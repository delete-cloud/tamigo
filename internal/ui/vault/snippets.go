package vault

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

const snippetGroupAll = "All"

type batchTarget struct {
	Machine  domain.Machine
	Selected *ui.Signal[bool]
}

type snippetsController struct {
	app           *state.AppState
	query         *ui.Signal[string]
	selectedGroup *ui.Signal[string]

	// Editor sheet signals.
	editorOpen *ui.Signal[bool]
	editingID  *ui.Signal[uuid.UUID]
	name       *ui.Signal[string]
	group      *ui.Signal[string]
	iconChoice *ui.Signal[string]
	code       *ui.Signal[string]
	comment    *ui.Signal[string]
	editorErr  *ui.Signal[string]
	runErrOpen *ui.Signal[bool]

	confirm *ui.Signal[*theme.Confirm]

	*snippetBatchSheet
}

type snippetBatchSheet struct {
	batchOpen      *ui.Signal[bool]
	batchSnippetID *ui.Signal[uuid.UUID]
	batchTitle     *ui.Signal[string]
	batchCode      *ui.Signal[string]
	batchTargets   *ui.Signal[[]batchTarget]
	batchQuery     *ui.Signal[string]
	batchRun       *ui.Signal[*snippetBatch]
	confirmClose   *ui.Signal[bool]
	batchErr       *ui.Signal[string]
}

func newSnippetsController(app *state.AppState) *snippetsController {
	return &snippetsController{
		app:               app,
		snippetBatchSheet: newSnippetBatchSheet(),
		query:             ui.NewSignal(""),
		selectedGroup:     ui.NewSignal(snippetGroupAll),
		editorOpen:        ui.NewSignal(false),
		editingID:         ui.NewSignal(uuid.Nil),
		name:              ui.NewSignal(""),
		group:             ui.NewSignal(""),
		iconChoice:        ui.NewSignal("terminal"),
		code:              ui.NewSignal(""),
		comment:           ui.NewSignal(""),
		editorErr:         ui.NewSignal(""),
		runErrOpen:        ui.NewSignal(false),
		confirm:           ui.NewSignal[*theme.Confirm](nil),
	}
}

func newSnippetBatchSheet() *snippetBatchSheet {
	return &snippetBatchSheet{
		batchOpen:      ui.NewSignal(false),
		batchSnippetID: ui.NewSignal(uuid.Nil),
		batchTitle:     ui.NewSignal(""),
		batchCode:      ui.NewSignal(""),
		batchTargets:   ui.NewSignalFunc([]batchTarget{}, nil),
		batchQuery:     ui.NewSignal(""),
		batchRun:       ui.NewSignal[*snippetBatch](nil),
		confirmClose:   ui.NewSignal(false),
		batchErr:       ui.NewSignal(""),
	}
}

func (c *snippetsController) openCreate() {
	c.closeBatch()
	c.editingID.Set(uuid.Nil)
	c.name.Set("")
	c.group.Set("")
	c.iconChoice.Set("terminal")
	c.code.Set("#!/bin/bash\n")
	c.comment.Set("")
	c.editorErr.Set("")
	c.editorOpen.Set(true)
}

func (c *snippetsController) openEdit(sn domain.Snippet) {
	c.closeBatch()
	c.editingID.Set(sn.ID)
	c.name.Set(sn.Name)
	c.group.Set(sn.Group)
	c.iconChoice.Set(sn.Icon())
	c.code.Set(sn.Code)
	c.comment.Set(sn.Comment)
	c.editorErr.Set("")
	c.editorOpen.Set(true)
}

func (c *snippetsController) save() {
	id := c.editingID.Peek()
	if id == uuid.Nil {
		id = uuid.New()
	}
	sn := domain.Snippet{
		ID:      id,
		Name:    strings.TrimSpace(c.name.Peek()),
		Group:   c.group.Peek(),
		Code:    c.code.Peek(),
		Comment: c.comment.Peek(),
	}
	sn.SetIcon(c.iconChoice.Peek())
	if err := sn.Validate(); err != nil {
		c.editorErr.Set(err.Error())
		return
	}
	if err := c.app.SaveSnippet(sn); err != nil {
		c.editorErr.Set(err.Error())
		return
	}
	c.editorErr.Set("")
	c.editorOpen.Set(false)
}

func (c *snippetsController) duplicateSnippet(sn domain.Snippet) {
	cp := sn.SyncContent()
	cp.ID = uuid.New()
	cp.Name = sn.Name + " copy"
	if err := c.app.SaveSnippet(cp); err != nil {
		c.app.ShowToast(text(c.app, "Duplicate failed: ", "复制副本失败：")+err.Error(), theme.ToneDanger)
		return
	}
}

func (c *snippetsController) runInTerminal(sn domain.Snippet) {
	var targetID uuid.UUID
	if sel := c.app.SelectedMachineID.Peek(); sel != nil {
		targetID = *sel
	} else if all := c.app.Machines.Peek(); len(all) > 0 {
		targetID = all[0].ID
	}
	if targetID == uuid.Nil {
		c.app.ShowToast(text(c.app, "Add a server first to run in Terminal", "请先添加服务器，再在终端运行"), theme.ToneWarn)
		return
	}
	c.app.OpenTerminalWithSnippet(targetID, sn.Code)
}

func (c *snippetsController) openBatch(sn domain.Snippet) {
	c.resetBatch()
	c.editorOpen.Set(false)
	machines := c.app.Machines.Peek()
	targets := make([]batchTarget, len(machines))
	for i, m := range machines {
		targets[i] = batchTarget{
			Machine:  m,
			Selected: ui.NewSignal(false),
		}
	}
	c.batchSnippetID.Set(sn.ID)
	c.batchTitle.Set(sn.Name)
	c.batchCode.Set(sn.Code)
	c.batchTargets.Set(targets)
	c.batchErr.Set("")
	c.batchQuery.Set("")
	c.batchOpen.Set(true)
}

func (c *snippetsController) runSnippet(item domain.Snippet) {
	if strings.TrimSpace(item.Code) == "" {
		c.runErrOpen.Set(true)
		return
	}
	c.openBatch(item)
}

func (c *snippetsController) page() ui.Element {
	if sheet := snippetWindows[snippetWindow{ui.Current(), c.app}]; sheet != nil {
		c.snippetBatchSheet = sheet
	} else {
		// A standalone page has no shell to own its batch.
		ui.OnCleanup(c.closeBatch)
	}

	groupsMemo := ui.NewMemoFunc(func() []string {
		seen := make(map[string]struct{})
		for _, sn := range c.app.Snippets.Get() {
			if sn.Group != "" {
				seen[sn.Group] = struct{}{}
			}
		}
		out := []string{snippetGroupAll}
		extra := make([]string, 0, len(seen))
		for g := range seen {
			extra = append(extra, g)
		}
		slices.Sort(extra)
		return append(out, extra...)
	}, slices.Equal)

	effectiveGroup := ui.NewMemo(func() string {
		cur := c.selectedGroup.Get()
		groups := groupsMemo.Get()
		if cur != snippetGroupAll && !slices.Contains(groups, cur) {
			return snippetGroupAll
		}
		return cur
	})

	filteredMemo := ui.NewMemoFunc(func() []domain.Snippet {
		q := strings.TrimSpace(c.query.Get())
		grp := effectiveGroup.Get()
		all := c.app.Snippets.Get()
		out := make([]domain.Snippet, 0, len(all))
		for _, sn := range all {
			if grp != snippetGroupAll && sn.Group != grp {
				continue
			}
			if q != "" && !sn.MatchesSearch(q) {
				continue
			}
			out = append(out, sn)
		}
		slices.SortFunc(out, func(a, b domain.Snippet) int {
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
		return out
	}, nil)

	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompactSize(winSize.Get())
	})

	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.DynamicOn(c.app.Locale.Get, func(loc i18n.Locale) {
			ui.DynamicOn(isCompact.Get, func(compact bool) {
				if compact {
					tbCompact := theme.ToolbarSpec{
						Primary: &theme.ToolbarAction{
							Title:   c.app.TLoc(loc, i18n.KeySnippetsNew),
							Icon:    theme.IconPlus,
							Primary: true,
							OnClick: c.openCreate,
						},
						Search:       c.query,
						SearchPrompt: c.app.TLoc(loc, i18n.KeySnippetsSearch),
						Compact: &theme.CompactBar{
							Title:   func() string { return c.app.TLoc(loc, i18n.KeyNavSnippets) },
							Filters: func() { c.groupChips(loc, groupsMemo, effectiveGroup) },
						},
					}
					theme.PageScaffold("", tbCompact, true, func() {
						theme.DesktopPageTitle(c.app.TLoc(loc, i18n.KeyNavSnippets))
					}, func() {
						ui.Show(func() bool { return len(c.app.Snippets.Get()) == 0 }, func() {
							theme.EmptyStateIcon(
								theme.IconCodeXML,
								c.app.TLoc(loc, i18n.KeySnippetsEmptyTitle),
								c.app.TLoc(loc, i18n.KeySnippetsEmptyDesc),
								c.app.TLoc(loc, i18n.KeySnippetsNew),
								c.openCreate,
							)
						}, func() {
							ui.Show(func() bool { return len(filteredMemo.Get()) == 0 }, func() {
								theme.EmptyStateIcon(
									theme.IconSearch,
									c.app.TLoc(loc, i18n.KeyCommonNoMatches),
									c.app.TLoc(loc, i18n.KeyCommonTryAnotherSearch),
									"",
									nil,
								)
							}, func() {
								ui.Column().Style(
									s.Width(s.Fill),
									s.Columns(s.Repeat(1, s.Fr(1))),
									s.Gap(theme.S3),
								).Children(func() {
									ui.For(filteredMemo, func(sn domain.Snippet) uuid.UUID { return sn.ID }, func(sn domain.Snippet) {
										c.snippetCard(sn)
									})
								})
							})
						})
					})
					return
				}

				tbDesktop := theme.ToolbarSpec{
					Leading: func() {
						ui.Show(func() bool { return len(groupsMemo.Get()) > 1 }, func() {
							c.groupTabs(groupsMemo, effectiveGroup)
						})
					},
					Primary: &theme.ToolbarAction{
						Title:   c.app.TLoc(loc, snipParityNewSnippet),
						Icon:    theme.IconPlus,
						Primary: true,
						OnClick: c.openCreate,
					},
					Search:       c.query,
					SearchPrompt: c.app.TLoc(loc, snipParitySearch),
					Compact:      nil,
				}
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(0)).Children(func() {
					theme.Toolbar(tbDesktop)
					ui.Column().Style(
						s.Width(s.Fill), s.Grow(1), s.MinHeight(0),
						s.PaddingLeft(theme.S6), s.PaddingRight(theme.S6),
						s.PaddingTop(theme.S3), s.PaddingBottom(theme.S6),
						s.Gap(0),
					).Children(func() {
						ui.Text(c.app.TLoc(loc, snipParityPageTitle)).Style(theme.FPageTitle, s.TextColor(theme.CInk), s.Height(31), s.Shrink(0), s.SingleLine(true))
						ui.DynamicOn(func() [2]int {
							return [2]int{len(c.app.Snippets.Get()), len(filteredMemo.Get())}
						}, func(st [2]int) {
							switch {
							case st[0] == 0:
								theme.CardChrome(func() {
									ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.S3)).Children(func() {
										theme.Icon(theme.IconCodeXML, 32, theme.CInkTertiary)
										ui.Text(c.app.TLoc(loc, snipParityEmptyAll)).Style(theme.FSectionTitle, s.TextColor(theme.CInk))
										theme.Button(c.app.TLoc(loc, snipParityNewSnippet), theme.ButtonPrimary, c.openCreate)
									})
								}, s.Width(s.Fill), s.Height(200), s.MarginTop(theme.S5), s.Shrink(0))
							case st[1] == 0:
								theme.CardChrome(func() {
									ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.S3)).Children(func() {
										theme.Icon(theme.IconSearch, 32, theme.CInkTertiary)
										ui.Text(c.app.TLoc(loc, i18n.KeyCommonNoMatches)).Style(theme.FSectionTitle, s.TextColor(theme.CInk))
									})
								}, s.Width(s.Fill), s.Height(200), s.MarginTop(theme.S5), s.Shrink(0))
							default:
								scroll := ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MarginTop(theme.S5))
								sz := scroll.Size()
								gridCols := ui.NewMemo(func() int {
									w := sz.Get().Width
									if w <= 0 {
										w = winSize.Get().Width - 2*theme.S6
									}
									available := max(float32(280), w)
									return max(1, int((available+theme.S3)/(280+theme.S3)))
								})
								scroll.Children(func() {
									ui.DynamicOn(gridCols.Get, func(cols int) {
										ui.Column().Style(
											s.Width(s.Fill),
											s.Columns(s.Repeat(cols, s.Fr(1))),
											s.Gap(theme.S3),
											s.PaddingBottom(theme.S3),
										).Children(func() {
											ui.For(filteredMemo, func(sn domain.Snippet) uuid.UUID { return sn.ID }, c.snippetTile)
										})
									})
								})
							}
						})
					})
				})
			})
		})

		c.editorDialog()
		theme.ConfirmDialog(c.confirm)
		ui.Show(func() bool { return !c.app.Locked.Get() }, c.batchDialog)
		ui.DynamicOn(c.app.Locale.Get, func(loc i18n.Locale) {
			ui.AlertDialog(c.runErrOpen, c.app.TLoc(loc, snipParityNoCommand), "", ui.AlertButton{Label: c.app.TLoc(loc, snipParityOK)})
		})
	})
}

func (c *snippetsController) groupTabs(groupsMemo *ui.Memo[[]string], effectiveGroup *ui.Memo[string]) {
	ui.Row().Style(
		s.Align(s.Center),
		s.Padding(2),
		s.Gap(2),
		s.Radius(8),
		s.Background(theme.CTabTrack),
	).Children(func() {
		ui.For(groupsMemo, func(g string) string { return g }, func(g string) {
			grp := g
			ui.ButtonBase().Style(
				s.MinWidth(52),
				s.Height(24),
				s.PaddingX(13),
				s.Radius(6),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Background(func() s.Color {
					if effectiveGroup.Get() == grp {
						return theme.CTabSelected
					}
					return s.Transparent
				}),
			).OnClick(func() {
				c.selectedGroup.Set(grp)
			}).Children(func() {
				ui.Text(func() string {
					if grp == snippetGroupAll {
						return c.app.T(i18n.KeyCommonAll)
					}
					return grp
				}).Style(
					s.FontSize(12.5),
					s.FontWeight(func() s.Weight {
						if effectiveGroup.Get() == grp {
							return s.Medium
						}
						return s.Regular
					}),
					s.TextColor(s.Palette.Text),
					s.SingleLine(true),
				)
			})
		})
	})
}

func (c *snippetsController) snippetTile(sn domain.Snippet) {
	item := sn
	theme.CardChrome(func() {
		ui.DynamicOn(c.app.Locale.Get, func(loc i18n.Locale) {
			nameOrUntitled := item.Name
			if nameOrUntitled == "" {
				nameOrUntitled = c.app.TLoc(loc, snipParityUntitled)
			}
			ui.Row().Style(s.Width(s.Fill), s.Height(40), s.Shrink(0), s.Gap(8), s.Align(s.Start)).Children(func() {
				theme.SymbolTile(resolveSnippetIcon(item), 28, true).Style(s.Width(28), s.Height(28), s.Shrink(0))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1), s.MarginTop(0)).Children(func() {
					ui.Text(nameOrUntitled).Style(theme.FBodyStrong, s.SingleLine(true), s.Height(17), s.Width(s.Fill))
					if item.Comment != "" {
						ui.Text(item.Comment).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Height(14), s.Width(s.Fill))
					}
				})
				if item.Group != "" {
					theme.Tag(item.Group, "", theme.TagNeutral).Style(s.MarginTop(4), s.Shrink(0), s.MarginLeft(4))
				}
			})

			ui.Column().Style(
				s.Width(s.Fill),
				s.Height(70),
				s.Shrink(0),
				s.PaddingLeft(8),
				s.PaddingRight(8),
				s.PaddingTop(6),
				s.PaddingBottom(6),
				s.Radius(theme.RadiusMD),
				s.Background(theme.CTerminalBg),
				s.Overflow(s.Clip),
			).Children(func() {
				ui.Text(strings.TrimSpace(item.Code)).Style(
					s.Font("monospace"),
					s.FontSize(theme.FontCode),
					s.TextColor(theme.CTerminalFg),
					s.MaxLines(3),
				)
			})

			ui.Row().Style(s.Width(s.Fill), s.Height(22), s.Shrink(0), s.MarginTop(theme.S2), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				theme.IconButton(theme.IconSquareTerminal, c.app.TLoc(loc, i18n.KeySnippetsRunInTerm), theme.ButtonGhost, theme.ButtonSmall, func() {
					c.runInTerminal(item)
				}).Style(s.Width(22), s.Height(22))
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.Shrink(0)).Children(func() {
					theme.SmallButton(c.app.TLoc(loc, i18n.KeyCommonEdit), theme.ButtonGhost, func() { c.openEdit(item) })
					theme.ButtonWith(c.app.TLoc(loc, snipParityRunEllipsis), theme.IconPlay, theme.ButtonSecondary, theme.ButtonSmall, func() {
						c.runSnippet(item)
					}).Label(c.app.TLoc(loc, i18n.KeySnippetsBatchRun))
				})
			})
		})
	}, s.Width(s.Fill), s.Height(172), s.Shrink(0), s.Padding(theme.S4), s.Gap(0), s.Overflow(s.Clip)).ContextMenu(func(m *ui.Menu) {
		c.desktopSnippetMenu(m, item)
	})
}

func (c *snippetsController) desktopSnippetMenu(m *ui.Menu, item domain.Snippet) {
	m.Item(c.app.TLoc(c.app.Locale.Peek(), snipParityRunEllipsis)).OnClick(func() { c.runSnippet(item) })
	m.Item(c.app.TLoc(c.app.Locale.Peek(), snipParityEditEllipsis)).OnClick(func() { c.openEdit(item) })
	m.Item(c.app.TLoc(c.app.Locale.Peek(), snipParityDuplicate)).OnClick(func() { c.duplicateSnippet(item) })
	m.Item(c.app.TLoc(c.app.Locale.Peek(), snipParityCopyCommand)).OnClick(func() { ui.Current().WriteClipboard(item.Code) })
	m.Separator()
	m.Item(c.app.TLoc(c.app.Locale.Peek(), snipParityDeleteEllipsis)).Danger().OnClick(func() { c.deleteSnippetParity(item) })
}

func (c *snippetsController) deleteSnippetParity(item domain.Snippet) {
	loc := c.app.Locale.Peek()
	title := c.app.TLoc(loc, snipParityDeleteUntitled)
	if item.Name != "" {
		title = fmt.Sprintf(c.app.TLoc(loc, snipParityDeleteNamed), item.Name)
	}
	c.confirm.Set(&theme.Confirm{
		Title:   title,
		Message: "",
		Cancel:  c.app.TLoc(loc, i18n.KeyCommonCancel),
		Action:  c.app.TLoc(loc, i18n.KeyCommonDelete),
		OnConfirm: func() {
			if err := c.app.DeleteSnippet(item.ID); err != nil {
				c.app.ShowToast(text(c.app, "Delete failed: ", "删除失败：")+err.Error(), theme.ToneDanger)
			}
		},
	})
}

func (c *snippetsController) editorDialog() {
	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompactSize(winSize.Get())
	})
	canSaveMemo := ui.NewMemo(func() bool {
		return strings.TrimSpace(c.name.Get()) != "" && strings.TrimSpace(c.code.Get()) != ""
	})

	ui.DialogBase(c.editorOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(
			s.Background(theme.CScrim),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.PaddingTop(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Top
				}
				return theme.S5
			}),
			s.PaddingBottom(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Bottom
				}
				return theme.S5
			}),
			s.PaddingLeft(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Left
				}
				return theme.S5
			}),
			s.PaddingRight(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Right
				}
				return theme.S5
			}),
		)
		panel.Style(
			s.Width(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(560)
			}),
			s.Height(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(560)
			}),
			s.MaxWidth(s.Fill),
			s.MaxHeight(s.Fill),
			s.Padding(0),
			s.Gap(0),
			s.Background(theme.CSurfaceSolid),
			s.Radius(theme.RadiusCard),
			s.Overflow(s.Clip),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Opacity: true, Pose: true}),
			s.Enter(s.Opacity(0), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Scale(0.96)),
		)

		panel.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(0), s.Padding(0)).Children(func() {
				ui.DynamicOn(c.app.Locale.Get, func(loc i18n.Locale) {
					ui.Row().Style(
						s.Width(s.Fill), s.Height(52), s.Shrink(0),
						s.PaddingLeft(20), s.PaddingRight(20), s.Align(s.Center),
					).Children(func() {
						ui.Text(func() string {
							if c.editingID.Get() == uuid.Nil {
								return c.app.TLoc(loc, snipParityNewSnippet)
							}
							return c.app.TLoc(loc, snipParityEditTitle)
						}).Style(theme.FSheetTitle, s.TextColor(theme.CInk), s.SingleLine(true))
					})
					theme.Hairline(false)

					ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
						ui.Column().Style(
							s.Width(s.Fill), s.Gap(14),
							s.PaddingLeft(20), s.PaddingRight(20),
							s.PaddingTop(16), s.PaddingBottom(8),
						).Children(func() {
							ui.Show(func() bool { return c.editorErr.Get() != "" }, func() {
								ui.Row().Style(errorBannerStyle).Children(func() {
									theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
									ui.Text(c.editorErr).Style(theme.FHelp, s.TextColor(theme.CDanger))
								})
							})

							ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S4), s.Shrink(0)).Children(func() {
								snipParityFormField(c.app.TLoc(loc, i18n.KeyCommonName), func() {
									theme.TextField(c.name, c.app.TLoc(loc, snipParityRestartNginx), false).Label("Snippet name")
								}, s.Grow(1), s.MinWidth(0))
								snipParityFormField(c.app.TLoc(loc, i18n.KeyCommonGroup), func() {
									theme.TextField(c.group, c.app.TLoc(loc, i18n.KeyCommonDefault), false).Label("Snippet group")
								}, s.Grow(1), s.MinWidth(0))
							})

							snipParityFormField(c.app.TLoc(loc, i18n.KeySnippetsIcon), func() {
								ui.DynamicOn(c.editorOpen.Get, func(_ bool) {
									choices := slices.Clone(snipParitySymbolChoices)
									cur := c.iconChoice.Peek()
									if !slices.Contains(choices, cur) {
										choices = append([]string{cur}, choices[:len(choices)-1]...)
									}
									ui.Column().Style(
										s.Width(s.Fill), s.Height(76), s.Shrink(0),
										s.Padding(theme.S2), s.Gap(4),
										s.Radius(theme.RadiusLG), s.Background(theme.CFill6),
									).Children(func() {
										for r := 0; r < 2; r++ {
											ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Shrink(0)).Children(func() {
												for col := 0; col < 12; col++ {
													sym := choices[r*12+col]
													ui.ButtonBase().Style(
														s.Grow(1), s.MinWidth(0), s.Height(28), s.Radius(6),
														s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
														s.Background(func() s.Color {
															if c.iconChoice.Get() == sym {
																return theme.CAccentSolid
															}
															return s.Transparent
														}),
														s.TextColor(func() s.Color {
															if c.iconChoice.Get() == sym {
																return theme.COnAccent
															}
															return s.Palette.Text
														}),
													).OnClick(func() {
														c.iconChoice.Set(sym)
													}).Tooltip(sym).Label(sym).Children(func() {
														theme.Icon(snipParityIconForSF(sym), 14, s.Color{})
													})
												}
											})
										}
									})
								})
							}, s.Shrink(0))

							snipParityFormField(c.app.TLoc(loc, snipParityCommandCaption), func() {
								ui.TextArea(c.code).Placeholder("").Capitalize(ui.CapitalizeNone).Autocorrect(false).Lines(4, 10).Label("Snippet command").Style(
									s.Width(s.Fill), s.Height(160), s.Shrink(0),
									s.Font("monospace"), s.FontSize(theme.FontCode),
									s.Radius(theme.RadiusMD), s.Background(theme.CTerminalBg),
									s.TextColor(theme.CTerminalFg), s.PlaceholderColor(theme.CTerminalMuted),
									s.Padding(8),
								)
							}, s.Shrink(0))

							snipParityFormField(c.app.TLoc(loc, i18n.KeyCommonComment), func() {
								theme.TextField(c.comment, c.app.TLoc(loc, snipParityOptional), false).Label("Snippet comment")
							}, s.Shrink(0))
						})
					})

					theme.Hairline(false)

					ui.Column().Style(
						s.Width(s.Fill), s.Height(56), s.Shrink(0),
						s.PaddingLeft(20), s.PaddingRight(20), s.PaddingBottom(12), s.Justify(s.End),
					).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Height(44), s.Align(s.Center), s.Justify(s.End), s.Gap(theme.S2)).Children(func() {
							ui.Show(func() bool { return c.editingID.Get() != uuid.Nil }, func() {
								theme.Button(c.app.TLoc(loc, snipParityDeleteEllipsis), theme.ButtonSecondary, func() {
									id := c.editingID.Peek()
									c.editorOpen.Set(false)
									for _, sn := range c.app.Snippets.Peek() {
										if sn.ID == id {
											c.deleteSnippetParity(sn)
											break
										}
									}
								})
							})
							ui.Spacer()
							theme.Button(c.app.TLoc(loc, i18n.KeyCommonCancel), theme.ButtonSecondary, func() { c.editorOpen.Set(false) })
							theme.Button(func() string {
								if c.editingID.Get() == uuid.Nil {
									return c.app.TLoc(loc, snipParityCreate)
								}
								return c.app.TLoc(loc, i18n.KeyCommonSave)
							}, theme.ButtonPrimary, c.save).Disabled(func() bool { return !canSaveMemo.Get() })
						})
					})
				})
			})
		})
	})
}

func (c *snippetsController) batchDialog() {
	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompactSize(winSize.Get())
	})

	ui.Watch(c.batchOpen.Get, func(open, _ bool) {
		if open {
			return
		}
		// MyGo dismisses on Escape or backdrop click as well as Close.
		if run := c.batchRun.Peek(); run != nil && run.running.Peek() {
			c.batchOpen.Set(true)
			c.confirmClose.Set(true)
			return
		}
		c.resetBatch()
	})
	ui.DialogBase(c.batchOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(
			s.Background(theme.CScrim),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.PaddingTop(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Top
				}
				return theme.S5
			}),
			s.PaddingBottom(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Bottom
				}
				return theme.S5
			}),
			s.PaddingLeft(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Left
				}
				return theme.S5
			}),
			s.PaddingRight(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Right
				}
				return theme.S5
			}),
		)
		panel.Style(
			s.Width(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				if c.batchRun.Get() == nil {
					return s.Px(520)
				}
				return s.Px(820)
			}),
			s.Height(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(470)
			}),
			s.MaxWidth(s.Fill),
			s.MaxHeight(s.Fill),
			s.Padding(0),
			s.Gap(0),
			s.Background(theme.CSurfaceSolid),
			s.Radius(theme.RadiusCard),
			s.Overflow(s.Clip),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Opacity: true, Pose: true}),
			s.Enter(s.Opacity(0), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Scale(0.96)),
		)

		panel.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(0)).Children(func() {
				ui.DynamicOn(c.app.Locale.Get, func(loc i18n.Locale) {
					ui.Row().Style(
						s.Width(s.Fill), s.Height(52), s.Shrink(0),
						s.PaddingLeft(theme.S5), s.PaddingRight(theme.S5), s.Align(s.Center),
					).Children(func() {
						ui.Text(func() string {
							return fmt.Sprintf(c.app.TLoc(loc, snipParityRunNamed), c.batchTitle.Get())
						}).Style(theme.FSheetTitle, s.TextColor(theme.CInk), s.SingleLine(true))
					})
					theme.Hairline(false)
					ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(0)).Children(func() {
						ui.DynamicOn(c.batchRun.Get, func(run *snippetBatch) {
							if run == nil {
								c.batchPicker()
							} else {
								c.batchRunningView(run)
							}
						})
					})
					theme.Hairline(false)
					ui.Column().Style(
						s.Width(s.Fill), s.Shrink(0),
						s.PaddingLeft(theme.S5), s.PaddingRight(theme.S5),
						s.PaddingTop(4), s.PaddingBottom(theme.S3), s.Gap(0),
					).Children(c.batchFooter)
				})
			})
		})
	})
}

func resolveSnippetIcon(sn domain.Snippet) theme.IconName {
	raw := strings.TrimSpace(sn.Icon())
	if raw != "" && theme.HasIcon(theme.IconName(raw)) {
		return theme.IconName(raw)
	}
	return snipParityIconForSF(raw)
}

func formatDurationShort(d time.Duration) string {
	if d < time.Millisecond {
		return "<1ms"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}
