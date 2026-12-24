package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/home"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestTrayAllServersSortedAndClickable(t *testing.T) {
	machines := make([]domain.Machine, 30)
	for i := range machines {
		machines[i] = domain.Machine{ID: uuid.New(), Name: fmt.Sprintf("server%d", 30-i)}
	}
	var selected uuid.UUID
	items := buildTrayMenuItems(traySnapshot{Locale: i18n.LocaleZHCN, Machines: machines}, trayCallbacks{onOpenServer: func(id uuid.UUID) { selected = id }})
	servers := items[3]
	if servers.Label != "服务器 (30)" || len(servers.Submenu) != 30 {
		t.Fatalf("server count: %s, %d", servers.Label, len(servers.Submenu))
	}
	if machines[0].Name != "server30" {
		t.Fatal("mutated input order")
	}
	for i, it := range servers.Submenu {
		it.Click(it, nil)
		want := machines[29-i]
		if it.Label != want.Name || selected != want.ID {
			t.Fatalf("row %d: %s opens %v", i, it.Label, selected)
		}
	}
}

func TestTrayLockedKeepsReopen(t *testing.T) {
	shown := false
	items := buildTrayMenuItems(traySnapshot{Locked: true, Machines: []domain.Machine{{Name: "hidden"}}, Sessions: []traySessionEntry{{Title: "private"}}}, trayCallbacks{onShow: func() { shown = true }})
	if len(items) != 3 || items[0].Label != "Show Tamigo" || items[2].Role != mygo.RoleQuit {
		t.Fatal("locked tray must expose only show and quit")
	}
	items[0].Click(nil, nil)
	if !shown {
		t.Fatal("locked tray did not reopen")
	}
}

func TestDockFallback(t *testing.T) {
	for _, os := range []string{"darwin", "linux", "windows", "ios"} {
		for _, tray := range []bool{false, true} {
			for _, visible := range []bool{false, true} {
				hide := canHideDock(os, tray, visible)
				if hide && (os != "darwin" || !tray || visible) {
					t.Fatalf("unsafe hide: %s tray=%v window=%v", os, tray, visible)
				}
			}
		}
	}
	if !canHideDock("darwin", true, false) {
		t.Fatal("Dock remains visible on close")
	}
}

func TestMenuBarReadings(t *testing.T) {
	now := time.Now()
	prefs := domain.DefaultPreferences()
	info := &domain.ServerStatusInfo{CollectedAt: now, Network: domain.NetworkInfo{Interfaces: []domain.NetworkInterface{
		{Device: "lo", TxBytesPerSec: 123456}, {Device: "eth0", TxBytesPerSec: 2048, RxBytesPerSec: 1048576},
	}}}
	for cpu, ms := range map[float32]int{0: 1000, 5: 500, 20: 250, 50: 100, 80: 50} {
		info.Processor.Summary.SumUsed = cpu
		r := readBar(info, prefs, i18n.LocaleEN, now)
		if r.pace != time.Duration(ms)*time.Millisecond || r.title != fmt.Sprintf("%.0f%% ↑2.0K ↓1.0M", cpu) || !strings.Contains(r.detail, "↑ 2.0 KB/s   ↓ 1.0 MB/s") {
			t.Fatalf("cpu %v: %+v", cpu, r)
		}
	}
	for _, r := range []barReading{readBar(nil, prefs, i18n.LocaleEN, now), readBar(info, prefs, i18n.LocaleZHCN, now.Add(time.Hour)), readBar(info, domain.Preferences{}, i18n.LocaleZHCN, now)} {
		if r.pace != 0 || strings.Contains(r.title, "↑") || r.detail == "" {
			t.Fatalf("inactive reading: %+v", r)
		}
	}
}

type fakeBarTray struct {
	title, tip string
	menu       *mygo.Menu
	destroyed  bool
}

func (f *fakeBarTray) SetTitle(v string) {
	if f.destroyed {
		panic("animation outlived monitor")
	}
	f.title = v
}
func (f *fakeBarTray) SetToolTip(v string)          { f.tip = v }
func (f *fakeBarTray) SetAccessibilityLabel(string) {}
func (f *fakeBarTray) SetMenu(v *mygo.Menu)         { f.menu = v }
func (f *fakeBarTray) Destroy()                     { f.destroyed = true }

func newMenuBarFixture(t *testing.T) (*state.AppState, *state.MenuBarPins, string) {
	t.Helper()
	dir := t.TempDir()
	vault, err := store.OpenVault(dir, store.NewMemoryKeyStore())
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.NewAppState(state.Options{Vault: vault})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	pins, err := st.InstallMenuBarPins(dir)
	if err != nil {
		t.Fatal(err)
	}
	return st, pins, dir
}

func TestMenuBarCreateFailureKeepsPin(t *testing.T) {
	st, pins, _ := newMenuBarFixture(t)
	m := domain.Machine{ID: uuid.New(), RemoteAddress: "sample.invalid", RemotePort: "22"}
	m.SetSignsInWithoutCredentials(true)
	if err := st.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	pins.Set(m.ID, true)
	calls := 0
	tray := &fakeBarTray{}
	mgr := &barManager{app: st, pins: pins, create: func(uuid.UUID) (barTray, error) {
		calls++
		if calls == 1 {
			return nil, fmt.Errorf("simulated failure")
		}
		return tray, nil
	}}
	tt := ui.NewTester(func() { mgr.mount(); ui.Text("Test") }, 200, 120)
	tt.Frame()
	st.MetricsByMachine.Notify()
	if calls != 1 || len(mgr.items) != 0 || !slices.Equal(pins.IDs(), []uuid.UUID{m.ID}) || st.Toast.Peek() == nil {
		t.Fatal("failed tray erased pin, retried immediately or failed silently")
	}
	st.Locked.Set(true)
	st.Locked.Set(false)
	if calls != 2 || len(mgr.items) != 1 {
		t.Fatal("failed to recover pin after unlock")
	}
	tt.Close()
	if !tray.destroyed {
		t.Fatal("failed to clean up tray on quit")
	}
}

func TestMenuBarLifecycle(t *testing.T) {
	st, pins, dir := newMenuBarFixture(t)
	a, b := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{a, b} {
		host := domain.Machine{ID: id, Name: id.String(), RemoteAddress: "test.invalid", RemotePort: "22"}
		host.SetSignsInWithoutCredentials(true)
		if err := st.SaveMachine(host); err != nil {
			t.Fatal(err)
		}
		pins.Set(id, true)
	}
	pins, err := st.InstallMenuBarPins(dir)
	if err != nil {
		t.Fatal(err)
	}
	shown := 0
	trays := map[uuid.UUID]*fakeBarTray{}
	mgr := &barManager{app: st, pins: pins, show: func() { shown++ }, create: func(id uuid.UUID) (barTray, error) {
		trays[id] = &fakeBarTray{}
		return trays[id], nil
	}}
	var ctx *ui.Context
	tt := ui.NewTester(func() { ctx = ui.Current(); mgr.mount(); ui.Text("Test") }, 200, 120)
	defer tt.Close()
	tt.Frame()
	if len(mgr.items) != 2 || trays[a].title != "…" || trays[b].title != "…" {
		t.Fatal("failed to restore both monitors")
	}
	st.Locale.Set(i18n.LocaleZHCN)
	st.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{a: {CollectedAt: ctx.Now(), Processor: domain.ProcessorInfo{Summary: domain.CorePercentInfo{SumUsed: 91}}}})
	first := trays[a].title
	tt.Advance(50 * time.Millisecond)
	if !strings.Contains(first, "91%") || trays[a].title == first || trays[b].title != "…" {
		t.Fatalf("animation: %q -> %q", first, trays[a].title)
	}
	menu := trays[a].menu.Items()
	if menu[1].Label != "打开监控" {
		t.Fatalf("menu: %q", menu[1].Label)
	}
	menu[1].Click(menu[1], nil)
	if shown != 1 || st.ActiveRoute.Peek() != state.RouteMonitor || !slices.Contains(st.OpenMonitorIDs.Peek(), a) {
		t.Fatal("did not reopen machine monitor")
	}
	tt.Advance(1 * time.Minute)
	if trays[a].title != "—" || !strings.Contains(trays[a].tip, "暂无近期数据") {
		t.Fatalf("stale sample still live: %v", trays[a])
	}
	old := trays[a]
	st.Locked.Set(true)
	if !old.destroyed || len(mgr.items) != 0 || len(pins.IDs()) != 2 {
		t.Fatal("locked menu exposed hosts or discarded pins")
	}
	st.Locked.Set(false)
	if len(mgr.items) != 2 || trays[a] == old {
		t.Fatal("did not re-create after unlock")
	}
	st.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{a: {CollectedAt: ctx.Now()}})
	current := trays[a]
	if err := st.DeleteMachine(a); err != nil {
		t.Fatal(err)
	}
	if !current.destroyed || !slices.Equal(pins.IDs(), []uuid.UUID{b}) {
		t.Fatal("deleted server still pinned")
	}
	menu[2].Click(menu[2], nil)
	if len(st.TerminalRequests.Peek()) != 0 {
		t.Fatal("stale menu opened a deleted machine")
	}
	menu = trays[b].menu.Items()
	menu[len(menu)-1].Click(nil, nil)
	tt.Advance(time.Second)
	if !trays[b].destroyed || len(pins.IDs()) != 0 || len(mgr.items) != 0 {
		t.Fatal("remove left a live monitor")
	}
	if len(tt.Untracked())+len(tt.OwnedWrites())+len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactive diagnostics: %v %v %v", tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
	}
}

func TestMenuBarInspectorPin(t *testing.T) {
	st, pins, _ := newMenuBarFixture(t)
	m := domain.Machine{ID: uuid.New(), Name: "sample", RemoteAddress: "sample.invalid", RemotePort: "22"}
	m.SetSignsInWithoutCredentials(true)
	if err := st.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	st.SelectMachine(&m.ID)
	st.Locale.Set(i18n.LocaleEN)
	tt := ui.NewTester(func() { home.Page(st) }, 1280, 800)
	defer tt.Close()
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if err := tt.Click("Monitor in Menu Bar"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Equal(pins.IDs(), []uuid.UUID{m.ID}) {
		t.Fatal("pin failed")
	}
	st.Locale.Set(i18n.LocaleZHCN)
	tt.Frame()
	if err := tt.Click("从菜单栏移除"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(pins.IDs()) != 0 || !slices.Contains(tt.Texts(), "在菜单栏监控") {
		t.Fatal("unpin failed")
	}
	if len(tt.Untracked())+len(tt.OwnedWrites())+len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactive diagnostics: %v %v %v", tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
	}
}
