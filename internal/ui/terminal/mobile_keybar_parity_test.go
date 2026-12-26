package terminal

import (
	"bytes"
	"math"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestMTermParityDefaultItemsOrderAndLabels(t *testing.T) {
	if got := MTermParityDefaultItems(); len(got) != 20 {
		t.Fatalf("expected 20 items, got %d", len(got))
	}
	mut := MTermParityDefaultItems()
	mut[0] = MTermParityBarItem{Kind: MTermParityKeySymbol, Symbol: "X"}
	mut[11].Symbol = "mutated"
	again := MTermParityDefaultItems()
	if again[0].Kind != MTermParityKeyEsc || again[0].Symbol != "" || again[11].Symbol != "|" {
		t.Fatalf("MTermParityDefaultItems did not return a defensive copy: %+v", again)
	}

	want := []MTermParityBarItem{
		{Kind: MTermParityKeyEsc},
		{Kind: MTermParityKeyTab},
		{Kind: MTermParityKeyCtrl},
		{Kind: MTermParityKeyAlt},
		{Kind: MTermParityKeyCommand},
		{Kind: MTermParityKeyDivider},
		{Kind: MTermParityKeyArrowLeft},
		{Kind: MTermParityKeyArrowUp},
		{Kind: MTermParityKeyArrowDown},
		{Kind: MTermParityKeyArrowRight},
		{Kind: MTermParityKeyDivider},
		{Kind: MTermParityKeySymbol, Symbol: "|"},
		{Kind: MTermParityKeySymbol, Symbol: "/"},
		{Kind: MTermParityKeySymbol, Symbol: "~"},
		{Kind: MTermParityKeySymbol, Symbol: "-"},
		{Kind: MTermParityKeySymbol, Symbol: "_"},
		{Kind: MTermParityKeySymbol, Symbol: "`"},
		{Kind: MTermParityKeySymbol, Symbol: "'"},
		{Kind: MTermParityKeySymbol, Symbol: "\""},
		{Kind: MTermParityKeyPaste},
	}
	got := MTermParityDefaultItems()
	for i := range want {
		if got[i].Kind != want[i].Kind || got[i].Symbol != want[i].Symbol {
			t.Fatalf("item %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	enLabels := []string{
		"Escape", "Tab", "Control", "Option", "Command", "",
		"Left Arrow", "Up Arrow", "Down Arrow", "Right Arrow", "",
		"|", "/", "~", "-", "_", "`", "'", "\"", "Paste",
	}
	for i, item := range got {
		if item.Kind == MTermParityKeyDivider {
			continue
		}
		if l := mtermParityChipLabel(item, i18n.LocaleEN); l != enLabels[i] {
			t.Fatalf("EN label[%d] = %q, want %q", i, l, enLabels[i])
		}
	}

	zhLabels := map[MTermParityItemKind]string{
		MTermParityKeyEsc:        "Escape",
		MTermParityKeyTab:        "Tab",
		MTermParityKeyCtrl:       "Control",
		MTermParityKeyAlt:        "Option",
		MTermParityKeyCommand:    "命令",
		MTermParityKeyArrowLeft:  "左箭头",
		MTermParityKeyArrowUp:    "上箭头",
		MTermParityKeyArrowDown:  "下箭头",
		MTermParityKeyArrowRight: "右箭头",
		MTermParityKeyPaste:      "粘贴",
	}
	for _, item := range got {
		if item.Kind == MTermParityKeyDivider {
			continue
		}
		wantZH := item.Symbol
		if w, ok := zhLabels[item.Kind]; ok {
			wantZH = w
		}
		if l := mtermParityChipLabel(item, i18n.LocaleZHCN); l != wantZH {
			t.Fatalf("ZH label for kind %v = %q, want %q", item.Kind, l, wantZH)
		}
	}
}

func TestMTermParityStickyTransitionsAndTiming(t *testing.T) {
	m := MTermParityNewStickyMachine()
	t0 := time.Unix(1700000000, 0)

	if st := m.Toggle(MTermParityModCtrl, t0); st.Ctrl != MTermParityArmed || st.Alt != MTermParityInactive || st.Command != MTermParityInactive {
		t.Fatalf("step 1: %+v", st)
	}
	if st := m.Toggle(MTermParityModCtrl, t0.Add(100*time.Millisecond)); st.Ctrl != MTermParityLocked {
		t.Fatalf("step 2 expected Locked at 100ms, got %+v", st)
	}
	ctrl, alt, super, next := m.ConsumeForNextKey()
	if !ctrl || alt || super || next.Ctrl != MTermParityLocked || m.Snapshot().Ctrl != MTermParityLocked {
		t.Fatalf("step 3: ctrl=%v alt=%v super=%v next=%+v", ctrl, alt, super, next)
	}
	if st := m.Toggle(MTermParityModCtrl, t0.Add(150*time.Millisecond)); st.Ctrl != MTermParityInactive {
		t.Fatalf("step 4 expected Inactive after locked click, got %+v", st)
	}

	t5 := t0.Add(400 * time.Millisecond)
	m.Toggle(MTermParityModCtrl, t5)
	if st := m.Toggle(MTermParityModCtrl, t5.Add(300*time.Millisecond)); st.Ctrl != MTermParityInactive {
		t.Fatalf("step 5 expected Inactive at exact 300ms, got %+v", st)
	}

	t6 := t0.Add(800 * time.Millisecond)
	m.Toggle(MTermParityModCtrl, t6)
	if st := m.Toggle(MTermParityModCtrl, t6.Add(299*time.Millisecond)); st.Ctrl != MTermParityLocked {
		t.Fatalf("step 6 expected Locked at 299ms, got %+v", st)
	}

	m.Toggle(MTermParityModCtrl, t6.Add(320*time.Millisecond))
	t7 := t0.Add(1200 * time.Millisecond)
	m.Toggle(MTermParityModCtrl, t7)
	if st := m.Toggle(MTermParityModCtrl, t7.Add(301*time.Millisecond)); st.Ctrl != MTermParityInactive {
		t.Fatalf("step 7 expected Inactive at 301ms, got %+v", st)
	}

	t8 := t0.Add(2 * time.Second)
	m.Toggle(MTermParityModAlt, t8)
	m.Toggle(MTermParityModCommand, t8)
	m.Toggle(MTermParityModCtrl, t8)
	m.Toggle(MTermParityModCtrl, t8.Add(50*time.Millisecond))
	ctrl, alt, super, next = m.ConsumeForNextKey()
	if !ctrl || !alt || !super {
		t.Fatalf("step 8 expected all active flags, got %v %v %v", ctrl, alt, super)
	}
	if next.Ctrl != MTermParityLocked || next.Alt != MTermParityInactive || next.Command != MTermParityInactive {
		t.Fatalf("step 8 next = %+v", next)
	}
	if st := m.Reset(); st != (MTermParityStickyState{}) || m.Snapshot() != (MTermParityStickyState{}) {
		t.Fatalf("step 9 reset failed: %+v snapshot=%+v", st, m.Snapshot())
	}
}

func TestMTermParityKeyEncodingAndTypedInput(t *testing.T) {
	it := func(k MTermParityItemKind) MTermParityBarItem { return MTermParityBarItem{Kind: k} }
	sym := func(s string) MTermParityBarItem { return MTermParityBarItem{Kind: MTermParityKeySymbol, Symbol: s} }

	for _, mods := range [][4]bool{
		{false, false, false, false},
		{true, false, false, false},
		{false, true, false, false},
		{false, false, false, true},
	} {
		if got := MTermParityEncodeBarKey(it(MTermParityKeyEsc), mods[0], mods[1], mods[2], mods[3]); !bytes.Equal(got, []byte{0x1b}) {
			t.Fatalf("Esc(%v) = %q", mods, got)
		}
	}
	if got := MTermParityEncodeBarKey(it(MTermParityKeyTab), false, false, false, false); !bytes.Equal(got, []byte{'\t'}) {
		t.Fatalf("Tab = %q", got)
	}
	if got := MTermParityEncodeBarKey(it(MTermParityKeyTab), false, true, false, false); !bytes.Equal(got, []byte("\x1b\t")) {
		t.Fatalf("Alt+Tab = %q", got)
	}

	arrowKinds := []MTermParityItemKind{MTermParityKeyArrowLeft, MTermParityKeyArrowUp, MTermParityKeyArrowDown, MTermParityKeyArrowRight}
	finals := []byte{'D', 'A', 'B', 'C'}
	for i, k := range arrowKinds {
		f := string(finals[i])
		cases := []struct {
			ctrl, alt, super, appCursor bool
			want                        string
		}{
			{false, false, false, false, "\x1b[" + f},
			{false, false, false, true, "\x1bO" + f},
			{false, true, false, true, "\x1b[1;3" + f},
			{true, false, false, true, "\x1b[1;5" + f},
			{false, false, true, false, "\x1b[1;9" + f},
			{true, true, true, false, "\x1b[1;15" + f},
			{true, true, true, true, "\x1b[1;15" + f},
		}
		for _, tc := range cases {
			if got := MTermParityEncodeBarKey(it(k), tc.ctrl, tc.alt, tc.super, tc.appCursor); !bytes.Equal(got, []byte(tc.want)) {
				t.Fatalf("arrow %c mods(%v,%v,%v,%v) = %q, want %q", finals[i], tc.ctrl, tc.alt, tc.super, tc.appCursor, got, tc.want)
			}
		}
	}
	if got := MTermParityEncodeBarKey(it(MTermParityKeyArrowUp), false, true, false, true); string(got) != "\x1b[1;3A" {
		t.Fatalf("Alt+Up appCursor = %q", got)
	}
	if got := MTermParityEncodeBarKey(it(MTermParityKeyArrowLeft), true, false, false, true); string(got) != "\x1b[1;5D" {
		t.Fatalf("Ctrl+Left appCursor = %q", got)
	}
	if got := MTermParityEncodeBarKey(it(MTermParityKeyArrowRight), false, false, true, true); string(got) != "\x1b[1;9C" {
		t.Fatalf("Super+Right appCursor = %q", got)
	}
	if got := MTermParityEncodeBarKey(it(MTermParityKeyArrowDown), true, true, true, false); string(got) != "\x1b[1;15B" {
		t.Fatalf("Ctrl+Alt+Super+Down = %q", got)
	}

	if got := MTermParityEncodeBarKey(sym("-"), false, false, false, false); string(got) != "-" {
		t.Fatalf("sym('-') = %q", got)
	}
	if got := MTermParityEncodeBarKey(sym("-"), true, false, false, false); !bytes.Equal(got, ApplyModifiers('-', true, false)) {
		t.Fatalf("Ctrl+'-' = %q", got)
	}
	if got := MTermParityEncodeBarKey(sym("_"), true, false, false, false); !bytes.Equal(got, []byte{0x1f}) {
		t.Fatalf("Ctrl+'_' = %q", got)
	}
	if got := MTermParityEncodeBarKey(sym("["), true, false, false, false); !bytes.Equal(got, []byte{0x1b}) {
		t.Fatalf("Ctrl+'[' = %q", got)
	}
	if got := MTermParityEncodeBarKey(sym("|"), false, true, false, false); string(got) != "\x1b|" {
		t.Fatalf("Alt+'|' = %q", got)
	}
	if got := MTermParityEncodeBarKey(sym("\""), false, false, false, false); !bytes.Equal(got, []byte{'"'}) {
		t.Fatalf("sym('\"') = %q", got)
	}
	if got := MTermParityEncodeBarKey(sym("|"), false, false, true, false); string(got) != "|" {
		t.Fatalf("super-only sym('|') = %q", got)
	}
	if got := MTermParityEncodeBarKey(it(MTermParityKeyPaste), true, true, true, true); got != nil || len(got) != 0 {
		t.Fatalf("Paste encoder must return nil, got %q", got)
	}

	now := time.Unix(1700000000, 0)

	m := MTermParityNewStickyMachine()
	m.Toggle(MTermParityModCtrl, now)
	if out, next := mtermParityProcessWebInput(m, []byte("c")); string(out) != "\x03" || next.Ctrl != MTermParityInactive {
		t.Fatalf("armed Ctrl + c: out=%q next=%+v", out, next)
	}

	m = MTermParityNewStickyMachine()
	m.Toggle(MTermParityModCtrl, now)
	m.Toggle(MTermParityModCtrl, now.Add(50*time.Millisecond))
	if out, next := mtermParityProcessWebInput(m, []byte("c")); string(out) != "\x03" || next.Ctrl != MTermParityLocked {
		t.Fatalf("locked Ctrl + c: out=%q next=%+v", out, next)
	}
	if out, next := mtermParityProcessWebInput(m, []byte{0x03}); string(out) != "\x03" || next.Ctrl != MTermParityLocked {
		t.Fatalf("locked Ctrl + raw 0x03 (no double Ctrl): out=%q next=%+v", out, next)
	}

	m = MTermParityNewStickyMachine()
	m.Toggle(MTermParityModAlt, now)
	if out, next := mtermParityProcessWebInput(m, []byte("\x1bb")); string(out) != "\x1bb" || next.Alt != MTermParityInactive {
		t.Fatalf("armed Alt + ESC-b: out=%q next=%+v", out, next)
	}

	m = MTermParityNewStickyMachine()
	m.Toggle(MTermParityModCtrl, now)
	if out, next := mtermParityProcessWebInput(m, []byte("\r")); string(out) != "\r" || next.Ctrl != MTermParityInactive {
		t.Fatalf("armed Ctrl + CR: out=%q next=%+v", out, next)
	}

	m = MTermParityNewStickyMachine()
	m.Toggle(MTermParityModCtrl, now)
	if out, next := mtermParityProcessWebInput(m, []byte("nihao")); string(out) != "nihao" || next.Ctrl != MTermParityInactive {
		t.Fatalf("armed Ctrl + multi-rune IME: out=%q next=%+v", out, next)
	}

	m = MTermParityNewStickyMachine()
	m.Toggle(MTermParityModCtrl, now)
	if out, next := mtermParityProcessWebInput(m, nil); out != nil || next.Ctrl != MTermParityArmed || m.Snapshot().Ctrl != MTermParityArmed {
		t.Fatalf("empty raw must not consume: out=%v next=%+v snap=%+v", out, next, m.Snapshot())
	}
}

func TestMTermParityAppCursorScannerAndDECCKM(t *testing.T) {
	up := MTermParityBarItem{Kind: MTermParityKeyArrowUp}
	var scan mtermParityAppCursorScanner
	if scan.Enabled() {
		t.Fatal("scanner starts enabled")
	}
	scan.Feed([]byte("\x1b[?"))
	if scan.Enabled() {
		t.Fatal("enabled before final byte")
	}
	scan.Feed([]byte("1h"))
	if !scan.Enabled() {
		t.Fatal("?1h across chunks must enable")
	}
	scan.Feed([]byte("\x1b[?1l"))
	if scan.Enabled() {
		t.Fatal("?1l must disable")
	}
	scan.Feed([]byte("\x1b[?2004;1h"))
	if !scan.Enabled() {
		t.Fatal("multi-param ?2004;1h must enable")
	}
	scan.Feed([]byte("\x1b]0;?1l\x07"))
	if !scan.Enabled() {
		t.Fatal("OSC payload must not disable DECCKM")
	}
	scan.Feed([]byte("\x1bP1$r?1l\x1b\\"))
	if !scan.Enabled() {
		t.Fatal("DCS payload must not disable DECCKM")
	}

	if got := MTermParityEncodeBarKey(up, false, false, false, scan.Enabled()); string(got) != "\x1bOA" {
		t.Fatalf("DECCKM on Up = %q, want \\x1bOA", got)
	}
	scan.Feed([]byte("\x1b[?1l"))
	if got := MTermParityEncodeBarKey(up, false, false, false, scan.Enabled()); string(got) != "\x1b[A" {
		t.Fatalf("DECCKM off Up = %q, want \\x1b[A", got)
	}
}

func TestMTermParityKeyBarClicksAndStickyLock(t *testing.T) {
	sticky := MTermParityNewStickyMachine()
	sig := ui.NewSignal(sticky.Snapshot())
	nowVal := time.Unix(1700000000, 0)
	var sent [][]byte
	pasteCalls := 0
	dis := false
	appCur := false
	tt := ui.NewTester(func() {
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Grow(1))
				MTermParityKeyBar(MTermParityKeyBarOptions{
					Sticky: sticky, StickySignal: sig,
					Now:       func() time.Time { return nowVal },
					AppCursor: func() bool { return appCur },
					Disabled:  func() bool { return dis },
					Locale:    func() i18n.Locale { return i18n.LocaleEN },
					OnSend:    func(b []byte) { sent = append(sent, append([]byte(nil), b...)) },
					OnPaste:   func() { pasteCalls++ },
				})
			})
		})
	}, 1000, 200)
	defer tt.Close()
	tt.Frame()

	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %s: %v; texts=%v", label, err, tt.Texts())
		}
		tt.Frame()
	}
	lastSent := func() string {
		if len(sent) == 0 {
			return ""
		}
		return string(sent[len(sent)-1])
	}

	click("Control")
	if len(sent) != 0 || sig.Peek().Ctrl != MTermParityArmed {
		t.Fatalf("step 1: sent=%d ctrl=%v", len(sent), sig.Peek().Ctrl)
	}
	click("Up Arrow")
	if lastSent() != "\x1b[1;5A" || sig.Peek().Ctrl != MTermParityInactive {
		t.Fatalf("step 2: last=%q ctrl=%v", lastSent(), sig.Peek().Ctrl)
	}

	nowVal = nowVal.Add(time.Second)
	click("Control")
	nowVal = nowVal.Add(100 * time.Millisecond)
	click("Control")
	if sig.Peek().Ctrl != MTermParityLocked {
		t.Fatalf("expected locked Ctrl, got %v", sig.Peek().Ctrl)
	}
	click("Up Arrow")
	if lastSent() != "\x1b[1;5A" || sig.Peek().Ctrl != MTermParityLocked {
		t.Fatalf("step 3 locked Up: last=%q ctrl=%v", lastSent(), sig.Peek().Ctrl)
	}

	appCur = true
	click("Up Arrow")
	if lastSent() != "\x1b[1;5A" {
		t.Fatalf("step 4 modified arrow with appCursor must stay CSI: %q", lastSent())
	}
	click("Control")
	click("Up Arrow")
	if lastSent() != "\x1bOA" {
		t.Fatalf("step 4 unmodified arrow with appCursor must be SS3: %q", lastSent())
	}
	appCur = false

	nowVal = nowVal.Add(time.Second)
	click("Control")
	click("Paste")
	if pasteCalls != 1 || sig.Peek().Ctrl != MTermParityInactive {
		t.Fatalf("step 5a paste consumption: pasteCalls=%d ctrl=%v", pasteCalls, sig.Peek().Ctrl)
	}
	nowVal = nowVal.Add(time.Second)
	click("Control")
	nowVal = nowVal.Add(50 * time.Millisecond)
	click("Control")
	click("Paste")
	if pasteCalls != 2 || sig.Peek().Ctrl != MTermParityLocked {
		t.Fatalf("step 5b locked paste: pasteCalls=%d ctrl=%v", pasteCalls, sig.Peek().Ctrl)
	}
	click("Control")
	if sig.Peek().Ctrl != MTermParityInactive {
		t.Fatalf("Ctrl not released after Paste test: %v", sig.Peek().Ctrl)
	}

	click("Option")
	click("~")
	if lastSent() != "\x1b~" {
		t.Fatalf("step 6 Option + ~: %q", lastSent())
	}
	click("Command")
	if sig.Peek().Command != MTermParityArmed {
		t.Fatalf("step 6 Command not armed: %+v", sig.Peek())
	}

	dis = true
	sentBefore := len(sent)
	pasteBefore := pasteCalls
	snapBefore := sticky.Snapshot()
	click("Control")
	click("Up Arrow")
	click("Paste")
	if len(sent) != sentBefore || pasteCalls != pasteBefore || sticky.Snapshot() != snapBefore {
		t.Fatalf("step 7 disabled bar must not send or consume: sent=%d/%d paste=%d/%d snap=%+v/%+v",
			len(sent), sentBefore, pasteCalls, pasteBefore, sticky.Snapshot(), snapBefore)
	}
	dis = false

	if u, st := tt.Untracked(), tt.StaticEffects(); len(u)+len(st) > 0 {
		t.Fatalf("reactive discipline: untracked=%v static=%v", u, st)
	}
}

func TestMTermParityKeyBarGeometryAndKeyboardInsets(t *testing.T) {
	sticky := MTermParityNewStickyMachine()
	sig := ui.NewSignal(sticky.Snapshot())
	tt := ui.NewTester(func() {
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Grow(1))
				MTermParityKeyBar(MTermParityKeyBarOptions{
					Sticky:       sticky,
					StickySignal: sig,
					Locale:       func() i18n.Locale { return i18n.LocaleEN },
				})
			})
		})
	}, 390, 844)
	defer tt.Close()
	tt.SetInsets(47, 0, 34, 0)
	tt.Frame()

	items := MTermParityDefaultItems()
	type chipPos struct {
		idx int
		r   ui.Rect
	}
	collect := func() []chipPos {
		var out []chipPos
		for i, item := range items {
			if item.Kind == MTermParityKeyDivider {
				continue
			}
			label := mtermParityChipLabel(item, i18n.LocaleEN)
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("chip %q not found", label)
			}
			out = append(out, chipPos{idx: i, r: r})
		}
		return out
	}
	sortByX := func(ps []chipPos) {
		for i := 1; i < len(ps); i++ {
			for j := i; j > 0 && ps[j].r.X < ps[j-1].r.X; j-- {
				ps[j], ps[j-1] = ps[j-1], ps[j]
			}
		}
	}

	ps := collect()
	sortByX(ps)
	chipY := ps[0].r.Y
	for _, p := range ps {
		if math.Abs(float64(p.r.W-36)) >= 0.5 || math.Abs(float64(p.r.H-36)) >= 0.5 {
			t.Fatalf("chip idx %d rect = %+v, want 36x36", p.idx, p.r)
		}
		if math.Abs(float64(p.r.Y-chipY)) >= 0.5 {
			t.Fatalf("chip idx %d Y=%v differs from %v (not single line)", p.idx, p.r.Y, chipY)
		}
	}
	for i := 1; i < len(ps); i++ {
		gap := ps[i].r.X - (ps[i-1].r.X + ps[i-1].r.W)
		idxDiff := ps[i].idx - ps[i-1].idx
		wantGap := float32(8)
		if idxDiff == 2 {
			wantGap = 22
		} else if idxDiff != 1 {
			t.Fatalf("unexpected adjacent sorted indices %d -> %d", ps[i-1].idx, ps[i].idx)
		}
		if math.Abs(float64(gap-wantGap)) >= 0.5 {
			t.Fatalf("gap between idx %d and %d = %v, want %v", ps[i-1].idx, ps[i].idx, gap, wantGap)
		}
	}
	barBottom := chipY - 8 + 52
	if math.Abs(float64(barBottom-(844-34))) >= 1 {
		t.Fatalf("keyboard down barBottom = %v, want 810", barBottom)
	}
	escR, ok := tt.Find("Escape")
	if !ok || math.Abs(float64(escR.X-10)) >= 0.5 {
		t.Fatalf("Escape X = %v (ok=%v), want 10", escR.X, ok)
	}

	tt.SetInsets(47, 0, 336, 0)
	tt.Frame()
	esc2, ok := tt.Find("Escape")
	if !ok {
		t.Fatal("Escape missing after keyboard up")
	}
	paste2, ok := tt.Find("Paste")
	if !ok {
		t.Fatal("Paste missing after keyboard up")
	}
	if math.Abs(float64(paste2.Y-esc2.Y)) >= 0.5 {
		t.Fatalf("Paste Y %v differs from Escape Y %v after keyboard inset", paste2.Y, esc2.Y)
	}
	barBottomUp := esc2.Y - 8 + 52
	if math.Abs(float64(barBottomUp-(844-336))) >= 1 {
		t.Fatalf("keyboard up barBottom = %v, want 508", barBottomUp)
	}
	ps2 := collect()
	for _, p := range ps2 {
		if math.Abs(float64(p.r.H-36)) >= 0.5 || math.Abs(float64(p.r.Y-esc2.Y)) >= 0.5 {
			t.Fatalf("chip %d moved off single row after keyboard up: %+v vs Y=%v", p.idx, p.r, esc2.Y)
		}
	}

	if u, st := tt.Untracked(), tt.StaticEffects(); len(u)+len(st) > 0 {
		t.Fatalf("reactive discipline: untracked=%v static=%v", u, st)
	}
}

func TestMTermParitySessionSubtitleTable(t *testing.T) {
	mk := func(addr, port, user string) domain.Machine {
		m := domain.Machine{RemoteAddress: addr, RemotePort: port, Attachment: map[string]string{}}
		if user != "" {
			m.SetUsername(user)
		}
		return m
	}
	cases := []struct {
		name string
		m    domain.Machine
		idU  string
		loc  bool
		want string
	}{
		{"machine root port 22", mk("192.0.2.1", "22", "root"), "", false, "root@192.0.2.1"},
		{"identity fallback custom port", mk("192.0.2.1", "2222", ""), "deploy", false, "deploy@192.0.2.1:2222"},
		{"machine overrides identity", mk("192.0.2.1", "2222", "admin"), "deploy", false, "admin@192.0.2.1:2222"},
		{"empty port defaults 22", mk("192.0.2.1", "", "root"), "", false, "root@192.0.2.1"},
		{"padded port 22 omitted", mk("192.0.2.1", " 22 ", "root"), "", false, "root@192.0.2.1"},
		{"default user when no username", mk("192.0.2.1", "22", ""), "", false, "root@192.0.2.1"},
		{"local tab empty", mk("192.0.2.1", "22", "root"), "", true, ""},
		{"empty address empty", mk("", "22", "root"), "", false, ""},
	}
	for _, tc := range cases {
		if got := mtermParitySessionSubtitle(tc.m, tc.idU, tc.loc); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
