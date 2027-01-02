package mcp

import (
	"context"
	"encoding/base64"
	"regexp"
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
	if plain := strings.Index(wrapped, "OutputRendering = 'PlainText'"); plain < 0 || plain > strings.Index(wrapped, "Invoke-Expression") {
		t.Fatalf("PowerShell 7 would color the output: %s", wrapped)
	}
	m := regexp.MustCompile(`FromBase64String\('([^']+)'\)`).FindStringSubmatch(wrapped)
	if m == nil {
		t.Fatalf("no script in %s", wrapped)
	}
	script, err := base64.StdEncoding.DecodeString(m[1])
	if err != nil || !strings.Contains(string(script), "\n"+command+"\n") || !strings.HasSuffix(string(script), ExitMarker+`$__code"`) {
		t.Fatalf("script = %q, %v", script, err)
	}
}

func TestWrapPowerShellRefusesWhatWindowsWouldCutOff(t *testing.T) {
	if wrapped, err := WrapPowerShell(ShellPowerShell, strings.Repeat("a", 5500)); err != nil || len(wrapped) > maxWindowsCommandLine {
		t.Fatalf("5500 bytes: length %d, %v", len(wrapped), err)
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
