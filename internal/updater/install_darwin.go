//go:build darwin && !ios

package updater

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const expectedMacBundleID = "sb.moe.tamigo"

var macInstallMu sync.Mutex

// CanSelfUpdateInPlace reports whether this process is running from a verified
// Tamigo macOS .app bundle that can be replaced and relaunched automatically.
func CanSelfUpdateInPlace() bool {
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

// StageAndScheduleInstall downloads the macOS DMG for info, verifies SHA-256
// (and Ed25519 manifest signature when ReleaseSigningPublicKeyHex is pinned),
// stages the new bundle inside an exclusively owned private directory, verifies
// the staged bundle's identity, version, and signature (including matching
// Apple TeamIdentifier when the running app is Developer-ID signed), stages any
// managed ~/.local/bin/tamigo-mcp binary, and launches a detached helper that
// coordinates replacement, rollback, backup retention, and relaunch once this
// process exits.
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
	targetTeamID := readCodeSignTeamID(ctx, targetApp)

	appParent := filepath.Dir(targetApp)
	if err := checkDirWritable(appParent); err != nil {
		return false, fmt.Errorf("updater: %s is not writable (%w); download manually from GitHub Releases", appParent, err)
	}

	report := func(stage ProgressStage, dl, total int64) {
		if onProgress != nil {
			onProgress(stage, dl, total)
		}
	}

	report(StageChecksums, 0, 0)
	sums, _, err := FetchChecksums(ctx, client, info.ChecksumsURL, info.ChecksumsSigURL)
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
	defer func() { _ = detachDMG() }()

	srcApp := filepath.Join(mntDir, "Tamigo.app")
	srcStat, err := os.Lstat(srcApp)
	if err != nil || !srcStat.IsDir() || srcStat.Mode()&os.ModeSymlink != 0 {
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
	_ = detachDMG()
	_ = os.Remove(dmgPath)

	if err := verifyStagedMacBundle(ctx, stagedApp, info.LatestVersion, targetTeamID); err != nil {
		return false, err
	}

	// Stage ~/.local/bin/tamigo-mcp separately (without overwriting yet) when the
	// user has a regular managed executable there; the swap helper commits MCP
	// only after Tamigo.app swap succeeds.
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
	errLog := filepath.Join(os.TempDir(), "tamigo-last-update.log")

	// Detached helper uses positional parameters ($1..$9) with zero shell interpolation.
	// It validates both bundles before swap, rolls back on swap OR open failure,
	// only swaps tamigo-mcp after the app swap succeeds, and writes diagnostics on error.
	const swapScript = `
pid="$1"
target="$2"
staged="$3"
backup="$4"
stageparent="$5"
workdir="$6"
mcpdst="$7"
mcpstaged="$8"
errlog="$9"
backupparent="$(dirname "$backup")"

log_err() {
  printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$1" > "$errlog" 2>/dev/null || true
}
cleanup_staging() {
  rm -rf "$stageparent" "$workdir"
  if [ -n "$mcpstaged" ]; then rm -f "$mcpstaged"; fi
}

i=0
while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 150 ]; do
  sleep 0.2
  i=$((i + 1))
done
if kill -0 "$pid" 2>/dev/null; then
  log_err "timed out waiting for Tamigo (pid $pid) to exit"
  rm -rf "$backupparent"
  cleanup_staging
  exit 1
fi

if [ -L "$target" ] || [ ! -d "$target" ] || [ -L "$staged" ] || [ ! -d "$staged" ]; then
  log_err "target or staged bundle failed pre-swap safety check"
  rm -rf "$backupparent"
  cleanup_staging
  exit 1
fi

if ! mv "$target" "$backup"; then
  log_err "failed to move current bundle to backup"
  rm -rf "$backupparent"
  cleanup_staging
  exit 1
fi

if ! mv "$staged" "$target"; then
  if ! mv "$backup" "$target"; then
    log_err "critical: swap failed and rollback failed; previous app preserved at $backup"
  else
    log_err "failed to place new bundle; rolled back to previous version"
    rm -rf "$backupparent"
  fi
  cleanup_staging
  exit 1
fi

if ! open "$target" >/dev/null 2>&1; then
  rm -rf "$staged"
  if mv "$target" "$staged" && mv "$backup" "$target"; then
    log_err "new bundle failed to launch via open; rolled back to previous version"
    rm -rf "$backupparent"
    open "$target" >/dev/null 2>&1 || true
  else
    log_err "new bundle failed to launch and rollback failed; backup at $backup"
  fi
  cleanup_staging
  exit 1
fi

if [ -n "$mcpdst" ] && [ -n "$mcpstaged" ] && [ ! -L "$mcpdst" ] && [ -f "$mcpstaged" ]; then
  mv -f "$mcpstaged" "$mcpdst" 2>/dev/null || log_err "app updated, but failed to replace tamigo-mcp"
fi

rm -f "$errlog"
rm -rf "$backupparent"
cleanup_staging
exit 0
`
	cmd := exec.Command("/bin/sh", "-c", swapScript, "tamigo-updater",
		strconv.Itoa(os.Getpid()),
		targetApp,
		stagedApp,
		backupApp,
		stageParent,
		workDir,
		mcpDst,
		mcpStaged,
		errLog,
	)
	if err := cmd.Start(); err != nil {
		return false, fmt.Errorf("updater: start swap helper: %w", err)
	}
	_ = cmd.Process.Release()
	cleanupStageParent = false
	cleanupBackupParent = false
	cleanupWorkDir = false
	cleanupMCPStaged = false
	return true, nil
}

func verifyStagedMacBundle(ctx context.Context, stagedApp, wantVersion, requiredTeamID string) error {
	st, err := os.Lstat(stagedApp)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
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
	if requiredTeamID != "" {
		stagedTeam := readCodeSignTeamID(ctx, stagedApp)
		if stagedTeam != requiredTeamID {
			return fmt.Errorf("updater: staged bundle TeamIdentifier %q does not match running app %q", stagedTeam, requiredTeamID)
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

func readCodeSignTeamID(ctx context.Context, appDir string) string {
	out, err := exec.CommandContext(ctx, "codesign", "-dv", "--verbose=2", appDir).CombinedOutput()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "TeamIdentifier=") {
			val := strings.TrimSpace(strings.TrimPrefix(line, "TeamIdentifier="))
			if val != "" && val != "not set" {
				return val
			}
		}
	}
	return ""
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
