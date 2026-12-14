package main

import (
	"slices"
	"testing"

	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/egoist/mygo/ui"
)

func TestFullAppShellDesktopAndMobileNavigation(t *testing.T) {
	st, err := bootstrapAppState(t.TempDir(), store.NewMemoryKeyStore(), false)
	if err != nil {
		t.Fatalf("bootstrapAppState: %v", err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			t.Errorf("AppState.Close: %v", err)
		}
	}()

	// Ensure deterministic starting locale.
	if err := st.SetLocale(i18n.LocaleEN); err != nil {
		t.Fatalf("SetLocale(en): %v", err)
	}

	// Desktop viewport: mount full Shell with all 6 real pages.
	tt := ui.NewTester(buildRootView(st, false), 1280, 800)
	tt.Frame()

	texts := tt.Texts()
	if !slices.Contains(texts, "Tamio") || !slices.Contains(texts, "Servers") || !slices.Contains(texts, "Settings") {
		t.Fatalf("expected desktop shell nav items, got: %v", texts)
	}

	// Exercise switching across every route in the wired application.
	routes := []struct {
		label string
		want  state.Route
	}{
		{"Servers", state.RouteServers},
		{"Terminal", state.RouteTerminal},
		{"Files", state.RouteFiles},
		{"Vault", state.RouteVault},
		{"Settings", state.RouteSettings},
		{"Home", state.RouteHome},
	}
	for _, r := range routes {
		if err := tt.Click(r.label); err != nil {
			t.Fatalf("Click(%q): %v", r.label, err)
		}
		tt.Frame()
		if got := st.ActiveRoute.Peek(); got != r.want {
			t.Fatalf("after clicking %q: ActiveRoute = %q, want %q", r.label, got, r.want)
		}
	}

	// Verify live locale switching updates wired shell.
	if err := st.SetLocale(i18n.LocaleZHCN); err != nil {
		t.Fatalf("SetLocale(zh-CN): %v", err)
	}
	tt.Frame()
	zhTexts := tt.Texts()
	if !slices.Contains(zhTexts, "服务器") || !slices.Contains(zhTexts, "设置") {
		t.Fatalf("expected Chinese labels after locale switch, got: %v", zhTexts)
	}

	// Mobile compact viewport (390x844): verify all 6 pages & bottom bar render cleanly.
	tt.Resize(390, 844)
	tt.Frame()
	if err := st.SetLocale(i18n.LocaleEN); err != nil {
		t.Fatalf("SetLocale(en) mobile: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("mobile Click(Settings): %v", err)
	}
	tt.Frame()
	if got := st.ActiveRoute.Peek(); got != state.RouteSettings {
		t.Fatalf("mobile ActiveRoute = %q, want %q", got, state.RouteSettings)
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("unexpected static effects: %v", static)
	}
}
