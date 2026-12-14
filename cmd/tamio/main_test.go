package main

import (
	"slices"
	"testing"

	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/delete-cloud/tamio-mygo/internal/ui/files"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/terminal"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestFullAppShellDesktopAndMobileNavigation(t *testing.T) {
	st, err := bootstrapAppState(t.TempDir(), store.NewMemoryKeyStore(), false)
	if err != nil {
		t.Fatalf("bootstrapAppState: %v", err)
	}
	defer func() {
		terminal.CloseShared(st)
		files.CloseShared(st)
		if err := st.Close(); err != nil {
			t.Errorf("AppState.Close: %v", err)
		}
	}()

	if err := st.SetLocale(i18n.LocaleEN); err != nil {
		t.Fatalf("SetLocale(en): %v", err)
	}

	if vibrancyForGlass(true) != mygo.VibrancySidebar || vibrancyForGlass(false) != mygo.VibrancyNone {
		t.Fatal("vibrancyForGlass must map true->VibrancySidebar and false->VibrancyNone")
	}

	// Desktop viewport: mount full Tamigo shell with all wired pages.
	tt := ui.NewTester(buildRootView(st, false, nil), 1280, 820)
	defer tt.Close()
	tt.Frame()

	texts := tt.Texts()
	for _, want := range []string{"Tamigo", "Home", "Manage", "Servers", "Identities", "Snippets", "Port Forwards", "Settings"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("expected desktop shell nav item %q, got: %v", want, texts)
		}
	}

	// Exercise switching across every Manage + Settings + Home route.
	routes := []struct {
		label string
		want  state.Route
	}{
		{"Servers", state.RouteServers},
		{"Identities", state.RouteIdentities},
		{"Snippets", state.RouteSnippets},
		{"Port Forwards", state.RoutePortForward},
		{"Settings", state.RouteSettings},
		{"Home", state.RouteHome},
	}
	for _, r := range routes {
		if err := tt.Click(r.label); err != nil {
			t.Fatalf("Click(%q): %v", r.label, r.label)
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
	if !slices.Contains(zhTexts, "服务器") || !slices.Contains(zhTexts, "设置") || !slices.Contains(zhTexts, "管理") {
		t.Fatalf("expected Chinese labels after locale switch, got: %v", zhTexts)
	}

	// Mobile compact viewport (390x844): verify 5-tab iOS bar + More hub navigation.
	tt.Resize(390, 844)
	tt.Frame()
	if err := st.SetLocale(i18n.LocaleEN); err != nil {
		t.Fatalf("SetLocale(en) mobile: %v", err)
	}
	tt.Frame()
	if err := tt.Click("More"); err != nil {
		t.Fatalf("mobile Click(More): %v", err)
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
