//go:build (darwin && !ios) || (linux && !android) || windows

package terminal

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	pluginterm "github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// desktopGhosttyRenderer wraps MyGo's Ghostty GPU terminal plugin for desktop OSes.
type desktopGhosttyRenderer struct {
	term              *pluginterm.Terminal
	once              sync.Once
	clipboard         desktopClipboard
	setClipboardWrite func(bool)

	fontMu      sync.Mutex
	lastFont    pluginterm.Font
	hasLastFont bool
}

// tamigoTerminalTheme builds Tamigo's default Ghostty palette using concrete
// sRGB colors. plugins/terminal pushes VT colors (Foreground, Background,
// Cursor, Palette) via raw Color.R/G/B without resolving style.LightDark or
// style.Palette tokens; keeping every field concrete avoids blacked-out ANSI
// colors and stays independent of painter internals.
func tamigoTerminalTheme(dark bool) *pluginterm.Theme {
	bg := s.Hex("#16171A")
	if dark {
		bg = s.Hex("#121316")
	}
	return &pluginterm.Theme{
		Foreground: theme.CTerminalFg,
		Background: bg,
		Cursor:     theme.CTerminalCursor,
		CursorText: bg,
		Selection:  s.RGBA(0x85, 0x83, 0xFF, 0.35),
		Palette: [16]s.Color{
			s.Hex("#2E3138"),      // 0 black (distinct from dark terminal background)
			theme.CTerminalRed,    // 1 red
			theme.CTerminalGreen,  // 2 green
			theme.CTerminalYellow, // 3 yellow
			theme.CTerminalBlue,   // 4 blue
			s.Hex("#9B8CFF"),      // 5 magenta (indigo-violet)
			s.Hex("#56C7E8"),      // 6 cyan
			theme.CTerminalFg,     // 7 white
			theme.CTerminalMuted,  // 8 bright black
			s.Hex("#FF948C"),      // 9 bright red
			s.Hex("#7BE09B"),      // 10 bright green
			s.Hex("#F3D382"),      // 11 bright yellow
			s.Hex("#99C9FF"),      // 12 bright blue
			theme.CTerminalCursor, // 13 bright magenta
			s.Hex("#82DCF5"),      // 14 bright cyan
			theme.COnAccent,       // 15 bright white
		},
	}
}

func resolveTerminalThemes(themeName string) (light, dark *pluginterm.Theme) {
	switch strings.ToLower(strings.TrimSpace(themeName)) {
	case "", "tamigo":
		return tamigoTerminalTheme(false), tamigoTerminalTheme(true)
	case "auto", "system":
		// Returning nil, nil instructs MyGo's Ghostty view to follow the window's
		// light/dark appearance automatically via LightTheme / DarkTheme.
		return nil, nil
	case "dark":
		t := pluginterm.DarkTheme()
		return t, t
	case "light":
		t := pluginterm.LightTheme()
		return t, t
	default:
		if th, err := pluginterm.GhosttyTheme(strings.TrimSpace(themeName)); err == nil && th != nil {
			return th, th
		}
		return tamigoTerminalTheme(false), tamigoTerminalTheme(true)
	}
}

func resolveCursorStyle(style domain.TerminalCursorStyle) pluginterm.CursorStyle {
	switch style {
	case domain.TerminalCursorBar:
		return pluginterm.CursorBar
	case domain.TerminalCursorUnderline:
		return pluginterm.CursorUnderline
	default:
		return pluginterm.CursorBlock
	}
}

func resolveCopyOnSelect(enabled bool) pluginterm.CopyOnSelect {
	if enabled {
		return pluginterm.CopyOnSelectClipboard
	}
	return pluginterm.CopyOnSelectNone
}

func resolveRightClick(action string) pluginterm.RightClickAction {
	switch action {
	case "paste":
		return pluginterm.RightClickPaste
	case "copy":
		return pluginterm.RightClickCopy
	case "copy-or-paste":
		return pluginterm.RightClickCopyOrPaste
	case "ignore":
		return pluginterm.RightClickIgnore
	default:
		return pluginterm.RightClickContextMenu
	}
}

func resolvePaddingColor(name string) pluginterm.PaddingColor {
	switch name {
	case "extend":
		return pluginterm.PaddingExtend
	case "extend-always":
		return pluginterm.PaddingExtendAlways
	default:
		return pluginterm.PaddingBackground
	}
}

func buildTerminalFont(prefs domain.Preferences) pluginterm.Font {
	cfg := parseTerminalGhosttyConfig(prefs.GhosttyConfig)
	size := prefs.TerminalFontSize
	if size <= 0 {
		size = 13
	}
	if size < 8 {
		size = 8
	}
	if size > 48 {
		size = 48
	}
	return pluginterm.Font{
		Family:     cfg.fontFamily,
		Size:       float32(size),
		Features:   append([]string(nil), cfg.fontFeatures...),
		CellWidth:  cfg.cellWidth,
		LineHeight: cfg.lineHeight,
	}
}

func sameTerminalFont(a, b pluginterm.Font) bool {
	return a.Family == b.Family &&
		a.Size == b.Size &&
		a.Weight == b.Weight &&
		a.CellWidth == b.CellWidth &&
		a.LineHeight == b.LineHeight &&
		a.Thicken == b.Thicken &&
		slices.Equal(a.Features, b.Features)
}

func applyColorOverrides(base *pluginterm.Theme, o terminalColorOverrides, opacity float32) *pluginterm.Theme {
	if base == nil {
		return nil
	}
	cp := *base
	if o.foreground != nil {
		cp.Foreground = *o.foreground
	}
	if o.background != nil {
		cp.Background = *o.background
	}
	if o.cursor != nil {
		cp.Cursor = *o.cursor
	}
	if o.cursorText != nil {
		cp.CursorText = *o.cursorText
	}
	if o.selection != nil {
		cp.Selection = *o.selection
	}
	if o.selectionText != nil {
		cp.SelectionText = *o.selectionText
	}
	for i := 0; i < 16; i++ {
		if o.hasPalette[i] {
			cp.Palette[i] = o.palette[i]
		}
	}
	if opacity > 0 && opacity < 1 {
		bg := cp.Background
		bg.A = uint8(math.Round(float64(bg.A) * float64(opacity)))
		cp.Background = bg
	}
	return &cp
}

func resolveConfigThemes(cfg terminalGhosttyExtra) (light, dark *pluginterm.Theme) {
	light, dark = resolveTerminalThemes(cfg.base.Theme)
	if light == nil && dark == nil {
		// Keep theme=auto following window appearance unless colors or opacity
		// explicitly override something.
		if !cfg.colors.any() && cfg.backgroundOpacity >= 1 {
			return nil, nil
		}
		return applyColorOverrides(pluginterm.LightTheme(), cfg.colors, cfg.backgroundOpacity),
			applyColorOverrides(pluginterm.DarkTheme(), cfg.colors, cfg.backgroundOpacity)
	}
	return applyColorOverrides(light, cfg.colors, cfg.backgroundOpacity),
		applyColorOverrides(dark, cfg.colors, cfg.backgroundOpacity)
}

func buildDesktopTerminalOptions(conn PTYConn, cb RendererCallbacks) pluginterm.Options {
	cfg := parseTerminalGhosttyConfig(cb.Prefs.GhosttyConfig)
	gs := cfg.base
	lightTheme, darkTheme := resolveConfigThemes(cfg)

	padding := pluginterm.Padding{X: 6, Y: 4}
	if cfg.paddingX > 0 {
		padding.X = cfg.paddingX
	}
	if cfg.paddingY > 0 {
		padding.Y = cfg.paddingY
	}
	scrollMult := pluginterm.ScrollMultiplier{}
	if cfg.scrollMultiplier > 0 {
		scrollMult = pluginterm.ScrollMultiplier{Precision: cfg.scrollMultiplier, Discrete: 3 * cfg.scrollMultiplier}
	}

	opts := pluginterm.Options{
		Conn:             conn,
		ShellIntegration: cb.Local,
		Font:             buildTerminalFont(cb.Prefs),
		Theme:            lightTheme,
		DarkTheme:        darkTheme,
		Cursor:           resolveCursorStyle(gs.CursorStyle),
		NoBlink:          !cfg.cursorBlink,
		MinimumContrast:  gs.MinimumContrast,
		OptionAsAlt:      gs.OptionAsAlt,
		CopyOnSelect:     resolveCopyOnSelect(gs.CopyOnSelect),
		RightClick:       resolveRightClick(cfg.rightClick),
		// OSC 52 clipboard guard: strictly deny silent reads; deny writes by default
		// unless explicitly enabled by the user in Terminal settings.
		NoClipboardWrite: !gs.AllowClipboardWrite,
		ClipboardRead:    pluginterm.ClipboardDeny,
		MiddleClickPaste: cfg.middleClickPaste,
		Transparent:      cfg.backgroundOpacity < 1,
		Padding:          padding,
		PaddingColor:     resolvePaddingColor(cfg.paddingColor),
		ScrollMultiplier: scrollMult,
		Scrollback:       cfg.scrollback,
		ImageLimit:       cfg.imageLimit,
		OnDirChange: func(dir string) {
			if cb.OnDirChange != nil {
				cb.OnDirChange(dir)
			}
		},
		OnTitle: func(title string) {
			if cb.OnTitle != nil {
				cb.OnTitle(title)
			}
		},
		OnExit: func(code int) {
			if cb.OnExit != nil {
				cb.OnExit(code)
			}
		},
	}
	if cb.OnSearch != nil {
		opts.OnSearch = func(st pluginterm.SearchStatus) {
			cb.OnSearch(TerminalSearchStatus{
				Text:      st.Text,
				Total:     st.Total,
				Selected:  st.Selected,
				Searching: st.Searching,
			})
		}
	}
	if cb.OnZoom != nil {
		opts.OnZoom = func(z pluginterm.Zoom) bool {
			cb.OnZoom(z.Steps, z.Reset)
			return true
		}
	}
	if cb.ContextMenu != nil {
		opts.ContextMenu = func(m *ui.Menu) {
			m.Separator()
			cb.ContextMenu(m)
		}
	}
	return opts
}

// newPlatformRenderer constructs a Ghostty GPU terminal view attached to conn
// (or a native local shell PTY when cb.Local is true), wired with OSC 7
// working-directory tracking, Ghostty theme/cursor preferences, and strict
// OSC 52 clipboard guards.
func newPlatformRenderer(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
	if conn == nil && !cb.Local {
		return nil, fmt.Errorf("terminal: PTY connection must not be nil")
	}

	opts := buildDesktopTerminalOptions(conn, cb)
	r := &desktopGhosttyRenderer{
		lastFont:    opts.Font,
		hasLastFont: true,
	}
	r.clipboard.chinese = cb.Prefs.Locale == "zh-CN"
	r.clipboard.setProtectionDisabled(!parseTerminalGhosttyConfig(cb.Prefs.GhosttyConfig).pasteProtection)
	opts.OnPaste = r.clipboard.onPaste
	onExit := opts.OnExit
	opts.OnExit = func(code int) {
		r.clipboard.stop()
		onExit(code)
	}
	if conn != nil {
		ready := make(chan struct{})
		defer close(ready)
		opts.Conn = desktopStartupConn{conn, ready}
	}
	term, err := pluginterm.New(opts)
	if err != nil {
		return nil, fmt.Errorf("terminal: init Ghostty view: %w", err)
	}
	r.term = term
	r.setClipboardWrite = observeBlockedWrites(term, r.clipboard.blocked)
	return r, nil
}

func (r *desktopGhosttyRenderer) Render() ui.Element {
	el := pluginterm.View(r.term).Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1))
	el.Focus()
	r.clipboard.render(r.term.Paste)
	return el
}

func (r *desktopGhosttyRenderer) Write(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	r.term.Send(data)
	return nil
}

// PasteText pastes text through Ghostty's native paste encoding (bracketed paste
// / Kitty clipboard), with Tamigo's risky-paste confirmation in front.
func (r *desktopGhosttyRenderer) PasteText(text string) error {
	if text == "" || r.term == nil {
		return nil
	}
	if r.clipboard.requestPaste(text) {
		return nil
	}
	r.term.Paste(text)
	return nil
}

func (r *desktopGhosttyRenderer) Search(text string) {
	if r.term != nil {
		r.term.Search(text)
	}
}

func (r *desktopGhosttyRenderer) SearchNext() {
	if r.term != nil {
		r.term.SearchNext()
	}
}

func (r *desktopGhosttyRenderer) SearchPrevious() {
	if r.term != nil {
		r.term.SearchPrevious()
	}
}

func (r *desktopGhosttyRenderer) EndSearch() {
	if r.term != nil {
		r.term.EndSearch()
	}
}

func (r *desktopGhosttyRenderer) SearchStatus() TerminalSearchStatus {
	if r.term == nil {
		return TerminalSearchStatus{}
	}
	st := r.term.SearchStatus()
	return TerminalSearchStatus{
		Text:      st.Text,
		Total:     st.Total,
		Selected:  st.Selected,
		Searching: st.Searching,
	}
}

func (r *desktopGhosttyRenderer) applyFont(f pluginterm.Font) {
	if r.term == nil {
		return
	}
	r.fontMu.Lock()
	if r.hasLastFont && sameTerminalFont(r.lastFont, f) {
		r.fontMu.Unlock()
		return
	}
	r.lastFont = f
	r.lastFont.Features = append([]string(nil), f.Features...)
	r.hasLastFont = true
	r.fontMu.Unlock()
	r.term.SetFont(f)
}

func (r *desktopGhosttyRenderer) Resize(cols, rows int) error {
	if r.term == nil {
		return nil
	}
	if cols <= 0 || rows <= 0 {
		return fmt.Errorf("terminal: invalid size %dx%d", cols, rows)
	}
	r.term.Resize(cols, rows)
	return nil
}

func (r *desktopGhosttyRenderer) SetFontSize(size float32) {
	if r.term == nil || size <= 0 {
		return
	}
	r.fontMu.Lock()
	f := r.lastFont
	if !r.hasLastFont {
		f = pluginterm.Font{Size: size}
	} else {
		f.Size = size
	}
	r.fontMu.Unlock()
	r.applyFont(f)
}

func (r *desktopGhosttyRenderer) ApplyPreferences(prefs domain.Preferences) {
	if r.term == nil {
		return
	}
	cfg := parseTerminalGhosttyConfig(prefs.GhosttyConfig)
	gs := cfg.base
	r.applyFont(buildTerminalFont(prefs))
	lightTheme, darkTheme := resolveConfigThemes(cfg)
	r.term.SetTheme(lightTheme, darkTheme)
	r.term.SetMinimumContrast(gs.MinimumContrast)
	r.term.SetCopyOnSelect(resolveCopyOnSelect(gs.CopyOnSelect))
	r.term.SetRightClick(resolveRightClick(cfg.rightClick))
	scrollMult := pluginterm.ScrollMultiplier{}
	if cfg.scrollMultiplier > 0 {
		scrollMult = pluginterm.ScrollMultiplier{Precision: cfg.scrollMultiplier, Discrete: 3 * cfg.scrollMultiplier}
	}
	r.term.SetScrollMultiplier(scrollMult)
	r.clipboard.setProtectionDisabled(!cfg.pasteProtection)
	r.clipboard.chinese = prefs.Locale == "zh-CN"
	if r.setClipboardWrite != nil {
		r.setClipboardWrite(gs.AllowClipboardWrite)
		if gs.AllowClipboardWrite {
			r.clipboard.dismiss(false)
		}
	}
}

func (r *desktopGhosttyRenderer) Close() error {
	var err error
	r.once.Do(func() {
		r.clipboard.stop()
		if r.term != nil {
			err = r.term.Close()
		}
	})
	return err
}
