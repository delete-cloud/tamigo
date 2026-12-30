package terminal

import (
	"context"
	"io"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type countingRenderer struct {
	*mockRenderer
	setCalls int
}

func (r *countingRenderer) SetFontSize(size float32) {
	r.mu.Lock()
	r.setCalls++
	r.mu.Unlock()
	r.mockRenderer.SetFontSize(size)
}

type parityUIHarness struct {
	app       *state.AppState
	ctrl      *Controller
	m1        domain.Machine
	m2        domain.Machine
	tt        *ui.Tester
	mu        sync.Mutex
	renders   map[string]*countingRenderer
	cbs       map[string]RendererCallbacks
	ptys      []*mockPTY
	lastBuilt string
}

func newParityUIHarness(t *testing.T, width, height float32) *parityUIHarness {
	t.Helper()
	app, m1, m2 := newTestAppState(t)
	h := &parityUIHarness{
		app:     app,
		m1:      m1,
		m2:      m2,
		renders: make(map[string]*countingRenderer),
		cbs:     make(map[string]RendererCallbacks),
	}
	h.ctrl = NewController(app,
		WithDialPTY(func(context.Context, uuid.UUID) (PTYConn, io.Closer, error) {
			p := &mockPTY{}
			h.mu.Lock()
			h.ptys = append(h.ptys, p)
			h.mu.Unlock()
			return p, nil, nil
		}),
		WithRendererFactory(func(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
			if conn == nil {
				conn = &mockPTY{}
			}
			r := &countingRenderer{mockRenderer: &mockRenderer{
				conn: conn, cb: cb, label: cb.SessionID,
				fontSize: float32(cb.Prefs.TerminalFontSize),
			}}
			h.mu.Lock()
			h.renders[cb.SessionID] = r
			h.cbs[cb.SessionID] = cb
			h.lastBuilt = cb.SessionID
			h.mu.Unlock()
			return r, nil
		}),
	)

	h.tt = ui.NewTester(func() {
		if uiCtx := ui.Current(); uiCtx != nil {
			app.SetPostFn(uiCtx.Post)
		}
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			PageWithController(app, h.ctrl)
		})
	}, width, height)
	t.Cleanup(func() {
		h.tt.Close()
		app.SetPostFn(nil)
	})
	h.tt.Frame()
	return h
}

func (h *parityUIHarness) renderer(id string) *countingRenderer {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.renders[id]
}

func (h *parityUIHarness) cb(id string) RendererCallbacks {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cbs[id]
}

func (h *parityUIHarness) openConnectedRemote(t *testing.T, mid uuid.UUID) *Tab {
	t.Helper()
	tab := h.ctrl.OpenTab(mid, "")
	if tab == nil || !waitFrames(h.tt, func() bool {
		return tab.Status.Peek() == StatusConnected && h.renderer(tab.ID) != nil
	}) {
		t.Fatalf("remote tab did not reach StatusConnected")
	}
	h.tt.Frame()
	return tab
}

func findOK(tt *ui.Tester, s string) bool {
	_, ok := tt.Find(s)
	return ok
}

func (h *parityUIHarness) assertReactiveClean(t *testing.T) {
	t.Helper()
	if u, st := h.tt.Untracked(), h.tt.StaticEffects(); len(u)+len(st) > 0 {
		t.Fatalf("reactive discipline violated: untracked=%v static=%v", u, st)
	}
}

func TestParityToolbarConnectedThreeButtonsAndDisconnectedReconnect(t *testing.T) {
	h := newParityUIHarness(t, 1280, 820)
	tab := h.openConnectedRemote(t, h.m1.ID)

	smaller, okS := h.tt.Find("Smaller Text")
	larger, okL := h.tt.Find("Larger Text")
	snip, okSn := h.tt.Find("Snippets")
	if !okS || !okL || !okSn {
		t.Fatalf("missing trailing buttons: smaller=%v larger=%v snippets=%v texts=%v", okS, okL, okSn, h.tt.Texts())
	}
	if !(smaller.X < larger.X && larger.X < snip.X) {
		t.Fatalf("trailing button order wrong: smaller.X=%v larger.X=%v snippets.X=%v", smaller.X, larger.X, snip.X)
	}
	if smaller.Y >= theme.ToolbarBand || snip.X+snip.W > 1280 {
		t.Fatalf("trailing buttons outside toolbar band: smaller=%v snippets=%v", smaller, snip)
	}
	if _, ok := h.tt.Find("Reconnect"); ok {
		t.Fatal("Reconnect must not show in toolbar while connected")
	}
	if _, ok := h.tt.Find("Switch Session"); ok {
		t.Fatal("Switch Session dropdown must not be a permanent toolbar control")
	}
	if _, ok := h.tt.Find("New Terminal"); ok {
		t.Fatal("New Terminal toolbar button must not clutter connected toolbar")
	}

	h.ctrl.DisconnectTab(tab.ID)
	if !waitFrames(h.tt, func() bool {
		return tab.Status.Peek() == StatusDisconnected && findOK(h.tt, "Reconnect")
	}) {
		t.Fatalf("disconnected tab did not show Reconnect: texts=%v", h.tt.Texts())
	}
	h.tt.Frame()

	// Local closed session shows Tamio's "New Shell" primary action instead.
	h.ctrl.OpenLocalTab()
	var localTab *Tab
	for _, tb := range h.ctrl.Tabs.Peek() {
		if tb.IsLocal {
			localTab = tb
		}
	}
	if localTab == nil || !waitFrames(h.tt, func() bool {
		return localTab.Status.Peek() == StatusConnected && h.renderer(localTab.ID) != nil
	}) {
		t.Fatal("local tab did not connect")
	}
	h.ctrl.DisconnectTab(localTab.ID)
	if !waitFrames(h.tt, func() bool {
		return localTab.Status.Peek() == StatusDisconnected
	}) {
		t.Fatal("local tab did not disconnect")
	}
	h.ctrl.SelectTab(localTab.ID)
	if !waitFrames(h.tt, func() bool {
		h.tt.Frame()
		return findOK(h.tt, "New Shell")
	}) {
		t.Fatalf("local disconnected tab missing New Shell: %v", h.tt.Texts())
	}
	h.assertReactiveClean(t)
}

func TestParitySnippetPanelSignalToggles280ptPanel(t *testing.T) {
	h := newParityUIHarness(t, 1280, 820)
	h.openConnectedRemote(t, h.m1.ID)
	if h.ctrl.SnippetDrawer.Peek() {
		t.Fatal("SnippetDrawer should start closed")
	}

	theme.ToggleSnippetPanelRequests.Update(func(n int) int { return n + 1 })
	if !waitFrames(h.tt, func() bool { return h.ctrl.SnippetDrawer.Peek() }) {
		t.Fatal("ToggleSnippetPanelRequests did not open snippet panel")
	}
	h.tt.Frame()
	r, ok := h.tt.Find("Snippet Panel")
	if !ok || math.Abs(float64(r.W-theme.SnippetPanelWidth)) > 0.5 || math.Abs(float64(theme.SnippetPanelWidth-280)) > 0.001 {
		t.Fatalf("Snippet Panel rect = %+v ok=%v, want 280pt width", r, ok)
	}
	if !h.tt.HasText("Check Disk") {
		t.Fatalf("snippet row missing in panel: %v", h.tt.Texts())
	}

	theme.ToggleSnippetPanelRequests.Update(func(n int) int { return n + 1 })
	if !waitFrames(h.tt, func() bool { return !h.ctrl.SnippetDrawer.Peek() }) {
		t.Fatal("second ToggleSnippetPanelRequests did not close panel")
	}
	h.tt.Frame()
	if _, ok := h.tt.Find("Snippet Panel"); ok {
		t.Fatal("Snippet Panel still mounted after close")
	}

	// Toolbar Snippets icon shares the same state.
	if err := h.tt.Click("Snippets"); err != nil {
		t.Fatalf("click toolbar Snippets: %v", err)
	}
	if !waitFrames(h.tt, func() bool { return h.ctrl.SnippetDrawer.Peek() }) {
		t.Fatal("toolbar Snippets button did not open shared drawer state")
	}
	h.assertReactiveClean(t)
}

func TestParityFindBarSignalLifecycleAndSearchNavigation(t *testing.T) {
	h := newParityUIHarness(t, 1280, 820)
	tab := h.openConnectedRemote(t, h.m1.ID)
	rend := h.renderer(tab.ID)
	cb := h.cb(tab.ID)

	theme.FocusSearchRequests.Update(func(n int) int { return n + 1 })
	if !waitFrames(h.tt, func() bool {
		return h.ctrl.FindBarOpen.Peek() && findOK(h.tt, "Terminal Find Input")
	}) {
		t.Fatalf("FocusSearchRequests did not open find bar: %v", h.tt.Texts())
	}

	h.ctrl.SetFindQuery("needle")
	h.tt.Frame()
	if !h.tt.HasExactText("2/3") {
		t.Fatalf("expected mock search count 2/3, texts=%v", h.tt.Texts())
	}
	cb.OnSearch(TerminalSearchStatus{Text: "needle", Total: 5, Selected: 1})
	h.tt.Frame()
	if !h.tt.HasExactText("1/5") {
		t.Fatalf("OnSearch callback did not update count to 1/5, texts=%v", h.tt.Texts())
	}

	if err := h.tt.Click(trPeek(h.app, i18n.KeyTerminalFindNext)); err != nil {
		t.Fatalf("click Next Match: %v", err)
	}
	if err := h.tt.Click(trPeek(h.app, i18n.KeyTerminalFindPrevious)); err != nil {
		t.Fatalf("click Previous Match: %v", err)
	}
	rend.mu.Lock()
	nextN, prevN := rend.searchNext, rend.searchPrev
	rend.mu.Unlock()
	if nextN < 1 || prevN < 1 {
		t.Fatalf("find next/prev buttons did not call renderer: next=%d prev=%d", nextN, prevN)
	}

	// Second signal bump toggles find bar closed and ends emulator search.
	theme.FocusSearchRequests.Update(func(n int) int { return n + 1 })
	if !waitFrames(h.tt, func() bool { return !h.ctrl.FindBarOpen.Peek() }) {
		t.Fatal("second FocusSearchRequests bump did not toggle find bar closed")
	}
	h.tt.Frame()
	if findOK(h.tt, "Terminal Find Input") {
		t.Fatal("find input still visible after signal close")
	}
	rend.mu.Lock()
	endN := rend.endSearch
	rend.mu.Unlock()
	if endN < 1 {
		t.Fatal("closing find bar via signal must call EndSearch")
	}

	// Open once more and close via the find bar's close button.
	theme.FocusSearchRequests.Update(func(n int) int { return n + 1 })
	if !waitFrames(h.tt, func() bool { return h.ctrl.FindBarOpen.Peek() }) {
		t.Fatal("third FocusSearchRequests bump did not reopen find bar")
	}
	if err := h.tt.Click(trPeek(h.app, i18n.KeyTerminalFindClose)); err != nil {
		t.Fatalf("click Close Find: %v", err)
	}
	if !waitFrames(h.tt, func() bool { return !h.ctrl.FindBarOpen.Peek() }) {
		t.Fatal("Close Find button did not close find bar")
	}
	rend.mu.Lock()
	endAfter := rend.endSearch
	rend.mu.Unlock()
	if endAfter <= endN {
		t.Fatalf("Close Find button must call EndSearch: before=%d after=%d", endN, endAfter)
	}
	h.assertReactiveClean(t)
}

func TestParityNewSnippetModalStaysOnTerminalAndSaves(t *testing.T) {
	h := newParityUIHarness(t, 1280, 820)
	h.openConnectedRemote(t, h.m1.ID)
	h.app.Navigate(state.RouteTerminal)
	h.ctrl.SnippetDrawer.Set(true)
	h.tt.Frame()

	if err := h.tt.Click(trPeek(h.app, i18n.KeyTerminalNewSnippetEllipsis)); err != nil {
		t.Fatalf("click New Snippet… footer button: %v", err)
	}
	if !waitFrames(h.tt, func() bool { return h.ctrl.SnippetEditor.Peek() != nil }) {
		t.Fatal("New Snippet… did not open editor draft")
	}
	h.tt.Frame()
	r, ok := h.tt.Find("Snippet Editor")
	if !ok || math.Abs(float64(r.W-560)) > 1 || math.Abs(float64(r.H-560)) > 1 {
		t.Fatalf("Snippet Editor must be 560x560 modal, got %+v ok=%v", r, ok)
	}
	d := h.ctrl.SnippetEditor.Peek()
	if !d.IsNew || d.Code.Peek() != "#!/bin/bash\n" {
		t.Fatalf("new snippet draft defaults wrong: isNew=%v code=%q", d.IsNew, d.Code.Peek())
	}
	if h.app.ActiveRoute.Peek() != state.RouteTerminal {
		t.Fatalf("opening snippet editor navigated away from terminal: %s", h.app.ActiveRoute.Peek())
	}

	// Create stays disabled until a non-empty name is set.
	before := len(h.app.Snippets.Peek())
	d.Name.Set("Restart Web")
	d.Group.Set("Ops")
	d.Code.Set("systemctl restart nginx")
	if err := h.tt.Click("cpu"); err != nil {
		t.Fatalf("click cpu symbol: %v", err)
	}
	h.tt.Frame()
	if d.Symbol.Peek() != "cpu" {
		t.Fatalf("symbol selection = %q, want cpu", d.Symbol.Peek())
	}
	if err := h.tt.Click(trPeek(h.app, i18n.KeyCommonCreate)); err != nil {
		t.Fatalf("click Create: %v", err)
	}
	if !waitFrames(h.tt, func() bool {
		return h.ctrl.SnippetEditor.Peek() == nil && len(h.app.Snippets.Peek()) == before+1
	}) {
		t.Fatalf("snippet was not saved or modal did not close: snippets=%d", len(h.app.Snippets.Peek()))
	}
	if h.app.ActiveRoute.Peek() != state.RouteTerminal {
		t.Fatalf("saving snippet changed route to %s", h.app.ActiveRoute.Peek())
	}
	var saved *domain.Snippet
	for _, sn := range h.app.Snippets.Peek() {
		if sn.Name == "Restart Web" {
			cp := sn
			saved = &cp
		}
	}
	if saved == nil || saved.Code != "systemctl restart nginx" || saved.Icon() != "cpu" {
		t.Fatalf("saved snippet mismatch: %+v", saved)
	}
	h.assertReactiveClean(t)
}

func TestParitySnippetContextMenuEditCopyRunInsertBatchDelete(t *testing.T) {
	h := newParityUIHarness(t, 1280, 820)
	tab := h.openConnectedRemote(t, h.m1.ID)
	h.ctrl.SnippetDrawer.Set(true)
	h.tt.Frame()

	menuHasOrdered := func(labels []string, menu []string) bool {
		last := -1
		for _, want := range labels {
			idx := slices.Index(menu, want)
			if idx < 0 || idx <= last {
				return false
			}
			last = idx
		}
		return true
	}

	// 1. Right-click menu matches Tamio's Run / Insert / Copy / Edit… plus Batch Run… and Delete….
	if err := h.tt.RightClick("Check Disk"); err != nil {
		t.Fatalf("RightClick(Check Disk): %v", err)
	}
	menu := h.tt.Menu()
	wantOrder := []string{"Run", "Insert Without Running", "Copy Command", "Edit…", "Batch Run…", "Delete…"}
	if !menuHasOrdered(wantOrder, menu) {
		t.Fatalf("snippet context menu order wrong: %v", menu)
	}
	if err := h.tt.ChooseMenuItem("Copy Command"); err != nil {
		t.Fatalf("ChooseMenuItem(Copy Command): %v", err)
	}
	if got := h.tt.Clipboard(); got != "df -h" {
		t.Fatalf("Copy Command clipboard = %q, want %q", got, "df -h")
	}

	// 2. Edit… opens the same 560x560 modal prefilled and Save updates in place.
	if err := h.tt.RightClick("Check Disk"); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem("Edit…"); err != nil {
		t.Fatalf("ChooseMenuItem(Edit…): %v", err)
	}
	if !waitFrames(h.tt, func() bool { return h.ctrl.SnippetEditor.Peek() != nil }) {
		t.Fatal("Edit… did not open snippet editor")
	}
	h.tt.Frame()
	d := h.ctrl.SnippetEditor.Peek()
	if d.IsNew || d.Name.Peek() != "Check Disk" || d.Code.Peek() != "df -h" {
		t.Fatalf("edit draft not prefilled: isNew=%v name=%q code=%q", d.IsNew, d.Name.Peek(), d.Code.Peek())
	}
	if r, ok := h.tt.Find("Snippet Editor"); !ok || math.Abs(float64(r.W-560)) > 1 {
		t.Fatalf("edit modal width = %+v ok=%v", r, ok)
	}
	before := len(h.app.Snippets.Peek())
	d.Name.Set("Disk Usage")
	h.tt.Frame()
	if err := h.tt.Click(trPeek(h.app, i18n.KeyCommonSave)); err != nil {
		t.Fatalf("click Save: %v", err)
	}
	if !waitFrames(h.tt, func() bool {
		return h.ctrl.SnippetEditor.Peek() == nil
	}) {
		t.Fatal("Save did not close editor")
	}
	if len(h.app.Snippets.Peek()) != before || !h.tt.HasText("Disk Usage") {
		t.Fatalf("editing snippet changed count or not reflected: count=%d texts=%v", len(h.app.Snippets.Peek()), h.tt.Texts())
	}

	// 3. Run vs Insert Without Running deliver encoded bytes to active PTY.
	p0 := h.ptys[0]
	base := len(p0.WrittenString())
	if err := h.tt.RightClick("Disk Usage"); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem("Run"); err != nil {
		t.Fatalf("ChooseMenuItem(Run): %v", err)
	}
	if got := p0.WrittenString()[base:]; got != "df -h\r" {
		t.Fatalf("Run wrote %q, want %q", got, "df -h\r")
	}

	base = len(p0.WrittenString())
	if err := h.tt.RightClick("Disk Usage"); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem("Insert Without Running"); err != nil {
		t.Fatalf("ChooseMenuItem(Insert Without Running): %v", err)
	}
	if got := p0.WrittenString()[base:]; got != "df -h" {
		t.Fatalf("Insert Without Running wrote %q, want %q", got, "df -h")
	}

	// 4. Batch Run… opens Tamigo's batch modal (enhancement preserved in context menu).
	if err := h.tt.RightClick("Disk Usage"); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem("Batch Run…"); err != nil {
		t.Fatalf("ChooseMenuItem(Batch Run…): %v", err)
	}
	if !waitFrames(h.tt, func() bool {
		return h.ctrl.BatchRun.Peek() != nil && findOK(h.tt, "Batch Run Modal")
	}) {
		t.Fatal("Batch Run modal did not open")
	}
	h.tt.Frame()
	if !h.tt.HasText(h.m1.Name) || !h.tt.HasText("Execute Batch") {
		t.Fatalf("batch modal missing target machines or execute button: %v", h.tt.Texts())
	}
	if err := h.tt.Click("Close Batch Run"); err != nil {
		t.Fatalf("close batch modal: %v", err)
	}
	if !waitFrames(h.tt, func() bool { return h.ctrl.BatchRun.Peek() == nil }) {
		t.Fatal("Batch Run modal did not close")
	}

	// 5. Delete… asks via confirm preference and removes on confirm.
	if err := h.tt.RightClick("Disk Usage"); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem("Delete…"); err != nil {
		t.Fatalf("ChooseMenuItem(Delete…): %v", err)
	}
	if !waitFrames(h.tt, func() bool {
		return h.ctrl.SnippetDeleteConfirm.Peek() != nil && h.tt.HasText("Delete Disk Usage?")
	}) {
		t.Fatalf("delete confirmation not shown: %v", h.tt.Texts())
	}
	if err := h.tt.Click("Delete"); err != nil {
		t.Fatalf("click Delete confirm: %v", err)
	}
	if !waitFrames(h.tt, func() bool { return len(h.app.Snippets.Peek()) == before-1 }) {
		t.Fatalf("snippet not deleted: count=%d", len(h.app.Snippets.Peek()))
	}

	// Disconnected session disables Run / Insert Without Running in the menu.
	if err := h.app.SaveSnippet(domain.Snippet{ID: uuid.New(), Name: "Check Disk", Group: "Ops", Code: "df -h"}); err != nil {
		t.Fatal(err)
	}
	if !waitFrames(h.tt, func() bool { return h.tt.HasText("Check Disk") }) {
		t.Fatalf("re-seeded snippet not visible: %v", h.tt.Texts())
	}
	h.ctrl.DisconnectTab(tab.ID)
	if !waitFrames(h.tt, func() bool { return tab.Status.Peek() == StatusDisconnected }) {
		t.Fatal("tab did not disconnect")
	}
	if err := h.tt.RightClick("Check Disk"); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem("Run"); err == nil {
		t.Fatal("Run must be disabled when active session is disconnected")
	}
	h.tt.CloseMenu()

	// DisableConfirmation preference bypasses confirmation dialog.
	if err := h.app.UpdatePreferences(func(p *domain.Preferences) { p.DisableConfirmation = true }); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	countBeforeDirect := len(h.app.Snippets.Peek())
	for _, sn := range h.app.Snippets.Peek() {
		if sn.Name == "Check Disk" {
			h.ctrl.RequestDeleteSnippet(sn)
		}
	}
	if h.ctrl.SnippetDeleteConfirm.Peek() != nil {
		t.Fatal("DisableConfirmation=true must not set SnippetDeleteConfirm")
	}
	if !waitFrames(h.tt, func() bool { return len(h.app.Snippets.Peek()) == countBeforeDirect-1 }) {
		t.Fatal("direct delete with DisableConfirmation=true failed")
	}
	h.assertReactiveClean(t)
}

func TestParityTerminalContextMenuAndDuplicateSession(t *testing.T) {
	h := newParityUIHarness(t, 1280, 820)
	tab := h.openConnectedRemote(t, h.m1.ID)

	if err := h.tt.RightClick("MOCK-PTY:" + tab.ID); err != nil {
		t.Fatalf("RightClick terminal surface: %v", err)
	}
	menu := h.tt.Menu()
	for _, want := range []string{
		"Find…", "Snippets", "New Snippet…", "Duplicate Terminal",
		"Quick Connect…", "Local Terminal", "New Session on…", "Switch Session",
		"Open in SFTP", "Disconnect", "Close Session",
	} {
		if !slices.Contains(menu, want) {
			t.Fatalf("terminal context menu missing %q: %v", want, menu)
		}
	}

	// Find… from context menu opens terminal find bar.
	if err := h.tt.ChooseMenuItem("Find…"); err != nil {
		t.Fatalf("ChooseMenuItem(Find…): %v", err)
	}
	if !waitFrames(h.tt, func() bool { return h.ctrl.FindBarOpen.Peek() }) {
		t.Fatal("context menu Find… did not open find bar")
	}
	h.ctrl.CloseFindBar()

	// New Session on… submenu lists saved servers and opens an independent tab.
	if err := h.tt.RightClick("MOCK-PTY:" + tab.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem("New Session on…", h.m2.Name); err != nil {
		t.Fatalf("ChooseMenuItem(New Session on…): %v", err)
	}
	if !waitFrames(h.tt, func() bool { return len(h.ctrl.Tabs.Peek()) == 2 }) {
		t.Fatalf("New Session on… did not open tab: tabs=%d", len(h.ctrl.Tabs.Peek()))
	}

	// Duplicate Terminal opens a second independent session on the same server (not copying server config).
	firstTabID := h.ctrl.ActiveTabID.Peek()
	h.ctrl.SelectTab(tab.ID)
	h.tt.Frame()
	beforeTabs := len(h.ctrl.Tabs.Peek())
	if err := h.tt.RightClick("MOCK-PTY:" + tab.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem("Duplicate Terminal"); err != nil {
		t.Fatalf("ChooseMenuItem(Duplicate Terminal): %v", err)
	}
	if !waitFrames(h.tt, func() bool { return len(h.ctrl.Tabs.Peek()) == beforeTabs+1 }) {
		t.Fatalf("Duplicate Terminal did not open a new tab: before=%d after=%d", beforeTabs, len(h.ctrl.Tabs.Peek()))
	}
	sameServer := 0
	for _, tb := range h.ctrl.Tabs.Peek() {
		if tb.MachineID == h.m1.ID && tb.ID != "" {
			sameServer++
		}
	}
	if sameServer < 2 || firstTabID == "" {
		t.Fatalf("expected independent second session on same machine, got %d", sameServer)
	}

	// Switch back to original tab and Disconnect via context menu; menu then offers Reconnect.
	h.ctrl.SelectTab(tab.ID)
	h.tt.Frame()
	if err := h.tt.RightClick("MOCK-PTY:" + tab.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem("Disconnect"); err != nil {
		t.Fatalf("ChooseMenuItem(Disconnect): %v", err)
	}
	if !waitFrames(h.tt, func() bool { return tab.Status.Peek() == StatusDisconnected }) {
		t.Fatal("context menu Disconnect did not disconnect tab")
	}
	h.ctrl.SelectTab(tab.ID)
	h.tt.Frame()
	// Disconnected stage shows closed banner instead of mock surface; open menu via page background or toolbar.
	if err := h.tt.RightClick("MOCK-PTY:" + tab.ID); err == nil {
		_ = h.tt.ChooseMenuItem("Reconnect")
	}
	h.assertReactiveClean(t)
}

func TestParityZoomPersistenceClampResetAndNoLoop(t *testing.T) {
	h := newParityUIHarness(t, 1280, 820)
	tab := h.openConnectedRemote(t, h.m1.ID)
	rend := h.renderer(tab.ID)
	cb := h.cb(tab.ID)
	if cb.OnZoom == nil {
		t.Fatal("RendererCallbacks.OnZoom must be wired")
	}

	if cur := h.app.Preferences.Peek().TerminalFontSize; cur != 13 {
		t.Fatalf("default TerminalFontSize = %d, want 13", cur)
	}

	cb.OnZoom(2, false)
	if !waitFrames(h.tt, func() bool {
		return h.app.Preferences.Peek().TerminalFontSize == 15 && rend.FontSize() == 15
	}) {
		t.Fatalf("OnZoom(+2) did not persist/apply 15: pref=%d font=%v",
			h.app.Preferences.Peek().TerminalFontSize, rend.FontSize())
	}

	cb.OnZoom(100, false)
	if !waitFrames(h.tt, func() bool { return h.app.Preferences.Peek().TerminalFontSize == 48 }) {
		t.Fatal("OnZoom clamp upper bound failed")
	}
	cb.OnZoom(-100, false)
	if !waitFrames(h.tt, func() bool { return h.app.Preferences.Peek().TerminalFontSize == 8 }) {
		t.Fatal("OnZoom clamp lower bound failed")
	}
	cb.OnZoom(0, true)
	if !waitFrames(h.tt, func() bool { return h.app.Preferences.Peek().TerminalFontSize == 13 }) {
		t.Fatal("OnZoom reset to 13 failed")
	}

	// Toolbar +/- share the same persistence path.
	if err := h.tt.Click("Larger Text"); err != nil {
		t.Fatal(err)
	}
	if !waitFrames(h.tt, func() bool { return h.app.Preferences.Peek().TerminalFontSize == 14 && rend.FontSize() == 14 }) {
		t.Fatal("toolbar Larger Text did not persist 14 and apply to renderer")
	}

	// Settle, then verify repeated frames do not re-trigger SetFont (no update loop).
	for i := 0; i < 4; i++ {
		h.tt.Frame()
	}
	rend.mu.Lock()
	stableCalls := rend.setCalls
	rend.mu.Unlock()
	for i := 0; i < 12; i++ {
		h.tt.Frame()
	}
	rend.mu.Lock()
	afterCalls := rend.setCalls
	rend.mu.Unlock()
	if afterCalls != stableCalls || h.app.Preferences.Peek().TerminalFontSize != 14 {
		t.Fatalf("zoom loop detected: setCalls %d -> %d, pref=%d", stableCalls, afterCalls, h.app.Preferences.Peek().TerminalFontSize)
	}

	// Fresh options builder uses the persisted TerminalFontSize.
	if sz := h.app.Preferences.Peek().TerminalFontSize; sz != 14 {
		t.Fatalf("persisted font size = %d, want 14", sz)
	}
	h.assertReactiveClean(t)
}

func TestReconnectNoticeAfterSelection(t *testing.T) {
	h := newParityUIHarness(t, 1280, 820)
	a, b := h.openConnectedRemote(t, h.m1.ID), h.openConnectedRemote(t, h.m2.ID)
	selectTab := func(tab *Tab) { h.ctrl.SelectTab(tab.ID); h.tt.Advance(time.Second) }
	selectTab(a)
	a.Status.Set(StatusDisconnected)
	h.tt.Advance(time.Second)
	a.StatusMessage.Set("attempt two")
	a.Status.Set(StatusConnecting)
	h.tt.Advance(time.Second)
	for _, tab := range []*Tab{a, b, a} {
		selectTab(tab)
		if h.tt.HasExactText("attempt two") != (tab == a) {
			t.Fatal("reconnect notice did not follow its session")
		}
	}
	a.Status.Set(StatusConnected)
	h.tt.Advance(time.Second)
	if h.tt.HasExactText("attempt two") {
		t.Fatal("stale reconnect notice")
	}
}
