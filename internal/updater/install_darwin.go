//go:build darwin && !ios

package updater

import (
	"context"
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

	startupLockMu   sync.Mutex
	startedLockFile *os.File
	ownsStartupLock bool
)

type codeSignInfo struct {
	AdHoc  bool
	TeamID string
}

type updateTransaction struct {
	FromVersion  string `json:"from_version"`
	ToVersion    string `json:"to_version"`
	BundleDir    string `json:"bundle_dir"`
	BundleName   string `json:"bundle_name"`
	BackupDir    string `json:"backup_dir"` // basename only, validated to start with stageDirPrefix
	HasStagedMCP bool   `json:"has_staged_mcp"`
	Started      bool   `json:"started"`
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
	stateDir := args[3]
	if err := runRelaunchHelper(parentPID, stateDir, defaultMacOpenBin, defaultExitWait, defaultHealthWait); err != nil {
		log.Printf("updater helper: %v", err)
		return true, 1
	}
	return true, 0
}

func runRelaunchHelper(parentPID int, stateDir, openBin string, exitWait, healthWait time.Duration) error {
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
			_ = rollbackUnderLock(stateDir, "", openBin, "Timed out waiting for Tamigo to exit; restored previous version.", false)
			return fmt.Errorf("timed out waiting for parent pid %d", parentPID)
		}
	}

	// Read validated target path under tx.lock before launching.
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
	targetApp, _, _, err := resolveValidatedTxPaths(tx, "")
	unlock()
	if err != nil {
		writeDiagnostic(errLogPath, "Update transaction metadata was invalid.")
		return err
	}

	// Launch the newly swapped bundle.
	launchErr := exec.Command(openBin, "-n", targetApp).Run()
	if launchErr == nil && healthWait > 0 {
		lockPath := filepath.Join(stateDir, "started.lock")
		deadline := time.Now().Add(healthWait)
		for time.Now().Before(deadline) {
			// Either the new app confirmed startup (removing tx.json) or reached
			// main() and created started.lock so PrepareStartupUpdate owns recovery.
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
	return rollbackUnderLock(stateDir, "", openBin, reason, true)
}

// rollbackUnderLock serializes with PrepareStartupUpdate / ConfirmStartupUpdate
// via tx.lock, re-checks whether confirmation or startup already succeeded, and
// atomically swaps backupApp back into targetApp via RENAME_SWAP. If swap fails,
// NEITHER bundle is deleted.
func rollbackUnderLock(stateDir, expectedTarget, openBin, reason string, relaunch bool) error {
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
	// If the new app reached main() before we took tx.lock, hand off ownership
	// to PrepareStartupUpdate / ConfirmStartupUpdate rather than racing it.
	if expectedTarget == "" {
		if _, statErr := os.Stat(lockPath); statErr == nil {
			return nil
		}
	}

	targetApp, backupParent, backupApp, err := resolveValidatedTxPaths(tx, expectedTarget)
	if err != nil {
		writeDiagnostic(errLogPath, "Update rollback aborted: invalid transaction paths.")
		return err
	}
	if !isRealDir(targetApp) || !isRealDir(backupApp) {
		writeDiagnostic(errLogPath, "Update rollback aborted: app or backup bundle missing; nothing deleted.")
		return fmt.Errorf("target or backup bundle missing")
	}

	if err := atomicSwapDirs(backupApp, targetApp); err != nil {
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

// PrepareStartupUpdate runs as early as possible during app startup (before UI
// initialization) to mark the first launch of a newly swapped version or roll
// back if a prior launch crashed before ConfirmStartupUpdate ran on window show.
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
	return prepareStartupUpdateIn(stateDir, runningApp, currentVersion, defaultMacOpenBin)
}

func prepareStartupUpdateIn(stateDir, runningApp, currentVersion, openBin string) bool {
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
	if strings.TrimPrefix(strings.TrimSpace(tx.ToVersion), "v") != strings.TrimPrefix(strings.TrimSpace(currentVersion), "v") {
		return false
	}
	targetApp, backupParent, backupApp, err := resolveValidatedTxPaths(tx, runningApp)
	if err != nil {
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
		startupLockMu.Unlock()
		return false
	}

	// tx.Started is already true AND we acquired started.lock: the previous launch
	// of ToVersion exited or crashed before ConfirmStartupUpdate ran on window show.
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

// ConfirmStartupUpdate runs ONLY after the newly launched app's main window has
// actually shown (Window.OnShow). When this process owns the startup lock for
// the active transaction, it commits any staged tamigo-mcp binary, removes the
// retained previous-version backup, clears the transaction, and returns any
// pending non-fatal warning (such as MCP replacement failure or prior rollback
// notice) so the app can surface it to the user.
func ConfirmStartupUpdate(currentVersion string) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	runningApp, ok := ResolveMacAppBundle(exe)
	if !ok {
		return ""
	}
	stateDir, err := defaultUpdateStateDir()
	if err != nil {
		return ""
	}
	mcpDst := ""
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		mcpDst = filepath.Join(home, ".local", "bin", "tamigo-mcp")
	}
	return confirmStartupUpdateIn(stateDir, runningApp, currentVersion, mcpDst)
}

func confirmStartupUpdateIn(stateDir, runningApp, currentVersion, mcpDst string) string {
	unlock, err := lockTx(stateDir)
	if err != nil {
		return ""
	}
	defer unlock()

	txPath := filepath.Join(stateDir, "tx.json")
	lockPath := filepath.Join(stateDir, "started.lock")
	errLogPath := diagnosticPath(stateDir)

	var warnings []string

	if tx, err := readTransaction(txPath); err == nil {
		startupLockMu.Lock()
		isOwner := ownsStartupLock
		startupLockMu.Unlock()

		if isOwner && strings.TrimPrefix(strings.TrimSpace(tx.ToVersion), "v") == strings.TrimPrefix(strings.TrimSpace(currentVersion), "v") {
			if _, backupParent, _, pathErr := resolveValidatedTxPaths(tx, runningApp); pathErr == nil {
				if tx.HasStagedMCP && mcpDst != "" {
					stagedMCP := filepath.Join(backupParent, stagedMCPName)
					if mcpErr := commitStagedMCP(stagedMCP, mcpDst); mcpErr != nil {
						warnings = append(warnings, fmt.Sprintf("Tamigo updated to v%s, but failed to update tamigo-mcp: %v", tx.ToVersion, mcpErr))
					}
				}
				_ = os.RemoveAll(backupParent)
				_ = os.Remove(txPath)
				releaseStartedLock(lockPath)
			}
		} else {
			// Another live process owns an active unconfirmed transaction; do not
			// touch tx.json, backupParent, or last-update.log yet.
			return ""
		}
	}

	if saved := strings.TrimSpace(readTextFileQuiet(errLogPath)); saved != "" {
		_ = os.Remove(errLogPath)
		warnings = append(warnings, saved)
	}
	return strings.Join(warnings, " ")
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
	startupLockMu.Unlock()
	if lockPath != "" {
		_ = os.Remove(lockPath)
	}
}

// StageAndScheduleInstall downloads the macOS DMG for info, verifies SHA-256
// (and Ed25519 manifest signature when ReleaseSigningPublicKeyHex is pinned),
// stages the new bundle inside an exclusively owned private directory, verifies
// the staged bundle's identity, version, and code signature (enforcing Apple's
// external Developer ID signing requirement when the running app is Developer-ID
// signed), stages any managed ~/.local/bin/tamigo-mcp binary inside the staging
// directory, persists an update transaction, atomically swaps the bundles via a
// single RENAME_SWAP syscall, and launches a detached relaunch helper.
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
	// binary yet; ConfirmStartupUpdate commits it only after the new window shows.
	hasStagedMCP := false
	if info.MCPAssetURL != "" && info.MCPAssetName != "" {
		if mcpSHA, ok := sums[info.MCPAssetName]; ok {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				cand := filepath.Join(home, ".local", "bin", "tamigo-mcp")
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

	unlock, err := lockTx(stateDir)
	if err != nil {
		return false, fmt.Errorf("updater: acquire transaction lock: %w", err)
	}
	txPath := filepath.Join(stateDir, "tx.json")
	startedLockPath := filepath.Join(stateDir, "started.lock")
	releaseStartedLock(startedLockPath)

	tx := updateTransaction{
		FromVersion:  info.CurrentVersion,
		ToVersion:    info.LatestVersion,
		BundleDir:    appParent,
		BundleName:   bundleName,
		BackupDir:    filepath.Base(stageParent),
		HasStagedMCP: hasStagedMCP,
		Started:      false,
	}
	if err := writeTransactionAtomic(txPath, tx); err != nil {
		unlock()
		return false, fmt.Errorf("updater: persist update transaction: %w", err)
	}

	// Single atomic kernel syscall swap: targetApp becomes vNext and stagedApp
	// (inside stageParent) becomes the intact vOld backup. Zero missing-app window.
	if err := atomicSwapDirs(stagedApp, targetApp); err != nil {
		_ = os.Remove(txPath)
		unlock()
		return false, fmt.Errorf("updater: atomic bundle swap failed: %w", err)
	}
	unlock()

	// Spawn the detached relaunch helper using the intact old executable now
	// residing in stagedApp (the backup copy of our currently running version).
	backupExe := filepath.Join(stagedApp, "Contents", "MacOS", filepath.Base(exe))
	cmd := exec.Command(backupExe, updaterHelperFlag, strconv.Itoa(os.Getpid()), stateDir)
	if err := cmd.Start(); err != nil {
		// Helper failed to spawn: atomically roll back right now while still running!
		if u2, lErr := lockTx(stateDir); lErr == nil {
			_ = atomicSwapDirs(stagedApp, targetApp)
			_ = os.Remove(txPath)
			u2()
		}
		return false, fmt.Errorf("updater: start relaunch helper: %w", err)
	}
	_ = cmd.Process.Release()
	cleanupStageParent = false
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
			return fmt.Errorf("updater: staged bundle failed Apple Developer ID requirement: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// developerIDRequirement returns the inline codesign -R argument (prefixed with
// "=" per Apple's Code Signing Guide so codesign parses it as a requirement
// string rather than a file path).
func developerIDRequirement(bundleID, teamID string) string {
	return fmt.Sprintf(`=anchor apple generic and identifier "%s" and certificate leaf[subject.OU] = "%s"`, bundleID, teamID)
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
	if expectedTargetApp != "" {
		wantClean := filepath.Clean(expectedTargetApp)
		gotResolved, err1 := filepath.EvalSymlinks(targetApp)
		wantResolved, err2 := filepath.EvalSymlinks(wantClean)
		match := targetApp == wantClean
		if err1 == nil && err2 == nil && gotResolved == wantResolved {
			match = true
		}
		if !match {
			return "", "", "", fmt.Errorf("transaction target %q does not match running bundle %q", targetApp, wantClean)
		}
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
