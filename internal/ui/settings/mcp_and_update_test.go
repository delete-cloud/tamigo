package settings

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/delete-cloud/tamigo/skills"
	"github.com/egoist/mygo/ui"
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

func TestUpdateMenuLeavesSettingsSearch(t *testing.T) {
	app := newTestApp(t, nil)
	tt := ui.NewTester(func() {
		ui.Themed(theme.Light()).Children(func() { Page(app) })
	}, 1060, 640)
	defer tt.Close()
	tt.Frame()
	if err := tt.Focus("Search settings"); err != nil {
		t.Fatal(err)
	}
	tt.Type("ssh")
	tt.Frame()
	if !tt.HasText("Search Results") {
		t.Fatal("expected active search")
	}
	app.OpenSettingsTab(tabAbout)
	tt.Frame()
	if tt.HasText("Search Results") || !tt.HasText("Check for Updates") {
		t.Fatal("menu request did not reveal the update controls")
	}
	assertNoReactiveBugs(t, tt)
}

func TestUpdateActionsFitSettings(t *testing.T) {
	for _, width := range []float32{320, 390, 820, 1060} {
		app := newTestApp(t, nil)
		app.OpenSettingsTab(tabAbout)
		tt := ui.NewTester(func() {
			ui.Themed(theme.Light()).Children(func() { Page(app) })
		}, width, 720)
		tt.Frame()
		app.SetAvailableUpdate(&UpdateCheckResult{
			UpdateAvailable: true, LatestVersion: "0.2.0",
			ReleaseURL: "https://github.com/delete-cloud/tamigo/releases/tag/v0.2.0",
		})
		us := app.UpdateState.Peek()
		us.CheckedAt = time.Date(2026, 12, 25, 15, 4, 5, 0, time.Local)
		app.UpdateState.Set(us)
		tt.Frame()
		for _, label := range []string{"Update available: v0.2.0", "Checked at 2026-12-25 15:04", "Download and install this update manually", "Open Release", "Check for Updates"} {
			r, ok := tt.Find(label)
			if !ok || r.X < 0 || r.X+r.W > width || r.Y < 0 || r.Y+r.H > 720 {
				t.Errorf("%vpt: %q outside viewport: %v", width, label, r)
			}
		}
		assertNoReactiveBugs(t, tt)
		tt.Close()
	}
}

func TestCheckButtonShowsFreshResult(t *testing.T) {
	app := newTestApp(t, nil)
	app.OpenSettingsTab(tabAbout)
	tt := ui.NewTester(func() {
		ui.Themed(theme.Light()).Children(func() { Page(app) })
	}, 1060, 640)
	defer tt.Close()
	tt.Frame()
	// Click during the background check so the real button promotes it
	// without making a network request.
	queue := make(chan func(), 8)
	app.SetPostFn(func(fn func()) { queue <- fn })
	defer app.SetPostFn(nil)
	dispatch := func() {
		t.Helper()
		select {
		case fn := <-queue:
			fn()
			tt.Frame()
		case <-time.After(2 * time.Second):
			t.Fatal("no update callback")
		}
	}
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	app.CheckForUpdatesWith(true, nil, func(ctx context.Context, _ *http.Client, _, current string) (UpdateCheckResult, error) {
		select {
		case <-release:
			return UpdateCheckResult{LatestVersion: current}, nil
		case <-ctx.Done():
			return UpdateCheckResult{}, ctx.Err()
		}
	})
	if err := tt.Click("Check for Updates"); err != nil {
		t.Fatal(err)
	}
	dispatch()
	if !tt.HasText("Checking…") || tt.HasText("Contacting GitHub…") || hasTextContaining(tt.Texts(), "Checked at ") {
		t.Fatal(tt.Texts())
	}
	unblock()
	dispatch()
	checked := app.UpdateState.Peek().CheckedAt
	if checked.IsZero() || !tt.HasText("Checked at "+checked.Format("2006-01-02 15:04")) || !hasTextContaining(tt.Texts(), "Up to date (v") {
		t.Fatal(tt.Texts())
	}
	app.Locale.Set(i18n.LocaleZHCN)
	tt.Frame()
	if !tt.HasText("检查时间 "+checked.Format("2006-01-02 15:04")) || !hasTextContaining(tt.Texts(), "已是最新版本") {
		t.Fatal(tt.Texts())
	}
	assertNoReactiveBugs(t, tt)
}

func TestFailedRecheckKeepsVersionAndDetails(t *testing.T) {
	app := newTestApp(t, nil)
	app.OpenSettingsTab(tabAbout)
	app.Locale.Set(i18n.LocaleZHCN)
	tt := ui.NewTester(func() { ui.Themed(theme.Dark()).Children(func() { Page(app) }) }, 320, 640)
	defer tt.Close()
	tt.Frame()
	app.SetAvailableUpdate(&UpdateCheckResult{UpdateAvailable: true, LatestVersion: "0.2.0", ReleaseURL: "https://github.com/delete-cloud/tamigo/releases/tag/v0.2.0", ReleaseNotes: "Fixes"})
	tt.Frame()
	// Run a failed manual check after a successful one, keeping all UI work on this thread.
	queue := make(chan func(), 4)
	app.SetPostFn(func(fn func()) { queue <- fn })
	defer app.SetPostFn(nil)
	failure := &net.DNSError{Err: "no such host", Name: "api.github.com"}
	app.CheckForUpdatesWith(false, nil, func(context.Context, *http.Client, string, string) (UpdateCheckResult, error) {
		return UpdateCheckResult{}, failure
	})
	for range 2 {
		select {
		case fn := <-queue:
			fn()
			tt.Frame()
		case <-time.After(2 * time.Second):
			t.Fatal("missing callback")
		}
	}
	for _, label := range []string{"发现新版本：v0.2.0", "无法连接 GitHub", "查看详情", "打开下载页", "Fixes"} {
		if !tt.HasText(label) {
			t.Errorf("missing %q in %v", label, tt.Texts())
		}
	}
	if tt.HasText(failure.Error()) {
		t.Fatal("raw error initially exposed")
	}
	if err := tt.Click("查看详情"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(failure.Error()) {
		t.Fatal("missing diagnostic")
	}
	app.UpdateState.Set(state.UpdateState{Info: &UpdateCheckResult{}, Error: "HTTP 403", ErrorAction: state.UpdateActionCheck})
	tt.Frame()
	if hasTextContaining(tt.Texts(), "已是最新版本") || tt.HasText("HTTP 403") || tt.HasText("打开下载页") {
		t.Fatal(tt.Texts())
	}
	assertNoReactiveBugs(t, tt)
}
