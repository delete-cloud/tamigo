package app_test

import (
	"slices"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestSidebarHoverAndFocusChrome(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newTestAppState(t)
	ctrl := terminal.Shared(st)
	id := uuid.New()
	m := domain.Machine{ID: id, Name: "edge-node", RemoteAddress: "10.0.0.9", RemotePort: "22"}
	if err := st.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	a, b := sidebarTab(id, "a"), sidebarTab(id, "b")
	ctrl.Tabs.Set([]*terminal.Tab{a, b})

	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 1280, 820)
	defer tt.Close()
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 34, ControlsLeft: 20})
	tt.Frame()
	away := ui.Point{X: 960, Y: 720}
	tt.MoveTo(away)
	tt.Frame()

	if _, ok := tt.Find("Close " + m.Name); ok {
		t.Fatal("owner close button must be hidden at rest")
	}
	if _, ok := tt.Find("Close tab " + a.ID); ok {
		t.Fatal("subrow close button must be hidden at rest")
	}
	restTitle, ok := tt.Find(m.Name)
	if !ok {
		t.Fatal("owner title missing")
	}

	// Hover reveals 18x18 close button and swaps out trailing tool icons.
	if err := tt.Hover(m.Name); err != nil {
		t.Fatal(err)
	}
	closeRect, ok := tt.Find("Close " + m.Name)
	if !ok || closeRect.W != 18 || closeRect.H != 18 {
		t.Fatalf("hover owner close rect = %+v ok=%v, want 18x18", closeRect, ok)
	}
	if closeRect.X+closeRect.W < 200 || closeRect.X+closeRect.W > 210 {
		t.Fatalf("close button right edge = %v, want ~206 (row right 214 minus 8pt inset)", closeRect.X+closeRect.W)
	}
	hoverTitle, _ := tt.Find(m.Name)
	if hoverTitle.W == restTitle.W {
		t.Fatalf("expected trailing tools to be replaced on hover (title width %v -> %v)", restTitle.W, hoverTitle.W)
	}

	// Subrows expose their own close button only on their hover.
	if err := tt.Hover("tab-a"); err != nil {
		t.Fatal(err)
	}
	subClose, ok := tt.Find("Close tab " + a.ID)
	if !ok || subClose.W != 18 || subClose.H != 18 {
		t.Fatalf("subrow close rect = %+v ok=%v", subClose, ok)
	}
	if _, ok := tt.Find("Close tab " + b.ID); ok {
		t.Fatal("unhovered subrow must not show close button")
	}

	// Leaving hover removes close buttons again.
	tt.MoveTo(away)
	tt.Frame()
	if _, ok := tt.Find("Close " + m.Name); ok {
		t.Fatal("owner close button stayed after pointer left")
	}
	if _, ok := tt.Find("Close tab " + a.ID); ok {
		t.Fatal("subrow close button stayed after pointer left")
	}

	// Keyboard focus on owner row also reveals close affordance.
	if err := tt.Focus(m.Name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("Close " + m.Name); !ok {
		t.Fatal("focused owner row should expose close button")
	}
	if err := tt.Focus("Home"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("Close " + m.Name); ok {
		t.Fatal("owner close button should hide once focus leaves row")
	}
	if reads := tt.Untracked(); len(reads) > 0 {
		t.Fatal(reads)
	}
}

func TestSidebarDuplicateTerminalMenus(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newTestAppState(t)
	if err := st.UpdatePreferences(func(p *domain.Preferences) { p.OpenInterfaceAutomatically = false }); err != nil {
		t.Fatal(err)
	}
	ctrl := terminal.Shared(st)
	id := uuid.New()
	m := domain.Machine{ID: id, Name: "dup-host", RemoteAddress: "127.0.0.1", RemotePort: "1"}
	monOnly := domain.Machine{ID: uuid.New(), Name: "mon-only", RemoteAddress: "127.0.0.2", RemotePort: "22"}
	for _, mm := range []domain.Machine{m, monOnly} {
		if err := st.SaveMachine(mm); err != nil {
			t.Fatal(err)
		}
	}
	t1, t2 := sidebarTab(id, "a"), sidebarTab(id, "b")
	loc1, loc2 := sidebarTab(uuid.Nil, "loc1"), sidebarTab(uuid.Nil, "loc2")
	loc1.IsLocal, loc2.IsLocal = true, true
	ctrl.Tabs.Set([]*terminal.Tab{t1, t2, loc1, loc2})
	st.OpenMonitorForMachine(monOnly.ID)
	st.Navigate(state.RouteHome)

	tt := ui.NewTester(func() {
		st.SetPostFn(ui.Current().Post)
		app.Shell(st, stubPages())
	}, 1280, 820)
	defer tt.Close()
	defer st.SetPostFn(nil)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 34, ControlsLeft: 20})
	tt.Frame()

	// Owner context menu: Duplicate Terminal first, then separator, Tamigo tool switcher items preserved.
	if err := tt.RightClick(m.Name); err != nil {
		t.Fatal(err)
	}
	menu := tt.Menu()
	if len(menu) < 3 || menu[0] != "Duplicate Terminal" || menu[1] != "-" {
		t.Fatalf("owner menu must start with Duplicate Terminal, '-': %v", menu)
	}
	for _, want := range []string{"Terminal", "Files", "Monitor", "Close All Sessions"} {
		if !slices.Contains(menu, want) {
			t.Fatalf("owner menu missing Tamigo item %q: %v", want, menu)
		}
	}
	machineCount := len(st.Machines.Peek())
	initialTabs := len(ctrl.Tabs.Peek())
	// Conservation: each requested terminal is either still pending in TerminalRequests
	// or was consumed into a new tab by the shell's background consumer.
	totalOpened := func() int {
		return (len(ctrl.Tabs.Peek()) - initialTabs) + len(st.TerminalRequests.Peek())
	}
	if err := tt.ChooseMenuItem("Duplicate Terminal"); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		tt.Advance(20 * time.Millisecond)
	}
	if len(st.Machines.Peek()) != machineCount {
		t.Fatal("Duplicate Terminal must never duplicate the machine record")
	}
	if st.ActiveRoute.Peek() != state.RouteTerminal {
		t.Fatalf("duplicate must route to Terminal, got %q", st.ActiveRoute.Peek())
	}
	if totalOpened() != 1 {
		t.Fatalf("owner duplicate opened %d terminals (tabs=%d pending=%d), want 1", totalOpened(), len(ctrl.Tabs.Peek())-initialTabs, len(st.TerminalRequests.Peek()))
	}
	for _, req := range st.TerminalRequests.Peek() {
		if req.ReuseExisting || req.Local || req.MachineID != id {
			t.Fatalf("owner duplicate request = %+v, want fresh remote request for %s", req, id)
		}
	}

	// Subrow context menu: exact item order Duplicate / Reconnect / - / Close Terminal.
	if err := tt.RightClick("tab-b"); err != nil {
		t.Fatal(err)
	}
	menu = tt.Menu()
	wantSubMenu := []string{"Duplicate Terminal", "Reconnect", "-", "Close Terminal"}
	if !slices.Equal(menu, wantSubMenu) {
		t.Fatalf("subrow menu = %v, want %v", menu, wantSubMenu)
	}
	if err := tt.ChooseMenuItem("Duplicate Terminal"); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		tt.Advance(20 * time.Millisecond)
	}
	if totalOpened() != 2 {
		t.Fatalf("subrow duplicate cumulative opened = %d, want 2 (tabs=%d pending=%d)", totalOpened(), len(ctrl.Tabs.Peek())-initialTabs, len(st.TerminalRequests.Peek()))
	}
	for _, req := range st.TerminalRequests.Peek() {
		if req.ReuseExisting || req.Local || req.MachineID != id {
			t.Fatalf("subrow duplicate pending request = %+v, want fresh remote request for %s", req, id)
		}
	}

	// Local subrow duplicate opens a new local shell via OpenLocalTerminal.
	if err := tt.RightClick("tab-loc2"); err != nil {
		t.Fatal(err)
	}
	if menu = tt.Menu(); !slices.Equal(menu, wantSubMenu) {
		t.Fatalf("local subrow menu = %v, want %v", menu, wantSubMenu)
	}
	if err := tt.ChooseMenuItem("Duplicate Terminal"); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		tt.Advance(20 * time.Millisecond)
	}
	if totalOpened() != 3 {
		t.Fatalf("local duplicate cumulative opened = %d, want 3 (tabs=%d pending=%d)", totalOpened(), len(ctrl.Tabs.Peek())-initialTabs, len(st.TerminalRequests.Peek()))
	}
	// Either consumed into a new local tab (MachineID == uuid.Nil) or still pending with Local=true.
	localNew := 0
	for _, tab := range ctrl.Tabs.Peek()[initialTabs:] {
		if tab.IsLocal || tab.MachineID == uuid.Nil {
			localNew++
		}
	}
	for _, req := range st.TerminalRequests.Peek() {
		if req.Local {
			localNew++
		}
	}
	if localNew != 1 {
		t.Fatalf("local duplicate must open one local session, got %d local among %d new", localNew, totalOpened())
	}

	// Monitor-only owner (no terminals) omits Duplicate Terminal.
	if err := tt.RightClick(monOnly.Name); err != nil {
		t.Fatal(err)
	}
	if menu = tt.Menu(); slices.Contains(menu, "Duplicate Terminal") {
		t.Fatalf("monitor-only owner must not offer Duplicate Terminal: %v", menu)
	}
	tt.CloseMenu()

	// Multi-selection context menu still takes precedence (no Duplicate item).
	tt.HoldModifiers(ui.Cmd)
	for _, lbl := range []string{"tab-a", "tab-b"} {
		if err := tt.Click(lbl); err != nil {
			t.Fatal(err)
		}
	}
	tt.HoldModifiers(0)
	tt.Frame()
	if err := tt.RightClick("tab-a"); err != nil {
		t.Fatal(err)
	}
	menu = tt.Menu()
	if slices.Contains(menu, "Duplicate Terminal") || !slices.Contains(menu, "Close 2 Sessions") {
		t.Fatalf("multi-select menu must stay batch close, got %v", menu)
	}
	if err := tt.ChooseMenuItem("Deselect All"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if reads := tt.Untracked(); len(reads) > 0 {
		t.Fatal(reads)
	}
}

func TestSidebarSlideReduceMotionAndRetarget(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newTestAppState(t)
	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 1280, 820)
	defer tt.Close()
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 34, ControlsLeft: 20})
	tt.SetReduceMotion(true)
	tt.Frame()

	expanded, ok := tt.Find("PAGE_HOME_MARKER")
	if !ok {
		t.Fatal("home marker missing")
	}
	// Reduce motion snaps immediately without waiting 240ms.
	if err := tt.Click("Hide Sidebar"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !st.SidebarCollapsed.Peek() {
		t.Fatal("expected SidebarCollapsed=true after Hide Sidebar")
	}
	if _, ok := tt.Find("Settings"); ok {
		t.Fatal("reduce motion must snap sidebar closed immediately")
	}
	if _, ok := tt.Find("Show Sidebar"); !ok {
		t.Fatal("Show Sidebar floating toggle missing after reduce-motion collapse")
	}
	closed, _ := tt.Find("PAGE_HOME_MARKER")
	if diff := closed.X - (expanded.X - theme.SidebarSpan); diff > 0.5 || diff < -0.5 {
		t.Fatalf("reduce-motion collapsed detail X = %v, want %v", closed.X, expanded.X-theme.SidebarSpan)
	}

	if err := tt.Click("Show Sidebar"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if st.SidebarCollapsed.Peek() {
		t.Fatal("reduce motion must snap sidebar open immediately")
	}
	if _, found := tt.Find("Show Sidebar"); found {
		t.Fatal("Show Sidebar toggle should unmount once sidebar is expanded")
	}
	if _, ok := tt.Find("Settings"); !ok {
		t.Fatal("sidebar missing after reduce-motion expand")
	}
	restored, _ := tt.Find("PAGE_HOME_MARKER")
	if diff := restored.X - expanded.X; diff > 0.5 || diff < -0.5 {
		t.Fatalf("reduce-motion expanded detail X = %v, want %v", restored.X, expanded.X)
	}

	// Animated retarget mid-slide settles expanded without remounting page content.
	tt.SetReduceMotion(false)
	tt.Frame()
	if err := tt.Click("Hide Sidebar"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(70 * time.Millisecond)
	st.ToggleSidebar()
	tt.Frame()
	tt.Advance(350 * time.Millisecond)
	if st.SidebarCollapsed.Peek() {
		t.Fatal("retargeted toggle should end expanded")
	}
	finalRect, ok := tt.Find("PAGE_HOME_MARKER")
	if !ok || diffAbs(finalRect.X-expanded.X) > 0.5 {
		t.Fatalf("final detail X = %v (ok=%v), want %v", finalRect.X, ok, expanded.X)
	}
}

func diffAbs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func TestToolbarSearchFocusSignal(t *testing.T) {
	query := ui.NewSignal("")
	withSearch := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Show(withSearch.Get, func() {
			theme.Toolbar(theme.ToolbarSpec{
				Leading: func() {
					theme.Button("Blur target", theme.ButtonSecondary, func() {})
				},
				Search:       query,
				SearchPrompt: "Find alpha servers",
			})
		}, func() {
			theme.Toolbar(theme.ToolbarSpec{})
		})
	}, 1000, 700)
	defer tt.Close()
	tt.Frame()

	if tt.Focused("Find alpha servers") {
		t.Fatal("search field must NOT be focused on mount")
	}
	// Typing before the signal goes nowhere (or at least not into query).
	tt.Type("zzz")
	if query.Peek() != "" {
		t.Fatal("query changed before FocusSearchRequests was incremented")
	}

	theme.FocusSearchRequests.Update(func(n int) int { return n + 1 })
	tt.Frame()
	if !tt.Focused("Find alpha servers") {
		t.Fatal("FocusSearchRequests increment did not focus toolbar search field")
	}
	tt.Type("web")
	if query.Peek() != "web" {
		t.Fatalf("typed text did not reach search signal: %q", query.Peek())
	}

	// Clicking elsewhere blurs; unrelated frames do not re-steal focus.
	if err := tt.Click("Blur target"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.Focused("Find alpha servers") {
		t.Fatal("clicking another control should blur search")
	}
	tt.Frame()
	tt.Frame()
	if tt.Focused("Find alpha servers") {
		t.Fatal("search focus must not be re-applied on later unrelated frames")
	}

	// Toolbar without Search ignores increments safely.
	withSearch.Set(false)
	tt.Frame()
	theme.FocusSearchRequests.Update(func(n int) int { return n + 1 })
	tt.Frame()
	if tt.Focused("Find alpha servers") {
		t.Fatal("unmounted search must not regain focus")
	}
}

func TestDesktopToolbarToggleAndLeadingClearance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newTestAppState(t)
	pages := stubPages()
	pages.Home = func(*state.AppState) ui.Element {
		return theme.PageScaffold("", theme.ToolbarSpec{
			Leading: func() {
				theme.IconButton(theme.IconPanelLeft, "Lead Action", theme.ButtonGhost, theme.ButtonRegular, nil)
			},
		}, true, nil, nil)
	}
	tt := ui.NewTester(func() { app.Shell(st, pages) }, 1280, 820)
	defer tt.Close()
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 34, ControlsLeft: 20})
	tt.Frame()

	assertClear := func(phase string) (ui.Rect, ui.Rect) {
		t.Helper()
		hideR, hasHide := tt.Find("Hide Sidebar")
		showR, hasShow := tt.Find("Show Sidebar")
		if hasHide == hasShow {
			t.Fatalf("%s: expected exactly one sidebar toggle (hide=%v show=%v)", phase, hasHide, hasShow)
		}
		tg := hideR
		if hasShow {
			tg = showR
		}
		if tg.X < 78-0.01 || tg.Y < -0.01 || tg.Y+tg.H > theme.ToolbarBand+0.01 {
			t.Fatalf("%s: toggle outside window-control-free toolbar band: %+v", phase, tg)
		}
		lead, ok := tt.Find("Lead Action")
		if !ok {
			t.Fatalf("%s: leading toolbar control missing", phase)
		}
		if lead.X < tg.X+tg.W+0.5 || lead.X < 78 {
			t.Fatalf("%s: leading control overlaps toggle or window controls: lead=%+v toggle=%+v", phase, lead, tg)
		}
		return lead, tg
	}

	lead0, _ := assertClear("expanded")
	if want := theme.SidebarSpan + theme.S4; diffAbs(lead0.X-want) > 0.5 {
		t.Fatalf("expanded leading X = %v, want %v", lead0.X, want)
	}
	if err := tt.Click("Hide Sidebar"); err != nil {
		t.Fatalf("Click(Hide Sidebar): %v", err)
	}
	tt.Advance(64 * time.Millisecond)
	assertClear("mid-slide")
	tt.Advance(400 * time.Millisecond)
	leadCol, tgCol := assertClear("collapsed")
	if want := tgCol.X + tgCol.W + theme.S2; diffAbs(leadCol.X-want) > 0.5 {
		t.Fatalf("collapsed leading X = %v, want %v", leadCol.X, want)
	}
	if err := tt.Click("Show Sidebar"); err != nil {
		t.Fatalf("Click(Show Sidebar): %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	leadBack, _ := assertClear("re-expanded")
	if diffAbs(leadBack.X-lead0.X) > 0.5 {
		t.Fatalf("re-expanded leading X = %v, want %v", leadBack.X, lead0.X)
	}
}
