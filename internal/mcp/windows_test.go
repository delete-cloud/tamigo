package mcp

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestWrapPowerShellCarriesTheScriptUnchanged(t *testing.T) {
	command := "Write-Output \"it's $env:TEMP 100% 中文\" | Out-String # note"
	wrapped, err := WrapPowerShell(ShellPwsh, command)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(wrapped, "pwsh -NoLogo -NoProfile -NonInteractive -Command \"") {
		t.Fatalf("wrapped = %s", wrapped)
	}
	// cmd.exe expands %, an outer PowerShell expands $ and ` inside quotes.
	if strings.ContainsAny(wrapped, "%$`\n") || strings.Count(wrapped, `"`) != 2 {
		t.Fatalf("the login shell would change this: %s", wrapped)
	}
	var sent []string
	for _, m := range regexp.MustCompile(`'([^']+)'`).FindAllStringSubmatch(wrapped, -1) {
		text, err := base64.StdEncoding.DecodeString(m[1])
		if err != nil {
			t.Fatal(err)
		}
		sent = append(sent, string(text))
	}
	if !slices.Equal(sent, []string{command, powerShellRunner}) {
		t.Fatalf("sent %q", sent)
	}
}

// Runs the wrapper for real where PowerShell 7 is installed, as on GitHub's
// Linux runners. status is what SSH would report.
func TestWrapPowerShellRuns(t *testing.T) {
	if _, err := exec.LookPath("pwsh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs pwsh and sh")
	}
	home := t.TempDir()
	for _, tc := range []struct {
		name, script, out, stderr string
		marker, status            int // marker -1: none printed
	}{
		{"text", "\"it's 中文 `$x 100%\"", "it's 中文 $x 100%\n", "", 0, 0},
		{"native failure", "sh -c 'exit 7'", "", "", 7, 0},
		{"native failure, then fine", "sh -c 'exit 7'; 'ok'", "ok\n", "", 0, 0},
		{"native warning", "sh -c 'echo w >&2' 2>&1 | Out-Null; sh -c 'exit 0'", "", "", 0, 0},
		{"cmdlet error", "Get-Item /nosuch", "", "Cannot find path", 1, 0},
		{"native error record, exit 0", "Write-Error w -ErrorId NativeCommandError", "", "w", 0, 0},
		{"syntax error", "if (", "", "Missing closing", 1, 0},
		{"throw", "'a'; throw 'boom'", "a\n", "boom", -1, 1},
		{"exit", "'a'; exit 3", "a\n", "", -1, 3},
		{"param", "param($a = 1); \"a=$a\"", "a=1\n", "", 0, 0},
		{"using", "using namespace System.Text\n[StringBuilder]::new('ok').ToString()", "ok\n", "", 0, 0},
		{"return", "'a'; return", "a\n", "", 0, 0},
		{"comment", "'a' # note", "a\n", "", 0, 0},
		{"trailing backtick", "'a' `", "a\n", "", 0, 0},
		{"table without colors", "[pscustomobject]@{A=1;B='中'}", "\nA B\n- -\n1 中\n", "", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrapped, err := WrapPowerShell(ShellPwsh, tc.script)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "-c", wrapped)
			cmd.Env = append(os.Environ(), "HOME="+home, "TERM=xterm-256color", "POWERSHELL_TELEMETRY_OPTOUT=1")
			var stdout, stderr strings.Builder
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			_ = cmd.Run()
			out, code := ParseExitMarker(stdout.String())
			marker := -1
			if code != nil {
				marker = *code
			}
			if out != tc.out || marker != tc.marker || cmd.ProcessState.ExitCode() != tc.status {
				t.Errorf("out %q, marker %d, status %d; want %q, %d, %d", out, marker, cmd.ProcessState.ExitCode(), tc.out, tc.marker, tc.status)
			}
			if got := stderr.String(); !strings.Contains(got, tc.stderr) || tc.stderr == "" && got != "" || strings.Contains(got, "\x1b") {
				t.Errorf("stderr %q, want %q", got, tc.stderr)
			}
		})
	}
}

// OpenSSH for Windows 7.7 loses the quotes when the login shell is PowerShell.
func TestWrapPowerShellRunsNothingWithoutItsQuotes(t *testing.T) {
	if _, err := exec.LookPath("pwsh"); err != nil {
		t.Skip("needs pwsh")
	}
	wrapped, err := WrapPowerShell(ShellPwsh, "'one'; 'two'\n'three'")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("pwsh", "-NoProfile", "-c", strings.ReplaceAll(wrapped, `"`, ""))
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "POWERSHELL_TELEMETRY_OPTOUT=1")
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	_ = cmd.Run()
	if stdout.String() != "" || cmd.ProcessState.ExitCode() != 1 || !strings.Contains(stderr.String(), "was not run") {
		t.Fatalf("status %d, stdout %q, stderr %q", cmd.ProcessState.ExitCode(), stdout.String(), stderr.String())
	}
}

func TestWrapPowerShellRefusesWhatWindowsWouldCutOff(t *testing.T) {
	if wrapped, err := WrapPowerShell(ShellPowerShell, strings.Repeat("a", 5000)); err != nil || len(wrapped) > maxWindowsCommandLine {
		t.Fatalf("5000 bytes: length %d, %v", len(wrapped), err)
	}
	if _, err := WrapPowerShell(ShellPowerShell, strings.Repeat("a", 6000)); err == nil || !strings.Contains(err.Error(), "not run") {
		t.Fatalf("6000 bytes: %v", err)
	}
}

func TestParseCodePage(t *testing.T) {
	for reply, want := range map[string]int{
		"Active code page: 437\r\n":                         437,
		"Aktive Codepage: 850.\r\n":                         850,
		"\xbb\xee\xb6\xaf\xb4\xfa\xc2\xeb\xd2\xb3: 936\r\n": 936,
		"'chcp.com' is not recognized":                      0,
		"":                                                  0,
	} {
		if got := ParseCodePage(reply); got != want {
			t.Errorf("ParseCodePage(%q) = %d, want %d", reply, got, want)
		}
	}
}

func TestDecodeCodePage(t *testing.T) {
	for _, tc := range []struct {
		text     string
		codePage int
		want     string
	}{
		{"\xd6\xd0\xce\xc4\r\n", 936, "中文\r\n"},
		{"\x93\xfa\x96\x7b", 932, "日本"},
		{"caf\x82", 850, "café"},
		{"already 中文", 936, "already 中文"},
		{"cut 中文"[:len("cut 中文")-1], 936, "cut 中文"[:len("cut 中文")-1]}, // UTF-8 cut short
		{"a \xe5\xa3", 936, "a 澹"},                                    // not UTF-8 cut short
		{"\xd6\xd0\xce", 936, "中\uFFFD"},
		{"\xd6\xd0", 99999, "\xd6\xd0"},
	} {
		if got := DecodeCodePage(tc.text, tc.codePage); got != tc.want {
			t.Errorf("DecodeCodePage(%q, %d) = %q, want %q", tc.text, tc.codePage, got, tc.want)
		}
	}
}

func TestRunToolsPassShellAndShowItForApproval(t *testing.T) {
	h := newTestHarness(t)
	if text, isErr := callTool(t, h.server, h.session, "add_host", map[string]any{"address": "win", "auth": "none"}); isErr {
		t.Fatal(text)
	}
	for _, shell := range []string{"cmd", "bash", "PowerShell -x"} {
		before := len(h.runner.requests)
		text, isErr := callTool(t, h.server, h.session, "run_command", map[string]any{
			"targets": map[string]any{"all": true}, "command": "dir", "shell": shell,
		})
		if !isErr || !strings.Contains(text, "powershell or pwsh") || len(h.runner.requests) != before {
			t.Fatalf("shell %q: isErr=%v %s", shell, isErr, text)
		}
	}
	h.runner.fn = func(_ context.Context, req RunCommandRequest) ([]RunResult, error) { return nil, nil }
	if text, isErr := callTool(t, h.server, h.session, "run_command", map[string]any{
		"targets": map[string]any{"all": true}, "command": "Get-Date", "shell": "powershell",
	}); isErr {
		t.Fatal(text)
	}
	if got := h.runner.requests[len(h.runner.requests)-1]; got.Shell != ShellPowerShell || got.Command != "Get-Date" {
		t.Fatalf("request = %+v", got)
	}
	if got := h.approver.requests[len(h.approver.requests)-1]; got.Summary != "Run on 1 server in powershell" || got.Detail != "Get-Date" {
		t.Fatalf("approval = %+v", got)
	}
}
