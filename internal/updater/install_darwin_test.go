//go:build darwin && !ios

package updater

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestParseCodeSignOutputFailClosed(t *testing.T) {
	adhocOut := `Executable=/Applications/Tamigo.app/Contents/MacOS/Tamigo
Identifier=sb.moe.tamigo
Signature=adhoc
TeamIdentifier=not set
`
	info, err := parseCodeSignOutput(adhocOut)
	if err != nil || !info.AdHoc || info.TeamID != "" {
		t.Fatalf("expected adhoc info, got %+v err=%v", info, err)
	}

	devIDOut := `Executable=/Applications/Tamigo.app/Contents/MacOS/Tamigo
Identifier=sb.moe.tamigo
Authority=Developer ID Application: Example Corp (ABCD123456)
TeamIdentifier=ABCD123456
`
	info, err = parseCodeSignOutput(devIDOut)
	if err != nil || info.AdHoc || info.TeamID != "ABCD123456" {
		t.Fatalf("expected Developer ID info, got %+v err=%v", info, err)
	}

	badCases := []struct {
		name string
		out  string
	}{
		{"empty", ""},
		{"missing_team_and_adhoc", "Identifier=sb.moe.tamigo\n"},
		{"not_set_without_adhoc", "Identifier=sb.moe.tamigo\nTeamIdentifier=not set\n"},
		{"contradictory_adhoc_with_team", "Signature=adhoc\nTeamIdentifier=ABCD123456\n"},
		{"contradictory_adhoc_with_authority", "Signature=adhoc\nAuthority=Developer ID Application: Foo\nTeamIdentifier=not set\n"},
		{"invalid_team_chars", "TeamIdentifier=ABCD\"1234\n"},
	}
	for _, tc := range badCases {
		if got, err := parseCodeSignOutput(tc.out); err == nil {
			t.Fatalf("%s: expected fail-closed error, got %+v", tc.name, got)
		}
	}
}

func TestDeveloperIDRequirementSyntaxMatchesMacCodesign(t *testing.T) {
	req := developerIDRequirement(expectedMacBundleID, "ABCD123456")
	if !strings.HasPrefix(req, "=") {
		t.Fatalf("codesign -R inline requirement must start with '=': %q", req)
	}
	if !strings.Contains(req, `anchor apple generic`) || !strings.Contains(req, `certificate leaf[subject.OU] = "ABCD123456"`) {
		t.Fatalf("unexpected requirement string: %q", req)
	}

	// Verify against real /usr/bin/codesign that "=" inline -R syntax parses
	// (an ad-hoc signed Mach-O fails the Apple anchor policy, NOT syntax parsing).
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	tmpBin := filepath.Join(t.TempDir(), "probe-bin")
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatalf("ReadFile(exe): %v", err)
	}
	if err := os.WriteFile(tmpBin, data, 0o755); err != nil {
		t.Fatalf("WriteFile(tmpBin): %v", err)
	}
	if out, err := exec.Command("codesign", "--force", "-s", "-", "-i", expectedMacBundleID, tmpBin).CombinedOutput(); err != nil {
		t.Fatalf("codesign adhoc failed: %v (%s)", err, string(out))
	}
	if out, err := exec.Command("codesign", "--verify", "--strict", "-R", `=identifier "`+expectedMacBundleID+`"`, tmpBin).CombinedOutput(); err != nil {
		t.Fatalf("codesign -R '=' inline requirement failed: %v (%s)", err, string(out))
	}
	out, err := exec.Command("codesign", "--verify", "--strict", "-R", req, tmpBin).CombinedOutput()
	if err == nil {
		t.Fatal("ad-hoc binary must NOT satisfy Apple Developer ID requirement")
	}
	if strings.Contains(string(out), "invalid requirement") || strings.Contains(string(out), "No such file") {
		t.Fatalf("codesign rejected requirement syntax instead of policy: %s", string(out))
	}
}

func TestResolveValidatedTxPathsRejectsTraversalAndForeignDirs(t *testing.T) {
	root := t.TempDir()
	appDir := filepath.Join(root, "Applications")
	targetApp := filepath.Join(appDir, "Tamigo.app")
	if err := os.MkdirAll(targetApp, 0o755); err != nil {
		t.Fatal(err)
	}

	valid := updateTransaction{
		BundleDir:  appDir,
		BundleName: "Tamigo.app",
		BackupDir:  ".tamigo-stage-abc123",
	}
	if gotTarget, gotParent, gotBackup, err := resolveValidatedTxPaths(valid, targetApp); err != nil {
		t.Fatalf("valid tx rejected: %v", err)
	} else if gotTarget != targetApp || gotParent != filepath.Join(appDir, ".tamigo-stage-abc123") || gotBackup != filepath.Join(gotParent, "Tamigo.app") {
		t.Fatalf("unexpected resolved paths: %q %q %q", gotTarget, gotParent, gotBackup)
	}

	badTxs := []struct {
		name           string
		tx             updateTransaction
		expectedTarget string
	}{
		{"relative_bundle_dir", updateTransaction{BundleDir: "Applications", BundleName: "Tamigo.app", BackupDir: ".tamigo-stage-1"}, ""},
		{"bundle_name_traversal", updateTransaction{BundleDir: appDir, BundleName: "../Tamigo.app", BackupDir: ".tamigo-stage-1"}, ""},
		{"backup_dir_traversal", updateTransaction{BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: "../important"}, ""},
		{"backup_dir_wrong_prefix", updateTransaction{BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: "Users"}, ""},
		{"backup_dir_absolute", updateTransaction{BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: "/tmp/.tamigo-stage-1"}, ""},
		{"mismatched_running_bundle", valid, filepath.Join(root, "Other", "Tamigo.app")},
	}
	for _, tc := range badTxs {
		if _, _, _, err := resolveValidatedTxPaths(tc.tx, tc.expectedTarget); err == nil {
			t.Fatalf("%s: expected validation error", tc.name)
		}
	}

	// Symlink backupParent must also be rejected.
	symParent := filepath.Join(appDir, ".tamigo-stage-sym")
	victim := filepath.Join(root, "victim")
	_ = os.MkdirAll(victim, 0o755)
	if err := os.Symlink(victim, symParent); err != nil {
		t.Fatal(err)
	}
	symTx := updateTransaction{BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: ".tamigo-stage-sym"}
	if _, _, _, err := resolveValidatedTxPaths(symTx, targetApp); err == nil {
		t.Fatal("symlink backupParent must be rejected")
	}
}

func makeFakeBundle(t *testing.T, path, marker string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(path, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", path, err)
	}
	if err := os.WriteFile(filepath.Join(path, "Contents", "version.txt"), []byte(marker), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
}

func readBundleMarker(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(path, "Contents", "version.txt"))
	if err != nil {
		t.Fatalf("readBundleMarker(%s): %v", path, err)
	}
	return string(b)
}

func makeStubOpen(t *testing.T, dir, scriptBody string) string {
	t.Helper()
	p := filepath.Join(dir, "stub-open.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+scriptBody+"\n"), 0o755); err != nil {
		t.Fatalf("WriteFile(stub-open): %v", err)
	}
	return p
}

func TestAtomicSwapDirsSwapsInSingleSyscall(t *testing.T) {
	root := t.TempDir()
	appA := filepath.Join(root, "Tamigo.app")
	stageParent := filepath.Join(root, ".tamigo-stage-swap")
	appB := filepath.Join(stageParent, "Tamigo.app")
	makeFakeBundle(t, appA, "0.1.9")
	makeFakeBundle(t, appB, "0.1.10")

	if err := atomicSwapDirs(appB, appA); err != nil {
		t.Fatalf("atomicSwapDirs: %v", err)
	}
	if got := readBundleMarker(t, appA); got != "0.1.10" {
		t.Fatalf("after swap appA = %q, want 0.1.10", got)
	}
	if got := readBundleMarker(t, appB); got != "0.1.9" {
		t.Fatalf("after swap appB (backup) = %q, want 0.1.9", got)
	}
}

func TestRelaunchHelperAndConfirmLifecycleCommitsMCPAndCleansBackup(t *testing.T) {
	t.Cleanup(func() { releaseStartedLock("") })

	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	appDir := filepath.Join(root, "Applications")
	targetApp := filepath.Join(appDir, "Tamigo.app")
	stageParent := filepath.Join(appDir, ".tamigo-stage-happy")
	stagedApp := filepath.Join(stageParent, "Tamigo.app")
	makeFakeBundle(t, targetApp, "0.1.9")
	makeFakeBundle(t, stagedApp, "0.1.10")

	mcpDir := filepath.Join(root, "bin")
	_ = os.MkdirAll(mcpDir, 0o755)
	mcpDst := filepath.Join(mcpDir, "tamigo-mcp")
	_ = os.WriteFile(mcpDst, []byte("old-mcp"), 0o755)
	_ = os.WriteFile(filepath.Join(stageParent, stagedMCPName), []byte("new-mcp"), 0o755)

	tx := updateTransaction{
		FromVersion:  "0.1.9",
		ToVersion:    "0.1.10",
		BundleDir:    appDir,
		BundleName:   "Tamigo.app",
		BackupDir:    filepath.Base(stageParent),
		HasStagedMCP: true,
	}
	if err := writeTransactionAtomic(filepath.Join(stateDir, "tx.json"), tx); err != nil {
		t.Fatal(err)
	}
	if err := atomicSwapDirs(stagedApp, targetApp); err != nil {
		t.Fatal(err)
	}

	// Stub open simulates launching v0.1.10 which enters PrepareStartupUpdate.
	lockPath := filepath.Join(stateDir, "started.lock")
	openBin := makeStubOpen(t, root, `touch "`+lockPath+`"; exit 0`)
	if err := runRelaunchHelper(0, stateDir, openBin, time.Second, time.Second); err != nil {
		t.Fatalf("runRelaunchHelper: %v", err)
	}
	// Remove stub-created lock so PrepareStartupUpdate can acquire cleanly in-process.
	_ = os.Remove(lockPath)

	// MCP MUST NOT be replaced yet before window confirmation!
	if gotMCP, _ := os.ReadFile(mcpDst); string(gotMCP) != "old-mcp" {
		t.Fatalf("MCP must wait until ConfirmStartupUpdate, got %q", string(gotMCP))
	}
	// Backup MUST still be intact until ConfirmStartupUpdate!
	if got := readBundleMarker(t, stagedApp); got != "0.1.9" {
		t.Fatalf("backup must remain intact until confirmation, got %q", got)
	}

	// Simulate v0.1.10 startup -> PrepareStartupUpdate -> Window.OnShow -> ConfirmStartupUpdate.
	if relaunched := prepareStartupUpdateIn(stateDir, targetApp, "0.1.10", openBin); relaunched {
		t.Fatal("first start must not roll back")
	}
	if warn := confirmStartupUpdateIn(stateDir, targetApp, "0.1.10", mcpDst); warn != "" {
		t.Fatalf("unexpected confirmation warning: %q", warn)
	}
	if gotMCP, err := os.ReadFile(mcpDst); err != nil || string(gotMCP) != "new-mcp" {
		t.Fatalf("MCP should be updated after ConfirmStartupUpdate, got %q err=%v", string(gotMCP), err)
	}
	if _, err := os.Stat(stageParent); !os.IsNotExist(err) {
		t.Fatalf("backup stageParent should be cleaned after confirmation, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "tx.json")); !os.IsNotExist(err) {
		t.Fatalf("tx.json should be removed after confirmation, err=%v", err)
	}
}

func TestRelaunchHelperRollsBackOnOpenFailureAndPreMainCrash(t *testing.T) {
	for _, tc := range []struct {
		name       string
		openScript string
	}{
		{"open_fails", `if [ ! -f "$0.once" ]; then touch "$0.once"; exit 1; fi; exit 0`},
		{"pre_main_crash", `exit 0`}, // never creates started.lock
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			stateDir := filepath.Join(root, "state")
			appDir := filepath.Join(root, "Applications")
			targetApp := filepath.Join(appDir, "Tamigo.app")
			stageParent := filepath.Join(appDir, ".tamigo-stage-fail")
			stagedApp := filepath.Join(stageParent, "Tamigo.app")
			makeFakeBundle(t, targetApp, "0.1.9")
			makeFakeBundle(t, stagedApp, "0.1.10")

			tx := updateTransaction{
				FromVersion: "0.1.9",
				ToVersion:   "0.1.10",
				BundleDir:   appDir,
				BundleName:  "Tamigo.app",
				BackupDir:   filepath.Base(stageParent),
			}
			_ = writeTransactionAtomic(filepath.Join(stateDir, "tx.json"), tx)
			if err := atomicSwapDirs(stagedApp, targetApp); err != nil {
				t.Fatal(err)
			}

			openBin := makeStubOpen(t, root, tc.openScript)
			_ = runRelaunchHelper(0, stateDir, openBin, time.Second, 250*time.Millisecond)

			if got := readBundleMarker(t, targetApp); got != "0.1.9" {
				t.Fatalf("expected atomic rollback to 0.1.9, got %q", got)
			}
			if _, err := os.Stat(stageParent); !os.IsNotExist(err) {
				t.Fatalf("broken bundle stageParent should be cleaned after successful rollback, err=%v", err)
			}
			if warn := confirmStartupUpdateIn(stateDir, targetApp, "0.1.9", ""); !strings.Contains(warn, "restored v0.1.9") {
				t.Fatalf("expected rollback diagnostic on restored 0.1.9 startup, got %q", warn)
			}
		})
	}
}

func TestRollbackNeverDeletesAppIfBackupAlreadyConfirmedOrMissing(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	appDir := filepath.Join(root, "Applications")
	targetApp := filepath.Join(appDir, "Tamigo.app")
	stageParent := filepath.Join(appDir, ".tamigo-stage-gone")
	makeFakeBundle(t, targetApp, "0.1.10")

	// Backup dir is missing (e.g. removed externally or already confirmed).
	tx := updateTransaction{
		FromVersion: "0.1.9",
		ToVersion:   "0.1.10",
		BundleDir:   appDir,
		BundleName:  "Tamigo.app",
		BackupDir:   filepath.Base(stageParent),
	}
	_ = writeTransactionAtomic(filepath.Join(stateDir, "tx.json"), tx)

	if err := rollbackUnderLock(stateDir, "", defaultMacOpenBin, "test", false); err == nil {
		t.Fatal("expected rollback error when backup is missing")
	}
	// Critical safety invariant: targetApp MUST STILL EXIST intact!
	if got := readBundleMarker(t, targetApp); got != "0.1.10" {
		t.Fatalf("targetApp must never be deleted when rollback fails, got %q", got)
	}
}

func TestPrepareStartupUpdateCrashRollbackOwnershipAndMCPFailureWarning(t *testing.T) {
	t.Cleanup(func() { releaseStartedLock("") })

	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	appDir := filepath.Join(root, "Applications")
	targetApp := filepath.Join(appDir, "Tamigo.app")
	stageParent := filepath.Join(appDir, ".tamigo-stage-crash")
	stagedApp := filepath.Join(stageParent, "Tamigo.app")
	makeFakeBundle(t, targetApp, "0.1.9")
	makeFakeBundle(t, stagedApp, "0.1.10")

	tx := updateTransaction{
		FromVersion: "0.1.9",
		ToVersion:   "0.1.10",
		BundleDir:   appDir,
		BundleName:  "Tamigo.app",
		BackupDir:   filepath.Base(stageParent),
	}
	_ = writeTransactionAtomic(filepath.Join(stateDir, "tx.json"), tx)
	if err := atomicSwapDirs(stagedApp, targetApp); err != nil {
		t.Fatal(err)
	}

	openBin := makeStubOpen(t, root, `exit 0`)

	// First start of 0.1.10 acquires started.lock and sets Started=true + ownsStartupLock=true.
	if relaunched := prepareStartupUpdateIn(stateDir, targetApp, "0.1.10", openBin); relaunched {
		t.Fatal("first start must not roll back")
	}

	// Simulate a concurrent non-owner trying to confirm while the owner is still booting:
	// temporarily drop ownsStartupLock without releasing started.lock.
	startupLockMu.Lock()
	ownsStartupLock = false
	startupLockMu.Unlock()
	if warn := confirmStartupUpdateIn(stateDir, targetApp, "0.1.10", ""); warn != "" {
		t.Fatalf("non-owner confirm returned warning %q", warn)
	}
	// Backup MUST STILL exist because non-owner is not allowed to confirm!
	if got := readBundleMarker(t, stagedApp); got != "0.1.9" {
		t.Fatalf("non-owner confirmation deleted backup, got %q", got)
	}

	// Verify flock is held, so a concurrent PrepareStartupUpdate does not roll back.
	lf, err := os.OpenFile(filepath.Join(stateDir, "started.lock"), os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if flockErr := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); flockErr == nil {
		_ = lf.Close()
		t.Fatal("started.lock must remain locked while first start is alive")
	}
	_ = lf.Close()

	// Simulate first start crashing before OnShow (OS releases flock).
	releaseStartedLock("")

	// Next launch sees Started=true and free lock -> rolls back atomically to 0.1.9!
	if relaunched := prepareStartupUpdateIn(stateDir, targetApp, "0.1.10", openBin); !relaunched {
		t.Fatal("second launch after crash before OnShow must roll back and relaunch")
	}
	if got := readBundleMarker(t, targetApp); got != "0.1.9" {
		t.Fatalf("expected rollback to 0.1.9, got %q", got)
	}
	if warn := confirmStartupUpdateIn(stateDir, targetApp, "0.1.9", ""); !strings.Contains(warn, "Rolled back failed update to v0.1.10") {
		t.Fatalf("expected rollback warning on 0.1.9 startup, got %q", warn)
	}

	// Verify MCP failure during ConfirmStartupUpdate returns a warning instead of losing diagnostics.
	stageParent2 := filepath.Join(appDir, ".tamigo-stage-mcpwarn")
	stagedApp2 := filepath.Join(stageParent2, "Tamigo.app")
	makeFakeBundle(t, stagedApp2, "0.1.11")
	_ = os.WriteFile(filepath.Join(stageParent2, stagedMCPName), []byte("new-mcp"), 0o755)
	_ = writeTransactionAtomic(filepath.Join(stateDir, "tx.json"), updateTransaction{
		FromVersion:  "0.1.9",
		ToVersion:    "0.1.11",
		BundleDir:    appDir,
		BundleName:   "Tamigo.app",
		BackupDir:    filepath.Base(stageParent2),
		HasStagedMCP: true,
	})
	if err := atomicSwapDirs(stagedApp2, targetApp); err != nil {
		t.Fatal(err)
	}
	// Point mcpDst at a symlink so commitStagedMCP rejects it safely and surfaces a warning.
	mcpDir := filepath.Join(root, "bin2")
	_ = os.MkdirAll(mcpDir, 0o755)
	realMCP := filepath.Join(mcpDir, "real-mcp")
	_ = os.WriteFile(realMCP, []byte("old-mcp"), 0o755)
	symMCP := filepath.Join(mcpDir, "tamigo-mcp")
	_ = os.Symlink(realMCP, symMCP)

	if prepareStartupUpdateIn(stateDir, targetApp, "0.1.11", openBin) {
		t.Fatal("unexpected rollback")
	}
	warn := confirmStartupUpdateIn(stateDir, targetApp, "0.1.11", symMCP)
	if !strings.Contains(warn, "tamigo-mcp") {
		t.Fatalf("expected MCP replacement warning on startup confirmation, got %q", warn)
	}
}
