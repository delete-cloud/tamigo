package main

import (
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/home"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func barText(loc i18n.Locale, en, zh string) string {
	if loc == i18n.LocaleZHCN {
		return zh
	}
	return en
}

func cpuFrameInterval(cpu float32) time.Duration {
	switch {
	case cpu < 5:
		return time.Second
	case cpu < 20:
		return 500 * time.Millisecond
	case cpu < 50:
		return 250 * time.Millisecond
	case cpu < 80:
		return 100 * time.Millisecond
	default:
		return 50 * time.Millisecond
	}
}

type barReading struct {
	title, detail string
	pace          time.Duration
	expires       time.Time
}

// Use the same background samples as Home. Do not open another connection,
// silently enroll hosts in TOFU, or run a user-supplied proxy in the background.
func readBar(info *domain.ServerStatusInfo, prefs domain.Preferences, loc i18n.Locale, now time.Time) barReading {
	if !prefs.LiveMonitorEnabled {
		return barReading{title: "Ⅱ", detail: barText(loc, "Live server status is off", "已关闭实时服务器监控")}
	}
	if info == nil || info.CollectedAt.IsZero() {
		return barReading{title: "…", detail: barText(loc, "No data yet. Check the connection and host key.", "暂无数据，请检查连接和主机密钥。")}
	}
	interval := prefs.MonitorIntervalSeconds
	if interval < 1 {
		interval = 5
	}
	timeout := prefs.SSHTimeoutSeconds
	if timeout < 1 {
		timeout = 15
	}
	expires := info.CollectedAt.Add(time.Duration(2*interval+timeout) * time.Second)
	if !now.Before(expires) {
		return barReading{title: "—", detail: barText(loc, "No recent data", "暂无近期数据")}
	}
	cpu := min(max(info.Processor.Summary.SumUsed, 0), 100)
	rx, tx, _, _ := home.AggregateNetwork(info.Network)
	compact := func(rate int64) string {
		value, unit := home.FormatRateParts(rate)
		return value + unit[:1]
	}
	return barReading{
		title:   fmt.Sprintf("%.0f%% ↑%s ↓%s", cpu, compact(tx), compact(rx)),
		detail:  fmt.Sprintf("CPU %.1f%%   ↑ %s   ↓ %s", cpu, home.FormatRate(tx), home.FormatRate(rx)),
		pace:    cpuFrameInterval(cpu),
		expires: expires,
	}
}

type barTray interface {
	SetTitle(string)
	SetToolTip(string)
	SetAccessibilityLabel(string)
	SetMenu(*mygo.Menu)
	Destroy()
}

func openBarTray(id uuid.UUID) (barTray, error) {
	tray, err := mygo.NewTray(mygo.TrayOptions{ID: "tamigo.monitor." + id.String(), Title: "…", MonospacedTitle: true})
	if err != nil {
		return nil, err
	}
	if !tray.Visible() {
		tray.SetVisible(true)
		if !tray.Visible() {
			tray.Destroy()
			return nil, fmt.Errorf("monitor tray is not visible")
		}
	}
	return tray, nil
}

// All callbacks, including the animation clock, run on the UI thread. The
// window's timer service wakes independently of redraws while it is hidden.
type barMonitor struct {
	tray    barTray
	name    string
	loc     i18n.Locale
	reading barReading
	frame   int
	cancel  func()
}

func (m *barMonitor) stop() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.tray.Destroy()
}

func (m *barMonitor) animate(ctx *ui.Context) {
	if m.reading.pace == 0 {
		m.tray.SetTitle(m.reading.title)
		return
	}
	frames := [...]string{"◐", "◓", "◑", "◒"}
	m.tray.SetTitle(frames[m.frame] + " " + m.reading.title)
	m.frame = (m.frame + 1) % len(frames)
	m.cancel = ctx.After(m.reading.pace, func() {
		m.cancel = nil
		if !ctx.Now().Before(m.reading.expires) {
			m.update(ctx, m.name, m.loc, barReading{title: "—", detail: barText(m.loc, "No recent data", "暂无近期数据")})
			return
		}
		m.animate(ctx)
	})
}

func (m *barMonitor) update(ctx *ui.Context, name string, loc i18n.Locale, r barReading) {
	if m.name == name && m.loc == loc && m.reading == r {
		return
	}
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.name, m.loc, m.reading = name, loc, r
	tip := name + " · " + r.detail
	m.tray.SetToolTip(tip)
	m.tray.SetAccessibilityLabel(tip)
	m.animate(ctx)
}

type barManager struct {
	app    *state.AppState
	pins   *state.MenuBarPins
	show   func()
	create func(uuid.UUID) (barTray, error)
	items  map[uuid.UUID]*barMonitor
}

func (b *barManager) menu(id uuid.UUID, m *barMonitor) *mygo.Menu {
	loc := m.loc
	action := func(label string, fn func()) *mygo.MenuItem {
		return &mygo.MenuItem{Label: label, Click: func(*mygo.MenuItem, *mygo.Window) {
			// A menu may stay open while a host is deleted or the app locks.
			if b.items[id] != m || b.app.Locked.Peek() {
				b.show()
				return
			}
			if _, ok := b.app.MachineByID(id); !ok {
				b.show()
				return
			}
			fn()
		}}
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: m.name, Disabled: true},
		action(barText(loc, "Open Monitor", "打开监控"), func() { b.show(); b.app.OpenMonitorForMachine(id) }),
		action(barText(loc, "Open Terminal", "打开终端"), func() { b.show(); b.app.OpenTerminalForMachine(id) }),
		mygo.Separator(),
		action(barText(loc, "Show Tamigo", "显示 Tamigo"), b.show),
		action(barText(loc, "Remove from Menu Bar", "从菜单栏移除"), func() { b.pins.Set(id, false) }),
	})
}

func (b *barManager) mount() {
	ctx := ui.Current()
	b.items = make(map[uuid.UUID]*barMonitor)
	ui.OnCleanup(func() {
		for id, item := range b.items {
			delete(b.items, id)
			item.stop()
		}
	})
	ui.WatchFunc(func() []domain.Machine {
		b.app.Identities.Get()
		return b.app.Machines.Get()
	}, func(_, _ []domain.Machine) { b.pins.Prune() }, nil)
	ui.WatchFunc(func() []uuid.UUID {
		if b.app.Locked.Get() {
			return nil
		}
		return b.pins.IDs()
	}, func(ids, _ []uuid.UUID) { b.sync(ctx, ids) }, slices.Equal[[]uuid.UUID])

	// Separate sample changes from tray creation. A transient native failure
	// must not erase a saved pin or retry on every fleet update.
	ui.Effect(func() {
		if b.app.Locked.Get() || len(b.pins.IDs()) == 0 {
			return
		}
		b.app.Locale.Get()
		b.app.Preferences.Get()
		b.app.Machines.Get()
		b.app.MetricsByMachine.Get()
		for id, item := range b.items {
			b.refresh(ctx, id, item)
		}
	})
}

func (b *barManager) sync(ctx *ui.Context, ids []uuid.UUID) {
	for id, item := range b.items {
		if !slices.Contains(ids, id) {
			delete(b.items, id)
			item.stop()
		}
	}
	loc := b.app.Locale.Peek()
	for _, id := range ids {
		if _, ok := b.app.MachineByID(id); !ok {
			continue
		}
		if b.items[id] == nil {
			tray, err := b.create(id)
			if err != nil {
				log.Printf("tamigo: create monitor tray: %v", err)
				b.app.ShowToast(barText(loc, "Could not create menu bar monitor", "无法创建菜单栏监控"), theme.ToneWarn)
				continue
			}
			item := &barMonitor{tray: tray}
			b.items[id] = item
			b.refresh(ctx, id, item)
		}
	}
}

func (b *barManager) refresh(ctx *ui.Context, id uuid.UUID, item *barMonitor) {
	host, ok := b.app.MachineByID(id)
	if !ok {
		return
	}
	loc := b.app.Locale.Peek()
	r := readBar(b.app.MetricsByMachine.Peek()[id], b.app.Preferences.Peek(), loc, ctx.Now())
	name := home.MachineBaseName(host)
	menuChanged := item.name != name || item.loc != loc
	item.update(ctx, name, loc, r)
	if menuChanged {
		item.tray.SetMenu(b.menu(id, item))
	}
}
