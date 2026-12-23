//go:build darwin && !ios

package updater

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	expectedMacBundleID = "sb.moe.tamigo"
	defaultMacOpenBin   = "/usr/bin/open"
	defaultHealthWait   = 10 * time.Second
	defaultExitWait     = 30 * time.Second
	stageDirPrefix      = ".tamigo-stage-"
	stagedMCPName       = "tamigo-mcp.staged"
	updaterHelperFlag   = "--tamigo-updater-helper"
)

var (
	macInstallMu      sync.Mutex
	canSelfUpdateOnce sync.Once
	canSelfUpdateVal  bool

	startupLockMu     sync.Mutex
	startedLockFile   *os.File
	ownsStartupLock   bool
	activeStartupTxID string
)

type codeSignInfo struct {
	AdHoc  bool
	TeamID string
}

type updateTransaction struct {
	TxID         string `json:"tx_id"`
	FromVersion  string `json:"from_version"`
	ToVersion    string `json:"to_version"`
	BundleDir    string `json:"bundle_dir"`
	BundleName   string `json:"bundle_name"`
	BackupDir    string `json:"backup_dir"` // basename only, validated to start with stageDirPrefix
	HasStagedMCP bool   `json:"has_staged_mcp"`
	Started      bool   `json:"started"`
	Committed    bool   `json:"committed"`
}

// CanSelfUpdateInPlace reports whether this process is running from a verified
// Tamigo macOS .app bundle that can be replaced and relaunched automatically.
// Result is cached for the lifetime of the process so reactive UI renders do not
// repeatedly invoke plutil on the UI thread.
func CanSelfUpdateInPlace() bool {
	canSelfUpdateOnce.Do(func() {
		canSelfUpdateVal = probeCanSelfUpdateInPlace()
	})
	return canSelfUpdateVal
}

func probeCanSelfUpdateInPlace() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	appDir, ok := ResolveMacAppBundle(exe)
	if !ok {
		return false
	}
	gotID, err := readBundlePlistString(context.Background(), appDir, "CFBundleIdentifier")
	return err == nil && gotID == expectedMacBundleID
}

// MaybeRunRelaunchHelper checks os.Args for the internal detached relaunch
// helper flag before Cocoa/UI initialization. Returns (true, exitCode) when the
// process was launched as the updater helper and should exit immediately.
func MaybeRunRelaunchHelper(args []string) (handled bool, exitCode int) {
	if len(args) < 4 || args[1] != updaterHelperFlag {
		return false, 0
	}
	parentPID, err := strconv.Atoi(args[2])
	if err != nil || parentPID < 0 {
		return true, 1
	}
	txID := strings.TrimSpace(args[3])
	if txID == "" {
		return true, 1
	}
	exe, err := os.Executable()
	if err != nil {
		return true, 1
	}
	selfBundle, ok := ResolveMacAppBundle(exe)
	if !ok {
		return true, 1
	}
	stateDir, err := defaultUpdateStateDir()
	if err != nil {
		return true, 1
	}
	if err := runRelaunchHelper(parentPID, txID, stateDir, selfBundle, defaultMacOpenBin, defaultExitWait, defaultHealthWait); err != nil {
		log.Printf("updater helper: %v", err)
		return true, 1
	}
	return true, 0
}

func runRelaunchHelper(parentPID int, expectedTxID, stateDir, selfBackupBundle, openBin string, exitWait, healthWait time.Duration) error {
	if expectedTxID == "" {
		return fmt.Errorf("missing transaction ID")
	}
	if openBin == "" {
		openBin = defaultMacOpenBin
	}
	errLogPath := diagnosticPath(stateDir)

	// Wait for the old app process to exit cleanly before launching the new bundle.
	if parentPID > 0 {
		deadline := time.Now().Add(exitWait)
		for time.Now().Before(deadline) {
			if err := syscall.Kill(parentPID, 0); errors.Is(err, syscall.ESRCH) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if err := syscall.Kill(parentPID, 0); !errors.Is(err, syscall.ESRCH) {
			_ = rollbackUnderLock(stateDir, expectedTxID, "", selfBackupBundle, openBin, "Timed out waiting for Tamigo to exit; restored previous version.", false)
			return fmt.Errorf("timed out waiting for parent pid %d", parentPID)
		}
	}

	// Read and validate transaction ownership & backup bundle identity under tx.lock.
	unlock, err := lockTx(stateDir)
	if err != nil {
		return err
	}
	txPath := filepath.Join(stateDir, "tx.json")
	tx, err := readTransaction(txPath)
	if err != nil {
		unlock()
		return nil // Already confirmed or cleaned up.
	}
	if tx.TxID != expectedTxID || tx.Committed {
		unlock()
		return nil // Owned by a different or already-committed transaction.
	}
	targetApp, _, backupApp, err := resolveValidatedTxPaths(tx, "")
	if err == nil && !samePath(selfBackupBundle, backupApp) {
		err = fmt.Errorf("helper bundle %q does not match transaction backup %q", selfBackupBundle, backupApp)
	}
	unlock()
	if err != nil {
		writeDiagnostic(errLogPath, "Update transaction validation failed.")
		return err
	}

	// Launch the newly swapped bundle.
	launchErr := exec.Command(openBin, "-n", targetApp).Run()
	if launchErr == nil && healthWait > 0 {
		lockPath := filepath.Join(stateDir, "started.lock")
		deadline := time.Now().Add(healthWait)
		for time.Now().Before(deadline) {
			if _, statErr := os.Stat(txPath); errors.Is(statErr, os.ErrNotExist) {
				return nil
			}
			if _, statErr := os.Stat(lockPath); statErr == nil {
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
		launchErr = fmt.Errorf("updated bundle did not reach startup within %s", healthWait)
	}
	if launchErr == nil {
		return nil
	}

	reason := fmt.Sprintf("Updated Tamigo v%s failed to start; restored v%s.", tx.ToVersion, tx.FromVersion)
	return rollbackUnderLock(stateDir, expectedTxID, "", selfBackupBundle, openBin, reason, true)
}

// rollbackUnderLock serializes with PrepareStartupUpdate / ConfirmStartupUpdate
// via tx.lock, verifies TxID and bundle identity, checks whether confirmation
// or startup already succeeded, and atomically swaps backupApp back into
// targetApp via RENAME_SWAP. If swap fails, NEITHER bundle is deleted.
func rollbackUnderLock(stateDir, expectedTxID, expectedTarget, expectedBackup, openBin, reason string, relaunch bool) error {
	return rollbackUnderLockWith(stateDir, expectedTxID, expectedTarget, expectedBackup, openBin, reason, relaunch, atomicSwapDirs)
}

func rollbackUnderLockWith(stateDir, expectedTxID, expectedTarget, expectedBackup, openBin, reason string, relaunch bool, swapFn func(string, string) error) error {
	unlock, err := lockTx(stateDir)
	if err != nil {
		return err
	}
	defer unlock()

	txPath := filepath.Join(stateDir, "tx.json")
	lockPath := filepath.Join(stateDir, "started.lock")
	errLogPath := diagnosticPath(stateDir)

	tx, err := readTransaction(txPath)
	if err != nil {
		return nil // Already confirmed or rolled back by another owner.
	}
	if expectedTxID != "" && tx.TxID != expectedTxID {
		return nil // Transaction replaced by a different ID; do not touch.
	}
	if tx.Committed {
		return nil // Already committed on healthy window show.
	}
	// If the new app reached main() and created started.lock before we took
	// tx.lock, hand off ownership to PrepareStartupUpdate / ConfirmStartupUpdate.
	if _, statErr := os.Stat(lockPath); statErr == nil {
		return nil
	}

	targetApp, backupParent, backupApp, err := resolveValidatedTxPaths(tx, expectedTarget)
	if err != nil {
		writeDiagnostic(errLogPath, "Update rollback aborted: invalid transaction paths.")
		return err
	}
	if expectedBackup != "" && !samePath(expectedBackup, backupApp) {
		return fmt.Errorf("helper backup %q does not match transaction backup %q", expectedBackup, backupApp)
	}
	if !isRealDir(targetApp) || !isRealDir(backupApp) {
		writeDiagnostic(errLogPath, "Update rollback aborted: app or backup bundle missing; nothing deleted.")
		return fmt.Errorf("target or backup bundle missing")
	}

	if err := swapFn(backupApp, targetApp); err != nil {
		writeDiagnostic(errLogPath, "Update rollback swap failed; both bundles preserved on disk.")
		return fmt.Errorf("atomic rollback swap failed: %w", err)
	}

	// Only delete the displaced broken bundle AFTER atomic swap restored targetApp.
	_ = os.RemoveAll(backupParent)
	_ = os.Remove(txPath)
	_ = os.Remove(lockPath)
	writeDiagnostic(errLogPath, reason)

	if relaunch {
		if openBin == "" {
			openBin = defaultMacOpenBin
		}
		cmd := exec.Command(openBin, "-n", targetApp)
		if err := cmd.Start(); err != nil {
			log.Printf("updater: failed to relaunch restored bundle %s: %v", targetApp, err)
			return err
		}
		_ = cmd.Process.Release()
	}
	return nil
}

// reconcileStaleTxLocked inspects an existing tx.json while tx.lock is held.
// It fails closed unless ALL of the following are positively verified:
//   - tx.json parses and !tx.Committed
//   - started.lock is absent (ENOENT) or unlocked via non-blocking flock
//   - readVerFn(targetApp) succeeds and matches tx.FromVersion
// Only then does it remove the leftover pre-swap / post-rollback transaction.
func reconcileStaleTxLocked(stateDir, runningApp string, readVerFn func(string) (string, error)) bool {
	if readVerFn == nil {
		return false
	}
	txPath := filepath.Join(stateDir, "tx.json")
	lockPath := filepath.Join(stateDir, "started.lock")

	tx, err := readTransaction(txPath)
	if err != nil {
		return false
	}
	if tx.Committed {
		return false
	}
	// Fail closed on any lock-open error other than ENOENT, or if flock fails.
	lf, openErr := os.OpenFile(lockPath, os.O_RDWR, 0o600)
	if openErr == nil {
		flockErr := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if flockErr != nil {
			_ = lf.Close()
			return false
		}
		_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
		_ = lf.Close()
	} else if !errors.Is(openErr, os.ErrNotExist) {
		return false
	}

	targetApp, backupParent, backupApp, pathErr := resolveValidatedTxPaths(tx, runningApp)
	if pathErr != nil {
		return false
	}

	// Require a successful, non-empty read of the installed bundle version;
	// never fall back to the caller's in-memory version.
	rawVer, vErr := readVerFn(targetApp)
	if vErr != nil {
		return false
	}
	installedVer := strings.TrimPrefix(strings.TrimSpace(rawVer), "v")
	fromVer := strings.TrimPrefix(strings.TrimSpace(tx.FromVersion), "v")
	if fromVer == "" || installedVer == "" || installedVer != fromVer {
		return false
	}

	// targetApp is positively confirmed to be FromVersion. Only clean backupParent
	// if backupApp is absent or positively confirmed NOT to be FromVersion.
	if isRealDir(backupApp) {
		bv, bErr := readVerFn(backupApp)
		if bErr == nil && strings.TrimSpace(bv) != "" && strings.TrimPrefix(strings.TrimSpace(bv), "v") != fromVer {
			_ = os.RemoveAll(backupParent)
		}
	} else {
		_ = os.RemoveAll(backupParent)
	}
	_ = os.Remove(txPath)
	_ = os.Remove(lockPath)
	return true
}

// PrepareStartupUpdate runs as early as possible during app startup (before UI
// initialization) to finish any interrupted post-commit cleanup, mark the first
// launch of a newly swapped version, or roll back if a prior launch crashed
// before ConfirmStartupUpdate committed on window show.
// Returns true when it restored and relaunched the previous version and this
// process should exit immediately.
func PrepareStartupUpdate(currentVersion string) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	runningApp, ok := ResolveMacAppBundle(exe)
	if !ok {
		return false
	}
	stateDir, err := defaultUpdateStateDir()
	if err != nil {
		return false
	}
	mcpDst := defaultManagedMCPPath()
	return prepareStartupUpdateIn(stateDir, runningApp, currentVersion, defaultMacOpenBin, mcpDst)
}

func prepareStartupUpdateIn(stateDir, runningApp, currentVersion, openBin, mcpDst string) bool {
	unlock, err := lockTx(stateDir)
	if err != nil {
		return false
	}
	defer unlock()

	txPath := filepath.Join(stateDir, "tx.json")
	lockPath := filepath.Join(stateDir, "started.lock")

	tx, err := readTransaction(txPath)
	if err != nil {
		return false
	}
	if strings.TrimSpace(tx.TxID) == "" {
		return false
	}
	if strings.TrimPrefix(strings.TrimSpace(tx.ToVersion), "v") != strings.TrimPrefix(strings.TrimSpace(currentVersion), "v") {
		// If we booted back into FromVersion after an interrupted pre-swap or
		// post-rollback transaction, reconcile the stale tx.json cleanly.
		reconcileStaleTxLocked(stateDir, runningApp, func(app string) (string, error) {
			return readBundlePlistString(context.Background(), app, "CFBundleShortVersionString")
		})
		return false
	}
	targetApp, backupParent, backupApp, err := resolveValidatedTxPaths(tx, runningApp)
	if err != nil {
		return false
	}

	// If a prior run already persisted Committed=true and crashed during final
	// MCP/backup cleanup, finish cleanup cleanly and NEVER roll back.
	if tx.Committed {
		if tx.HasStagedMCP && mcpDst != "" {
			stagedMCP := filepath.Join(backupParent, stagedMCPName)
			if _, statErr := os.Lstat(stagedMCP); statErr == nil {
				if mcpErr := commitStagedMCP(stagedMCP, mcpDst); mcpErr != nil {
					writeDiagnostic(diagnosticPath(stateDir), fmt.Sprintf("Tamigo updated to v%s, but failed to update tamigo-mcp: %v", tx.ToVersion, mcpErr))
				}
			}
		}
		_ = os.RemoveAll(backupParent)
		_ = os.Remove(txPath)
		releaseStartedLock(lockPath)
		return false
	}

	// Acquire non-blocking exclusive flock on started.lock. If another live
	// instance of ToVersion is already booting, flock returns EWOULDBLOCK and we
	// must NOT claim ownership or roll back.
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lf.Close()
		startupLockMu.Lock()
		ownsStartupLock = false
		activeStartupTxID = ""
		startupLockMu.Unlock()
		return false
	}

	if !tx.Started {
		tx.Started = true
		if err := writeTransactionAtomic(txPath, tx); err != nil {
			_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
			_ = lf.Close()
			return false
		}
		startupLockMu.Lock()
		if startedLockFile != nil {
			_ = startedLockFile.Close()
		}
		startedLockFile = lf
		ownsStartupLock = true
		activeStartupTxID = tx.TxID
		startupLockMu.Unlock()
		return false
	}

	// tx.Started is already true AND we acquired started.lock: the previous launch
	// of ToVersion exited or crashed before ConfirmStartupUpdate committed.
	defer func() {
		_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
		_ = lf.Close()
		_ = os.Remove(lockPath)
	}()

	if !isRealDir(targetApp) || !isRealDir(backupApp) {
		return false
	}
	if err := atomicSwapDirs(backupApp, targetApp); err != nil {
		writeDiagnostic(diagnosticPath(stateDir), "Failed to roll back crashed update; both bundles preserved.")
		return false
	}

	_ = os.RemoveAll(backupParent)
	_ = os.Remove(txPath)
	writeDiagnostic(diagnosticPath(stateDir), fmt.Sprintf("Rolled back failed update to v%s; restored v%s.", tx.ToVersion, tx.FromVersion))

	if openBin == "" {
		openBin = defaultMacOpenBin
	}
	cmd := exec.Command(openBin, "-n", targetApp)
	if err := cmd.Start(); err != nil {
		log.Printf("updater: failed to relaunch restored bundle %s: %v", targetApp, err)
		return false
	}
	_ = cmd.Process.Release()
	return true
}

func hasActiveStartupOwnership() bool {
	startupLockMu.Lock()
	defer startupLockMu.Unlock()
	return ownsStartupLock && activeStartupTxID != ""
}

// ConfirmStartupUpdate runs ONLY after the newly launched app's main window has
// actually shown (Window.OnShow). When this process owns the startup lock for
// the active TxID, it first persists Committed=true (making rollback impossible
// thereafter), then commits any staged tamigo-mcp binary, removes the retained
// previous-version backup, clears the transaction, and returns any pending
// non-fatal warning plus whether startup confirmation completed (false allows
// bounded automatic retry if persisting Committed=true transiently failed).
func ConfirmStartupUpdate(currentVersion string) (warning string, confirmed bool) {
	owner := hasActiveStartupOwnership()
	exe, err := os.Executable()
	if err != nil {
		if owner {
			return "Failed to resolve executable for update confirmation; will retry.", false
		}
		return "", true
	}
	runningApp, ok := ResolveMacAppBundle(exe)
	if !ok {
		if owner {
			return "Failed to resolve bundle for update confirmation; will retry.", false
		}
		return "", true
	}
	stateDir, err := defaultUpdateStateDir()
	if err != nil {
		if owner {
			return "Failed to resolve update state directory for confirmation; will retry.", false
		}
		return "", true
	}
	return confirmStartupUpdateIn(stateDir, runningApp, currentVersion, defaultManagedMCPPath())
}

func confirmStartupUpdateIn(stateDir, runningApp, currentVersion, mcpDst string) (string, bool) {
	unlock, err := lockTx(stateDir)
	if err != nil {
		if hasActiveStartupOwnership() {
			return "Failed to acquire update confirmation lock; will retry.", false
		}
		return "", true
	}
	defer unlock()

	txPath := filepath.Join(stateDir, "tx.json")
	lockPath := filepath.Join(stateDir, "started.lock")
	errLogPath := diagnosticPath(stateDir)

	var warnings []string

	tx, readErr := readTransaction(txPath)
	if readErr != nil {
		if !errors.Is(readErr, os.ErrNotExist) && hasActiveStartupOwnership() {
			return fmt.Sprintf("Failed to read update transaction for confirmation (%v); will retry.", readErr), false
		}
	} else {
		startupLockMu.Lock()
		isOwner := ownsStartupLock && activeStartupTxID != "" && activeStartupTxID == tx.TxID
		startupLockMu.Unlock()

		if isOwner && strings.TrimPrefix(strings.TrimSpace(tx.ToVersion), "v") == strings.TrimPrefix(strings.TrimSpace(currentVersion), "v") {
			_, backupParent, _, pathErr := resolveValidatedTxPaths(tx, runningApp)
			if pathErr != nil {
				return fmt.Sprintf("Failed to validate update paths for confirmation (%v); will retry.", pathErr), false
			}
			// Persist Committed=true BEFORE irreversible post-confirmation work
			// (such as replacing tamigo-mcp) so a crash here cannot roll back
			// the app while leaving the new MCP behind.
			tx.Committed = true
			if writeErr := writeTransactionAtomic(txPath, tx); writeErr != nil {
				return fmt.Sprintf("Failed to confirm update startup (%v); will retry.", writeErr), false
			}
			if tx.HasStagedMCP && mcpDst != "" {
				stagedMCP := filepath.Join(backupParent, stagedMCPName)
				if mcpErr := commitStagedMCP(stagedMCP, mcpDst); mcpErr != nil {
					warnings = append(warnings, fmt.Sprintf("Tamigo updated to v%s, but failed to update tamigo-mcp: %v", tx.ToVersion, mcpErr))
				}
			}
			_ = os.RemoveAll(backupParent)
			_ = os.Remove(txPath)
			releaseStartedLock(lockPath)
		} else {
			// Another live process owns an active unconfirmed transaction; do not
			// touch tx.json, backupParent, or last-update.log yet.
			return "", true
		}
	}

	if saved := strings.TrimSpace(readTextFileQuiet(errLogPath)); saved != "" {
		_ = os.Remove(errLogPath)
		warnings = append(warnings, saved)
	}
	return strings.Join(warnings, " "), true
}

func commitStagedMCP(stagedPath, dstPath string) error {
	srcInfo, err := os.Lstat(stagedPath)
	if err != nil || !srcInfo.Mode().IsRegular() {
		return fmt.Errorf("staged tamigo-mcp missing or not a regular file")
	}
	dstInfo, err := os.Lstat(dstPath)
	if err != nil || !dstInfo.Mode().IsRegular() || dstInfo.Mode()&0o111 == 0 {
		return fmt.Errorf("destination tamigo-mcp is not a regular executable")
	}

	dstDir := filepath.Dir(dstPath)
	srcFile, err := os.Open(stagedPath)
	if err != nil {
		return err
	}
	defer func() { _ = srcFile.Close() }()

	tmp, err := os.CreateTemp(dstDir, ".tamigo-mcp.commit-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmp, io.LimitReader(srcFile, MaxMCPBinaryBytes+1)); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func releaseStartedLock(lockPath string) {
	startupLockMu.Lock()
	if startedLockFile != nil {
		_ = syscall.Flock(int(startedLockFile.Fd()), syscall.LOCK_UN)
		_ = startedLockFile.Close()
		startedLockFile = nil
	}
	ownsStartupLock = false
	activeStartupTxID = ""
	startupLockMu.Unlock()
	if lockPath != "" {
		_ = os.Remove(lockPath)
	}
}

// StageAndScheduleInstall downloads the macOS DMG for info, verifies SHA-256
// (and Ed25519 manifest signature when ReleaseSigningPublicKeyHex is pinned),
// stages the new bundle inside an exclusively owned private directory, verifies
// the staged bundle's identity, version, and code signature (enforcing Apple
// TN3127 Developer ID Application requirements when the running app is
// Developer-ID signed), stages any managed ~/.local/bin/tamigo-mcp binary inside
// the staging directory, rejects overlapping active transactions, persists a
// uniquely identified update transaction, atomically swaps the bundles via
// RENAME_SWAP, and launches a detached relaunch helper.
func StageAndScheduleInstall(
	ctx context.Context,
	client *http.Client,
	info ReleaseInfo,
	onProgress func(stage ProgressStage, downloaded, total int64),
) (relaunchScheduled bool, err error) {
	if !macInstallMu.TryLock() {
		return false, fmt.Errorf("updater: another update installation is already in progress")
	}
	defer macInstallMu.Unlock()

	if !info.UpdateAvailable {
		return false, fmt.Errorf("updater: no newer release available")
	}
	if info.AssetURL == "" || info.AssetName == "" || info.ChecksumsURL == "" {
		return false, fmt.Errorf("updater: release metadata missing verified macOS DMG or SHA256SUMS.txt")
	}
	exe, err := os.Executable()
	if err != nil {
		return false, fmt.Errorf("updater: resolve executable: %w", err)
	}
	targetApp, ok := ResolveMacAppBundle(exe)
	if !ok {
		return false, fmt.Errorf("updater: automatic install requires running from Tamigo.app")
	}
	targetID, err := readBundlePlistString(ctx, targetApp, "CFBundleIdentifier")
	if err != nil || targetID != expectedMacBundleID {
		return false, fmt.Errorf("updater: running bundle %q has unexpected identifier %q", targetApp, targetID)
	}
	runningSign, err := inspectCodeSign(ctx, targetApp)
	if err != nil {
		return false, fmt.Errorf("updater: inspect running app signature: %w", err)
	}

	appParent := filepath.Dir(targetApp)
	if err := checkDirWritable(appParent); err != nil {
		return false, fmt.Errorf("updater: %s is not writable (%w); download manually from GitHub Releases", appParent, err)
	}
	stateDir, err := defaultUpdateStateDir()
	if err != nil {
		return false, err
	}

	report := func(stage ProgressStage, dl, total int64) {
		if onProgress != nil {
			onProgress(stage, dl, total)
		}
	}

	report(StageChecksums, 0, 0)
	sums, err := FetchChecksums(ctx, client, info.ChecksumsURL, info.ChecksumsSigURL)
	if err != nil {
		return false, err
	}
	dmgSHA, ok := sums[info.AssetName]
	if !ok {
		return false, fmt.Errorf("updater: %s missing from SHA256SUMS.txt", info.AssetName)
	}

	workDir, err := os.MkdirTemp("", "tamigo-update-*")
	if err != nil {
		return false, fmt.Errorf("updater: create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	dmgPath := filepath.Join(workDir, info.AssetName)
	report(StageDownloading, 0, info.AssetSize)
	if err := DownloadAndVerify(ctx, client, info.AssetURL, dmgSHA, dmgPath, MaxAssetDownloadBytes, func(dl, total int64) {
		if total <= 0 {
			total = info.AssetSize
		}
		report(StageDownloading, dl, total)
	}); err != nil {
		return false, err
	}

	report(StageVerifying, 0, 0)
	mntDir := filepath.Join(workDir, "mnt")
	if err := os.MkdirAll(mntDir, 0o700); err != nil {
		return false, fmt.Errorf("updater: create mount dir: %w", err)
	}
	if out, err := exec.CommandContext(ctx, "hdiutil", "attach", "-nobrowse", "-readonly", "-mountpoint", mntDir, dmgPath).CombinedOutput(); err != nil {
		return false, fmt.Errorf("updater: mount DMG: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	detached := false
	detachDMG := func() error {
		if detached {
			return nil
		}
		for attempt := 0; attempt < 2; attempt++ {
			dCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			args := []string{"detach", mntDir, "-quiet"}
			if attempt == 1 {
				args = []string{"detach", mntDir, "-force", "-quiet"}
			}
			err := exec.CommandContext(dCtx, "hdiutil", args...).Run()
			cancel()
			if err == nil {
				detached = true
				return nil
			}
			time.Sleep(500 * time.Millisecond)
		}
		return fmt.Errorf("updater: failed to detach mounted DMG at %s", mntDir)
	}
	defer func() {
		if dErr := detachDMG(); dErr != nil {
			log.Printf("%v", dErr)
		}
	}()

	srcApp := filepath.Join(mntDir, "Tamigo.app")
	if !isRealDir(srcApp) {
		return false, fmt.Errorf("updater: mounted DMG does not contain a valid Tamigo.app directory")
	}

	// Stage into an exclusively created 0700 directory on the same filesystem as
	// targetApp, THEN verify the staged artifact (eliminating DMG-to-stage TOCTOU).
	stageParent, err := os.MkdirTemp(appParent, stageDirPrefix+"*")
	if err != nil {
		return false, fmt.Errorf("updater: create exclusive staging dir: %w", err)
	}
	cleanupStageParent := true
	defer func() {
		if cleanupStageParent {
			_ = os.RemoveAll(stageParent)
		}
	}()
	bundleName := filepath.Base(targetApp)
	stagedApp := filepath.Join(stageParent, bundleName)
	if out, err := exec.CommandContext(ctx, "ditto", srcApp, stagedApp).CombinedOutput(); err != nil {
		return false, fmt.Errorf("updater: stage app bundle: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	if dErr := detachDMG(); dErr != nil {
		log.Printf("%v", dErr)
	}
	_ = os.Remove(dmgPath)

	if err := verifyStagedMacBundle(ctx, stagedApp, info.LatestVersion, runningSign); err != nil {
		return false, err
	}

	// Stage ~/.local/bin/tamigo-mcp inside stageParent without touching the user's
	// binary yet; ConfirmStartupUpdate commits it only after Committed=true.
	hasStagedMCP := false
	if info.MCPAssetURL != "" && info.MCPAssetName != "" {
		if mcpSHA, ok := sums[info.MCPAssetName]; ok {
			if cand := defaultManagedMCPPath(); cand != "" {
				if st, lErr := os.Lstat(cand); lErr == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
					mcpArchive := filepath.Join(workDir, info.MCPAssetName)
					if err := DownloadAndVerify(ctx, client, info.MCPAssetURL, mcpSHA, mcpArchive, MaxMCPBinaryBytes, nil); err != nil {
						return false, fmt.Errorf("updater: download tamigo-mcp: %w", err)
					}
					stagedPath := filepath.Join(stageParent, stagedMCPName)
					if err := ExtractTarGzBinary(ctx, mcpArchive, "tamigo-mcp", stagedPath, MaxMCPBinaryBytes); err != nil {
						return false, fmt.Errorf("updater: stage tamigo-mcp: %w", err)
					}
					hasStagedMCP = true
				}
			}
		}
	}

	report(StageInstalling, 0, 0)

	tx := updateTransaction{
		TxID:         newTxID(),
		FromVersion:  info.CurrentVersion,
		ToVersion:    info.LatestVersion,
		BundleDir:    appParent,
		BundleName:   bundleName,
		BackupDir:    filepath.Base(stageParent),
		HasStagedMCP: hasStagedMCP,
		Started:      false,
		Committed:    false,
	}
	backupExe := filepath.Join(stagedApp, "Contents", "MacOS", filepath.Base(exe))
	startHelper := func(exePath string, args ...string) error {
		cmd := exec.Command(exePath, args...)
		if err := cmd.Start(); err != nil {
			return err
		}
		_ = cmd.Process.Release()
		return nil
	}

	ownershipTransferred, err := commitSwapAndLaunchHelper(
		stateDir,
		targetApp,
		stageParent,
		stagedApp,
		backupExe,
		os.Getpid(),
		tx,
		func(app string) (string, error) { return readBundlePlistString(ctx, app, "CFBundleShortVersionString") },
		atomicSwapDirs,
		startHelper,
	)
	if ownershipTransferred {
		cleanupStageParent = false
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// commitSwapAndLaunchHelper is the testable production handoff from installer to
// detached relaunch helper. Before rejecting an existing tx.json, it reconciles
// any stale interrupted pre-swap or post-rollback transaction. Once the initial
// swap succeeds, ownership of stageParent (now holding the previous app backup)
// is transferred immediately, and helper-spawn failure uses the same guarded
// rollbackUnderLockWith semantics (verifying TxID, Committed, and started.lock).
func commitSwapAndLaunchHelper(
	stateDir, targetApp, stageParent, stagedApp, backupExe string,
	parentPID int,
	tx updateTransaction,
	readVerFn func(string) (string, error),
	swapFn func(string, string) error,
	startHelperFn func(string, ...string) error,
) (ownershipTransferred bool, err error) {
	unlock, err := lockTx(stateDir)
	if err != nil {
		return false, fmt.Errorf("updater: acquire transaction lock: %w", err)
	}
	txPath := filepath.Join(stateDir, "tx.json")
	startedLockPath := filepath.Join(stateDir, "started.lock")

	// Reconcile stale interrupted transactions (e.g. crash before swap or after
	// rollback swap), then reject any genuinely active overlapping transaction.
	if _, statErr := os.Stat(txPath); statErr == nil {
		reconcileStaleTxLocked(stateDir, targetApp, readVerFn)
	}
	if existing, rErr := readTransaction(txPath); rErr == nil {
		unlock()
		return false, fmt.Errorf("updater: another update transaction (%s -> v%s) is already active", existing.TxID, existing.ToVersion)
	} else if !errors.Is(rErr, os.ErrNotExist) {
		unlock()
		return false, fmt.Errorf("updater: inspect existing transaction: %w", rErr)
	}

	releaseStartedLock(startedLockPath)

	if err := writeTransactionAtomic(txPath, tx); err != nil {
		unlock()
		return false, fmt.Errorf("updater: persist update transaction: %w", err)
	}

	// Single atomic kernel syscall swap: targetApp becomes vNext and stagedApp
	// (inside stageParent) becomes the intact vOld backup.
	if err := swapFn(stagedApp, targetApp); err != nil {
		_ = os.Remove(txPath)
		unlock()
		return false, fmt.Errorf("updater: atomic bundle swap failed: %w", err)
	}
	// Transfer ownership immediately: stageParent now holds the ONLY known-good
	// backup of the previous app and MUST NOT be deleted by deferred cleanup.
	ownershipTransferred = true
	unlock()

	if startErr := startHelperFn(backupExe, updaterHelperFlag, strconv.Itoa(parentPID), tx.TxID); startErr != nil {
		// Use the same guarded rollback path (checks TxID, Committed, started.lock)
		// so we never clobber a newly launched instance that already claimed ownership.
		_ = rollbackUnderLockWith(
			stateDir,
			tx.TxID,
			targetApp,
			stagedApp,
			"",
			"Failed to start relaunch helper; restored previous version.",
			false,
			swapFn,
		)
		return true, fmt.Errorf("updater: start relaunch helper: %w", startErr)
	}
	return true, nil
}

func atomicSwapDirs(pathA, pathB string) error {
	if !isRealDir(pathA) || !isRealDir(pathB) {
		return fmt.Errorf("atomic swap requires two real non-symlink directories")
	}
	return unix.RenameatxNp(unix.AT_FDCWD, pathA, unix.AT_FDCWD, pathB, unix.RENAME_SWAP)
}

func verifyStagedMacBundle(ctx context.Context, stagedApp, wantVersion string, runningSign codeSignInfo) error {
	if !isRealDir(stagedApp) {
		return fmt.Errorf("updater: staged app bundle is missing or not a real directory")
	}
	gotID, err := readBundlePlistString(ctx, stagedApp, "CFBundleIdentifier")
	if err != nil {
		return fmt.Errorf("updater: inspect staged bundle identifier: %w", err)
	}
	if gotID != expectedMacBundleID {
		return fmt.Errorf("updater: unexpected staged bundle identifier %q (want %q)", gotID, expectedMacBundleID)
	}
	gotVer, err := readBundlePlistString(ctx, stagedApp, "CFBundleShortVersionString")
	if err != nil {
		return fmt.Errorf("updater: inspect staged bundle version: %w", err)
	}
	if strings.TrimPrefix(gotVer, "v") != strings.TrimPrefix(wantVersion, "v") {
		return fmt.Errorf("updater: staged bundle version %q does not match release %q", gotVer, wantVersion)
	}
	if out, err := exec.CommandContext(ctx, "codesign", "--verify", "--deep", "--strict", stagedApp).CombinedOutput(); err != nil {
		return fmt.Errorf("updater: staged code signature verification failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	stagedSign, err := inspectCodeSign(ctx, stagedApp)
	if err != nil {
		return fmt.Errorf("updater: inspect staged bundle signature: %w", err)
	}
	if !runningSign.AdHoc {
		if stagedSign.AdHoc || stagedSign.TeamID != runningSign.TeamID {
			return fmt.Errorf("updater: staged bundle signer (adHoc=%v team=%q) does not match running Developer ID team %q", stagedSign.AdHoc, stagedSign.TeamID, runningSign.TeamID)
		}
		req := developerIDRequirement(expectedMacBundleID, runningSign.TeamID)
		if out, err := exec.CommandContext(ctx, "codesign", "--verify", "--deep", "--strict", "-R", req, stagedApp).CombinedOutput(); err != nil {
			return fmt.Errorf("updater: staged bundle failed Apple Developer ID Application requirement: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// developerIDRequirement returns the inline codesign -R argument (prefixed with
// "=" per Apple's Code Signing Guide and TN3127) restricting verification to
// Apple Developer ID Application certificates (intermediate OID 1.2.840.113635.100.6.2.6,
// leaf OID 1.2.840.113635.100.6.1.13) for the given bundle ID and Team ID.
func developerIDRequirement(bundleID, teamID string) string {
	return fmt.Sprintf(
		`=anchor apple generic and identifier "%s" and certificate 1[field.1.2.840.113635.100.6.2.6] /* exists */ and certificate leaf[field.1.2.840.113635.100.6.1.13] and certificate leaf[subject.OU] = "%s"`,
		bundleID,
		teamID,
	)
}

func readBundlePlistString(ctx context.Context, appDir, key string) (string, error) {
	plistPath := filepath.Join(appDir, "Contents", "Info.plist")
	out, err := exec.CommandContext(ctx, "plutil", "-extract", key, "raw", plistPath).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func inspectCodeSign(ctx context.Context, appDir string) (codeSignInfo, error) {
	out, err := exec.CommandContext(ctx, "codesign", "-dv", "--verbose=2", appDir).CombinedOutput()
	if err != nil {
		return codeSignInfo{}, fmt.Errorf("codesign -dv failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return parseCodeSignOutput(string(out))
}

func parseCodeSignOutput(output string) (codeSignInfo, error) {
	var sawAdHoc bool
	var sawAuthority bool
	var sawTeamLine bool
	var teamVal string

	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		switch {
		case line == "Signature=adhoc":
			sawAdHoc = true
		case strings.HasPrefix(line, "Authority="):
			if strings.TrimSpace(strings.TrimPrefix(line, "Authority=")) != "" {
				sawAuthority = true
			}
		case strings.HasPrefix(line, "TeamIdentifier="):
			sawTeamLine = true
			teamVal = strings.TrimSpace(strings.TrimPrefix(line, "TeamIdentifier="))
		}
	}

	if sawAdHoc {
		if sawAuthority || (teamVal != "" && teamVal != "not set") {
			return codeSignInfo{}, fmt.Errorf("contradictory codesign output: adhoc signature with authority/team %q", teamVal)
		}
		return codeSignInfo{AdHoc: true}, nil
	}

	if !sawTeamLine || teamVal == "" || teamVal == "not set" {
		return codeSignInfo{}, fmt.Errorf("unrecognized codesign output: neither adhoc nor valid TeamIdentifier")
	}
	if !isValidTeamID(teamVal) {
		return codeSignInfo{}, fmt.Errorf("invalid TeamIdentifier %q", teamVal)
	}
	return codeSignInfo{AdHoc: false, TeamID: teamVal}, nil
}

func isValidTeamID(s string) bool {
	if len(s) < 4 || len(s) > 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func resolveValidatedTxPaths(tx updateTransaction, expectedTargetApp string) (targetApp, backupParent, backupApp string, err error) {
	if !isSafeAbsolutePath(tx.BundleDir) {
		return "", "", "", fmt.Errorf("invalid bundle_dir %q", tx.BundleDir)
	}
	if tx.BundleName == "" || filepath.Base(tx.BundleName) != tx.BundleName || !strings.HasSuffix(tx.BundleName, ".app") || strings.Contains(tx.BundleName, "..") {
		return "", "", "", fmt.Errorf("invalid bundle_name %q", tx.BundleName)
	}
	if tx.BackupDir == "" || filepath.Base(tx.BackupDir) != tx.BackupDir || !strings.HasPrefix(tx.BackupDir, stageDirPrefix) || strings.Contains(tx.BackupDir, "..") {
		return "", "", "", fmt.Errorf("invalid backup_dir %q", tx.BackupDir)
	}
	targetApp = filepath.Join(tx.BundleDir, tx.BundleName)
	if expectedTargetApp != "" && !samePath(targetApp, expectedTargetApp) {
		return "", "", "", fmt.Errorf("transaction target %q does not match running bundle %q", targetApp, expectedTargetApp)
	}
	backupParent = filepath.Join(tx.BundleDir, tx.BackupDir)
	if filepath.Dir(backupParent) != tx.BundleDir {
		return "", "", "", fmt.Errorf("backup_parent escapes bundle_dir")
	}
	if st, lErr := os.Lstat(backupParent); lErr == nil && st.Mode()&os.ModeSymlink != 0 {
		return "", "", "", fmt.Errorf("backup_parent must not be a symlink")
	}
	backupApp = filepath.Join(backupParent, tx.BundleName)
	return targetApp, backupParent, backupApp, nil
}

func samePath(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if ca == cb {
		return true
	}
	ra, err1 := filepath.EvalSymlinks(ca)
	rb, err2 := filepath.EvalSymlinks(cb)
	return err1 == nil && err2 == nil && ra == rb
}

func lockTx(stateDir string) (func(), error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(stateDir, "tx.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

func diagnosticPath(stateDir string) string {
	return filepath.Join(stateDir, "last-update.log")
}

func defaultManagedMCPPath() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".local", "bin", "tamigo-mcp")
	}
	return ""
}

func defaultUpdateStateDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(base) == "" {
		return "", fmt.Errorf("updater: resolve user cache dir: %w", err)
	}
	dir := filepath.Join(base, expectedMacBundleID, "updater")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("updater: create updater state dir: %w", err)
	}
	return dir, nil
}

func readTransaction(path string) (updateTransaction, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return updateTransaction{}, err
	}
	var tx updateTransaction
	if err := json.Unmarshal(raw, &tx); err != nil {
		return updateTransaction{}, err
	}
	return tx, nil
}

func writeTransactionAtomic(path string, tx updateTransaction) error {
	data, err := json.Marshal(tx)
	if err != nil {
		return err
	}
	return writeTextAtomic(path, string(data)+"\n")
}

func writeTextAtomic(path, content string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tx-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func readTextFileQuiet(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func writeDiagnostic(path, msg string) {
	if !isSafeAbsolutePath(path) {
		return
	}
	_ = writeTextAtomic(path, msg+"\n")
}

func isSafeAbsolutePath(p string) bool {
	return p != "" && filepath.IsAbs(p) && filepath.Clean(p) == p
}

func isRealDir(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0
}

func checkDirWritable(dir string) error {
	tmp, err := os.CreateTemp(dir, ".tamigo-write-check-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(name)
	return nil
}

func newTxID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}
