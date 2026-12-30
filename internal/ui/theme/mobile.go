package theme

import (
	"sync"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Phone metrics. Desktop measurements stay in tokens.go; every shared
// component switches to these through Compact with a single binding.
const (
	TouchTarget      float32 = 44 // smallest box a finger is asked to hit
	TouchSmallHeight float32 = 36 // drawn height of secondary actions (slop makes it 44)
	touchSlop                = (TouchTarget - TouchSmallHeight) / 2

	MobileBarHeight      float32 = 52
	MobileBarShortHeight float32 = 46
	MobileFieldHeight    float32 = 44

	// ShortViewport is the height below which a wide window is a phone held
	// sideways rather than a small desktop window (WindowMinHeight is 640).
	ShortViewport float32 = 480
	// phoneLandscapeMax is the widest phone held sideways.
	phoneLandscapeMax float32 = 1000

	// keyboardInset is the bottom inset above which the soft keyboard shows;
	// a home indicator or navigation bar alone stays well under it.
	keyboardInset float32 = 120
)

// IsCompactSize reports whether a window uses the phone layout: a narrow one,
// or a phone held sideways, which is wide but very short.
func IsCompactSize(size ui.Size) bool {
	return IsCompact(size.Width) || IsShortSize(size)
}

// IsShortSize reports whether size is a phone held sideways, where vertical
// room is the scarce one.
func IsShortSize(size ui.Size) bool {
	return size.Width > 0 && size.Width < phoneLandscapeMax && size.Height > 0 && size.Height < ShortViewport
}

// Compact reports, reactively, whether the current window uses the phone layout.
func Compact() bool { return IsCompactSize(ui.Current().Size().Get()) }

// ShortWindow reports, reactively, whether the current window is a phone held sideways.
func ShortWindow() bool { return IsShortSize(ui.Current().Size().Get()) }

// KeyboardShown reports, reactively, whether the soft keyboard is up.
func KeyboardShown() bool { return ui.Current().SafeArea().Get().Bottom > keyboardInset }

// SafeAreaPadding keeps a dialog's content clear of the system bars and the
// keyboard, with extra on every side. The window's root does so by itself,
// but dialogs are laid out over the whole window.
func SafeAreaPadding(extra float32) s.Attr {
	safe := func() ui.Insets { return ui.Current().SafeArea().Get() }
	return s.Of(
		s.PaddingTop(func() float32 { return safe().Top + extra }),
		s.PaddingRight(func() float32 { return safe().Right + extra }),
		s.PaddingBottom(func() float32 { return safe().Bottom + extra }),
		s.PaddingLeft(func() float32 { return safe().Left + extra }),
	)
}

// SheetBackdrop centers a dialog with a desktop margin or the phone's live
// safe-area insets. Only compact windows subscribe to inset changes.
func SheetBackdrop(compact func() bool, margin float32) s.Attr {
	insets := func() ui.Insets {
		if compact() {
			return ui.Current().SafeArea().Get()
		}
		return ui.Insets{Top: margin, Bottom: margin, Left: margin, Right: margin}
	}
	return s.Of(s.Background(CScrim), s.Align(s.Center), s.Justify(s.Center),
		s.PaddingTop(func() float32 { return insets().Top }),
		s.PaddingBottom(func() float32 { return insets().Bottom }),
		s.PaddingLeft(func() float32 { return insets().Left }),
		s.PaddingRight(func() float32 { return insets().Right }),
	)
}

// SheetSize fills a compact window and otherwise uses the desktop dimension.
func SheetSize(compact func() bool, desktop s.Length) func() s.Length {
	return func() s.Length {
		if compact() {
			return s.Fill
		}
		return desktop
	}
}

// BackNav is where a pushed phone page goes back to.
type BackNav struct {
	Label func() string
	Go    func()
	Plain func() bool
}

type mobileChrome struct {
	nav         BackNav
	visible     func() bool
	glass       func() bool
	bottomInset func() float32
	policyFn    func() MNavParityHeaderPolicy
	policyGen   int
	innerBack   *BackNav
	innerGen    int
}

type MNavParityNavAction struct {
	Icon    IconName
	Label   func() string
	Enabled func() bool
	OnClick func()
}

type MNavParityHeaderPolicy struct {
	PlainPrimary  bool
	BeforePrimary *MNavParityNavAction
}

func mnavChromeForCurrent() *mobileChrome {
	if v, ok := mobileWindows.Load(ui.Current()); ok {
		return v.(*mobileChrome)
	}
	return nil
}

func MNavParityProvideHeaderPolicy(fn func() MNavParityHeaderPolicy) {
	shell := mnavChromeForCurrent()
	if shell == nil {
		return
	}
	shell.policyGen++
	myGen := shell.policyGen
	shell.policyFn = fn
	ui.OnCleanup(func() {
		if shell.policyGen == myGen {
			shell.policyFn = nil
		}
	})
}

func MNavParityCurrentPolicy() MNavParityHeaderPolicy {
	shell := mnavChromeForCurrent()
	if shell != nil && shell.policyFn != nil {
		return shell.policyFn()
	}
	return MNavParityHeaderPolicy{}
}

func MNavParityInnerBack() (BackNav, bool) {
	shell := mnavChromeForCurrent()
	if shell != nil && shell.innerBack != nil {
		return *shell.innerBack, true
	}
	return BackNav{}, false
}

func mnavParityPublishInnerBack(back *BackNav) {
	if back == nil {
		return
	}
	shell := mnavChromeForCurrent()
	if shell == nil {
		return
	}
	shell.innerGen++
	myGen := shell.innerGen
	b := *back
	shell.innerBack = &b
	ui.OnCleanup(func() {
		if shell.innerGen == myGen {
			shell.innerBack = nil
		}
	})
}

var mobileWindows sync.Map // *ui.Context -> *mobileChrome

// ProvideMobileChrome shares the current window's back target, material
// preference and floating navigation inset with its pages.
func ProvideMobileChrome(nav BackNav, visible, glassOn func() bool, bottomInset func() float32) {
	key := ui.Current()
	mine := &mobileChrome{nav: nav, visible: visible, glass: glassOn, bottomInset: bottomInset}
	mobileWindows.Store(key, mine)
	ui.OnCleanup(func() { mobileWindows.CompareAndDelete(key, mine) })
}

// GlassAllowed follows live accessibility changes.
func GlassAllowed() bool {
	p := ui.Current().Preferences()
	return !p.ReduceTransparency && !p.HighContrast
}

// MobileGlass is scoped to a particular window, including when the desktop
// shell replaces the phone layout after a resize.
func MobileGlass() bool {
	v, ok := mobileWindows.Load(ui.Current())
	return ok && v.(*mobileChrome).glass()
}

func mobileBodyPadding() float32 {
	if v, ok := mobileWindows.Load(ui.Current()); ok {
		return S6 + v.(*mobileChrome).bottomInset()
	}
	return S6
}

// CompactBar customises a ToolbarSpec's phone header. Zero fields fall back
// to the desktop slots.
type CompactBar struct {
	Scroll       *ui.ScrollState
	Title        func() string
	Subtitle     func() string
	SubtitleMono bool             // 15pt title over 11pt mono subtitle, centered without chevron
	TitleMenu    func(m *ui.Menu) // makes the title a menu button
	Back         *BackNav         // overrides the shell's back target
	Trailing     func()           // replaces Trailing
	Filters      func()           // first row of the scrolling list, below the fixed search field
}

var (
	touchRegular = s.When(Compact, s.Height(TouchTarget), s.PaddingX(18), s.FontSize(15), s.Gap(7))
	touchSmall   = s.When(Compact, s.Height(TouchSmallHeight), s.PaddingX(14), s.FontSize(14), s.Gap(6), s.HitSlopY(touchSlop))
	touchIcon    = s.When(Compact, s.Width(TouchTarget), s.Height(TouchTarget), s.PaddingX(0))
	touchIconSm  = s.When(Compact, s.Width(TouchSmallHeight), s.Height(TouchSmallHeight), s.PaddingX(0), s.HitSlop(touchSlop))
	touchField   = s.When(Compact, s.Height(MobileFieldHeight), s.PaddingX(S3), s.FontSize(16))
	touchGlyph   = s.When(Compact, s.Width(20), s.Height(20))
	touchGlyphSm = s.When(Compact, s.Width(17), s.Height(17))
	touchGlyphXS = s.When(Compact, s.Width(16), s.Height(16))

	// TouchSwitch widens a switch's touch area to a full target on phones.
	TouchSwitch = s.When(Compact, s.HitSlop(10))

	mobileBarStyle = s.Of(
		s.Width(s.Fill),
		s.Shrink(0),
		s.Align(s.Center),
		s.Gap(S1),
		s.PaddingRight(S2),
	)
	mobileTitleBtnStyle = s.Of(
		s.Grow(1),
		s.MinWidth(0),
		s.Height(TouchTarget),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.Start),
		s.Gap(S1),
		s.Radius(RadiusLG),
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.Cursor(s.CursorPointer),
		PressMotion, s.Pressed(s.Background(CFill7)),
	)
	mobileRowStyle = s.Of(
		s.Width(s.Fill),
		s.MinHeight(56),
		s.PaddingX(S4),
		s.PaddingY(S2),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(S3),
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.Cursor(s.CursorPointer),
		PressMotion, s.Pressed(s.Background(CFill7)),
	)
)

// mobileHeader renders a page's phone header: back, title and actions on one
// line, then the full-width search field.
func mobileHeader(spec ToolbarSpec) {
	bar := CompactBar{}
	if spec.Compact != nil {
		bar = *spec.Compact
	}
	back, showBack := bar.Back, func() bool { return true }
	if back == nil {
		if v, ok := mobileWindows.Load(ui.Current()); ok {
			shell := v.(*mobileChrome)
			back, showBack = &shell.nav, shell.visible
		} else {
			showBack = func() bool { return false }
		}
	}
	trailing := spec.Trailing
	if bar.Trailing != nil {
		trailing = bar.Trailing
	}
	// The parent's name shows next to the chevron only where no action
	// competes with the title for the width of a small phone.
	namedBack := trailing == nil && spec.Primary == nil
	collapsed := func() bool { return bar.Scroll != nil && bar.Scroll.Y() > 12 }

	ui.Column().Style(s.Width(s.Fill), s.Shrink(0), SurfaceMotion, s.When(collapsed, s.Background(CSurfaceSolid))).Children(func() {
		ui.Show(func() bool { return bar.Back != nil }, func() {
			ui.Box().Style(s.Width(0), s.Height(0)).Children(func() {
				mnavParityPublishInnerBack(bar.Back)
			})
		})
		ui.Row().Style(
			mobileBarStyle,
			s.Height(func() float32 {
				if ShortWindow() {
					return MobileBarShortHeight
				}
				return MobileBarHeight
			}),
			s.PaddingLeft(func() float32 {
				if back != nil && showBack() {
					return S1
				}
				return S4
			}),
		).Children(func() {
			if back != nil {
				nav := *back
				ui.Show(showBack, func() { mobileBackButton(nav, namedBack) })
			}
			mobileTitle(spec, bar, showBack)
			ui.DynamicOn(MNavParityCurrentPolicy, func(pol MNavParityHeaderPolicy) {
				if trailing != nil {
					ui.Row().Style(s.Align(s.Center), s.Shrink(0)).Children(trailing)
				}
				if na := pol.BeforePrimary; na != nil && na.OnClick != nil {
					enabled := na.Enabled
					if enabled == nil {
						enabled = func() bool { return true }
					}
					ui.Show(enabled, func() {
						ui.ButtonBase().Label(na.Label).Tooltip(na.Label).Style(
							buttonStyleFor(ButtonGhost, ButtonRegular),
							s.Width(ControlHeight),
							s.Height(ControlHeight),
							s.Padding(0),
							s.Shrink(0),
							touchIcon,
						).OnClick(na.OnClick).Children(func() {
							Icon(na.Icon, 14, s.Color{}).Style(touchGlyph)
						})
					})
				}
				if act := spec.Primary; act != nil {
					if pol.PlainPrimary {
						mnavParityPlainPrimary(act)
					} else {
						mobilePrimary(act)
					}
				}
			})
		})
		if spec.Search != nil {
			ui.Box().Style(s.Width(s.Fill), s.PaddingX(S4), s.PaddingBottom(S2)).Children(func() {
				SearchField(spec.Search, searchPrompt(spec), 0)
			})
		}
	})
}

func mobileBackButton(nav BackNav, named bool) {
	label := nav.Label
	if label == nil {
		label = func() string { return "Back" }
	}
	plain := func() bool { return nav.Plain != nil && nav.Plain() }
	btn := ui.ButtonBase().Label(label).Style(
		s.Height(TouchTarget),
		s.MinWidth(TouchTarget),
		s.MaxWidth(150),
		s.PaddingRight(func() float32 {
			if plain() || named {
				return S2
			}
			return 0
		}),
		s.When(plain, s.PaddingX(S2)),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Shrink(0),
		s.Radius(RadiusLG),
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.TextColor(CAccent),
		s.Cursor(s.CursorPointer),
		PressMotion, s.Pressed(s.Background(CFill7)),
	).Children(func() {
		ui.DynamicOn(plain, func(isPlain bool) {
			if isPlain {
				ui.Text(label).Style(s.FontSize(17), s.FontWeight(s.Semibold), s.TextColor(CAccent), s.SingleLine(true))
				return
			}
			Icon(IconChevronLeft, 24, CAccent)
			if named {
				ui.Text(label).Style(s.FontSize(16), s.TextColor(CAccent), s.SingleLine(true), s.MinWidth(0))
			}
		})
	})
	btn.OnClick(nav.Go)
	// Advertise Android Back only for the lifetime of this visible back
	// button. At the root the system should handle Back as usual.
	ui.Shortcut(0, ui.KeyBack, nav.Go)
}

func mnavParityPlainPrimary(act *ToolbarAction) {
	if act.Icon == "" {
		Button(act.Title, ButtonPrimary, act.OnClick)
		return
	}
	btn := ui.ButtonBase().Label(act.Title).Style(
		s.Width(TouchTarget),
		s.Height(TouchTarget),
		s.Shrink(0),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Radius(RadiusLG),
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.TextColor(CAccent),
		s.Cursor(s.CursorPointer),
		PressMotion, s.Pressed(s.Opacity(0.6)),
	).Children(func() {
		Icon(act.Icon, 22, CAccent)
	})
	if act.OnClick != nil {
		btn.OnClick(act.OnClick)
	}
}

func mobileTitle(spec ToolbarSpec, bar CompactBar, pushed func() bool) {
	if bar.Title == nil {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(S2)).Children(func() {
			if spec.Leading != nil {
				spec.Leading()
			}
		})
		return
	}
	text := func() {
		if bar.SubtitleMono {
			ui.Column().Style(s.MinWidth(0), s.Shrink(1), s.Align(s.Center), s.Gap(1)).Children(func() {
				ui.Text(bar.Title).Style(
					s.FontSize(15),
					s.FontWeight(s.Semibold),
					s.TextColor(s.Palette.Text),
					s.SingleLine(true),
					s.MaxWidth(s.Fill),
				)
				if bar.Subtitle != nil {
					ui.Show(func() bool { return bar.Subtitle() != "" }, func() {
						ui.Text(bar.Subtitle).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MaxWidth(s.Fill))
					})
				}
			})
			return
		}
		ui.Column().Style(s.MinWidth(0), s.Shrink(1), s.Align(s.Start)).Children(func() {
			ui.Text(bar.Title).Style(
				s.FontSize(func() float32 {
					if bar.Scroll == nil || ShortWindow() || bar.Subtitle != nil || pushed() {
						return 17
					}
					return 17 + 4*max(0, 1-bar.Scroll.Y()/44)
				}), s.FontWeight(s.Semibold),
				s.TextColor(s.Palette.Text),
				s.SingleLine(true),
				s.MaxWidth(s.Fill),
			)
			if bar.Subtitle != nil {
				ui.Show(func() bool { return bar.Subtitle() != "" }, func() {
					ui.Text(bar.Subtitle).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MaxWidth(s.Fill))
				})
			}
		})
	}
	if bar.TitleMenu == nil {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(text)
		return
	}
	if bar.SubtitleMono {
		ui.ButtonBase().Label(bar.Title).Style(mobileTitleBtnStyle, s.Justify(s.Center)).Menu(MotionMenu(bar.TitleMenu)).Children(func() {
			text()
		})
		return
	}
	ui.ButtonBase().Label(bar.Title).Style(mobileTitleBtnStyle).Menu(MotionMenu(bar.TitleMenu)).Children(func() {
		text()
		Icon(IconChevronDown, 16, s.Palette.TextMuted)
	})
}

// mobilePrimary renders a page's main action as a filled circle, its title
// kept as the accessible name.
func mobilePrimary(act *ToolbarAction) {
	if act.Icon == "" {
		Button(act.Title, ButtonPrimary, act.OnClick)
		return
	}
	btn := ui.ButtonBase().Label(act.Title).Style(
		s.Width(TouchSmallHeight),
		s.Height(TouchSmallHeight),
		s.MarginX(S1),
		s.HitSlop(touchSlop),
		s.Radius(RadiusPill),
		s.Shrink(0),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(CAccentSolid),
		s.TextColor(COnAccent),
		s.Cursor(s.CursorPointer),
		PressMotion, s.Pressed(s.Opacity(0.85)),
	).MaterialFunc(func() ui.Material {
		if MobileGlass() {
			return glass.Glass{Tint: CAccentSolid, Interactive: true}
		}
		return nil
	}).Children(func() { Icon(act.Icon, 20, COnAccent) })
	if act.OnClick != nil {
		btn.OnClick(act.OnClick)
	}
}

// DesktopPageTitle renders a page's large title where the phone header does
// not already show it.
func DesktopPageTitle[T ui.StringValue](title T) {
	ui.Show(func() bool { return !Compact() }, func() { PageTitle(title, "") })
}

// MoreButton renders the "…" button holding a row's or page's secondary
// actions in a menu, a full touch target on phones.
func MoreButton[V ui.StringValue](label V, build func(m *ui.Menu)) ui.Element {
	return ui.ButtonBase().Label(label).Style(
		btnGhostRegular,
		s.Width(ControlHeight),
		s.Padding(0),
		s.Shrink(0),
		touchIcon,
	).Menu(MotionMenu(build)).Children(func() {
		Icon(IconEllipsis, 14, s.Color{}).Style(touchGlyph)
	})
}

// ChipRow renders one line of chips that scrolls sideways, edge to edge,
// instead of wrapping and pushing the content down.
func ChipRow(chips func()) ui.Element {
	return ui.Row().Scrollbars(false).Style(
		s.Width(s.Fill),
		s.Height(TouchTarget),
		s.Shrink(0),
		s.PaddingX(S4),
		s.Align(s.Center),
		s.Gap(S2),
		s.Overflow(s.ScrollX),
	).Children(chips)
}

// Chip renders one choice of a ChipRow.
func Chip[V ui.StringValue](label V, icon IconName, selected func() bool, onClick func()) ui.Element {
	return ui.ButtonBase().Label(label).Style(
		s.Height(TouchSmallHeight),
		s.HitSlopY(touchSlop),
		s.PaddingX(14),
		s.Radius(RadiusPill),
		s.Shrink(0),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(6),
		s.BorderWidth(0),
		s.Cursor(s.CursorPointer),
		SelectionMotion, s.Pressed(s.Opacity(0.80)),
		s.Background(func() s.Color {
			if selected() {
				return CAccentSolid
			}
			if MobileGlass() {
				return s.LightDark(white(.72), white(.10))
			}
			return CFill7
		}),
		s.TextColor(func() s.Color {
			if selected() {
				return COnAccent
			}
			return s.Palette.Text
		}),
	).OnClick(onClick).Children(func() {
		if icon != "" {
			Icon(icon, 16, s.Color{})
		}
		ui.Text(label).Style(s.FontSize(14), s.FontWeight(s.Medium), s.SingleLine(true), s.MaxWidth(200))
	})
}

// ToolSwitch renders the tools of a session as icons, which fit a phone
// header next to the title; their names stay as accessible labels.
func ToolSwitch[T comparable](sel *ui.Signal[T], opts []Option[T]) ui.Element {
	return ui.Row().Style(s.Align(s.Center), s.Shrink(0)).Children(func() {
		for _, opt := range opts {
			isSel := func() bool { return sel.Get() == opt.Value }
			ui.ButtonBase().Label(opt.Label).Style(
				s.Width(TouchTarget),
				s.Height(TouchTarget),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Background(s.Transparent),
				s.BorderWidth(0),
				s.Cursor(s.CursorPointer),
				s.TextColor(func() s.Color {
					if isSel() {
						return CAccent
					}
					return s.Palette.TextMuted
				}),
			).OnClick(func() { sel.Set(opt.Value) }).Children(func() {
				ui.Box().Style(
					s.Width(38),
					s.Height(TouchSmallHeight),
					s.Radius(RadiusLG),
					s.Align(s.Center),
					s.Justify(s.Center),
					SelectionMotion,
					s.Background(func() s.Color {
						if isSel() {
							return CAccentFill
						}
						return s.Transparent
					}),
				).Children(func() { Icon(opt.Icon, 20, s.Color{}) })
			})
		}
	})
}

// MobileRow is one tappable row of a grouped phone list.
type MobileRow struct {
	Icon     IconName
	Step     string // number shown instead of Icon in a guided sequence
	Title    func() string
	Subtitle func() string
	Detail   func() string
	Tone     func() Tone // colours Detail when set
	Trailing func()      // extra content before the chevron
	OnClick  func()
}

// MobileNavRow renders a grouped-list row leading to another page.
func MobileNavRow(row MobileRow) ui.Element {
	btn := ui.ButtonBase().Style(mobileRowStyle).Children(func() {
		if row.Step != "" {
			ui.Box().Style(s.Width(28), s.Height(28), s.Shrink(0), s.Radius(RadiusPill), s.Background(CAccentFill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(row.Step).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(CAccent))
			})
		} else if row.Icon != "" {
			SymbolTile(row.Icon, 32, true)
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Align(s.Start)).Children(func() {
			ui.Text(row.Title).Style(s.FontSize(16), s.TextColor(s.Palette.Text))
			if row.Subtitle != nil {
				ui.Show(func() bool { return row.Subtitle() != "" }, func() {
					ui.Text(row.Subtitle).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
				})
			}
		})
		if row.Detail != nil {
			ui.Show(func() bool { return row.Detail() != "" }, func() {
				ui.Text(row.Detail).Style(s.FontSize(14), FTabular, s.SingleLine(true), s.MaxWidth(140), s.Shrink(0), s.TextColor(func() s.Color {
					if row.Tone == nil {
						return s.Palette.TextMuted
					}
					if t := row.Tone(); t != ToneNeutral {
						return ToneColor(t)
					}
					return s.Palette.TextMuted
				}))
			})
		}
		if row.Trailing != nil {
			ui.Row().Style(s.Align(s.Center), s.Shrink(0)).Children(row.Trailing)
		}
		Icon(IconChevronRight, 16, CInkTertiary)
	})
	if row.OnClick != nil {
		btn.OnClick(row.OnClick)
	}
	return btn
}

// MobileGroup renders rows as one grouped card, with an optional caption
// above and a note below.
func MobileGroup(caption, note string, rows ...func()) ui.Element {
	return ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		if caption != "" {
			ui.Text(caption).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted), s.PaddingX(S4))
		}
		CardChrome(func() { DividedStack(rows...) })
		if note != "" {
			ui.Text(note).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.PaddingX(S4))
		}
	})
}
