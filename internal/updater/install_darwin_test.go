//go:build darwin && !ios

package updater

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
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

func TestSwapHelperHappyPathRetainsBackupUntilConfirm(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	appParent := filepath.Join(root, "Applications")
	workDir := filepath.Join(root, "work")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	targetApp := filepath.Join(appParent, "Tamigo.app")
	stageParent := filepath.Join(appParent, ".tamigo-stage-1")
	stagedApp := filepath.Join(stageParent, "Tamigo.app")
	backupParent := filepath.Join(appParent, ".tamigo-backup-1")
	backupApp := filepath.Join(backupParent, "Tamigo.app")
	makeFakeBundle(t, targetApp, "0.1.9")
	makeFakeBundle(t, stagedApp, "0.1.10")
	if err := os.MkdirAll(backupParent, 0o700); err != nil {
		t.Fatal(err)
	}

	mcpDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(mcpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mcpDst := filepath.Join(mcpDir, "tamigo-mcp")
	mcpStaged := filepath.Join(mcpDir, ".tamigo-mcp.staged")
	if err := os.WriteFile(mcpDst, []byte("old-mcp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mcpStaged, []byte("new-mcp"), 0o755); err != nil {
		t.Fatal(err)
	}

	txPath := filepath.Join(stateDir, "tx.json")
	txStatePath := filepath.Join(stateDir, "tx.state")
	lockPath := filepath.Join(stateDir, "started.lock")
	errLog := filepath.Join(stateDir, "last-update.log")
	tx := updateTransaction{
		FromVersion:  "0.1.9",
		ToVersion:    "0.1.10",
		TargetApp:    targetApp,
		BackupApp:    backupApp,
		BackupParent: backupParent,
		StagedApp:    stagedApp,
		StageParent:  stageParent,
		ErrLog:       errLog,
	}
	if err := writeTransactionAtomic(txPath, tx); err != nil {
		t.Fatal(err)
	}
	if err := writeTextAtomic(txStatePath, "prepared\n"); err != nil {
		t.Fatal(err)
	}

	// Stub open creates started.lock (simulating the new binary reaching main()).
	openLog := filepath.Join(root, "open.log")
	openBin := makeStubOpen(t, root, `echo "$1" >> "`+openLog+`"; touch "`+lockPath+`"; exit 0`)

	cmd := buildSwapCommand(swapSpec{
		PID:          0,
		TargetApp:    targetApp,
		StagedApp:    stagedApp,
		BackupApp:    backupApp,
		StageParent:  stageParent,
		WorkDir:      workDir,
		MCPDst:       mcpDst,
		MCPStaged:    mcpStaged,
		ErrLog:       errLog,
		TxStateFile:  txStatePath,
		StartedLock:  lockPath,
		OpenBin:      openBin,
		HealthChecks: 10,
	})
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("swap helper failed: %v (%s)", err, string(out))
	}

	if got := readBundleMarker(t, targetApp); got != "0.1.10" {
		t.Fatalf("targetApp version = %q, want 0.1.10", got)
	}
	// Backup MUST still exist until ConfirmStartupUpdate runs!
	if got := readBundleMarker(t, backupApp); got != "0.1.9" {
		t.Fatalf("backupApp must be retained until startup confirmation, got %q", got)
	}
	if gotMCP, err := os.ReadFile(mcpDst); err != nil || string(gotMCP) != "new-mcp" {
		t.Fatalf("mcpDst = %q err=%v, want new-mcp", string(gotMCP), err)
	}
	if _, err := os.Stat(stageParent); !os.IsNotExist(err) {
		t.Fatalf("stageParent should be cleaned, err=%v", err)
	}
	if gotState := strings.TrimSpace(readTextFileQuiet(txStatePath)); gotState != "launched" {
		t.Fatalf("tx.state = %q, want launched", gotState)
	}

	// ConfirmStartupUpdate removes backupParent and transaction files cleanly.
	if warn := confirmStartupUpdateIn(stateDir, "0.1.10"); warn != "" {
		t.Fatalf("unexpected startup warning: %q", warn)
	}
	if _, err := os.Stat(backupParent); !os.IsNotExist(err) {
		t.Fatalf("backupParent should be removed after ConfirmStartupUpdate, err=%v", err)
	}
	if _, err := os.Stat(txPath); !os.IsNotExist(err) {
		t.Fatalf("tx.json should be removed after ConfirmStartupUpdate, err=%v", err)
	}
}

func TestSwapHelperRollsBackOnOpenFailureAndPreMainCrash(t *testing.T) {
	for _, tc := range []struct {
		name         string
		openScript   string
		healthChecks int
		wantLogSub   string
	}{
		{
			name:         "open_fails_immediately",
			openScript:   `if [ ! -f "$0.failed_once" ]; then touch "$0.failed_once"; exit 1; fi; exit 0`,
			healthChecks: 5,
			wantLogSub:   "failed to launch",
		},
		{
			name:         "pre_main_dyld_crash",
			openScript:   `exit 0`, // never creates started.lock
			healthChecks: 2,
			wantLogSub:   "failed to start",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			stateDir := filepath.Join(root, "state")
			appParent := filepath.Join(root, "Applications")
			workDir := filepath.Join(root, "work")
			_ = os.MkdirAll(stateDir, 0o700)
			_ = os.MkdirAll(workDir, 0o700)
			targetApp := filepath.Join(appParent, "Tamigo.app")
			stageParent := filepath.Join(appParent, ".tamigo-stage-1")
			stagedApp := filepath.Join(stageParent, "Tamigo.app")
			backupParent := filepath.Join(appParent, ".tamigo-backup-1")
			backupApp := filepath.Join(backupParent, "Tamigo.app")
			makeFakeBundle(t, targetApp, "0.1.9")
			makeFakeBundle(t, stagedApp, "0.1.10")
			_ = os.MkdirAll(backupParent, 0o700)

			mcpDir := filepath.Join(root, "bin")
			_ = os.MkdirAll(mcpDir, 0o755)
			mcpDst := filepath.Join(mcpDir, "tamigo-mcp")
			mcpStaged := filepath.Join(mcpDir, ".tamigo-mcp.staged")
			_ = os.WriteFile(mcpDst, []byte("old-mcp"), 0o755)
			_ = os.WriteFile(mcpStaged, []byte("new-mcp"), 0o755)

			txStatePath := filepath.Join(stateDir, "tx.state")
			lockPath := filepath.Join(stateDir, "started.lock")
			errLog := filepath.Join(stateDir, "last-update.log")
			_ = writeTextAtomic(txStatePath, "prepared\n")

			openBin := makeStubOpen(t, root, tc.openScript)
			cmd := buildSwapCommand(swapSpec{
				PID:          0,
				TargetApp:    targetApp,
				StagedApp:    stagedApp,
				BackupApp:    backupApp,
				StageParent:  stageParent,
				WorkDir:      workDir,
				MCPDst:       mcpDst,
				MCPStaged:    mcpStaged,
				ErrLog:       errLog,
				TxStateFile:  txStatePath,
				StartedLock:  lockPath,
				OpenBin:      openBin,
				HealthChecks: tc.healthChecks,
			})
			if err := cmd.Run(); err == nil {
				t.Fatal("expected swap helper to exit non-zero after rollback")
			}

			// Original bundle and original MCP must both remain intact.
			if got := readBundleMarker(t, targetApp); got != "0.1.9" {
				t.Fatalf("expected rollback to 0.1.9, got %q", got)
			}
			if gotMCP, err := os.ReadFile(mcpDst); err != nil || string(gotMCP) != "old-mcp" {
				t.Fatalf("MCP must not be overwritten on rollback, got %q err=%v", string(gotMCP), err)
			}
			if logText := readTextFileQuiet(errLog); !strings.Contains(logText, tc.wantLogSub) {
				t.Fatalf("expected errlog to contain %q, got %q", tc.wantLogSub, logText)
			}
		})
	}
}

func TestSwapHelperPreservesMCPFailureDiagnostic(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	appParent := filepath.Join(root, "Applications")
	workDir := filepath.Join(root, "work")
	_ = os.MkdirAll(stateDir, 0o700)
	_ = os.MkdirAll(workDir, 0o700)
	targetApp := filepath.Join(appParent, "Tamigo.app")
	stageParent := filepath.Join(appParent, ".tamigo-stage-1")
	stagedApp := filepath.Join(stageParent, "Tamigo.app")
	backupParent := filepath.Join(appParent, ".tamigo-backup-1")
	backupApp := filepath.Join(backupParent, "Tamigo.app")
	makeFakeBundle(t, targetApp, "0.1.9")
	makeFakeBundle(t, stagedApp, "0.1.10")
	_ = os.MkdirAll(backupParent, 0o700)

	// Make mcpDst a symlink so the pre-replace safety check rejects it and logs a warning.
	mcpDir := filepath.Join(root, "bin")
	_ = os.MkdirAll(mcpDir, 0o755)
	realMCP := filepath.Join(mcpDir, "real-mcp")
	_ = os.WriteFile(realMCP, []byte("old-mcp"), 0o755)
	mcpDst := filepath.Join(mcpDir, "tamigo-mcp")
	if err := os.Symlink(realMCP, mcpDst); err != nil {
		t.Fatal(err)
	}
	mcpStaged := filepath.Join(mcpDir, ".tamigo-mcp.staged")
	_ = os.WriteFile(mcpStaged, []byte("new-mcp"), 0o755)

	txPath := filepath.Join(stateDir, "tx.json")
	txStatePath := filepath.Join(stateDir, "tx.state")
	lockPath := filepath.Join(stateDir, "started.lock")
	errLog := filepath.Join(stateDir, "last-update.log")
	_ = writeTransactionAtomic(txPath, updateTransaction{
		FromVersion:  "0.1.9",
		ToVersion:    "0.1.10",
		TargetApp:    targetApp,
		BackupApp:    backupApp,
		BackupParent: backupParent,
		ErrLog:       errLog,
	})
	_ = writeTextAtomic(txStatePath, "prepared\n")

	openBin := makeStubOpen(t, root, `touch "`+lockPath+`"; exit 0`)
	cmd := buildSwapCommand(swapSpec{
		PID:          0,
		TargetApp:    targetApp,
		StagedApp:    stagedApp,
		BackupApp:    backupApp,
		StageParent:  stageParent,
		WorkDir:      workDir,
		MCPDst:       mcpDst,
		MCPStaged:    mcpStaged,
		ErrLog:       errLog,
		TxStateFile:  txStatePath,
		StartedLock:  lockPath,
		OpenBin:      openBin,
		HealthChecks: 5,
	})
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("swap helper failed: %v (%s)", err, string(out))
	}

	// ErrLog MUST be preserved and then returned & cleared by ConfirmStartupUpdate.
	warn := confirmStartupUpdateIn(stateDir, "0.1.10")
	if !strings.Contains(warn, "tamigo-mcp") {
		t.Fatalf("expected MCP failure warning to survive to ConfirmStartupUpdate, got %q", warn)
	}
	if _, err := os.Stat(errLog); !os.IsNotExist(err) {
		t.Fatalf("errLog should be cleared after being surfaced, err=%v", err)
	}
}

func TestPrepareStartupUpdateRecoversInterruptedSwap(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	appParent := filepath.Join(root, "Applications")
	_ = os.MkdirAll(stateDir, 0o700)

	targetApp := filepath.Join(appParent, "Tamigo.app") // missing because SIGKILL struck mid-swap!
	backupParent := filepath.Join(appParent, ".tamigo-backup-1")
	backupApp := filepath.Join(backupParent, "Tamigo.app")
	stageParent := filepath.Join(appParent, ".tamigo-stage-1")
	stagedApp := filepath.Join(stageParent, "Tamigo.app")
	makeFakeBundle(t, backupApp, "0.1.9")
	makeFakeBundle(t, stagedApp, "0.1.10")

	errLog := filepath.Join(stateDir, "last-update.log")
	_ = writeTransactionAtomic(filepath.Join(stateDir, "tx.json"), updateTransaction{
		FromVersion:  "0.1.9",
		ToVersion:    "0.1.10",
		TargetApp:    targetApp,
		BackupApp:    backupApp,
		BackupParent: backupParent,
		StagedApp:    stagedApp,
		StageParent:  stageParent,
		ErrLog:       errLog,
	})
	_ = writeTextAtomic(filepath.Join(stateDir, "tx.state"), "swapping\n")

	if relaunched := prepareStartupUpdateIn(stateDir, "0.1.9", ""); relaunched {
		t.Fatal("interrupted swap recovery should restore in place and return false")
	}
	if got := readBundleMarker(t, targetApp); got != "0.1.9" {
		t.Fatalf("targetApp should be restored to 0.1.9, got %q", got)
	}
	if warn := confirmStartupUpdateIn(stateDir, "0.1.9"); !strings.Contains(warn, "interrupted update") {
		t.Fatalf("expected interrupted update warning, got %q", warn)
	}
}

func TestPrepareStartupUpdateRollsBackAfterCrashBeforeConfirm(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	appParent := filepath.Join(root, "Applications")
	_ = os.MkdirAll(stateDir, 0o700)

	targetApp := filepath.Join(appParent, "Tamigo.app")
	backupParent := filepath.Join(appParent, ".tamigo-backup-1")
	backupApp := filepath.Join(backupParent, "Tamigo.app")
	makeFakeBundle(t, targetApp, "0.1.10")
	makeFakeBundle(t, backupApp, "0.1.9")

	errLog := filepath.Join(stateDir, "last-update.log")
	_ = writeTransactionAtomic(filepath.Join(stateDir, "tx.json"), updateTransaction{
		FromVersion:  "0.1.9",
		ToVersion:    "0.1.10",
		TargetApp:    targetApp,
		BackupApp:    backupApp,
		BackupParent: backupParent,
		ErrLog:       errLog,
		Started:      false,
	})
	_ = writeTextAtomic(filepath.Join(stateDir, "tx.state"), "launched\n")

	relaunchMarker := filepath.Join(root, "relaunched.txt")
	openBin := makeStubOpen(t, root, `echo "$@" > "`+relaunchMarker+`"; exit 0`)

	// First start of 0.1.10 acquires started.lock and marks Started=true.
	if relaunched := prepareStartupUpdateIn(stateDir, "0.1.10", openBin); relaunched {
		t.Fatal("first start should not roll back")
	}
	// While first start is still holding started.lock, a concurrent launch must NOT roll back.
	lf, err := os.OpenFile(filepath.Join(stateDir, "started.lock"), os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if flockErr := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); flockErr == nil {
		_ = lf.Close()
		t.Fatal("expected started.lock to be held by first start")
	}
	_ = lf.Close()
	if relaunched := prepareStartupUpdateIn(stateDir, "0.1.10", openBin); relaunched {
		t.Fatal("concurrent second instance while first is booting must not roll back")
	}

	// Simulate first start crashing before ConfirmStartupUpdate (OS releases flock).
	releaseStartedLock("")

	// Next launch of 0.1.10 sees Started=true and free lock -> rolls back to 0.1.9 and relaunches!
	if relaunched := prepareStartupUpdateIn(stateDir, "0.1.10", openBin); !relaunched {
		t.Fatal("second launch after unconfirmed crash must roll back and relaunch previous version")
	}
	if got := readBundleMarker(t, targetApp); got != "0.1.9" {
		t.Fatalf("expected rollback to 0.1.9, got %q", got)
	}
	if warn := confirmStartupUpdateIn(stateDir, "0.1.9"); !strings.Contains(warn, "Rolled back failed update to v0.1.10") {
		t.Fatalf("expected rollback notice on restored 0.1.9 startup, got %q", warn)
	}
}
