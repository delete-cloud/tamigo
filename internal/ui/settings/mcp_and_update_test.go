package settings

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/delete-cloud/tamio-mygo/skills"
)

func TestMCPSetupHelpersAndSkillInstall(t *testing.T) {
	claudeUnix := MCPClaudeCodeCommand("/Users/alice/.local/bin/tamigo-mcp", "/tmp/tamigo.sock", "darwin")
	if !strings.Contains(claudeUnix, "claude mcp add --transport stdio -e TAMIGO_MCP_SOCKET=/tmp/tamigo.sock tamigo -- /Users/alice/.local/bin/tamigo-mcp") {
		t.Fatalf("unexpected Claude Code unix command: %s", claudeUnix)
	}

	// Shell injection prevention: $(), backticks, and single quotes must be neutralized with POSIX single quotes.
	injected := MCPClaudeCodeCommand("/tmp/$(touch /tmp/pwned)/it's-tamigo-mcp", "/tmp/`id`/sock", "darwin")
	if !strings.Contains(injected, `'/tmp/$(touch /tmp/pwned)/it'\''s-tamigo-mcp'`) {
		t.Fatalf("POSIX single-quote escaping failed on command path: %s", injected)
	}
	if !strings.Contains(injected, `'TAMIGO_MCP_SOCKET=/tmp/`+"`id`"+`/sock'`) {
		t.Fatalf("POSIX single-quote escaping failed on endpoint: %s", injected)
	}

	claudeWin := MCPClaudeCodeCommand(`C:\Program Files\Tamigo\$(New-Item C:\pwned)\it's-tamigo-mcp.exe`, `\\.\pipe\%APPDATA%`, "windows")
	if !strings.Contains(claudeWin, `'C:\Program Files\Tamigo\$(New-Item C:\pwned)\it''s-tamigo-mcp.exe'`) {
		t.Fatalf("Windows PowerShell single-quote escaping failed on command: %s", claudeWin)
	}
	if !strings.Contains(claudeWin, `'TAMIGO_MCP_ENDPOINT=\\.\pipe\%APPDATA%'`) {
		t.Fatalf("Windows PowerShell single-quote escaping failed on endpoint: %s", claudeWin)
	}

	codex := MCPCodexConfigTOML("/usr/local/bin/tamigo-mcp", "/tmp/t.sock", "linux")
	if !strings.Contains(codex, "[mcp_servers.tamigo]") ||
		!strings.Contains(codex, `command = "/usr/local/bin/tamigo-mcp"`) ||
		!strings.Contains(codex, `TAMIGO_MCP_SOCKET = "/tmp/t.sock"`) {
		t.Fatalf("unexpected Codex TOML:\n%s", codex)
	}

	home := t.TempDir()
	dst, err := InstallAgentSkill(home)
	if err != nil {
		t.Fatalf("InstallAgentSkill: %v", err)
	}
	wantDst := filepath.Join(home, ".agents", "skills", "tamigo", "SKILL.md")
	if dst != wantDst {
		t.Fatalf("installed path = %q, want %q", dst, wantDst)
	}
	gotBytes, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", dst, err)
	}
	if !bytes.Equal(gotBytes, skills.TamigoSkillMD) || len(gotBytes) == 0 {
		t.Fatalf("installed SKILL.md bytes mismatch (len=%d vs embedded=%d)", len(gotBytes), len(skills.TamigoSkillMD))
	}

	if _, err := InstallAgentSkill(""); err == nil {
		t.Fatal("expected error for empty homeDir")
	}
}

func TestCompareSemverAndCheckLatestRelease(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.1.9", "0.1.8", 1},
		{"0.1.10", "0.1.9", 1},
		{"0.1.8", "v0.1.8", 0},
		{"0.1.7", "0.1.8", -1},
		{"1.0.0", "1.0.0-beta.14", 1},
		{"1.0.0-beta.14", "1.0.0", -1},
		{"1.0.0-beta.10", "1.0.0-beta.2", 1},
		{"1.0.0-beta.2", "1.0.0-beta.10", -1},
	}
	for _, tc := range cases {
		if got := CompareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}

	// Update available case using canonical renamed repo URL (delete-cloud/tamigo).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v0.2.0","html_url":"https://github.com/delete-cloud/tamigo/releases/tag/v0.2.0"}`))
	}))
	defer srv.Close()

	res, err := CheckLatestRelease(context.Background(), srv.Client(), srv.URL, "0.1.8")
	if err != nil {
		t.Fatalf("CheckLatestRelease: %v", err)
	}
	if !res.UpdateAvailable || res.LatestVersion != "0.2.0" || !strings.HasPrefix(res.ReleaseURL, "https://") {
		t.Fatalf("unexpected update result: %+v", res)
	}

	// Up-to-date + untrusted host URL stripped even over https.
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v0.1.8","html_url":"https://evil.example/delete-cloud/tamio-mygo/releases/tag/v0.1.8"}`))
	}))
	defer srv2.Close()

	res2, err := CheckLatestRelease(context.Background(), srv2.Client(), srv2.URL, "0.1.8")
	if err != nil {
		t.Fatalf("CheckLatestRelease(#2): %v", err)
	}
	if res2.UpdateAvailable || res2.ReleaseURL != "" {
		t.Fatalf("expected up-to-date and stripped untrusted host URL, got %+v", res2)
	}

	// HTTP error returns non-nil error.
	srvErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srvErr.Close()
	if _, err := CheckLatestRelease(context.Background(), srvErr.Client(), srvErr.URL, "0.1.8"); err == nil {
		t.Fatal("expected error on HTTP 500")
	}
}
