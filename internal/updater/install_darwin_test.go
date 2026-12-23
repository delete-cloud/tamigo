//go:build darwin && !ios

package updater

import (
	"errors"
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

func TestDeveloperIDRequirementSyntaxMatchesMacCodesignTN3127(t *testing.T) {
	req := developerIDRequirement(expectedMacBundleID, "ABCD123456")
	if !strings.HasPrefix(req, "=") {
		t.Fatalf("codesign -R inline requirement must start with '=': %q", req)
	}
	for _, want := range []string{
		`anchor apple generic`,
		`1.2.840.113635.100.6.2.6`,
		`1.2.840.113635.100.6.1.13`,
		`certificate leaf[subject.OU] = "ABCD123456"`,
	} {
		if !strings.Contains(req, want) {
			t.Fatalf("TN3127 Developer ID requirement missing %q: %q", want, req)
		}
	}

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
		t.Fatal("ad-hoc binary must NOT satisfy Apple Developer ID Application requirement")
	}
	if strings.Contains(string(out), "invalid requirement") || strings.Contains(string(out), "No such file") {
		t.Fatalf("codesign rejected TN3127 requirement syntax instead of policy: %s", string(out))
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
		TxID:       "tx-valid",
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

func readFakeBundleVer(path string) (string, error) {
	b, err := os.ReadFile(filepath.Join(path, "Contents", "version.txt"))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func readBundleMarker(t *testing.T, path string) string {
	t.Helper()
	v, err := readFakeBundleVer(path)
	if err != nil {
		t.Fatalf("readBundleMarker(%s): %v", path, err)
	}
	return v
}

func makeStubOpen(t *testing.T, dir, scriptBody string) string {
	t.Helper()
	p := filepath.Join(dir, "stub-open.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+scriptBody+"\n"), 0o755); err != nil {
		t.Fatalf("WriteFile(stub-open): %v", err)
	}
	return p
}

func TestCommitSwapAndLaunchHelperHandoffFailuresAndOverlapRejection(t *testing.T) {
	t.Cleanup(func() { releaseStartedLock("") })

	// Case 1: Helper spawn fails AND reverse swap fails -> backup & tx MUST be preserved!
	t.Run("helper_start_fails_and_reverse_swap_fails_preserves_backup", func(t *testing.T) {
		root := t.TempDir()
		stateDir := filepath.Join(root, "state")
		appDir := filepath.Join(root, "Applications")
		targetApp := filepath.Join(appDir, "Tamigo.app")
		stageParent := filepath.Join(appDir, ".tamigo-stage-revfail")
		stagedApp := filepath.Join(stageParent, "Tamigo.app")
		makeFakeBundle(t, targetApp, "0.1.9")
		makeFakeBundle(t, stagedApp, "0.1.10")

		tx := updateTransaction{
			TxID: "tx-revfail", FromVersion: "0.1.9", ToVersion: "0.1.10",
			BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: filepath.Base(stageParent),
		}
		swapCalls := 0
		flakySwap := func(a, b string) error {
			swapCalls++
			if swapCalls == 1 {
				return atomicSwapDirs(a, b)
			}
			return errors.New("injected reverse swap failure")
		}
		transferred, err := commitSwapAndLaunchHelper(
			stateDir, targetApp, stageParent, stagedApp, "/nonexistent/helper", 0, tx,
			readFakeBundleVer, flakySwap,
			func(string, ...string) error { return errors.New("spawn failed") },
		)
		if err == nil || !transferred {
			t.Fatalf("expected error + ownership transfer, got transferred=%v err=%v", transferred, err)
		}
		if got := readBundleMarker(t, stagedApp); got != "0.1.9" {
			t.Fatalf("backup in stageParent was destroyed! got %q", got)
		}
		if _, statErr := os.Stat(filepath.Join(stateDir, "tx.json")); statErr != nil {
			t.Fatalf("tx.json must be retained when reverse swap fails, err=%v", statErr)
		}
	})

	// Case 2: New app acquires started.lock during helper-spawn failure -> guarded
	// rollback yields to the running new app instead of ripping it out!
	t.Run("helper_start_failure_yields_when_new_app_claimed_startup", func(t *testing.T) {
		root := t.TempDir()
		stateDir := filepath.Join(root, "state")
		appDir := filepath.Join(root, "Applications")
		targetApp := filepath.Join(appDir, "Tamigo.app")
		stageParent := filepath.Join(appDir, ".tamigo-stage-raced")
		stagedApp := filepath.Join(stageParent, "Tamigo.app")
		makeFakeBundle(t, targetApp, "0.1.9")
		makeFakeBundle(t, stagedApp, "0.1.10")

		tx := updateTransaction{
			TxID: "tx-raced", FromVersion: "0.1.9", ToVersion: "0.1.10",
			BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: filepath.Base(stageParent),
		}
		var heldLock *os.File
		defer func() {
			if heldLock != nil {
				_ = syscall.Flock(int(heldLock.Fd()), syscall.LOCK_UN)
				_ = heldLock.Close()
			}
		}()
		transferred, err := commitSwapAndLaunchHelper(
			stateDir, targetApp, stageParent, stagedApp, "fake-exe", 0, tx,
			readFakeBundleVer, atomicSwapDirs,
			func(string, ...string) error {
				// Simulate the newly launched 0.1.10 acquiring an exclusive flock on started.lock.
				lf, lErr := os.OpenFile(filepath.Join(stateDir, "started.lock"), os.O_CREATE|os.O_RDWR, 0o600)
				if lErr == nil {
					_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
					heldLock = lf
				}
				return errors.New("spawn failed")
			},
		)
		if err == nil || !transferred {
			t.Fatalf("expected error + ownership transfer, got transferred=%v err=%v", transferred, err)
		}
		// Guarded rollback must NOT have rolled back 0.1.10!
		if got := readBundleMarker(t, targetApp); got != "0.1.10" {
			t.Fatalf("guarded rollback clobbered active new app: got %q", got)
		}
		if got := readBundleMarker(t, stagedApp); got != "0.1.9" {
			t.Fatalf("backup must remain intact for active new app, got %q", got)
		}
	})

	// Case 3: Overlapping active installation rejected; mismatched TxID & self-bundle rejected.
	t.Run("rejects_overlapping_installation_and_binds_txid", func(t *testing.T) {
		root := t.TempDir()
		stateDir := filepath.Join(root, "state")
		appDir := filepath.Join(root, "Applications")
		targetApp := filepath.Join(appDir, "Tamigo.app")
		stageParent1 := filepath.Join(appDir, ".tamigo-stage-one")
		stagedApp1 := filepath.Join(stageParent1, "Tamigo.app")
		stageParent2 := filepath.Join(appDir, ".tamigo-stage-two")
		stagedApp2 := filepath.Join(stageParent2, "Tamigo.app")
		makeFakeBundle(t, targetApp, "0.1.9")
		makeFakeBundle(t, stagedApp1, "0.1.10")
		makeFakeBundle(t, stagedApp2, "0.1.11")

		tx1 := updateTransaction{
			TxID: "tx-first", FromVersion: "0.1.9", ToVersion: "0.1.10",
			BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: filepath.Base(stageParent1),
		}
		var launchedArgs []string
		transferred, err := commitSwapAndLaunchHelper(
			stateDir, targetApp, stageParent1, stagedApp1, "fake-exe", 123, tx1,
			readFakeBundleVer, atomicSwapDirs,
			func(_ string, args ...string) error {
				launchedArgs = append([]string{}, args...)
				return nil
			},
		)
		if err != nil || !transferred {
			t.Fatalf("first install handoff failed: transferred=%v err=%v", transferred, err)
		}
		if len(launchedArgs) != 3 || launchedArgs[0] != updaterHelperFlag || launchedArgs[2] != "tx-first" {
			t.Fatalf("unexpected helper args: %v", launchedArgs)
		}

		// targetApp is now 0.1.10 (!= FromVersion 0.1.9), so tx1 is genuinely active.
		tx2 := updateTransaction{
			TxID: "tx-second", FromVersion: "0.1.9", ToVersion: "0.1.11",
			BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: filepath.Base(stageParent2),
		}
		transferred2, err := commitSwapAndLaunchHelper(
			stateDir, targetApp, stageParent2, stagedApp2, "fake-exe", 456, tx2,
			readFakeBundleVer, atomicSwapDirs,
			func(string, ...string) error { return nil },
		)
		if err == nil || transferred2 {
			t.Fatalf("overlapping install must fail cleanly, got transferred=%v err=%v", transferred2, err)
		}
		if err := runRelaunchHelper(0, "tx-wrong", stateDir, stagedApp1, defaultMacOpenBin, time.Second, 50*time.Millisecond); err != nil {
			t.Fatalf("mismatched txID helper should be a no-op, got %v", err)
		}
		if err := runRelaunchHelper(0, "tx-first", stateDir, stagedApp2, defaultMacOpenBin, time.Second, 50*time.Millisecond); err == nil {
			t.Fatal("helper with mismatched self backup bundle must fail validation")
		}
		if got := readBundleMarker(t, targetApp); got != "0.1.10" {
			t.Fatalf("targetApp was disturbed: %q", got)
		}
	})

	// Case 4: Interrupted before initial swap OR after rollback swap leaves stale
	// tx.json with targetApp still at FromVersion -> reconciled cleanly so future
	// updates are NEVER permanently blocked!
	t.Run("reconciles_stale_pre_swap_and_post_rollback_transactions", func(t *testing.T) {
		for _, sub := range []string{"interrupted_before_swap", "interrupted_after_rollback"} {
			t.Run(sub, func(t *testing.T) {
				root := t.TempDir()
				stateDir := filepath.Join(root, "state")
				appDir := filepath.Join(root, "Applications")
				targetApp := filepath.Join(appDir, "Tamigo.app")
				staleStage := filepath.Join(appDir, ".tamigo-stage-stale")
				staleBackupApp := filepath.Join(staleStage, "Tamigo.app")
				makeFakeBundle(t, targetApp, "0.1.9")
				if sub == "interrupted_before_swap" {
					makeFakeBundle(t, staleBackupApp, "0.1.10")
				}
				staleTx := updateTransaction{
					TxID: "tx-stale", FromVersion: "0.1.9", ToVersion: "0.1.10",
					BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: filepath.Base(staleStage),
					Started: sub == "interrupted_after_rollback",
				}
				_ = writeTransactionAtomic(filepath.Join(stateDir, "tx.json"), staleTx)

				// Subsequent installation of 0.1.11 reconciles stale tx and succeeds!
				newStage := filepath.Join(appDir, ".tamigo-stage-fresh")
				newStagedApp := filepath.Join(newStage, "Tamigo.app")
				makeFakeBundle(t, newStagedApp, "0.1.11")
				freshTx := updateTransaction{
					TxID: "tx-fresh", FromVersion: "0.1.9", ToVersion: "0.1.11",
					BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: filepath.Base(newStage),
				}
				transferred, err := commitSwapAndLaunchHelper(
					stateDir, targetApp, newStage, newStagedApp, "fake-exe", 0, freshTx,
					readFakeBundleVer, atomicSwapDirs,
					func(string, ...string) error { return nil },
				)
				if err != nil || !transferred {
					t.Fatalf("stale tx blocked subsequent update: transferred=%v err=%v", transferred, err)
				}
				if got := readBundleMarker(t, targetApp); got != "0.1.11" {
					t.Fatalf("expected fresh 0.1.11 installed, got %q", got)
				}
				if _, statErr := os.Stat(staleStage); !os.IsNotExist(statErr) {
					t.Fatalf("stale unswapped stage dir should be cleaned, err=%v", statErr)
				}
			})
		}
	})

	// Case 5: Fail-closed reconciliation when version read or lock inspection fails!
	t.Run("reconcile_fails_closed_on_version_read_or_lock_errors", func(t *testing.T) {
		root := t.TempDir()
		stateDir := filepath.Join(root, "state")
		appDir := filepath.Join(root, "Applications")
		targetApp := filepath.Join(appDir, "Tamigo.app")
		stageParent := filepath.Join(appDir, ".tamigo-stage-active")
		stagedApp := filepath.Join(stageParent, "Tamigo.app")
		makeFakeBundle(t, targetApp, "0.1.10")
		makeFakeBundle(t, stagedApp, "0.1.9")

		activeTx := updateTransaction{
			TxID: "tx-active", FromVersion: "0.1.9", ToVersion: "0.1.10",
			BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: filepath.Base(stageParent),
		}
		txPath := filepath.Join(stateDir, "tx.json")
		_ = writeTransactionAtomic(txPath, activeTx)

		// Unreadable version metadata must NOT clear active transaction!
		if reconciled := reconcileStaleTxLocked(stateDir, targetApp, func(string) (string, error) {
			return "", errors.New("plutil timeout")
		}); reconciled {
			t.Fatal("reconcileStaleTxLocked must fail closed when version read fails")
		}
		if _, err := os.Stat(txPath); err != nil {
			t.Fatalf("active tx.json was cleared after version read error: %v", err)
		}

		// Active flock on started.lock must prevent reconciliation even if targetApp is FromVersion.
		_ = os.WriteFile(filepath.Join(targetApp, "Contents", "version.txt"), []byte("0.1.9"), 0o644)
		lockPath := filepath.Join(stateDir, "started.lock")
		lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			_ = lf.Close()
			t.Fatal(err)
		}
		if reconciled := reconcileStaleTxLocked(stateDir, targetApp, readFakeBundleVer); reconciled {
			_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
			_ = lf.Close()
			t.Fatal("reconcileStaleTxLocked must not clear tx while started.lock is flocked")
		}
		_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
		_ = lf.Close()

		// Unreadable started.lock (permission denied, not ENOENT) must also fail closed!
		if err := os.Chmod(lockPath, 0o000); err != nil {
			t.Fatal(err)
		}
		reconciled := reconcileStaleTxLocked(stateDir, targetApp, readFakeBundleVer)
		_ = os.Chmod(lockPath, 0o600)
		if reconciled {
			t.Fatal("reconcileStaleTxLocked must fail closed on non-ENOENT lock open error")
		}
		if _, err := os.Stat(txPath); err != nil {
			t.Fatalf("tx.json was cleared after lock open error: %v", err)
		}
	})
}

func TestRelaunchHelperAndConfirmLifecycleCommitsMCPAndCrashAfterCommitDoesNotRollBack(t *testing.T) {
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
		TxID: "tx-happy", FromVersion: "0.1.9", ToVersion: "0.1.10",
		BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: filepath.Base(stageParent),
		HasStagedMCP: true,
	}
	if _, err := commitSwapAndLaunchHelper(stateDir, targetApp, stageParent, stagedApp, "fake-exe", 0, tx, readFakeBundleVer, atomicSwapDirs, func(string, ...string) error { return nil }); err != nil {
		t.Fatal(err)
	}

	lockPath := filepath.Join(stateDir, "started.lock")
	openBin := makeStubOpen(t, root, `touch "`+lockPath+`"; exit 0`)
	if err := runRelaunchHelper(0, "tx-happy", stateDir, stagedApp, openBin, time.Second, time.Second); err != nil {
		t.Fatalf("runRelaunchHelper: %v", err)
	}
	_ = os.Remove(lockPath)

	if gotMCP, _ := os.ReadFile(mcpDst); string(gotMCP) != "old-mcp" {
		t.Fatalf("MCP must wait until ConfirmStartupUpdate, got %q", string(gotMCP))
	}
	if got := readBundleMarker(t, stagedApp); got != "0.1.9" {
		t.Fatalf("backup must remain intact until confirmation, got %q", got)
	}

	if relaunched := prepareStartupUpdateIn(stateDir, targetApp, "0.1.10", openBin, mcpDst); relaunched {
		t.Fatal("first start must not roll back")
	}

	// Simulate transient tx.json read failure while owning startup lock:
	// must fail closed with confirmed=false so automatic retry runs.
	txPath := filepath.Join(stateDir, "tx.json")
	if err := os.Chmod(txPath, 0o000); err != nil {
		t.Fatal(err)
	}
	warnReadFail, confirmedReadFail := confirmStartupUpdateIn(stateDir, targetApp, "0.1.10", mcpDst)
	_ = os.Chmod(txPath, 0o600)
	if confirmedReadFail || warnReadFail == "" {
		t.Fatalf("expected confirmed=false + warning on tx read failure, got warn=%q confirmed=%v", warnReadFail, confirmedReadFail)
	}

	// Simulate transient persistence failure (read-only stateDir) during ConfirmStartupUpdate:
	// must surface warning + confirmed=false so caller can retry, then succeed once writable!
	if err := os.Chmod(stateDir, 0o500); err != nil {
		t.Fatal(err)
	}
	warnFail, confirmedFail := confirmStartupUpdateIn(stateDir, targetApp, "0.1.10", mcpDst)
	_ = os.Chmod(stateDir, 0o700)
	if confirmedFail || warnFail == "" {
		t.Fatalf("expected confirmed=false + warning on persistence failure, got warn=%q confirmed=%v", warnFail, confirmedFail)
	}

	// Retry once writable succeeds cleanly.
	warn, confirmed := confirmStartupUpdateIn(stateDir, targetApp, "0.1.10", mcpDst)
	if !confirmed || warn != "" {
		t.Fatalf("unexpected retry confirmation result: warn=%q confirmed=%v", warn, confirmed)
	}
	if gotMCP, err := os.ReadFile(mcpDst); err != nil || string(gotMCP) != "new-mcp" {
		t.Fatalf("MCP should be updated after ConfirmStartupUpdate, got %q err=%v", string(gotMCP), err)
	}
	if _, err := os.Stat(stageParent); !os.IsNotExist(err) {
		t.Fatalf("backup stageParent should be cleaned after confirmation, err=%v", err)
	}

	// Simulate crash right after Committed=true: next startup finishes cleanup & NEVER rolls back.
	stageParent2 := filepath.Join(appDir, ".tamigo-stage-postcommit")
	stagedApp2 := filepath.Join(stageParent2, "Tamigo.app")
	makeFakeBundle(t, stagedApp2, "0.1.10")
	_ = os.WriteFile(filepath.Join(stageParent2, stagedMCPName), []byte("mcp-0.1.11"), 0o755)
	_ = os.WriteFile(filepath.Join(targetApp, "Contents", "version.txt"), []byte("0.1.11"), 0o644)
	_ = writeTransactionAtomic(filepath.Join(stateDir, "tx.json"), updateTransaction{
		TxID: "tx-postcommit", FromVersion: "0.1.10", ToVersion: "0.1.11",
		BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: filepath.Base(stageParent2),
		HasStagedMCP: true, Started: true, Committed: true,
	})

	if relaunched := prepareStartupUpdateIn(stateDir, targetApp, "0.1.11", openBin, mcpDst); relaunched {
		t.Fatal("committed transaction must NEVER roll back on subsequent startup")
	}
	if got := readBundleMarker(t, targetApp); got != "0.1.11" {
		t.Fatalf("committed 0.1.11 must remain installed, got %q", got)
	}
	if gotMCP, _ := os.ReadFile(mcpDst); string(gotMCP) != "mcp-0.1.11" {
		t.Fatalf("interrupted post-commit cleanup must finish MCP update, got %q", string(gotMCP))
	}
	if _, err := os.Stat(stageParent2); !os.IsNotExist(err) {
		t.Fatalf("post-commit backup dir should be cleaned, err=%v", err)
	}
}

func TestRelaunchHelperRollsBackOnOpenFailureAndPreMainCrash(t *testing.T) {
	for _, tc := range []struct {
		name       string
		openScript string
	}{
		{"open_fails", `if [ ! -f "$0.once" ]; then touch "$0.once"; exit 1; fi; exit 0`},
		{"pre_main_crash", `exit 0`},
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
				TxID: "tx-fail", FromVersion: "0.1.9", ToVersion: "0.1.10",
				BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: filepath.Base(stageParent),
			}
			if _, err := commitSwapAndLaunchHelper(stateDir, targetApp, stageParent, stagedApp, "fake-exe", 0, tx, readFakeBundleVer, atomicSwapDirs, func(string, ...string) error { return nil }); err != nil {
				t.Fatal(err)
			}

			openBin := makeStubOpen(t, root, tc.openScript)
			_ = runRelaunchHelper(0, "tx-fail", stateDir, stagedApp, openBin, time.Second, 250*time.Millisecond)

			if got := readBundleMarker(t, targetApp); got != "0.1.9" {
				t.Fatalf("expected atomic rollback to 0.1.9, got %q", got)
			}
			if _, err := os.Stat(stageParent); !os.IsNotExist(err) {
				t.Fatalf("broken bundle stageParent should be cleaned after successful rollback, err=%v", err)
			}
			if warn, ok := confirmStartupUpdateIn(stateDir, targetApp, "0.1.9", ""); !ok || !strings.Contains(warn, "restored v0.1.9") {
				t.Fatalf("expected rollback diagnostic on restored 0.1.9 startup, got warn=%q ok=%v", warn, ok)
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

	tx := updateTransaction{
		TxID: "tx-gone", FromVersion: "0.1.9", ToVersion: "0.1.10",
		BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: filepath.Base(stageParent),
	}
	_ = writeTransactionAtomic(filepath.Join(stateDir, "tx.json"), tx)

	if err := rollbackUnderLock(stateDir, "tx-gone", "", "", defaultMacOpenBin, "test", false); err == nil {
		t.Fatal("expected rollback error when backup is missing")
	}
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
		TxID: "tx-crash", FromVersion: "0.1.9", ToVersion: "0.1.10",
		BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: filepath.Base(stageParent),
	}
	if _, err := commitSwapAndLaunchHelper(stateDir, targetApp, stageParent, stagedApp, "fake-exe", 0, tx, readFakeBundleVer, atomicSwapDirs, func(string, ...string) error { return nil }); err != nil {
		t.Fatal(err)
	}

	openBin := makeStubOpen(t, root, `exit 0`)

	if relaunched := prepareStartupUpdateIn(stateDir, targetApp, "0.1.10", openBin, ""); relaunched {
		t.Fatal("first start must not roll back")
	}

	// Non-owner cannot confirm or delete backup.
	startupLockMu.Lock()
	ownsStartupLock = false
	startupLockMu.Unlock()
	if warn, _ := confirmStartupUpdateIn(stateDir, targetApp, "0.1.10", ""); warn != "" {
		t.Fatalf("non-owner confirm returned warning %q", warn)
	}
	if got := readBundleMarker(t, stagedApp); got != "0.1.9" {
		t.Fatalf("non-owner confirmation deleted backup, got %q", got)
	}

	lf, err := os.OpenFile(filepath.Join(stateDir, "started.lock"), os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if flockErr := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); flockErr == nil {
		_ = lf.Close()
		t.Fatal("started.lock must remain locked while first start is alive")
	}
	_ = lf.Close()

	// Simulate first start crashing before OnShow.
	releaseStartedLock("")

	if relaunched := prepareStartupUpdateIn(stateDir, targetApp, "0.1.10", openBin, ""); !relaunched {
		t.Fatal("second launch after crash before OnShow must roll back and relaunch")
	}
	if got := readBundleMarker(t, targetApp); got != "0.1.9" {
		t.Fatalf("expected rollback to 0.1.9, got %q", got)
	}
	if warn, ok := confirmStartupUpdateIn(stateDir, targetApp, "0.1.9", ""); !ok || !strings.Contains(warn, "Rolled back failed update to v0.1.10") {
		t.Fatalf("expected rollback warning on 0.1.9 startup, got warn=%q ok=%v", warn, ok)
	}

	// MCP failure during ConfirmStartupUpdate returns a warning instead of losing diagnostics.
	stageParent2 := filepath.Join(appDir, ".tamigo-stage-mcpwarn")
	stagedApp2 := filepath.Join(stageParent2, "Tamigo.app")
	makeFakeBundle(t, stagedApp2, "0.1.11")
	_ = os.WriteFile(filepath.Join(stageParent2, stagedMCPName), []byte("new-mcp"), 0o755)
	tx2 := updateTransaction{
		TxID: "tx-mcpwarn", FromVersion: "0.1.9", ToVersion: "0.1.11",
		BundleDir: appDir, BundleName: "Tamigo.app", BackupDir: filepath.Base(stageParent2),
		HasStagedMCP: true,
	}
	if _, err := commitSwapAndLaunchHelper(stateDir, targetApp, stageParent2, stagedApp2, "fake-exe", 0, tx2, readFakeBundleVer, atomicSwapDirs, func(string, ...string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	mcpDir := filepath.Join(root, "bin2")
	_ = os.MkdirAll(mcpDir, 0o755)
	realMCP := filepath.Join(mcpDir, "real-mcp")
	_ = os.WriteFile(realMCP, []byte("old-mcp"), 0o755)
	symMCP := filepath.Join(mcpDir, "tamigo-mcp")
	_ = os.Symlink(realMCP, symMCP)

	if prepareStartupUpdateIn(stateDir, targetApp, "0.1.11", openBin, symMCP) {
		t.Fatal("unexpected rollback")
	}
	warn, ok := confirmStartupUpdateIn(stateDir, targetApp, "0.1.11", symMCP)
	if !ok || !strings.Contains(warn, "tamigo-mcp") {
		t.Fatalf("expected MCP replacement warning on startup confirmation, got warn=%q ok=%v", warn, ok)
	}
}
