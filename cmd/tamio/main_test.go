package main

import (
	"slices"
	"testing"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/files"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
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

func TestBuildAppMenuCallbacksRealWiring(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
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

	// Headless AppState postFn runs inline; winFn returning nil (and nil winFn itself)
	// must never panic and never force a window.
	winFn := func() *mygo.Window { return nil }
	cb := buildAppMenuCallbacks(st, winFn, i18n.LocaleEN)
	cbNilWinFn := buildAppMenuCallbacks(st, nil, i18n.LocaleZHCN)
	if cb.locale != i18n.LocaleEN || cbNilWinFn.locale != i18n.LocaleZHCN {
		t.Fatalf("callback locale = %q / %q, want en / zh-CN", cb.locale, cbNilWinFn.locale)
	}

	// New Server… opens global editor overlay from ANY route without navigating away.
	st.Navigate(state.RouteHome)
	cb.onNewServer()
	req := st.EditorTarget.Peek()
	if req == nil || req.MachineID != nil {
		t.Fatalf("New Server must open EditorTarget with nil MachineID, got %+v", req)
	}
	if st.ActiveRoute.Peek() != state.RouteHome {
		t.Fatalf("New Server changed route to %q; expected overlay on current route home", st.ActiveRoute.Peek())
	}
	st.CloseServerEditor()
	if st.EditorTarget.Peek() != nil {
		t.Fatal("CloseServerEditor did not clear EditorTarget")
	}
	cbNilWinFn.onNewServer()
	if st.EditorTarget.Peek() == nil {
		t.Fatal("onNewServer with nil winFn did not open editor")
	}
	st.CloseServerEditor()

	// Open Terminals… increments app.OpenTerminalsRequests.
	beforeOT := app.OpenTerminalsRequests.Peek()
	cb.onOpenTerminals()
	if app.OpenTerminalsRequests.Peek() != beforeOT+1 {
		t.Fatal("Open Terminals callback did not increment app.OpenTerminalsRequests")
	}

	// Find… increments theme.FocusSearchRequests (without touching route or editor).
	beforeFind := theme.FocusSearchRequests.Peek()
	cb.onFind()
	if theme.FocusSearchRequests.Peek() != beforeFind+1 {
		t.Fatal("Find callback did not increment theme.FocusSearchRequests")
	}
	if st.ActiveRoute.Peek() != state.RouteHome {
		t.Fatal("Find must not navigate away from current route")
	}

	// Toggle Snippet Panel increments theme.ToggleSnippetPanelRequests (Opt+Cmd+S).
	beforeSnip := theme.ToggleSnippetPanelRequests.Peek()
	cb.onToggleSnippets()
	cbNilWinFn.onToggleSnippets()
	if theme.ToggleSnippetPanelRequests.Peek() != beforeSnip+2 {
		t.Fatal("Toggle Snippet Panel callback did not increment theme.ToggleSnippetPanelRequests")
	}

	// Toggle Sidebar flips SidebarCollapsed.
	beforeCollapsed := st.SidebarCollapsed.Peek()
	cb.onToggleSidebar()
	if st.SidebarCollapsed.Peek() == beforeCollapsed {
		t.Fatal("Toggle Sidebar callback did not flip SidebarCollapsed")
	}

	// Settings, Backup & Sync, MCP deep-links use verified settings tab IDs.
	cb.onOpenSettings()
	if st.ActiveRoute.Peek() != state.RouteSettings {
		t.Fatalf("onOpenSettings route = %q, want settings", st.ActiveRoute.Peek())
	}
	cb.onOpenBackup()
	if st.ActiveRoute.Peek() != state.RouteSettings || st.SettingsTabRequest.Peek() != "backup" {
		t.Fatalf("onOpenBackup got route=%q tab=%q, want settings/backup", st.ActiveRoute.Peek(), st.SettingsTabRequest.Peek())
	}
	cb.onOpenMCP()
	if st.ActiveRoute.Peek() != state.RouteSettings || st.SettingsTabRequest.Peek() != "mcp" {
		t.Fatalf("onOpenMCP got route=%q tab=%q, want settings/mcp", st.ActiveRoute.Peek(), st.SettingsTabRequest.Peek())
	}

	// Navigation routes.
	for _, route := range []state.Route{state.RouteServers, state.RouteIdentities, state.RouteSnippets, state.RoutePortForward, state.RouteHome} {
		cb.onNavigate(route)
		if st.ActiveRoute.Peek() != route {
			t.Fatalf("onNavigate(%q) set ActiveRoute = %q", route, st.ActiveRoute.Peek())
		}
	}

	// New Local Terminal enqueues a Local request and routes to Terminal.
	cb.onNewLocalTerminal()
	termReqs := st.TerminalRequests.Peek()
	if st.ActiveRoute.Peek() != state.RouteTerminal || len(termReqs) != 1 || !termReqs[0].Local || termReqs[0].MachineID != uuid.Nil {
		t.Fatalf("onNewLocalTerminal: route=%q reqs=%+v", st.ActiveRoute.Peek(), termReqs)
	}

	// Close Window never closes terminal tabs; with nil window it is a no-op.
	ctrl := terminal.Shared(st)
	keepTab := &terminal.Tab{
		ID: "keep-local", MachineID: uuid.Nil, IsLocal: true, HostLabel: "localhost",
		Title: ui.NewSignal("keep"), Status: ui.NewSignal(terminal.StatusConnected),
		Renderer: ui.NewSignal[terminal.TerminalRenderer](nil),
	}
	ctrl.Tabs.Set([]*terminal.Tab{keepTab})
	cb.onCloseWindow()
	cbNilWinFn.onCloseWindow()
	cb.onMainWindow()
	if len(ctrl.Tabs.Peek()) != 1 || ctrl.Tabs.Peek()[0].ID != "keep-local" {
		t.Fatal("onCloseWindow must never close terminal tabs directly")
	}
	// With keep-alive (darwin / desktop tray), Close Window's OnClose interception hides window and preserves tabs.
	prevented, hidden := false, false
	if !handleMainWindowClose(false, true, func() { prevented = true }, func() { hidden = true }) {
		t.Fatal("handleMainWindowClose must intercept non-quitting close when keepAlive=true")
	}
	if !prevented || !hidden || len(ctrl.Tabs.Peek()) != 1 {
		t.Fatalf("keep-alive close: prevented=%v hidden=%v tabs=%d", prevented, hidden, len(ctrl.Tabs.Peek()))
	}
	if cb.onCheckUpdates == nil {
		t.Fatal("onCheckUpdates callback must be wired (invocation tested via menu dispatch to avoid live GitHub egress)")
	}
}

func TestRootViewHooksLocaleChangeRebuildsMenuLabels(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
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

	var seen []i18n.Locale
	var settingsLabels []string
	tt := ui.NewTester(buildRootViewWithHooks(st, false, nil, rootViewHooks{
		onLocaleChange: func(loc i18n.Locale) {
			seen = append(seen, loc)
			top := buildDesktopAppMenu("darwin", buildAppMenuCallbacks(st, nil, loc)).Items()
			settingsLabels = append(settingsLabels, top[0].Submenu[3].Label)
		},
	}), 1280, 820)
	defer tt.Close()
	tt.Frame()
	tt.Frame()
	if len(seen) != 0 {
		t.Fatalf("onLocaleChange must not fire on initial mount, got %v", seen)
	}

	if err := st.SetLocale(i18n.LocaleZHCN); err != nil {
		t.Fatalf("SetLocale(zh-CN): %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !slices.Equal(seen, []i18n.Locale{i18n.LocaleZHCN}) {
		t.Fatalf("after switching to zh-CN, hook calls = %v", seen)
	}
	if !slices.Equal(settingsLabels, []string{"设置…"}) {
		t.Fatalf("rebuilt menu settings label = %v, want [设置…]", settingsLabels)
	}

	if err := st.SetLocale(i18n.LocaleEN); err != nil {
		t.Fatalf("SetLocale(en) 2: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !slices.Equal(seen, []i18n.Locale{i18n.LocaleZHCN, i18n.LocaleEN}) {
		t.Fatalf("after switching back to en, hook calls = %v", seen)
	}
	if !slices.Equal(settingsLabels, []string{"设置…", "Settings…"}) {
		t.Fatalf("rebuilt menu settings labels = %v, want [设置… Settings…]", settingsLabels)
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("unexpected static effects: %v", static)
	}
}
