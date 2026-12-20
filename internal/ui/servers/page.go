package servers

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const groupAll = "All"

type importCandidate struct {
	Machine       domain.Machine
	Selected      *ui.Signal[bool]
	Exists        bool
	EncryptedKeys []string
}

type controller struct {
	app           *state.AppState
	query         *ui.Signal[string]
	selectedGroup *ui.Signal[string]
	selectedID    *ui.Signal[uuid.UUID]
	selectedIDs   *ui.Signal[map[uuid.UUID]bool]
	confirmBatchDelete *ui.Signal[bool]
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
		selectedID:         ui.NewSignal(uuid.Nil),
		selectedIDs:        ui.NewSignalFunc(map[uuid.UUID]bool{}, nil),
		confirmBatchDelete: ui.NewSignal(false),
		redaction:          ui.NewSignal(domain.RedactedNone),
		importOpen:       ui.NewSignal(false),
		importText:       ui.NewSignal(""),
		importErr:        ui.NewSignal(""),
		importCandidates: ui.NewSignalFunc([]importCandidate{}, nil),
	}
}

func (c *controller) toggleMultiSelect(id uuid.UUID) {
	cur := c.selectedIDs.Peek()
	next := make(map[uuid.UUID]bool, len(cur)+1)
	for k, v := range cur {
		if v {
			next[k] = true
		}
	}
	if next[id] {
		delete(next, id)
	} else {
		next[id] = true
	}
	c.selectedIDs.Set(next)
}

func (c *controller) clearMultiSelect() {
	c.confirmBatchDelete.Set(false)
	if len(c.selectedIDs.Peek()) > 0 {
		c.selectedIDs.Set(map[uuid.UUID]bool{})
	}
}

func (c *controller) toggleSelectAll(list []domain.Machine) {
	cur := c.selectedIDs.Peek()
	allSelected := len(list) > 0
	for _, m := range list {
		if !cur[m.ID] {
			allSelected = false
			break
		}
	}
	if allSelected {
		c.selectedIDs.Set(map[uuid.UUID]bool{})
		return
	}
	next := make(map[uuid.UUID]bool, len(list))
	for _, m := range list {
		next[m.ID] = true
	}
	c.selectedIDs.Set(next)
}

func (c *controller) selectedMachines(list []domain.Machine) []domain.Machine {
	cur := c.selectedIDs.Peek()
	if len(cur) == 0 {
		return nil
	}
	out := make([]domain.Machine, 0, len(cur))
	for _, m := range list {
		if cur[m.ID] {
			out = append(out, m)
		}
	}
	return out
}

func (c *controller) selectedMachinesReactive(list []domain.Machine) []domain.Machine {
	cur := c.selectedIDs.Get()
	if len(cur) == 0 {
		return nil
	}
	out := make([]domain.Machine, 0, len(cur))
	for _, m := range list {
		if cur[m.ID] {
			out = append(out, m)
		}
	}
	return out
}

func (c *controller) duplicateMachine(src domain.Machine) {
	dup, err := c.app.DuplicateMachine(src.ID)
	if err != nil {
		c.app.ShowToast("Duplicate failed: "+err.Error(), theme.ToneDanger)
		return
	}
	c.app.ShowToast("Duplicated server "+dup.Name, theme.ToneOK)
}

var (
	tableHeaderRowStyle = s.Of(
		s.Width(s.Fill),
		s.Height(theme.TableHeaderHeight),
		s.PaddingX(theme.S3),
		s.Align(s.Center),
		s.Gap(theme.S2),
	)
	tableBodyRowStyle = s.Of(
		s.Width(s.Fill),
		s.MinHeight(theme.TableRowHeight),
		s.PaddingX(theme.S3),
		s.PaddingY(theme.S1),
		s.Radius(theme.RadiusLG),
		s.Align(s.Center),
		s.Gap(theme.S2),
		s.Cursor(s.CursorPointer),
	)
	compactRowStyle = s.Of(
		s.Width(s.Fill),
		s.MinHeight(56),
		s.PaddingX(theme.S4),
		s.PaddingY(theme.S3),
		s.Gap(theme.S2),
	)
	redactionBannerStyle = s.Of(
		s.Height(theme.ControlHeight),
		s.PaddingX(theme.S3),
		s.Radius(theme.RadiusPill),
		s.Background(theme.CPill),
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
		if len(cur) == 0 {
			return
		}
		valid := make(map[uuid.UUID]bool, len(visible))
		for _, m := range visible {
			valid[m.ID] = true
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
			ctrl.selectedIDs.Set(next)
			if len(next) == 0 {
				ctrl.confirmBatchDelete.Set(false)
			}
		}
	}, nil)

	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompact(winSize.Get().Width)
	})

	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
			tb := theme.ToolbarSpec{
				Leading: func() {
					ui.Show(func() bool { return len(groupsMemo.Get()) > 1 && !isCompact.Get() }, func() {
						ctrl.groupTabs(groupsMemo, effectiveGroup)
					})
				},
				Trailing: func() {
					ui.Show(func() bool { return !isCompact.Get() }, func() {
						theme.ButtonWith(app.TLoc(loc, i18n.KeyServersImportSSHConfig), theme.IconImport, theme.ButtonSecondary, theme.ButtonRegular, ctrl.openImport).
							Tooltip(app.TLoc(loc, i18n.KeyServersImportTitle)).
							Label(app.TLoc(loc, i18n.KeyServersImportSSHConfig))
						ctrl.redactionMenuButton()
						theme.IconButton(theme.IconLayers, app.TLoc(loc, i18n.KeyHomeOpenTerminal), theme.ButtonGhost, theme.ButtonRegular, func() {
							ctrl.openQuickTerminal()
						})
					}, func() {
						theme.IconButton(theme.IconImport, app.TLoc(loc, i18n.KeyServersImportSSHConfig), theme.ButtonSecondary, theme.ButtonRegular, ctrl.openImport).
							Label(app.TLoc(loc, i18n.KeyServersImportSSHConfig))
					})
				},
				Primary: &theme.ToolbarAction{
					Title:   app.TLoc(loc, i18n.KeyServersNewServer),
					Icon:    theme.IconPlus,
					Primary: true,
					OnClick: func() { OpenEditor(app, nil) },
				},
				Search:       ctrl.query,
				SearchPrompt: app.TLoc(loc, i18n.KeyHomeSearchServers),
			}

			theme.PageScaffold("", tb, true, func() {
				theme.PageTitle(app.TLoc(loc, i18n.KeyNavServers), "")

				// Compact mode shows group filter pills below the page title.
				ui.Show(func() bool { return len(groupsMemo.Get()) > 1 && isCompact.Get() }, func() {
					ctrl.groupTabs(groupsMemo, effectiveGroup)
				})

				ui.Show(func() bool { return ctrl.redaction.Get() != domain.RedactedNone }, func() {
					ui.Row().Style(s.Width(s.Fill)).Children(func() {
						ui.Row().Style(redactionBannerStyle).Children(func() {
							theme.Icon(theme.IconEyeOff, 13, s.Palette.TextMuted)
							ui.Text(func() string {
								if ctrl.redaction.Get() == domain.RedactedAll {
									return "Names and addresses hidden"
								}
								return "Addresses hidden"
							}).Style(theme.FBody, s.TextColor(s.Palette.TextMuted))
							theme.SmallButton("Show", theme.ButtonSecondary, func() {
								ctrl.redaction.Set(domain.RedactedNone)
							})
						})
					})
				})
			}, func() {
				ui.Show(func() bool { return len(app.Machines.Get()) == 0 }, func() {
					theme.EmptyStateIcon(
						theme.IconServer,
						app.TLoc(loc, i18n.KeyServersEmptyTitle),
						app.TLoc(loc, i18n.KeyHomeEmpty),
						app.TLoc(loc, i18n.KeyServersNewServer),
						func() { OpenEditor(app, nil) },
					)
				}, func() {
					ui.Show(func() bool { return len(filteredMemo.Get()) == 0 }, func() {
						theme.EmptyStateIcon(
							theme.IconSearch,
							app.TLoc(loc, i18n.KeyCommonNoMatches),
							app.TLoc(loc, i18n.KeyCommonTryAnotherSearch),
							"",
							nil,
						)
					}, func() {
						ui.Show(isCompact, func() {
							ctrl.compactList(filteredMemo)
						}, func() {
							ctrl.desktopTable(filteredMemo, winSize)
						})
					})
				})
			})
		})

		// Mount ~/.ssh/config import modal dialog.
		ctrl.importDialog()
	})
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
		s.Hover(s.Background(theme.CFill7)),
	).Tooltip("Privacy / Redaction").Label("Privacy").Menu(func(m *ui.Menu) {
		cur := c.redaction.Peek()
		m.Item("Show Everything").Icon(theme.MenuIcon(theme.IconEye)).Checked(cur == domain.RedactedNone).OnClick(func() {
			c.redaction.Set(domain.RedactedNone)
		})
		m.Item("Hide Addresses").Icon(theme.MenuIcon(theme.IconEyeOff)).Checked(cur == domain.RedactedSensitive).OnClick(func() {
			c.redaction.Set(domain.RedactedSensitive)
		})
		m.Item("Hide Names and Addresses").Icon(theme.MenuIcon(theme.IconEyeOff)).Checked(cur == domain.RedactedAll).OnClick(func() {
			c.redaction.Set(domain.RedactedAll)
		})
	}).Children(func() {
		ui.Show(func() bool { return c.redaction.Get() == domain.RedactedNone }, func() {
			theme.Icon(theme.IconEye, 14, s.Color{})
		}, func() {
			theme.Icon(theme.IconEyeOff, 14, s.Color{})
		})
	})
}

func (c *controller) openQuickTerminal() {
	if id := c.selectedID.Peek(); id != uuid.Nil {
		if _, ok := c.app.MachineByID(id); ok {
			c.app.OpenTerminalForMachine(id)
			return
		}
	}
	if all := c.app.Machines.Peek(); len(all) > 0 {
		c.app.OpenTerminalForMachine(all[0].ID)
		return
	}
	c.app.ShowToast("Add a server first to open a terminal", theme.ToneWarn)
}

func (c *controller) desktopTable(filteredMemo *ui.Memo[[]domain.Machine], winSize ui.Reader[ui.Size]) {
	detailWidth := func() float32 {
		w := winSize.Get().Width
		if !theme.IsCompact(w) && !c.app.SidebarCollapsed.Get() {
			w -= theme.SidebarSpan
		}
		return w
	}
	showIdentity := ui.NewMemo(func() bool { return detailWidth() >= 680 })
	showMetrics := ui.NewMemo(func() bool { return detailWidth() >= 820 })
	showNet := ui.NewMemo(func() bool { return detailWidth() >= 960 })
	showLastUsed := ui.NewMemo(func() bool { return detailWidth() >= 1120 })

	theme.CardChrome(func() {
		// Batch action bar shown whenever one or more visible servers are multi-selected.
		ui.Show(func() bool { return len(c.selectedMachinesReactive(filteredMemo.Get())) > 0 }, func() {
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
						return fmt.Sprintf("%d selected", len(c.selectedMachinesReactive(filteredMemo.Get())))
					}).Style(theme.FBodyStrong, s.TextColor(theme.CAccent))
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
						theme.ButtonWith("Open Terminals", theme.IconSquareTerminal, theme.ButtonSecondary, theme.ButtonSmall, func() {
							selected := c.selectedMachines(filteredMemo.Peek())
							for _, m := range selected {
								c.app.OpenTerminalForMachine(m.ID)
							}
							c.clearMultiSelect()
						})
						theme.ButtonWith("Copy Addresses", theme.IconCopy, theme.ButtonSecondary, theme.ButtonSmall, func() {
							selected := c.selectedMachines(filteredMemo.Peek())
							addrs := make([]string, 0, len(selected))
							for _, m := range selected {
								if a := strings.TrimSpace(m.RemoteAddress); a != "" {
									addrs = append(addrs, a)
								}
							}
							if len(addrs) > 0 {
								ui.Current().WriteClipboard(strings.Join(addrs, "\n"))
								c.app.ShowToast(fmt.Sprintf("Copied %d addresses", len(addrs)), theme.ToneOK)
							}
						})
						theme.ButtonWith("Delete Selected", theme.IconTrash, theme.ButtonDanger, theme.ButtonSmall, func() {
							if len(c.selectedMachines(filteredMemo.Peek())) > 0 {
								c.confirmBatchDelete.Set(true)
							}
						})
						theme.SmallButton("Clear", theme.ButtonGhost, func() {
							c.clearMultiSelect()
						})
					})
				})

				// Explicit confirmation strip before batch-deleting servers & their private credentials.
				ui.Show(c.confirmBatchDelete.Get, func() {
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
							n := len(c.selectedMachinesReactive(filteredMemo.Get()))
							return fmt.Sprintf("Delete %d selected servers and their saved private credentials? This cannot be undone.", n)
						}).Style(theme.FBodyStrong, s.TextColor(theme.CDanger))
						ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
							theme.SmallButton("Cancel", theme.ButtonSecondary, func() {
								c.confirmBatchDelete.Set(false)
							})
							theme.SmallButton("Confirm Delete", theme.ButtonDanger, func() {
								selected := c.selectedMachines(filteredMemo.Peek())
								deleted := 0
								for _, m := range selected {
									if err := c.app.DeleteMachine(m.ID); err != nil {
										c.app.ShowToast("Delete failed: "+err.Error(), theme.ToneDanger)
										break
									}
									deleted++
								}
								c.clearMultiSelect()
								if deleted > 0 {
									c.app.ShowToast(fmt.Sprintf("Deleted %d servers", deleted), theme.ToneOK)
								}
							})
						})
					})
				})
			})
		})

		// Table Header Row
		ui.Row().Style(tableHeaderRowStyle).Children(func() {
			ui.ButtonBase().Label("Select All Servers").Tooltip("Select or deselect all visible servers").Style(
				s.Width(20),
				s.Height(20),
				s.Shrink(0),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Radius(5),
				s.Cursor(s.CursorPointer),
				s.Background(s.Transparent),
				s.Hover(s.Background(theme.CFill7)),
			).OnClick(func() {
				c.toggleSelectAll(filteredMemo.Peek())
			}).Children(func() {
				ui.Show(func() bool {
					list := filteredMemo.Get()
					sel := c.selectedIDs.Get()
					if len(list) == 0 {
						return false
					}
					for _, m := range list {
						if !sel[m.ID] {
							return false
						}
					}
					return true
				}, func() {
					theme.Icon(theme.IconSquareCheck, 14, theme.CAccent)
				}, func() {
					theme.Icon(theme.IconSquare, 14, s.Palette.TextMuted)
				})
			})
			ui.Row().Style(s.Grow(1), s.MinWidth(180)).Children(func() {
				theme.CapsLabel("Name", s.Color{})
			})
			ui.Row().Style(s.Width(162), s.Shrink(0)).Children(func() {
				theme.CapsLabel("Address", s.Color{})
			})
			ui.Show(showIdentity, func() {
				ui.Row().Style(s.Width(108), s.Shrink(0)).Children(func() {
					theme.CapsLabel("Identity", s.Color{})
				})
			})
			ui.Show(showMetrics, func() {
				ui.Row().Style(s.Width(44), s.Shrink(0)).Children(func() {
					theme.CapsLabel("CPU", s.Color{})
				})
				ui.Row().Style(s.Width(44), s.Shrink(0)).Children(func() {
					theme.CapsLabel("Mem", s.Color{})
				})
				ui.Row().Style(s.Width(44), s.Shrink(0)).Children(func() {
					theme.CapsLabel("Disk", s.Color{})
				})
			})
			ui.Show(showNet, func() {
				ui.Row().Style(s.Width(112), s.Shrink(0)).Children(func() {
					theme.CapsLabel("Net", s.Color{})
				})
			})
			ui.Show(showLastUsed, func() {
				ui.Row().Style(s.Width(74), s.Shrink(0)).Children(func() {
					theme.CapsLabel("Last used", s.Color{})
				})
			})
			ui.Row().Style(s.Width(136), s.Shrink(0), s.Justify(s.End)).Children(func() {
				theme.CapsLabel("Actions", s.Color{})
			})
		})

		theme.Hairline(false)

		// Table Body Rows
		ui.Column().Style(s.Width(s.Fill), s.PaddingTop(theme.S1), s.Gap(2)).Children(func() {
			ui.For(filteredMemo, func(m domain.Machine) uuid.UUID { return m.ID }, func(m domain.Machine) {
				c.desktopRow(m, showIdentity, showMetrics, showNet, showLastUsed)
			})
		})
	}, s.Padding(theme.S2))
}

func (c *controller) desktopRow(
	m domain.Machine,
	showIdentity, showMetrics, showNet, showLastUsed *ui.Memo[bool],
) {
	machine := m
	ident := c.lookupRedactedIdentity(machine)
	authLabel, authIcon, authTagStyle := c.resolveAuthTag(machine, ident)
	endpoint := formatEndpoint(machine, ident)
	title := displayMachineName(machine)
	flag := theme.Flag(title)
	tags := machine.Tags()

	metricsFn := func() *domain.ServerStatusInfo {
		all := c.app.MetricsByMachine.Get()
		if all == nil {
			return nil
		}
		return all[machine.ID]
	}

	row := ui.Row().Style(
		tableBodyRowStyle,
		s.Background(func() s.Color {
			if c.selectedID.Get() == machine.ID || c.selectedIDs.Get()[machine.ID] {
				return theme.CRowSelected
			}
			return s.Transparent
		}),
		s.Hover(s.Background(theme.CRowHover)),
	).OnClick(func() {
		id := machine.ID
		c.selectedID.Set(id)
		c.app.SelectMachine(&id)
	}).ContextMenu(func(menu *ui.Menu) {
		c.buildContextMenu(menu, machine)
	})

	row.Children(func() {
		// Multi-select checkbox for batch operations.
		ui.ButtonBase().Label("Select "+title).Style(
			s.Width(20),
			s.Height(20),
			s.Shrink(0),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Radius(5),
			s.Cursor(s.CursorPointer),
			s.Background(s.Transparent),
			s.Hover(s.Background(theme.CFill7)),
		).OnClick(func() {
			c.toggleMultiSelect(machine.ID)
		}).Children(func() {
			ui.Show(func() bool { return c.selectedIDs.Get()[machine.ID] }, func() {
				theme.Icon(theme.IconSquareCheck, 14, theme.CAccent)
			}, func() {
				theme.Icon(theme.IconSquare, 14, s.Palette.TextMuted)
			})
		})

		// Name + Flag + Group Pill + Second-line Tags/Comment (clipped to prevent column overlap)
		ui.Column().Style(s.Grow(1), s.MinWidth(180), s.Overflow(s.Clip), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
				if flag != "" {
					ui.Text(flag).Style(s.FontSize(14), s.Shrink(0))
				}
				ui.Text(func() string {
					if c.redaction.Get() == domain.RedactedAll {
						return "••••••"
					}
					return title
				}).Style(theme.FBodyStrong, s.SingleLine(true), s.MinWidth(0))
				if g := strings.TrimSpace(machine.Group); g != "" {
					ui.Row().Style(s.Shrink(0)).Children(func() {
						theme.Tag(g, "", theme.TagAccent)
					})
				}
			})
			comment := strings.TrimSpace(machine.Comment)
			if comment != "" || len(tags) > 0 {
				ui.Show(func() bool { return c.redaction.Get() == domain.RedactedNone }, func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4), s.MinWidth(0)).Children(func() {
						limit := min(2, len(tags))
						for _, t := range tags[:limit] {
							ui.Row().Style(s.Shrink(0)).Children(func() {
								theme.Tag("#"+t, "", theme.TagNeutral)
							})
						}
						if comment != "" {
							ui.Text(comment).Style(theme.FHelp, s.SingleLine(true), s.MinWidth(0))
						}
					})
				})
			}
		})

		// Address (monospace user@host:port)
		ui.Column().Style(s.Width(162), s.Shrink(0), s.Overflow(s.Clip), s.Gap(1)).Children(func() {
			ui.Text(func() string {
				if c.redaction.Get() != domain.RedactedNone {
					return "••••••"
				}
				return endpoint
			}).Style(theme.FCode, s.SingleLine(true))
			if pc := machine.ProxyCommand(); pc != "" {
				ui.Text("via ProxyCommand").Style(theme.FHelp, s.SingleLine(true))
			}
		})

		// Identity / Auth Badge
		ui.Show(showIdentity, func() {
			ui.Row().Style(s.Width(108), s.Shrink(0), s.Align(s.Center)).Children(func() {
				theme.Tag(authLabel, authIcon, authTagStyle)
			})
		})

		// Live CPU / Mem / Disk percentages
		ui.Show(showMetrics, func() {
			c.metricPercentCell(44, func() (float64, bool) {
				info := metricsFn()
				if info == nil {
					return 0, false
				}
				return float64(info.Processor.Summary.SumUsed), true
			})
			c.metricPercentCell(44, func() (float64, bool) {
				info := metricsFn()
				if info == nil || info.Memory.MemTotal <= 0 {
					return 0, false
				}
				return info.Memory.UsedPercent(), true
			})
			c.metricPercentCell(44, func() (float64, bool) {
				info := metricsFn()
				if info == nil {
					return 0, false
				}
				return maxDiskPercent(info.FileSystem)
			})
		})

		// Live Network Up/Down
		ui.Show(showNet, func() {
			ui.Row().Style(s.Width(112), s.Shrink(0), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					info := metricsFn()
					if info == nil {
						return "—"
					}
					rx, tx, ok := totalNetRates(info.Network)
					if !ok {
						return "—"
					}
					return fmt.Sprintf("↑%s ↓%s", formatRateShort(tx), formatRateShort(rx))
				}).Style(
					s.FontSize(theme.FontCode),
					theme.FTabular,
					s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true),
				)
			})
		})

		// Last Used
		ui.Show(showLastUsed, func() {
			ui.Row().Style(s.Width(74), s.Shrink(0), s.Align(s.Center)).Children(func() {
				ui.Text(formatRelativeTime(machine.LastConnection)).Style(
					theme.FHelp,
					theme.FTabular,
					s.SingleLine(true),
				)
			})
		})

		// Round Lucide Quick Actions: Terminal, SFTP, Monitor, Edit, Delete
		ui.Row().Style(s.Width(136), s.Shrink(0), s.Align(s.Center), s.Justify(s.End), s.Gap(theme.S1)).Children(func() {
			c.quickActionButtons(machine)
		})
	})
}

func (c *controller) metricPercentCell(width float32, valueFn func() (float64, bool)) {
	ui.Row().Style(s.Width(width), s.Shrink(0), s.Align(s.Center)).Children(func() {
		ui.Text(func() string {
			v, ok := valueFn()
			if !ok {
				return "—"
			}
			return fmt.Sprintf("%.0f%%", v)
		}).Style(
			s.FontSize(theme.FontBody),
			theme.FTabular,
			s.SingleLine(true),
			s.TextColor(func() s.Color {
				v, ok := valueFn()
				if !ok {
					return s.Palette.TextMuted
				}
				return theme.UsageColor(v, s.Palette.Text)
			}),
		)
	})
}

func (c *controller) compactList(filteredMemo *ui.Memo[[]domain.Machine]) {
	theme.CardChrome(func() {
		ui.For(filteredMemo, func(m domain.Machine) uuid.UUID { return m.ID }, func(m domain.Machine) {
			machine := m
			ident := c.lookupRedactedIdentity(machine)
			authLabel, authIcon, authTagStyle := c.resolveAuthTag(machine, ident)
			endpoint := formatEndpoint(machine, ident)
			title := displayMachineName(machine)
			flag := theme.Flag(title)
			tags := machine.Tags()

			ui.Column().Style(
				compactRowStyle,
				s.BorderWidth(0, 0, 0.5, 0),
				s.BorderColor(s.Palette.Border),
			).ContextMenu(func(menu *ui.Menu) {
				c.buildContextMenu(menu, machine)
			}).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
							if flag != "" {
								ui.Text(flag).Style(s.FontSize(15), s.Shrink(0))
							}
							ui.Text(func() string {
								if c.redaction.Get() == domain.RedactedAll {
									return "••••••"
								}
								return title
							}).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.SingleLine(true))
							if g := strings.TrimSpace(machine.Group); g != "" {
								theme.Tag(g, "", theme.TagAccent)
							}
						})
						ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
							ui.Text(func() string {
								if c.redaction.Get() != domain.RedactedNone {
									return "••••••"
								}
								return endpoint
							}).Style(theme.FCode, s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
							theme.Tag(authLabel, authIcon, authTagStyle)
						})
					})
					theme.Icon(theme.IconChevronRight, 14, theme.CInkTertiary)
				})

				if len(tags) > 0 {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.S1), s.Wrap(true)).Children(func() {
						for _, t := range tags {
							theme.Tag("#"+t, "", theme.TagNeutral)
						}
					})
				}

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
					c.quickActionButtons(machine)
				})
			})
		})
	})
}

func (c *controller) quickActionButtons(machine domain.Machine) {
	m := machine
	theme.IconButton(theme.IconSquareTerminal, "Terminal", theme.ButtonSecondary, theme.ButtonSmall, func() {
		c.app.OpenTerminalForMachine(m.ID)
	})
	theme.IconButton(theme.IconFolder, "SFTP", theme.ButtonGhost, theme.ButtonSmall, func() {
		if startDir := strings.TrimSpace(m.FileTransferLoginPath()); startDir != "" {
			c.app.OpenSFTPAtPath(m.ID, startDir)
			return
		}
		c.app.OpenSFTPForMachine(m.ID)
	})
	theme.IconButton(theme.IconActivity, "Monitor", theme.ButtonGhost, theme.ButtonSmall, func() {
		c.app.OpenMonitorForMachine(m.ID)
	})
	theme.IconButton(theme.IconPencil, "Edit", theme.ButtonGhost, theme.ButtonSmall, func() {
		id := m.ID
		OpenEditor(c.app, &id)
	})
	theme.IconButton(theme.IconTrash, "Delete", theme.ButtonGhost, theme.ButtonSmall, func() {
		if err := c.app.DeleteMachine(m.ID); err != nil {
			c.app.ShowToast("Delete failed: "+err.Error(), theme.ToneDanger)
			return
		}
		c.app.ShowToast("Deleted server "+displayMachineName(m), theme.ToneOK)
	})
}

func (c *controller) buildContextMenu(menu *ui.Menu, m domain.Machine) {
	machine := m
	menu.Item("Open Terminal").Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(func() {
		c.app.OpenTerminalForMachine(machine.ID)
	})
	menu.Item("Open SFTP").Icon(theme.MenuIcon(theme.IconFolder)).OnClick(func() {
		if startDir := strings.TrimSpace(machine.FileTransferLoginPath()); startDir != "" {
			c.app.OpenSFTPAtPath(machine.ID, startDir)
			return
		}
		c.app.OpenSFTPForMachine(machine.ID)
	})
	menu.Item("Open Monitor").Icon(theme.MenuIcon(theme.IconActivity)).OnClick(func() {
		c.app.OpenMonitorForMachine(machine.ID)
	})
	menu.Separator()
	menu.Item("Edit Server…").Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
		id := machine.ID
		OpenEditor(c.app, &id)
	})
	menu.Item("Duplicate").Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() {
		c.duplicateMachine(machine)
	})
	menu.Item("Copy Address").Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
		addr := strings.TrimSpace(machine.RemoteAddress)
		if addr != "" {
			ui.Current().WriteClipboard(addr)
			c.app.ShowToast("Copied address "+addr, theme.ToneOK)
		}
	})
	menu.Item("Copy SSH Command").Icon(theme.MenuIcon(theme.IconTerminal)).OnClick(func() {
		cmd := machine.SSHCommand(nil, true)
		ui.Current().WriteClipboard(cmd)
		c.app.ShowToast("Copied SSH command", theme.ToneOK)
	})
	menu.Item("Forget Host Key").Icon(theme.MenuIcon(theme.IconKeyRound)).OnClick(func() {
		removed, err := c.app.ForgetKnownHostForMachine(machine)
		if err != nil {
			c.app.ShowToast("Forget host key failed: "+err.Error(), theme.ToneDanger)
			return
		}
		if removed {
			c.app.ShowToast("Removed saved host key for "+displayMachineName(machine), theme.ToneOK)
		} else {
			c.app.ShowToast("No saved host key for "+displayMachineName(machine), theme.ToneNeutral)
		}
	})
	menu.Separator()
	menu.Item("Delete").Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() {
		if err := c.app.DeleteMachine(machine.ID); err != nil {
			c.app.ShowToast("Delete failed: "+err.Error(), theme.ToneDanger)
			return
		}
		c.app.ShowToast("Deleted server "+displayMachineName(machine), theme.ToneOK)
	})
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
	if t.IsZero() || t.Unix() <= 0 {
		return "Never"
	}
	d := time.Since(t)
	if d < 0 {
		return "Just now"
	}
	switch {
	case d < time.Minute:
		return "Just now"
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
