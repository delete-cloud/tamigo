//go:build darwin && !ios

package updater

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
)

const (
	expectedMacBundleID = "sb.moe.tamigo"
	defaultMacOpenBin   = "/usr/bin/open"
	defaultHealthChecks = 50 // 50 * 200ms = 10s wait for new binary to reach main()
)

var (
	macInstallMu      sync.Mutex
	canSelfUpdateOnce sync.Once
	canSelfUpdateVal  bool

	startedLockMu   sync.Mutex
	startedLockFile *os.File
)

type codeSignInfo struct {
	AdHoc  bool
	TeamID string
}

type updateTransaction struct {
	FromVersion  string `json:"from_version"`
	ToVersion    string `json:"to_version"`
	TargetApp    string `json:"target_app"`
	BackupApp    string `json:"backup_app"`
	BackupParent string `json:"backup_parent"`
	StagedApp    string `json:"staged_app"`
	StageParent  string `json:"stage_parent"`
	ErrLog       string `json:"err_log"`
	Started      bool   `json:"started"`
}

type swapSpec struct {
	PID          int
	TargetApp    string
	StagedApp    string
	BackupApp    string
	StageParent  string
	WorkDir      string
	MCPDst       string
	MCPStaged    string
	ErrLog       string
	TxStateFile  string
	StartedLock  string
	OpenBin      string
	HealthChecks int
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

// PrepareStartupUpdate runs as early as possible during app startup (before UI
// initialization) to recover from an interrupted mid-swap or roll back a newly
// installed version that crashed before calling ConfirmStartupUpdate.
// Returns true when it restored and relaunched the previous version and this
// process should exit immediately.
func PrepareStartupUpdate(currentVersion string) bool {
	stateDir, err := defaultUpdateStateDir()
	if err != nil {
		return false
	}
	return prepareStartupUpdateIn(stateDir, currentVersion, defaultMacOpenBin)
}

func prepareStartupUpdateIn(stateDir, currentVersion, openBin string) bool {
	txPath := filepath.Join(stateDir, "tx.json")
	statePath := filepath.Join(stateDir, "tx.state")
	lockPath := filepath.Join(stateDir, "started.lock")

	tx, err := readTransaction(txPath)
	if err != nil {
		return false
	}
	txState := strings.TrimSpace(readTextFileQuiet(statePath))
	if txState == "" || txState == "aborted" {
		_ = os.Remove(txPath)
		_ = os.Remove(statePath)
		_ = os.Remove(lockPath)
		return false
	}

	if txState == "swapping" {
		// Previous swap helper was killed mid-swap (e.g. SIGKILL / power loss).
		if isSafeAbsolutePath(tx.TargetApp) && isSafeAbsolutePath(tx.BackupApp) {
			if _, statErr := os.Lstat(tx.TargetApp); errors.Is(statErr, os.ErrNotExist) && isRealDir(tx.BackupApp) {
				if renErr := os.Rename(tx.BackupApp, tx.TargetApp); renErr == nil {
					if isSafeAbsolutePath(tx.BackupParent) {
						_ = os.RemoveAll(tx.BackupParent)
					}
					if isSafeAbsolutePath(tx.StageParent) {
						_ = os.RemoveAll(tx.StageParent)
					}
					writeDiagnostic(tx.ErrLog, "Recovered Tamigo from an interrupted update.")
					_ = os.Remove(txPath)
					_ = os.Remove(statePath)
					_ = os.Remove(lockPath)
				}
			}
		}
		return false
	}

	if txState != "launched" {
		return false
	}
	if strings.TrimPrefix(strings.TrimSpace(tx.ToVersion), "v") != strings.TrimPrefix(strings.TrimSpace(currentVersion), "v") {
		return false
	}

	// Acquire non-blocking exclusive flock on started.lock. If another live
	// instance of ToVersion is already booting, flock returns EWOULDBLOCK and we
	// must not falsely roll back.
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lf.Close()
		return false
	}

	if !tx.Started {
		tx.Started = true
		if err := writeTransactionAtomic(txPath, tx); err != nil {
			_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
			_ = lf.Close()
			return false
		}
		startedLockMu.Lock()
		if startedLockFile != nil {
			_ = startedLockFile.Close()
		}
		startedLockFile = lf
		startedLockMu.Unlock()
		return false
	}

	// tx.Started is already true AND we acquired the lock: the previous launch of
	// ToVersion exited or crashed before calling ConfirmStartupUpdate. Roll back!
	defer func() {
		_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
		_ = lf.Close()
		_ = os.Remove(lockPath)
	}()

	if !isSafeAbsolutePath(tx.TargetApp) || !isSafeAbsolutePath(tx.BackupApp) || !isSafeAbsolutePath(tx.BackupParent) {
		return false
	}
	if !isRealDir(tx.TargetApp) || !isRealDir(tx.BackupApp) {
		return false
	}

	failedApp := filepath.Join(tx.BackupParent, "Tamigo.failed.app")
	_ = os.RemoveAll(failedApp)
	if err := os.Rename(tx.TargetApp, failedApp); err != nil {
		return false
	}
	if err := os.Rename(tx.BackupApp, tx.TargetApp); err != nil {
		_ = os.Rename(failedApp, tx.TargetApp)
		return false
	}

	_ = os.RemoveAll(tx.BackupParent)
	_ = os.Remove(txPath)
	_ = os.Remove(statePath)
	writeDiagnostic(tx.ErrLog, fmt.Sprintf("Rolled back failed update to v%s; restored v%s.", tx.ToVersion, tx.FromVersion))

	if openBin == "" {
		openBin = defaultMacOpenBin
	}
	cmd := exec.Command(openBin, "-n", tx.TargetApp)
	if err := cmd.Start(); err != nil {
		log.Printf("updater: failed to relaunch restored bundle %s: %v", tx.TargetApp, err)
		return false
	}
	_ = cmd.Process.Release()
	return true
}

// ConfirmStartupUpdate runs once the newly launched UI has mounted. It cleans up
// the retained previous-version backup after a healthy update and returns any
// pending non-fatal update warning (such as MCP replacement failure or rollback
// notice) so the app can surface it to the user.
func ConfirmStartupUpdate(currentVersion string) string {
	stateDir, err := defaultUpdateStateDir()
	if err != nil {
		return ""
	}
	return confirmStartupUpdateIn(stateDir, currentVersion)
}

func confirmStartupUpdateIn(stateDir, currentVersion string) string {
	txPath := filepath.Join(stateDir, "tx.json")
	statePath := filepath.Join(stateDir, "tx.state")
	lockPath := filepath.Join(stateDir, "started.lock")
	errLogPath := filepath.Join(stateDir, "last-update.log")

	if tx, err := readTransaction(txPath); err == nil {
		txState := strings.TrimSpace(readTextFileQuiet(statePath))
		if tx.ErrLog != "" {
			errLogPath = tx.ErrLog
		}
		if txState == "launched" && strings.TrimPrefix(strings.TrimSpace(tx.ToVersion), "v") == strings.TrimPrefix(strings.TrimSpace(currentVersion), "v") {
			if isSafeAbsolutePath(tx.BackupParent) {
				_ = os.RemoveAll(tx.BackupParent)
			}
			_ = os.Remove(txPath)
			_ = os.Remove(statePath)
			releaseStartedLock(lockPath)
		}
	}

	warn := strings.TrimSpace(readTextFileQuiet(errLogPath))
	if warn != "" {
		_ = os.Remove(errLogPath)
	}
	return warn
}

func releaseStartedLock(lockPath string) {
	startedLockMu.Lock()
	if startedLockFile != nil {
		_ = syscall.Flock(int(startedLockFile.Fd()), syscall.LOCK_UN)
		_ = startedLockFile.Close()
		startedLockFile = nil
	}
	startedLockMu.Unlock()
	if lockPath != "" {
		_ = os.Remove(lockPath)
	}
}

// StageAndScheduleInstall downloads the macOS DMG for info, verifies SHA-256
// (and Ed25519 manifest signature when ReleaseSigningPublicKeyHex is pinned),
// stages the new bundle inside an exclusively owned private directory, verifies
// the staged bundle's identity, version, and code signature (enforcing Apple's
// external Developer ID signing requirement when the running app is Developer-ID
// signed), stages any managed ~/.local/bin/tamigo-mcp binary, persists an update
// transaction, and launches a detached helper that coordinates swap, rollback,
// backup retention until startup confirmation, and relaunch once this process exits.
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
	cleanupWorkDir := true
	defer func() {
		if cleanupWorkDir {
			_ = os.RemoveAll(workDir)
		}
	}()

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
	stageParent, err := os.MkdirTemp(appParent, ".tamigo-stage-*")
	if err != nil {
		return false, fmt.Errorf("updater: create exclusive staging dir: %w", err)
	}
	cleanupStageParent := true
	defer func() {
		if cleanupStageParent {
			_ = os.RemoveAll(stageParent)
		}
	}()
	stagedApp := filepath.Join(stageParent, "Tamigo.app")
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

	// Stage ~/.local/bin/tamigo-mcp separately (without overwriting yet) when the
	// user has a regular managed executable there; the swap helper commits MCP
	// only after Tamigo.app swap and launch succeed.
	var mcpDst, mcpStaged string
	if info.MCPAssetURL != "" && info.MCPAssetName != "" {
		if mcpSHA, ok := sums[info.MCPAssetName]; ok {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				cand := filepath.Join(home, ".local", "bin", "tamigo-mcp")
				if st, lErr := os.Lstat(cand); lErr == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
					mcpArchive := filepath.Join(workDir, info.MCPAssetName)
					if err := DownloadAndVerify(ctx, client, info.MCPAssetURL, mcpSHA, mcpArchive, MaxMCPBinaryBytes, nil); err != nil {
						return false, fmt.Errorf("updater: download tamigo-mcp: %w", err)
					}
					stagedPath := filepath.Join(filepath.Dir(cand), ".tamigo-mcp.staged-"+randomSuffix())
					if err := ExtractTarGzBinary(ctx, mcpArchive, "tamigo-mcp", stagedPath, MaxMCPBinaryBytes); err != nil {
						return false, fmt.Errorf("updater: stage tamigo-mcp: %w", err)
					}
					mcpDst = cand
					mcpStaged = stagedPath
				}
			}
		}
	}
	cleanupMCPStaged := true
	defer func() {
		if cleanupMCPStaged && mcpStaged != "" {
			_ = os.Remove(mcpStaged)
		}
	}()

	report(StageInstalling, 0, 0)
	backupParent, err := os.MkdirTemp(appParent, ".tamigo-backup-*")
	if err != nil {
		return false, fmt.Errorf("updater: create backup dir: %w", err)
	}
	cleanupBackupParent := true
	defer func() {
		if cleanupBackupParent {
			_ = os.RemoveAll(backupParent)
		}
	}()
	backupApp := filepath.Join(backupParent, "Tamigo.app")
	txPath := filepath.Join(stateDir, "tx.json")
	txStatePath := filepath.Join(stateDir, "tx.state")
	startedLockPath := filepath.Join(stateDir, "started.lock")
	errLog := filepath.Join(stateDir, "last-update.log")

	// Clear any stale lock file from a prior completed/aborted run before launching.
	releaseStartedLock(startedLockPath)

	tx := updateTransaction{
		FromVersion:  info.CurrentVersion,
		ToVersion:    info.LatestVersion,
		TargetApp:    targetApp,
		BackupApp:    backupApp,
		BackupParent: backupParent,
		StagedApp:    stagedApp,
		StageParent:  stageParent,
		ErrLog:       errLog,
		Started:      false,
	}
	if err := writeTransactionAtomic(txPath, tx); err != nil {
		return false, fmt.Errorf("updater: persist update transaction: %w", err)
	}
	if err := writeTextAtomic(txStatePath, "prepared\n"); err != nil {
		_ = os.Remove(txPath)
		return false, fmt.Errorf("updater: persist update state: %w", err)
	}

	cmd := buildSwapCommand(swapSpec{
		PID:          os.Getpid(),
		TargetApp:    targetApp,
		StagedApp:    stagedApp,
		BackupApp:    backupApp,
		StageParent:  stageParent,
		WorkDir:      workDir,
		MCPDst:       mcpDst,
		MCPStaged:    mcpStaged,
		ErrLog:       errLog,
		TxStateFile:  txStatePath,
		StartedLock:  startedLockPath,
		OpenBin:      defaultMacOpenBin,
		HealthChecks: defaultHealthChecks,
	})
	if err := cmd.Start(); err != nil {
		_ = os.Remove(txPath)
		_ = os.Remove(txStatePath)
		return false, fmt.Errorf("updater: start swap helper: %w", err)
	}
	_ = cmd.Process.Release()
	cleanupStageParent = false
	cleanupBackupParent = false
	cleanupWorkDir = false
	cleanupMCPStaged = false
	return true, nil
}

// macSwapScript uses positional parameters ($1..${13}) with zero shell interpolation.
// It validates both bundles before swap, guards the swap window with a signal trap
// and persisted state file, rolls back on mv/open/pre-main launch failure, retains
// the backup until ConfirmStartupUpdate runs on healthy UI mount, and preserves
// MCP replacement failure diagnostics without deleting them.
const macSwapScript = `
pid="$1"
target="$2"
staged="$3"
backup="$4"
stageparent="$5"
workdir="$6"
mcpdst="$7"
mcpstaged="$8"
errlog="$9"
txstate="${10}"
startedlock="${11}"
openbin="${12}"
healthchecks="${13}"
backupparent="$(dirname "$backup")"

log_err() {
  printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$1" > "$errlog" 2>/dev/null || true
}
write_state() {
  tmpstate="${txstate}.tmp.$$"
  if printf '%s\n' "$1" > "$tmpstate" 2>/dev/null; then
    mv -f "$tmpstate" "$txstate" 2>/dev/null || rm -f "$tmpstate"
  fi
}
cleanup_staging() {
  rm -rf "$stageparent" "$workdir"
  if [ -n "$mcpstaged" ]; then rm -f "$mcpstaged"; fi
}
rollback_launched() {
  reason="$1"
  failedapp="${stageparent}/Tamigo.failed.app"
  rm -rf "$failedapp"
  if mv "$target" "$failedapp" && mv "$backup" "$target"; then
    log_err "$reason"
    rm -rf "$backupparent"
    write_state "aborted"
    "$openbin" "$target" >/dev/null 2>&1 || true
  else
    log_err "${reason}; rollback failed — previous app preserved at $backup"
  fi
  cleanup_staging
  exit 1
}

if [ "$pid" -gt 0 ] 2>/dev/null; then
  i=0
  while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 150 ]; do
    sleep 0.2
    i=$((i + 1))
  done
  if kill -0 "$pid" 2>/dev/null; then
    log_err "timed out waiting for Tamigo (pid $pid) to exit"
    write_state "aborted"
    rm -rf "$backupparent"
    cleanup_staging
    exit 1
  fi
fi

if [ -L "$target" ] || [ ! -d "$target" ] || [ -L "$staged" ] || [ ! -d "$staged" ]; then
  log_err "target or staged bundle failed pre-swap safety check"
  write_state "aborted"
  rm -rf "$backupparent"
  cleanup_staging
  exit 1
fi

# shellcheck disable=SC2329
on_interrupt() {
  if [ ! -e "$target" ] && [ -d "$backup" ] && [ ! -L "$backup" ]; then
    mv "$backup" "$target" 2>/dev/null || true
  fi
  write_state "aborted"
  log_err "update interrupted during swap; restored previous version"
  cleanup_staging
  exit 1
}
trap 'on_interrupt' INT TERM HUP

write_state "swapping"

if ! mv "$target" "$backup"; then
  trap - INT TERM HUP
  log_err "failed to move current bundle to backup"
  write_state "aborted"
  rm -rf "$backupparent"
  cleanup_staging
  exit 1
fi

if ! mv "$staged" "$target"; then
  trap - INT TERM HUP
  if ! mv "$backup" "$target"; then
    log_err "critical: swap failed and rollback failed; previous app preserved at $backup"
  else
    log_err "failed to place new bundle; rolled back to previous version"
    write_state "aborted"
    rm -rf "$backupparent"
  fi
  cleanup_staging
  exit 1
fi

write_state "launched"
trap - INT TERM HUP

if ! "$openbin" "$target" >/dev/null 2>&1; then
  rollback_launched "new bundle failed to launch; rolled back to previous version"
fi

if [ "$healthchecks" -gt 0 ] 2>/dev/null; then
  booted=0
  j=0
  while [ "$j" -lt "$healthchecks" ]; do
    if [ ! -f "$txstate" ] || [ -f "$startedlock" ]; then
      booted=1
      break
    fi
    sleep 0.2
    j=$((j + 1))
  done
  if [ "$booted" -eq 0 ]; then
    rollback_launched "new bundle failed to start; rolled back to previous version"
  fi
fi

mcp_err=0
if [ -n "$mcpdst" ] && [ -n "$mcpstaged" ]; then
  if [ -f "$mcpdst" ] && [ ! -L "$mcpdst" ] && [ -x "$mcpdst" ] && [ -f "$mcpstaged" ] && [ ! -L "$mcpstaged" ]; then
    if ! mv -f "$mcpstaged" "$mcpdst" 2>/dev/null; then
      log_err "Tamigo updated, but failed to replace tamigo-mcp"
      mcp_err=1
    fi
  else
    log_err "Tamigo updated, but skipped tamigo-mcp because target is not a regular executable"
    mcp_err=1
  fi
fi

if [ "$mcp_err" -eq 0 ]; then
  rm -f "$errlog"
fi

cleanup_staging
exit 0
`

func buildSwapCommand(spec swapSpec) *exec.Cmd {
	openBin := spec.OpenBin
	if openBin == "" {
		openBin = defaultMacOpenBin
	}
	return exec.Command("/bin/sh", "-c", macSwapScript, "tamigo-updater",
		strconv.Itoa(spec.PID),
		spec.TargetApp,
		spec.StagedApp,
		spec.BackupApp,
		spec.StageParent,
		spec.WorkDir,
		spec.MCPDst,
		spec.MCPStaged,
		spec.ErrLog,
		spec.TxStateFile,
		spec.StartedLock,
		openBin,
		strconv.Itoa(spec.HealthChecks),
	)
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
		req := fmt.Sprintf(`anchor apple generic and identifier "%s" and certificate leaf[subject.OU] = "%s"`, expectedMacBundleID, runningSign.TeamID)
		if out, err := exec.CommandContext(ctx, "codesign", "--verify", "--deep", "--strict", "-R", req, stagedApp).CombinedOutput(); err != nil {
			return fmt.Errorf("updater: staged bundle failed Apple Developer ID requirement: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	return nil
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

func randomSuffix() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.Itoa(os.Getpid())
	}
	return hex.EncodeToString(b[:])
}
