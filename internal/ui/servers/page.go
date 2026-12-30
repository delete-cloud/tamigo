package servers

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/selection"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const groupAll = "All"

type controller struct {
	app           *state.AppState
	query         *ui.Signal[string]
	selectedGroup *ui.Signal[string]
	selectedID    *ui.Signal[uuid.UUID]
	selectedIDs   *ui.Signal[map[uuid.UUID]bool]
	pendingDelete *ui.Signal[[]uuid.UUID]
	preview       *ui.Signal[*theme.Preview]
	singleDelete  *ui.Signal[uuid.UUID]
	confirmBox    *ui.Signal[*serverConfirm]
	anchor        uuid.UUID
	redaction     *ui.Signal[domain.RedactedLevel]

	// ~/.ssh/config import sheet signals.
	importOpen       *ui.Signal[bool]
	importText       *ui.Signal[string]
	importErr        *ui.Signal[string]
	importCandidates *ui.Signal[[]importCandidate]
}

func newController(app *state.AppState) *controller {
	return &controller{
		app:              app,
		query:            ui.NewSignal(""),
		selectedGroup:    ui.NewSignal(groupAll),
		selectedID:       ui.NewSignal(uuid.Nil),
		selectedIDs:      ui.NewSignalFunc(map[uuid.UUID]bool{}, nil),
		preview:          ui.NewSignal((*theme.Preview)(nil)),
		singleDelete:     ui.NewSignal(uuid.Nil),
		confirmBox:       ui.NewSignal[*serverConfirm](nil),
		pendingDelete:    ui.NewSignalFunc[[]uuid.UUID](nil, slices.Equal[[]uuid.UUID]),
		redaction:        app.ServerRedaction,
		importOpen:       ui.NewSignal(false),
		importText:       ui.NewSignal(""),
		importErr:        ui.NewSignal(""),
		importCandidates: ui.NewSignalFunc([]importCandidate{}, nil),
	}
}

func (c *controller) duplicateMachine(src domain.Machine) {
	dup, err := c.app.DuplicateMachine(src.ID)
	if err != nil {
		c.app.ShowToast(c.text("Duplicate failed: ", "创建副本失败：")+err.Error(), theme.ToneDanger)
		return
	}
	c.app.ShowToast(c.text("Duplicated server ", "已创建服务器副本：")+dup.Name, theme.ToneOK)
}

type serverConfirm struct {
	Title, Message, Action string
	Destructive            bool
	OnConfirm              func()
}

type serverColumns struct{ cpu, mem, disk, net, identity, lastUsed bool }

var (
	tableHeaderRowStyle = s.Of(
		s.Width(s.Fill),
		s.Height(theme.TableHeaderHeight),
		s.PaddingX(theme.S2),
		s.Align(s.Center),
		s.Gap(theme.S2),
		s.Shrink(0),
	)
	tableBodyRowStyle = s.Of(
		s.Width(s.Fill),
		s.Height(theme.TableRowHeight),
		s.PaddingX(theme.S2),
		s.Radius(theme.RadiusMD),
		s.Align(s.Center),
		s.Gap(theme.S2),
		s.Cursor(s.CursorPointer),
	)
	redactionBannerStyle = s.Of(
		s.Width(s.Fill),
		s.PaddingLeft(theme.S3),
		s.PaddingRight(theme.S3),
		s.PaddingTop(theme.S2),
		s.PaddingBottom(theme.S2),
		s.Radius(theme.RadiusLG),
		s.Background(theme.CAccentFill),
		s.Align(s.Center),
		s.Gap(theme.S2),
		s.Shrink(0),
	)
	errorBannerStyle = s.Of(
		s.Width(s.Fill),
		s.PaddingX(theme.S3),
		s.PaddingY(theme.S2),
		s.Radius(theme.RadiusLG),
		s.Background(theme.CDangerFill),
		s.Align(s.Center),
		s.Gap(theme.S2),
	)
)

// OpenEditor opens the global Server Editor modal for machineID (nil = New Server).
func OpenEditor(app *state.AppState, machineID *uuid.UUID) {
	if app == nil {
		return
	}
	app.OpenServerEditor(machineID)
}

// Page renders Tamigo's Servers Manage page with Tamio's toolbar, group filter tabs,
// server table / compact list, quick actions, and ~/.ssh/config import sheet.
func Page(app *state.AppState) ui.Element {
	if app == nil {
		panic("servers.Page: AppState must not be nil")
	}
	ctrl := newController(app)

	groupsMemo := ui.NewMemoFunc(func() []string {
		seen := make(map[string]struct{})
		for _, m := range app.Machines.Get() {
			if g := strings.TrimSpace(m.Group); g != "" {
				seen[g] = struct{}{}
			}
		}
		groups := make([]string, 0, len(seen)+1)
		groups = append(groups, groupAll)
		extra := make([]string, 0, len(seen))
		for g := range seen {
			extra = append(extra, g)
		}
		slices.Sort(extra)
		return append(groups, extra...)
	}, slices.Equal)

	effectiveGroup := ui.NewMemo(func() string {
		cur := ctrl.selectedGroup.Get()
		groups := groupsMemo.Get()
		if cur != groupAll && !slices.Contains(groups, cur) {
			return groupAll
		}
		return cur
	})

	filteredMemo := ui.NewMemoFunc(func() []domain.Machine {
		q := strings.TrimSpace(ctrl.query.Get())
		grp := effectiveGroup.Get()
		all := app.Machines.Get()
		out := make([]domain.Machine, 0, len(all))
		for _, m := range all {
			if grp != groupAll && strings.TrimSpace(m.Group) != grp {
				continue
			}
			if q != "" && !m.MatchesSearch(q) {
				continue
			}
			out = append(out, m)
		}
		slices.SortFunc(out, func(a, b domain.Machine) int {
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
		return out
	}, nil)

	// Prune multi-select entries whenever the visible filtered list changes
	// (search filter change, group switch, or server deletion) so selection
	// count and batch actions always match what is on screen.
	ui.WatchFunc(filteredMemo.Get, func(visible, _ []domain.Machine) {
		cur := ctrl.selectedIDs.Peek()
		if len(cur) == 0 && ctrl.anchor == uuid.Nil {
			return
		}
		valid := make(map[uuid.UUID]bool, len(visible))
		for _, m := range visible {
			valid[m.ID] = true
		}
		if !valid[ctrl.anchor] {
			ctrl.anchor = uuid.Nil
		}
		if !valid[ctrl.selectedID.Peek()] {
			ctrl.selectedID.Set(uuid.Nil)
		}
		changed := false
		next := make(map[uuid.UUID]bool, len(cur))
		for id := range cur {
			if valid[id] {
				next[id] = true
			} else {
				changed = true
			}
		}
		if changed {
			ctrl.setSelection(next, ctrl.anchor)
		}
	}, nil)

	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompactSize(winSize.Get())
	})
	ui.Watch(isCompact.Get, func(small, _ bool) {
		if small {
			ctrl.clearMultiSelect()
		}
	})

	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).Children(func() {
		type toolbarKey struct {
			loc     i18n.Locale
			compact bool
		}
		tbKey := ui.NewMemo(func() toolbarKey {
			return toolbarKey{loc: app.Locale.Get(), compact: isCompact.Get()}
		})
		ui.DynamicOn(tbKey.Get, func(tk toolbarKey) {
			loc := tk.loc
			var primary *theme.ToolbarAction
			if tk.compact {
				primary = &theme.ToolbarAction{
					Title:   app.TLoc(loc, i18n.KeyServersNewServer),
					Icon:    theme.IconPlus,
					Primary: true,
					OnClick: func() { OpenEditor(app, nil) },
				}
			}
			tb := theme.ToolbarSpec{
				Leading: func() {
					ui.Show(func() bool { return len(groupsMemo.Get()) > 1 }, func() {
						ctrl.groupTabs(groupsMemo, effectiveGroup)
					})
				},
				Trailing: func() {
					theme.IconButton(theme.IconImport, app.TLoc(loc, i18n.KeyServersImportTitle), theme.ButtonGhost, theme.ButtonRegular, ctrl.openImport).
						Label(app.TLoc(loc, i18n.KeyServersImportSSHConfig))
					ctrl.redactionMenuButton()
					theme.IconButton(theme.IconLayers, app.TLoc(loc, "servers.parity.openTerminalsHint"), theme.ButtonGhost, theme.ButtonRegular, theme.RequestOpenTerminals).
						Label(app.TLoc(loc, "servers.parity.openTerminalsEllipsis"))
					theme.ToolbarPrimary(app.TLoc(loc, "common.new"), theme.IconPlus, func() { OpenEditor(app, nil) }).
						Label(app.TLoc(loc, i18n.KeyServersNewServer)).
						Tooltip(app.TLoc(loc, i18n.KeyServersNewServer))
				},
				Primary:      primary,
				Search:       ctrl.query,
				SearchPrompt: app.TLoc(loc, i18n.KeyHomeSearchServers),
				Compact:      ctrl.compactBar(groupsMemo, effectiveGroup),
			}
			theme.Toolbar(tb)
			ui.Show(isCompact, func() {
				ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.PaddingX(theme.S4), s.PaddingTop(theme.S1), s.PaddingBottom(theme.S4), s.Gap(theme.S3)).Children(func() {
						if tb.Compact != nil && tb.Compact.Filters != nil {
							ui.Show(theme.Compact, tb.Compact.Filters)
						}
						ui.Show(func() bool { return ctrl.redaction.Get() != domain.RedactedNone }, func() { ctrl.redactionBanner() })
						ctrl.compactContent(filteredMemo)
					})
				})
			}, func() {
				ui.Column().Style(
					s.Width(s.Fill), s.Grow(1), s.MinHeight(0),
					s.PaddingLeft(theme.S6), s.PaddingRight(theme.S6),
					s.PaddingTop(theme.S3), s.PaddingBottom(theme.S6),
					s.Gap(theme.S4),
				).Children(func() {
					theme.DesktopPageTitle(app.TLoc(loc, i18n.KeyNavServers))
					ui.Show(func() bool { return ctrl.redaction.Get() != domain.RedactedNone }, func() { ctrl.redactionBanner() })
					ui.Show(func() bool { return len(app.Machines.Get()) == 0 }, func() {
						serverEmptyCard(theme.IconServer, app.TLoc(loc, i18n.KeyServersEmptyTitle), 200, app.TLoc(loc, i18n.KeyServersNewServer), func() { OpenEditor(app, nil) })
					}, func() {
						ui.Show(func() bool { return len(filteredMemo.Get()) == 0 }, func() {
							serverEmptyCard(theme.IconSearch, app.TLoc(loc, i18n.KeyCommonNoMatches), 160, "", nil)
						}, func() {
							ctrl.desktopTable(filteredMemo, winSize)
						})
					})
				})
			})
		})

		ctrl.importDialog()
		ctrl.singleDeleteDialog(filteredMemo)
		ui.Show(func() bool {
			return !app.Locked.Get() && ctrl.redaction.Get() == domain.RedactedNone && !theme.Compact()
		}, func() {
			ui.OnCleanup(func() { ctrl.preview.Set(nil) })
			theme.QuickLook(ctrl.preview, app.Locale.Peek() == i18n.LocaleZHCN)
		})
		ctrl.confirmDialog()
	})
}

func (c *controller) compactContent(filteredMemo *ui.Memo[[]domain.Machine]) {
	ui.DynamicOn(c.app.Locale.Get, func(loc i18n.Locale) {
		ui.Show(func() bool { return len(c.app.Machines.Get()) == 0 }, func() {
			serverEmptyCard(theme.IconServer, c.app.TLoc(loc, i18n.KeyServersEmptyTitle), 200, c.app.TLoc(loc, i18n.KeyServersNewServer), func() { OpenEditor(c.app, nil) })
		}, func() {
			ui.Show(func() bool { return len(filteredMemo.Get()) == 0 }, func() {
				serverEmptyCard(theme.IconSearch, c.app.TLoc(loc, i18n.KeyCommonNoMatches), 160, "", nil)
			}, func() {
				c.compactList(filteredMemo)
			})
		})
	})
}

func serverEmptyCard(icon theme.IconName, title string, height float32, actionTitle string, action func()) {
	theme.CardChrome(func() {
		ui.Column().Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.S2), s.PaddingX(theme.S6)).Children(func() {
			theme.Icon(icon, 32, theme.CInkTertiary)
			ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.SingleLine(true))
			if actionTitle != "" && action != nil {
				ui.Row().Style(s.PaddingTop(theme.S2)).Children(func() {
					theme.Button(actionTitle, theme.ButtonPrimary, action)
				})
			}
		})
	}, s.Width(s.Fill), s.Height(height), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center))
}

func (c *controller) groupTabs(groupsMemo *ui.Memo[[]string], effectiveGroup *ui.Memo[string]) {
	ui.Row().Style(
		s.Align(s.Center),
		s.Padding(2),
		s.Gap(2),
		s.Radius(8),
		s.Background(theme.CTabTrack),
		s.Wrap(true),
	).Children(func() {
		ui.For(groupsMemo, func(g string) string { return g }, func(g string) {
			groupName := g
			ui.ButtonBase().Style(
				s.MinWidth(44),
				s.Height(24),
				s.PaddingX(10),
				s.Radius(6),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				theme.SelectionMotion,
				s.Background(func() s.Color {
					if effectiveGroup.Get() == groupName {
						return theme.CTabSelected
					}
					return s.Transparent
				}),
				s.TextColor(s.Palette.Text),
			).OnClick(func() {
				c.selectedGroup.Set(groupName)
			}).Children(func() {
				ui.Text(groupName).Style(
					s.FontSize(12.5),
					s.FontWeight(func() s.Weight {
						if effectiveGroup.Get() == groupName {
							return s.Medium
						}
						return s.Regular
					}),
					s.SingleLine(true),
				)
			})
		})
	})
}

func (c *controller) redactionMenuButton() {
	ui.ButtonBase().Style(
		s.Width(theme.ControlHeight),
		s.Height(theme.ControlHeight),
		s.Radius(theme.RadiusPill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Shrink(0),
		theme.SelectionMotion,
		s.Background(func() s.Color {
			if c.redaction.Get() != domain.RedactedNone {
				return theme.CAccentFill
			}
			return s.Transparent
		}),
		s.TextColor(func() s.Color {
			if c.redaction.Get() != domain.RedactedNone {
				return theme.CAccent
			}
			return s.Palette.TextMuted
		}),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(theme.CFill7)), s.Pressed(s.Background(theme.CFill12)),
	).Label(func() string {
		return c.app.T("servers.parity.redactMenuLabel")
	}).Tooltip(func() string {
		return c.app.T("servers.parity.redactTooltip")
	}).Menu(theme.MotionMenu(func(m *ui.Menu) {
		cur := c.redaction.Peek()
		for _, opt := range []struct {
			level domain.RedactedLevel
			key   i18n.Key
		}{
			{domain.RedactedNone, "servers.parity.redactShowAll"},
			{domain.RedactedSensitive, "servers.parity.redactHideAddresses"},
			{domain.RedactedAll, "servers.parity.redactHideNamesAddresses"},
		} {
			lv := opt.level
			m.Item(c.app.TPeek(opt.key)).Checked(cur == lv).OnClick(func() { c.redaction.Set(lv) })
		}
	})).Children(func() {
		ui.DynamicOn(c.redaction.Get, func(lv domain.RedactedLevel) {
			icon := theme.IconEye
			if lv != domain.RedactedNone {
				icon = theme.IconEyeOff
			}
			theme.Icon(icon, 16, s.Palette.TextMuted)
		})
	})
}

func (c *controller) redactionBanner() {
	ui.Row().Style(redactionBannerStyle).Children(func() {
		theme.Icon(theme.IconEyeOff, 13, theme.CAccent).Style(s.Shrink(0))
		ui.Text(func() string { return c.app.T("servers.parity.redactionBannerText") }).Style(theme.FBody, s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0))
		theme.SmallButton(func() string { return c.app.T("servers.parity.redactionShowDetails") }, theme.ButtonSecondary, func() {
			c.redaction.Set(domain.RedactedNone)
		}).Style(s.Shrink(0))
	})
}

func (c *controller) desktopTable(filteredMemo *ui.Memo[[]domain.Machine], winSize ui.Reader[ui.Size]) {
	detailWidth := func() float32 {
		w := winSize.Get().Width
		if !theme.IsCompact(w) && !c.app.SidebarCollapsed.Get() {
			w -= theme.SidebarSpan
		}
		return w
	}
	colsMemo := ui.NewMemo(func() serverColumns {
		w := detailWidth() - 2*theme.S6 - 16
		room := w - 574
		fits := func(col float32) bool {
			if room < col {
				return false
			}
			room -= col
			return true
		}
		return serverColumns{
			cpu:      fits(70),
			mem:      fits(70),
			disk:     fits(70),
			net:      fits(150),
			identity: fits(130),
			lastUsed: fits(110),
		}
	})

	theme.CardChrome(func() {
		// Batch action bar shown whenever one or more visible servers are multi-selected.
		ui.Show(func() bool { return len(c.selectedIDs.Get()) > 0 }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
				ui.Row().Style(
					s.Width(s.Fill),
					s.PaddingX(theme.S3),
					s.PaddingY(theme.S2),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(theme.S2),
					s.Wrap(true),
					s.Background(theme.CAccentFill),
					s.Radius(theme.RadiusLG),
				).Children(func() {
					ui.Text(func() string {
						return c.app.Tf(i18n.KeyHomeSelectedCount, len(c.selectedIDs.Get()))
					}).Style(theme.FBodyStrong, s.TextColor(theme.CAccent))
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
						theme.ButtonWith(c.app.TPeek(i18n.KeyHomeOpenTerminals), theme.IconSquareTerminal, theme.ButtonSecondary, theme.ButtonSmall, func() { c.openSelected(filteredMemo.Peek()) })
						selection.CopyAddressButton(c.app, filteredMemo.Peek, c.selectedIDs.Peek)
						theme.ButtonWith(c.app.TPeek(i18n.KeyServersDeleteSelected), theme.IconTrash, theme.ButtonDanger, theme.ButtonSmall, func() { c.askDelete(filteredMemo.Peek()) })
						theme.SmallButton(c.app.TPeek(i18n.KeyServersClearSelection), theme.ButtonGhost, c.clearMultiSelect)
					})
				})

				// Explicit confirmation strip before batch-deleting servers & their private credentials.
				ui.Show(func() bool { return len(c.pendingDelete.Get()) > 0 }, func() {
					ui.Row().Style(
						s.Width(s.Fill),
						s.PaddingX(theme.S3),
						s.PaddingY(theme.S2),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Gap(theme.S2),
						s.Wrap(true),
						s.Background(theme.CDangerFill),
						s.Radius(theme.RadiusLG),
					).Children(func() {
						ui.Text(func() string {
							n := len(c.selectedIDs.Get())
							return selection.DeletePrompt(c.app, n)
						}).Style(theme.FBodyStrong, s.TextColor(theme.CDanger))
						ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
							theme.SmallButton(c.app.TPeek(i18n.KeyCommonCancel), theme.ButtonSecondary, func() {
								c.pendingDelete.Set(nil)
							})
							theme.SmallButton(c.app.TPeek(i18n.KeyServersConfirmDelete), theme.ButtonDanger, func() { c.deleteSelected(filteredMemo.Peek()) })
						})
					})
				})
			})
		})

		// Table Header Row
		ui.Row().Style(tableHeaderRowStyle).Children(func() {
			hdrText := func(en, zh string) {
				ui.Text(func() string { return textFor(c.app.Locale.Get(), en, zh) }).Style(
					s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			}
			ui.Row().Style(s.Grow(1), s.MinWidth(140)).Children(func() { hdrText("Name", "名称") })
			ui.Row().Style(s.Width(145), s.Shrink(0)).Children(func() { hdrText("Address", "地址") })
			ui.Show(func() bool { return colsMemo.Get().identity }, func() {
				ui.Row().Style(s.Width(120), s.Shrink(0)).Children(func() { hdrText("Identity", "身份凭据") })
			})
			ui.Show(func() bool { return colsMemo.Get().cpu }, func() {
				ui.Row().Style(s.Width(62), s.Shrink(0)).Children(func() { hdrText("CPU", "CPU") })
			})
			ui.Show(func() bool { return colsMemo.Get().mem }, func() {
				ui.Row().Style(s.Width(62), s.Shrink(0)).Children(func() { hdrText("Mem", "内存") })
			})
			ui.Show(func() bool { return colsMemo.Get().disk }, func() {
				ui.Row().Style(s.Width(62), s.Shrink(0)).Children(func() { hdrText("Disk", "磁盘") })
			})
			ui.Show(func() bool { return colsMemo.Get().net }, func() {
				ui.Row().Style(s.Width(148), s.Shrink(0)).Children(func() { hdrText("Net ↑ ↓", "网络 ↑ ↓") })
			})
			ui.Show(func() bool { return colsMemo.Get().lastUsed }, func() {
				ui.Row().Style(s.Width(100), s.Shrink(0)).Children(func() { hdrText("Last used", "上次使用") })
			})
			ui.Row().Style(s.Width(238), s.Shrink(0)).Children(func() {})
		})

		theme.Hairline(false)

		selected := ui.NewSelector(c.selectedID)
		// A selected row and its independent highlight must stay aligned even
		// when a filter clamps the scroll offset in the same frame.
		canReflow := ui.NewMemo(func() bool { return c.selectedID.Get() == uuid.Nil && len(c.selectedIDs.Get()) == 0 })
		reflow := theme.Reflow(canReflow.Get)
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
				c.selectionHighlight(filteredMemo)
				ui.For(filteredMemo, func(m domain.Machine) uuid.UUID { return m.ID }, func(m domain.Machine) {
					c.desktopRow(m, filteredMemo, colsMemo, selected, reflow)
				})
			})
		})
	}, s.Padding(theme.S2), s.Grow(1), s.MinHeight(0))
}

// selectionHighlight shares the rows' scroll coordinates. Only the paint
// moves: hover, keyboard focus and actions always belong to the real rows.
func (c *controller) selectionHighlight(visible *ui.Memo[[]domain.Machine]) {
	type target struct {
		id    uuid.UUID
		index int
	}
	positions := ui.NewMemoFunc(func() map[uuid.UUID]int {
		list := visible.Get()
		indices := make(map[uuid.UUID]int, len(list))
		for i := range list {
			indices[list[i].ID] = i
		}
		return indices
	}, nil)
	y := ui.NewAnimated(0, ui.Animation{Duration: 210 * time.Millisecond, Ease: ui.CubicBezier(0.24, 0.70, 0.26, 1)})
	alpha := ui.NewAnimated(0, ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.CubicBezier(0.2, 0.75, 0.25, 1)})
	ui.Watch(func() target {
		id := c.selectedID.Get()
		if i, ok := positions.Get()[id]; ok && id != uuid.Nil {
			return target{id, i}
		}
		return target{}
	}, func(next, prev target) {
		top := float32(next.index) * theme.TableRowHeight
		switch {
		case next.id == uuid.Nil:
			alpha.Jump(0)
			y.Jump(0)
		case prev.id == uuid.Nil:
			y.Jump(top)
			alpha.Set(1)
		case prev.id == next.id:
			// Filtering and reordering should not look like a new selection.
			y.Jump(top)
		default:
			y.Set(top)
		}
	})
	ui.Box().PassThrough(true).Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
		s.Height(theme.TableRowHeight), s.Radius(theme.RadiusMD),
		s.Background(theme.CRowSelected), ui.LivePose(ui.AnimatedPose{Y: y}), ui.LiveOpacity(alpha),
	)
}

func (c *controller) desktopRow(
	m domain.Machine,
	visible *ui.Memo[[]domain.Machine],
	cols *ui.Memo[serverColumns],
	selected *ui.Selector[uuid.UUID], reflow s.Attr,
) {
	machine := m
	title := displayMachineName(machine)
	flag := theme.Flag(title)

	metricsFn := func() *domain.ServerStatusInfo {
		all := c.app.MetricsByMachine.Get()
		if all == nil {
			return nil
		}
		return all[machine.ID]
	}

	row := ui.Row().Focusable().OnKey(func(k ui.KeyEvent) bool { return c.selectionKey(visible.Peek(), k) }).Style(
		tableBodyRowStyle, reflow,
		s.Dynamic(func() s.Attr {
			if selected.Is(machine.ID) {
				return s.Background(s.Transparent)
			}
			if c.selectedIDs.Get()[machine.ID] {
				return s.Background(theme.CRowSelected)
			}
			return s.Hover(s.Background(theme.CRowHover))
		}),
	).OnClick(func() {
		c.selectRow(visible.Peek(), machine.ID, ui.Current().Modifiers(), false)
	}).ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind == ui.InputPointerDown && ev.Clicks == 2 {
			c.app.OpenTerminalForMachine(machine.ID)
		}
	}).ContextMenu(theme.MotionMenu(func(menu *ui.Menu) {
		if sel := c.selectedIDs.Peek(); len(sel) > 1 && sel[machine.ID] {
			c.selectionMenu(menu, visible)
			return
		}
		if c.selectedID.Peek() != machine.ID && !c.selectedIDs.Peek()[machine.ID] {
			c.selectRow(visible.Peek(), machine.ID, 0, false)
		}
		c.buildContextMenu(menu, machine)
	}))

	row.Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(140), s.Overflow(s.Clip), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
			ui.Show(func() bool { return flag != "" && c.redaction.Get() != domain.RedactedAll }, func() {
				ui.Text(flag).Style(s.FontSize(13), s.Shrink(0))
			})
			ui.Text(func() string {
				if c.redaction.Get() == domain.RedactedAll {
					return redactedText
				}
				return title
			}).Style(theme.FBody, s.TextColor(s.Palette.Text), s.SingleLine(true), s.MinWidth(0))
			if g := strings.TrimSpace(machine.Group); g != "" {
				ui.Row().Style(s.Shrink(0)).Children(func() {
					theme.Tag(strings.TrimSpace(machine.Group), "", theme.TagNeutral)
				})
			}
		})

		ui.Row().Style(s.Width(145), s.Shrink(0), s.Overflow(s.Clip), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				if c.redaction.Get() != domain.RedactedNone {
					return redactedText
				}
				return strings.TrimSpace(machine.RemoteAddress)
			}).Style(theme.FCode, s.TextColor(s.Palette.Text), s.SingleLine(true))
		})

		ui.Show(func() bool { return cols.Get().identity }, func() {
			ui.Row().Style(s.Width(120), s.Shrink(0), s.Align(s.Start), s.Overflow(s.Clip)).Children(func() {
				ui.Text(func() string {
					if machine.SignsInWithoutCredentials() {
						return c.app.T(i18n.KeyCommonNone)
					}
					if ident := c.lookupRedactedIdentity(machine); ident != nil {
						if c.redaction.Get() != domain.RedactedNone {
							return redactedText
						}
						if ident.AuthKind == domain.IdentityAuthPassword || (ident.IsPrivate && !ident.HasPrivateKey && !ident.UsesAgent) {
							return c.app.T(i18n.KeyServersCredPassword)
						}
						if ident.DisplayName != "" {
							return ident.DisplayName
						}
						return ident.Name
					}
					return "—"
				}).Style(theme.FBody, s.TextColor(func() s.Color {
					if machine.SignsInWithoutCredentials() {
						return s.Palette.Text
					}
					if c.lookupRedactedIdentity(machine) == nil {
						return s.Palette.TextMuted
					}
					return s.Palette.Text
				}), s.SingleLine(true))
			})
		})

		ui.Show(func() bool { return cols.Get().cpu }, func() {
			c.metricPercentCell(62, func() (float64, bool) {
				info := metricsFn()
				if info == nil {
					return 0, false
				}
				return float64(info.Processor.Summary.SumUsed), true
			})
		})
		ui.Show(func() bool { return cols.Get().mem }, func() {
			c.metricPercentCell(62, func() (float64, bool) {
				info := metricsFn()
				if info == nil || info.Memory.MemTotal <= 0 {
					return 0, false
				}
				return info.Memory.UsedPercent(), true
			})
		})
		ui.Show(func() bool { return cols.Get().disk }, func() {
			c.metricPercentCell(62, func() (float64, bool) {
				info := metricsFn()
				if info == nil {
					return 0, false
				}
				return maxDiskPercent(info.FileSystem)
			})
		})

		ui.Show(func() bool { return cols.Get().net }, func() {
			ui.Row().Style(s.Width(148), s.Shrink(0), s.Align(s.Start)).Children(func() {
				ui.Text(func() string {
					info := metricsFn()
					if info == nil {
						return "—"
					}
					rx, tx, ok := totalNetRates(info.Network)
					if !ok {
						return "—"
					}
					return fmt.Sprintf("↑ %s  ↓ %s", formatRateShort(tx), formatRateShort(rx))
				}).Style(
					s.FontSize(12),
					theme.FTabular,
					s.TextColor(func() s.Color {
						info := metricsFn()
						if info == nil {
							return theme.CInkTertiary
						}
						if _, _, ok := totalNetRates(info.Network); !ok {
							return theme.CInkTertiary
						}
						return s.Palette.TextMuted
					}),
					s.SingleLine(true),
				)
			})
		})

		ui.Show(func() bool { return cols.Get().lastUsed }, func() {
			ui.Row().Style(s.Width(100), s.Shrink(0), s.Align(s.Start)).Children(func() {
				ui.Text(func() string { return formatRelativeTime(machine.LastConnection) }).Style(
					theme.FBody,
					theme.FTabular,
					s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true),
				)
			})
		})

		ui.Row().Style(s.Width(238), s.Shrink(0), s.Align(s.Center), s.Justify(s.End), s.Gap(theme.S1)).Children(func() {
			theme.SmallButton(func() string { return c.app.T("servers.parity.toolFiles") }, theme.ButtonSecondary, func() {
				c.openFiles(machine)
			}).Style(s.Radius(theme.RadiusPill))
			theme.SmallButton(func() string { return c.app.T("servers.parity.toolMonitor") }, theme.ButtonSecondary, func() {
				c.app.OpenMonitorForMachine(machine.ID)
			}).Style(s.Radius(theme.RadiusPill))
			theme.SmallButton(func() string { return c.app.T("servers.parity.toolTerminal") }, theme.ButtonSecondary, func() {
				c.app.OpenTerminalForMachine(machine.ID)
			}).Style(s.Radius(theme.RadiusPill))
		})
	})
}

func (c *controller) openFiles(machine domain.Machine) {
	if startDir := strings.TrimSpace(machine.FileTransferLoginPath()); startDir != "" {
		c.app.OpenSFTPAtPath(machine.ID, startDir)
		return
	}
	c.app.OpenSFTPForMachine(machine.ID)
}

func (c *controller) metricPercentCell(width float32, valueFn func() (float64, bool)) {
	ui.Row().Style(s.Width(width), s.Shrink(0), s.Align(s.Start)).Children(func() {
		ui.Text(func() string {
			v, ok := valueFn()
			if !ok {
				return "—"
			}
			return fmt.Sprintf("%.0f%%", v)
		}).Style(
			s.FontSize(12),
			theme.FTabular,
			s.SingleLine(true),
			s.TextColor(func() s.Color {
				v, ok := valueFn()
				if !ok {
					return theme.CInkTertiary
				}
				return theme.UsageColor(v, s.Palette.Text)
			}),
		)
	})
}

func (c *controller) buildContextMenu(menu *ui.Menu, m domain.Machine) {
	machine := m
	redactedName := func() string {
		if c.redaction.Peek() != domain.RedactedNone {
			return redactedText
		}
		return displayMachineName(machine)
	}
	menu.Item(c.app.TPeek(i18n.KeyHomeOpenTerminal)).Icon(theme.MenuIcon(theme.IconTerminal)).OnClick(func() {
		c.app.OpenTerminalSnapshot(machine.SyncContent(), "", true)
	})
	menu.Item(c.app.TPeek("servers.parity.openFiles")).Icon(theme.MenuIcon(theme.IconFolder)).OnClick(func() {
		c.openFiles(machine)
	})
	menu.Item(c.app.TPeek("servers.parity.openMonitor")).Icon(theme.MenuIcon(theme.IconGauge)).OnClick(func() {
		c.app.OpenMonitorForMachine(machine.ID)
	})
	menu.Item(c.app.TPeek("servers.parity.newTerminal")).Icon(theme.MenuIcon(theme.IconSquarePlus)).OnClick(func() {
		c.app.OpenTerminalForMachine(machine.ID)
	})
	if pins := c.app.MenuBarPins(); pins != nil {
		id := machine.ID
		menu.Item(c.app.TPeek("servers.parity.showInMenuBar")).Icon(theme.MenuIcon(theme.IconPanelTop)).Checked(slices.Contains(pins.IDs(), id)).OnClick(func() {
			if p := c.app.MenuBarPins(); p != nil {
				p.Set(id, !slices.Contains(p.IDs(), id))
			}
		})
	}
	menu.Separator()
	menu.Item(c.app.TPeek("servers.parity.editEllipsis")).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
		id := machine.ID
		OpenEditor(c.app, &id)
	})
	menu.Item(c.app.TPeek("servers.parity.duplicate")).Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() {
		c.askConfirm(
			c.app.TfPeek("servers.parity.duplicateTitle", redactedName()),
			"",
			c.app.TPeek("servers.parity.duplicate"),
			false,
			func() { c.duplicateMachine(machine) },
		)
	})
	menu.Item(c.app.TPeek("servers.parity.copyAddress")).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
		addr := strings.TrimSpace(machine.RemoteAddress)
		if addr != "" {
			ui.Current().WriteClipboard(addr)
			c.app.ShowToast(c.app.TPeek(i18n.KeyServersCopiedAddress), theme.ToneOK)
		}
	})
	menu.Item(c.app.TPeek(i18n.KeyServersCopySSHCmd)).Icon(theme.MenuIcon(theme.IconCodeXML)).OnClick(func() {
		cmd := machine.SSHCommand(nil, true)
		ui.Current().WriteClipboard(cmd)
		c.app.ShowToast(c.app.TPeek(i18n.KeyServersCopySSHCmd), theme.ToneOK)
	})
	menu.Item(c.app.TPeek("servers.parity.forgetHostKeyEllipsis")).Icon(theme.MenuIcon(theme.IconKeyRound)).OnClick(func() {
		c.askConfirm(
			c.app.TfPeek("servers.parity.forgetHostKeyTitle", redactedName()),
			c.app.TPeek("servers.parity.forgetHostKeyInformative"),
			c.app.TPeek("servers.parity.forgetAction"),
			false,
			func() { c.forgetHostKey(machine) },
		)
	})
	menu.Separator()
	menu.Item(c.app.TPeek("servers.parity.deleteEllipsis")).Icon(theme.MenuIcon(theme.IconTrash)).Danger().OnClick(func() {
		c.pendingDelete.Set(nil)
		c.singleDelete.Set(machine.ID)
	})
}

func (c *controller) forgetHostKey(machine domain.Machine) {
	removed, err := c.app.ForgetKnownHostForMachine(machine)
	name := displayMachineName(machine)
	if c.redaction.Peek() != domain.RedactedNone {
		name = redactedText
	}
	if err != nil {
		c.app.ShowToast(c.text("Forget host key failed: ", "忘记主机密钥失败：")+err.Error(), theme.ToneDanger)
		return
	}
	if removed {
		c.app.ShowToast(c.text("Removed saved host key for ", "已移除保存的主机密钥：")+name, theme.ToneOK)
	} else {
		c.app.ShowToast(c.text("No saved host key for ", "没有保存的主机密钥：")+name, theme.ToneNeutral)
	}
}

func (c *controller) lookupRedactedIdentity(m domain.Machine) *domain.RedactedIdentity {
	id, ok, err := m.AssociatedIdentityID()
	if err != nil || !ok {
		return nil
	}
	ident, found := c.app.IdentityByID(id)
	if !found {
		return nil
	}
	return &ident
}

func (c *controller) resolveAuthTag(m domain.Machine, ident *domain.RedactedIdentity) (string, theme.IconName, theme.TagStyle) {
	if m.SignsInWithoutCredentials() {
		return "None", theme.IconGlobe, theme.TagAccent
	}
	if ident == nil {
		return "Missing Auth", theme.IconTriangleAlert, theme.TagWarning
	}
	switch ident.AuthKind {
	case domain.IdentityAuthAgent:
		if ident.AgentName != "" {
			return ident.AgentName, theme.IconShieldCheck, theme.TagAccent
		}
		return "SSH Agent", theme.IconShieldCheck, theme.TagAccent
	case domain.IdentityAuthKey:
		if ident.KeyAlgorithm != "" {
			return strings.ToUpper(ident.KeyAlgorithm), theme.IconKeyRound, theme.TagSuccess
		}
		if !ident.IsPrivate && ident.DisplayName != "" {
			return ident.DisplayName, theme.IconKeyRound, theme.TagSuccess
		}
		return "SSH Key", theme.IconKeyRound, theme.TagSuccess
	case domain.IdentityAuthPassword:
		return "Password", theme.IconLock, theme.TagSuccess
	default:
		return "Missing Auth", theme.IconTriangleAlert, theme.TagWarning
	}
}

func displayMachineName(m domain.Machine) string {
	if name := strings.TrimSpace(m.Name); name != "" {
		return name
	}
	return strings.TrimSpace(m.RemoteAddress)
}

func formatEndpoint(m domain.Machine, ident *domain.RedactedIdentity) string {
	user := strings.TrimSpace(m.Username())
	if user == "" && ident != nil {
		user = strings.TrimSpace(ident.Username)
	}
	if user == "" {
		user = domain.DefaultSSHUsername
	}
	port := strings.TrimSpace(m.RemotePort)
	if port == "" || port == "22" {
		return fmt.Sprintf("%s@%s", user, m.RemoteAddress)
	}
	return fmt.Sprintf("%s@%s:%s", user, m.RemoteAddress, port)
}

func maxDiskPercent(fs domain.FileSystemInfo) (float64, bool) {
	if len(fs.Mounts) == 0 {
		return 0, false
	}
	for _, mt := range fs.Mounts {
		if mt.MountPoint == "/" {
			return float64(mt.Percent), true
		}
	}
	var maxPct float64
	for _, mt := range fs.Mounts {
		if float64(mt.Percent) > maxPct {
			maxPct = float64(mt.Percent)
		}
	}
	return maxPct, true
}

func totalNetRates(net domain.NetworkInfo) (rx, tx int64, ok bool) {
	for _, iface := range net.Interfaces {
		if iface.Device == "lo" || iface.Device == "lo0" {
			continue
		}
		rx += iface.RxBytesPerSec
		tx += iface.TxBytesPerSec
		ok = true
	}
	return rx, tx, ok
}

func formatRateShort(bytesPerSec int64) string {
	if bytesPerSec < 0 {
		bytesPerSec = 0
	}
	switch {
	case bytesPerSec >= 1024*1024*1024:
		return fmt.Sprintf("%.1fG", float64(bytesPerSec)/(1024*1024*1024))
	case bytesPerSec >= 1024*1024:
		return fmt.Sprintf("%.1fM", float64(bytesPerSec)/(1024*1024))
	case bytesPerSec >= 1024:
		return fmt.Sprintf("%.0fK", float64(bytesPerSec)/1024)
	default:
		return fmt.Sprintf("%dB", bytesPerSec)
	}
}

func formatRelativeTime(t time.Time) string {
	if t.IsZero() || t.Before(time.Date(1971, 1, 1, 0, 0, 0, 0, time.UTC)) {
		return "Never"
	}
	d := time.Since(t)
	if d >= -time.Minute && d < time.Minute {
		return "Now"
	}
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return t.Format("Jan 2")
	}
}
