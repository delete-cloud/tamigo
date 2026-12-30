package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ToolbarAction describes a toolbar button (typically the primary "+ New" capsule).
type ToolbarAction struct {
	Title   string
	Icon    IconName
	Primary bool
	OnClick func()
}

// ToolbarSpec configures a page's 52pt unified desktop toolbar band (or compact top actions).
type ToolbarSpec struct {
	Leading      func()
	Center       func()
	Trailing     func()
	Primary      *ToolbarAction
	Search       *ui.Signal[string]
	SearchPrompt string
	Compact      *CompactBar // phone header; nil keeps the desktop slots
}

// HasToolbar reports whether any slot in spec is populated.
func (tb ToolbarSpec) HasToolbar() bool {
	return tb.Leading != nil || tb.Center != nil || tb.Trailing != nil || tb.Primary != nil || tb.Search != nil
}

// Toolbar renders Tamio's 52pt draggable unified toolbar band at the top of the
// detail column: leading controls on the left, optional centered server tool
// switcher, and trailing actions + primary capsule + 200pt search field on the right.
//
// On phones it is one header row holding back, title and actions, with the
// search field at full width below.
func Toolbar(spec ToolbarSpec) ui.Element {
	return ui.Column().Style(s.Width(s.Fill), s.Shrink(0)).Children(func() {
		ui.Show(Compact, func() { mobileHeader(spec) }, func() { desktopToolbar(spec) })
	})
}

func searchPrompt(spec ToolbarSpec) string {
	if spec.SearchPrompt == "" {
		return "Search"
	}
	return spec.SearchPrompt
}

var desktopSidebarSlide *ui.Animated

// BindDesktopSidebarSlide connects the desktop shell's sidebar slide animation so
// page toolbars keep leading controls clear of the window controls and the sidebar
// toggle button throughout the slide (Tamio ToolbarLeadingAlignedHost).
func BindDesktopSidebarSlide(slide *ui.Animated) {
	desktopSidebarSlide = slide
}

// DesktopSidebarWidth is the visible span before a newly mounted page
// has its own measurement. Standalone views have no shell sidebar.
func DesktopSidebarWidth() float32 {
	if desktopSidebarSlide == nil {
		return 0
	}
	return SidebarSpan + desktopSidebarSlide.Get()
}

// DesktopSidebarToggleLeft returns the window X of the persistent sidebar toggle
// button in the 52pt desktop toolbar band, right after the window controls.
func DesktopSidebarToggleLeft() float32 {
	left := ui.Current().TitleBar().Get().Left
	if left > 0 {
		return left + S2
	}
	return S4
}

func desktopToolbar(spec ToolbarSpec) ui.Element {
	leadLeft := func() float32 { return S4 }
	if slide := desktopSidebarSlide; slide != nil {
		leadLeft = func() float32 {
			t := (slide.Get() + SidebarSpan) / SidebarSpan
			if t < 0 {
				t = 0
			} else if t > 1 {
				t = 1
			}
			collapsedLead := DesktopSidebarToggleLeft() + ControlHeight + S2
			return collapsedLead*(1-t) + S4*t
		}
	}
	return ui.Row().DragWindow().Style(
		s.Width(s.Fill),
		s.Height(ToolbarBand),
		s.Shrink(0),
		s.PaddingLeft(leadLeft),
		s.PaddingRight(S4),
		s.Align(s.Center),
		s.Gap(S3),
	).Children(func() {
		// Left cluster (takes equal flex weight when Center is present so Center stays centered).
		leftAttrs := []s.Attr{s.Align(s.Center), s.Gap(S2)}
		if spec.Center != nil {
			leftAttrs = append(leftAttrs, s.Grow(1), s.MinWidth(0))
		}
		ui.Row().Style(leftAttrs...).Children(func() {
			if spec.Leading != nil {
				spec.Leading()
			}
		})

		if spec.Center != nil {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).Children(spec.Center)
		} else {
			ui.Spacer()
		}

		// Right cluster.
		rightAttrs := []s.Attr{s.Align(s.Center), s.Justify(s.End), s.Gap(S2)}
		if spec.Center != nil {
			rightAttrs = append(rightAttrs, s.Grow(1), s.MinWidth(0))
		}
		ui.Row().Style(rightAttrs...).Children(func() {
			if spec.Trailing != nil {
				spec.Trailing()
			}
			if spec.Primary != nil {
				act := spec.Primary
				if act.Primary {
					ToolbarPrimary(act.Title, act.Icon, act.OnClick)
				} else if act.Icon != "" {
					IconButton(act.Icon, act.Title, ButtonGhost, ButtonRegular, act.OnClick)
				} else {
					Button(act.Title, ButtonSecondary, act.OnClick)
				}
			}
			if spec.Search != nil {
				searchEl := SearchField(spec.Search, searchPrompt(spec), 200)
				lastFocusReq := FocusSearchRequests.Peek()
				ui.Watch(FocusSearchRequests.Get, func(req, _ int) {
					if req != lastFocusReq {
						lastFocusReq = req
						searchEl.Focus()
					}
				})
			}
		})
	})
}

// PageScaffold renders Tamio's PageScaffold: optional 52pt Toolbar band over a
// padded content area (padH 24, top 12, bottom 24 on desktop; pad 16 on compact)
// with an optional 26pt PageTitle, header block, and content separated by 24pt.
func PageScaffold(title string, tb ToolbarSpec, scrolls bool, header, content func()) ui.Element {
	return ui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.MinHeight(0),
	).Children(func() {
		if title != "" && tb.Compact == nil {
			tb.Compact = &CompactBar{Title: func() string { return title }}
		}
		var scroll *ui.ScrollState
		if scrolls {
			scroll = ui.NewScrollState()
			if tb.Compact != nil {
				bar := *tb.Compact
				bar.Scroll = scroll
				tb.Compact = &bar
			}
		}
		if tb.HasToolbar() {
			Toolbar(tb)
		} else {
			ui.Show(Compact, func() { mobileHeader(tb) })
		}

		body := func() {
			// Keep the horizontal chip strip inside the vertical scroll view.
			// It slides out naturally without resizing or remounting the list.
			if tb.Compact != nil && tb.Compact.Filters != nil {
				ui.Show(Compact, tb.Compact.Filters)
			}
			bodyAttrs := []s.Attr{
				s.Width(s.Fill),
				s.PaddingX(func() float32 {
					if Compact() {
						return S4
					}
					return S6
				}),
				s.PaddingTop(func() float32 {
					if Compact() {
						return S1
					}
					return S3
				}),
				s.PaddingBottom(mobileBodyPadding),
			}
			if !scrolls {
				bodyAttrs = append(bodyAttrs, s.Grow(1), s.MinHeight(0))
			}
			ui.Column().Style(bodyAttrs...).Children(func() {
				hasHeader := title != "" || header != nil
				if hasHeader {
					ui.Column().Style(s.Width(s.Fill), s.Gap(S3)).Children(func() {
						if title != "" {
							DesktopPageTitle(title)
						}
						if header != nil {
							header()
						}
					})
				}
				if content != nil {
					contentAttrs := []s.Attr{s.Width(s.Fill)}
					if hasHeader {
						contentAttrs = append(contentAttrs, s.PaddingTop(func() float32 {
							if Compact() {
								return S2
							}
							return S6
						}))
					}
					if !scrolls {
						contentAttrs = append(contentAttrs, s.Grow(1), s.MinHeight(0))
					}
					ui.Column().Style(contentAttrs...).Children(content)
				}
			})
		}

		if scrolls {
			ui.ScrollView().TrackScroll(scroll).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(body)
		} else {
			body()
		}
	})
}

// Sheet renders Tamio's SheetScaffold (pad 24, 18pt bold title, optional lead, content, footer +20pt).
func Sheet(title, lead string, content, footer func()) ui.Element {
	return ui.Column().Style(
		s.Width(s.Fill),
		s.MaxHeight(s.Fill),
		s.Padding(S6),
		s.Background(CSurfaceSolid),
		s.Radius(RadiusCard),
		s.BorderWidth(0.5),
		s.BorderColor(CHairlineSolid),
		s.Shadow(s.BoxShadow{Y: 16, Blur: 60, Color: black(0.22)}),
		s.When(Compact, s.Padding(S4)),
	).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Shrink(0), s.Gap(S1), s.PaddingBottom(S5), s.When(Compact, s.PaddingBottom(S3))).Children(func() {
			ui.Text(title).Style(FSheetTitle)
			if lead != "" {
				ui.Text(lead).Style(SubtitleStyle)
			}
		})
		if content != nil {
			ui.Column().Style(s.Width(s.Fill), s.Shrink(1), s.MinHeight(0)).Children(content)
		}
		if footer != nil {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Shrink(0),
				s.PaddingTop(S5),
				s.When(Compact, s.PaddingTop(S3)),
				s.Align(s.Center),
				s.Justify(s.End),
				s.Gap(S2),
				s.Wrap(true),
			).Children(footer)
		}
	})
}

// ProgressHUD renders Tamio's modal progress overlay (Page.swift: ProgressHUD).
func ProgressHUD(text string) ui.Element {
	if text == "" {
		text = "Working…"
	}
	return ui.ZStack().Style(
		s.Position(s.Absolute),
		s.Top(0),
		s.Right(0),
		s.Bottom(0),
		s.Left(0),
		s.ZIndex(90),
		s.Background(CScrim),
		s.Align(s.Center),
		s.Justify(s.Center),
	).Children(func() {
		ui.Column().Style(
			s.MinWidth(200),
			s.PaddingX(S6),
			s.PaddingY(S5),
			s.Gap(S3),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Background(CSurfaceSolid),
			s.BorderWidth(0.5),
			s.BorderColor(CHairlineSolid),
			s.Radius(RadiusCard),
			s.Shadow(s.BoxShadow{Y: 8, Blur: 32, Color: black(0.20)}),
		).Children(func() {
			ui.Spinner()
			ui.Text(text).Style(FBody)
		})
	})
}
