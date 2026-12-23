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
)

const expectedMacBundleID = "sb.moe.tamigo"

// ProgressStage identifies the current step of an in-app update.
type ProgressStage string

const (
	StageChecksums   ProgressStage = "checksums"
	StageDownloading ProgressStage = "downloading"
	StageVerifying   ProgressStage = "verifying"
	StageInstalling  ProgressStage = "installing"
)

// CanSelfUpdateInPlace reports whether this process is running from a writable
// macOS .app bundle that can be replaced and relaunched automatically.
func CanSelfUpdateInPlace() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	_, ok := ResolveMacAppBundle(exe)
	return ok
}

// StageAndScheduleInstall downloads the macOS DMG for info, verifies its SHA-256
// against SHA256SUMS.txt, validates bundle identity and code signature, stages
// the new .app beside the running bundle, optionally updates ~/.local/bin/tamigo-mcp,
// and launches a detached helper that atomically swaps and relaunches Tamigo once
// this process exits.
//
// When relaunchScheduled is true, the caller should gracefully quit the application.
func StageAndScheduleInstall(
	ctx context.Context,
	client *http.Client,
	info ReleaseInfo,
	onProgress func(stage ProgressStage, downloaded, total int64),
) (relaunchScheduled bool, err error) {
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
	sums, err := FetchChecksums(ctx, client, info.ChecksumsURL)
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
	detachDMG := func() {
		if !detached {
			detached = true
			_ = exec.Command("hdiutil", "detach", mntDir, "-quiet").Run()
		}
	}
	defer detachDMG()

	srcApp := filepath.Join(mntDir, "Tamigo.app")
	if st, err := os.Stat(srcApp); err != nil || !st.IsDir() {
		return false, fmt.Errorf("updater: mounted DMG does not contain Tamigo.app")
	}

	// Verify bundle identifier, version, and code signature before staging.
	plistPath := filepath.Join(srcApp, "Contents", "Info.plist")
	bundleIDOut, err := exec.CommandContext(ctx, "plutil", "-extract", "CFBundleIdentifier", "raw", plistPath).Output()
	if err != nil {
		return false, fmt.Errorf("updater: inspect bundle identifier: %w", err)
	}
	if gotID := strings.TrimSpace(string(bundleIDOut)); gotID != expectedMacBundleID {
		return false, fmt.Errorf("updater: unexpected bundle identifier %q (want %q)", gotID, expectedMacBundleID)
	}
	verOut, err := exec.CommandContext(ctx, "plutil", "-extract", "CFBundleShortVersionString", "raw", plistPath).Output()
	if err != nil {
		return false, fmt.Errorf("updater: inspect bundle version: %w", err)
	}
	if gotVer := strings.TrimPrefix(strings.TrimSpace(string(verOut)), "v"); gotVer != info.LatestVersion {
		return false, fmt.Errorf("updater: bundle version %q does not match release %q", gotVer, info.LatestVersion)
	}
	if out, err := exec.CommandContext(ctx, "codesign", "--verify", "--deep", "--strict", srcApp).CombinedOutput(); err != nil {
		return false, fmt.Errorf("updater: code signature verification failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	report(StageInstalling, 0, 0)
	randTag := randomSuffix()
	stagedApp := filepath.Join(appParent, ".Tamigo.app.new-"+randTag)
	backupApp := filepath.Join(appParent, ".Tamigo.app.prev-"+randTag)
	cleanupStaged := true
	defer func() {
		if cleanupStaged {
			_ = os.RemoveAll(stagedApp)
		}
	}()

	if out, err := exec.CommandContext(ctx, "ditto", srcApp, stagedApp).CombinedOutput(); err != nil {
		return false, fmt.Errorf("updater: stage app bundle: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	detachDMG()
	_ = os.Remove(dmgPath)
	_ = exec.CommandContext(ctx, "xattr", "-cr", stagedApp).Run()

	// If the user has ~/.local/bin/tamigo-mcp installed and the release includes it,
	// update it atomically alongside the app bundle.
	if info.MCPAssetURL != "" && info.MCPAssetName != "" {
		if mcpSHA, ok := sums[info.MCPAssetName]; ok {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				mcpDst := filepath.Join(home, ".local", "bin", "tamigo-mcp")
				if st, statErr := os.Stat(mcpDst); statErr == nil && !st.IsDir() {
					mcpArchive := filepath.Join(workDir, info.MCPAssetName)
					if err := DownloadAndVerify(ctx, client, info.MCPAssetURL, mcpSHA, mcpArchive, MaxMCPBinaryBytes, nil); err != nil {
						return false, fmt.Errorf("updater: update tamigo-mcp: %w", err)
					}
					if err := ExtractTarGzBinary(mcpArchive, "tamigo-mcp", mcpDst, MaxMCPBinaryBytes); err != nil {
						return false, fmt.Errorf("updater: install tamigo-mcp: %w", err)
					}
					_ = exec.CommandContext(ctx, "xattr", "-cr", mcpDst).Run()
				}
			}
		}
	}

	// Detached helper uses positional parameters ($1..$5) with zero shell interpolation.
	const swapScript = `
pid="$1"
target="$2"
staged="$3"
backup="$4"
workdir="$5"
i=0
while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 150 ]; do
  sleep 0.2
  i=$((i + 1))
done
if kill -0 "$pid" 2>/dev/null; then
  rm -rf "$staged" "$workdir"
  exit 1
fi
rm -rf "$backup"
if mv "$target" "$backup"; then
  if mv "$staged" "$target"; then
    rm -rf "$backup" "$workdir"
    open "$target" >/dev/null 2>&1 || true
    exit 0
  else
    mv "$backup" "$target" 2>/dev/null || true
  fi
fi
rm -rf "$staged" "$workdir"
exit 1
`
	cmd := exec.Command("/bin/sh", "-c", swapScript, "tamigo-updater",
		strconv.Itoa(os.Getpid()),
		targetApp,
		stagedApp,
		backupApp,
		workDir,
	)
	if err := cmd.Start(); err != nil {
		return false, fmt.Errorf("updater: start swap helper: %w", err)
	}
	_ = cmd.Process.Release()
	cleanupStaged = false
	cleanupWorkDir = false
	return true, nil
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
