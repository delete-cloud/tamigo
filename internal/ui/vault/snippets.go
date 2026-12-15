package vault

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const snippetGroupAll = "All"

var curatedSnippetIcons = []theme.IconName{
	theme.IconTerminal,
	theme.IconCodeXML,
	theme.IconRefreshCW,
	theme.IconServer,
	theme.IconCPU,
	theme.IconHardDrive,
	theme.IconNetwork,
	theme.IconDatabase,
	theme.IconContainer,
	theme.IconShield,
	theme.IconZap,
	theme.IconFileText,
}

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
	iconChoice *ui.Signal[theme.IconName]
	code       *ui.Signal[string]
	comment    *ui.Signal[string]
	editorErr  *ui.Signal[string]

	// Batch Run sheet signals.
	batchOpen      *ui.Signal[bool]
	batchSnippetID *ui.Signal[uuid.UUID]
	batchTitle     *ui.Signal[string]
	batchCode      *ui.Signal[string]
	batchTargets   *ui.Signal[[]batchTarget]
	batchRunning   *ui.Signal[bool]
	batchErr       *ui.Signal[string]
	batchResults   *ui.Signal[[]state.SnippetRunResult]
}

func newSnippetsController(app *state.AppState) *snippetsController {
	return &snippetsController{
		app:            app,
		query:          ui.NewSignal(""),
		selectedGroup:  ui.NewSignal(snippetGroupAll),
		editorOpen:     ui.NewSignal(false),
		editingID:      ui.NewSignal(uuid.Nil),
		name:           ui.NewSignal(""),
		group:          ui.NewSignal(""),
		iconChoice:     ui.NewSignal(theme.IconTerminal),
		code:           ui.NewSignal(""),
		comment:        ui.NewSignal(""),
		editorErr:      ui.NewSignal(""),
		batchOpen:      ui.NewSignal(false),
		batchSnippetID: ui.NewSignal(uuid.Nil),
		batchTitle:     ui.NewSignal(""),
		batchCode:      ui.NewSignal(""),
		batchTargets:   ui.NewSignalFunc([]batchTarget{}, nil),
		batchRunning:   ui.NewSignal(false),
		batchErr:       ui.NewSignal(""),
		batchResults:   ui.NewSignalFunc([]state.SnippetRunResult{}, nil),
	}
}

func (c *snippetsController) openCreate() {
	c.batchOpen.Set(false)
	c.editingID.Set(uuid.Nil)
	c.name.Set("")
	c.group.Set("")
	c.iconChoice.Set(theme.IconTerminal)
	c.code.Set("")
	c.comment.Set("")
	c.editorErr.Set("")
	c.editorOpen.Set(true)
}

func (c *snippetsController) openEdit(sn domain.Snippet) {
	c.batchOpen.Set(false)
	c.editingID.Set(sn.ID)
	c.name.Set(sn.Name)
	c.group.Set(sn.Group)
	c.iconChoice.Set(resolveSnippetIcon(sn))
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
		Group:   strings.TrimSpace(c.group.Peek()),
		Code:    c.code.Peek(),
		Comment: strings.TrimSpace(c.comment.Peek()),
	}
	sn.SetIcon(string(c.iconChoice.Peek()))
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
	c.app.ShowToast("Saved snippet "+sn.Name, theme.ToneOK)
}

func (c *snippetsController) duplicateSnippet(sn domain.Snippet) {
	cp := sn.SyncContent()
	cp.ID = uuid.New()
	cp.Name = sn.Name + " copy"
	if err := c.app.SaveSnippet(cp); err != nil {
		c.app.ShowToast("Duplicate failed: "+err.Error(), theme.ToneDanger)
		return
	}
	c.app.ShowToast("Duplicated snippet "+cp.Name, theme.ToneOK)
}

func (c *snippetsController) runInTerminal(sn domain.Snippet) {
	var targetID uuid.UUID
	if sel := c.app.SelectedMachineID.Peek(); sel != nil {
		targetID = *sel
	} else if all := c.app.Machines.Peek(); len(all) > 0 {
		targetID = all[0].ID
	}
	if targetID == uuid.Nil {
		c.app.ShowToast("Add a server first to run in Terminal", theme.ToneWarn)
		return
	}
	c.app.OpenTerminalWithSnippet(targetID, sn.Code)
}

func (c *snippetsController) openBatch(sn domain.Snippet) {
	c.editorOpen.Set(false)
	machines := c.app.Machines.Peek()
	targets := make([]batchTarget, len(machines))
	for i, m := range machines {
		targets[i] = batchTarget{
			Machine:  m,
			Selected: ui.NewSignal(true),
		}
	}
	c.batchSnippetID.Set(sn.ID)
	c.batchTitle.Set(sn.Name)
	c.batchCode.Set(strings.TrimSpace(sn.Code))
	c.batchTargets.Set(targets)
	c.batchErr.Set("")
	c.batchResults.Set([]state.SnippetRunResult{})
	c.batchRunning.Set(false)
	c.batchOpen.Set(true)
}

func (c *snippetsController) executeBatch() {
	if c.batchRunning.Peek() {
		return
	}
	targets := c.batchTargets.Peek()
	ids := make([]uuid.UUID, 0, len(targets))
	for _, t := range targets {
		if t.Selected.Peek() {
			ids = append(ids, t.Machine.ID)
		}
	}
	if len(ids) == 0 {
		c.batchErr.Set("Select at least one target server")
		return
	}
	snippetID := c.batchSnippetID.Peek()
	c.batchErr.Set("")
	c.batchRunning.Set(true)
	c.batchResults.Set([]state.SnippetRunResult{})

	uiCtx := ui.Current()
	go func() {
		results, err := c.app.RunSnippetOnMachines(context.Background(), snippetID, ids)
		uiCtx.Post(func() {
			c.batchRunning.Set(false)
			if err != nil {
				c.batchErr.Set(err.Error())
				return
			}
			c.batchResults.Set(results)
		})
	}()
}

func (c *snippetsController) page() ui.Element {
	groupsMemo := ui.NewMemoFunc(func() []string {
		seen := make(map[string]struct{})
		for _, sn := range c.app.Snippets.Get() {
			if g := strings.TrimSpace(sn.Group); g != "" {
				seen[g] = struct{}{}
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
			if grp != snippetGroupAll && strings.TrimSpace(sn.Group) != grp {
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
		return theme.IsCompact(winSize.Get().Width)
	})
	gridCols := ui.NewMemo(func() int {
		w := winSize.Get().Width
		if theme.IsCompact(w) || w <= 0 {
			return 1
		}
		avail := w - theme.S6*2
		cols := int((avail + theme.S4) / (280 + theme.S4))
		if cols < 1 {
			return 1
		}
		if cols > 4 {
			return 4
		}
		return cols
	})

	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.DynamicOn(c.app.Locale.Get, func(loc i18n.Locale) {
			tb := theme.ToolbarSpec{
				Leading: func() {
					ui.Show(func() bool { return len(groupsMemo.Get()) > 1 && !isCompact.Get() }, func() {
						c.groupTabs(groupsMemo, effectiveGroup)
					})
				},
				Primary: &theme.ToolbarAction{
					Title:   c.app.TLoc(loc, i18n.KeySnippetsNew),
					Icon:    theme.IconPlus,
					Primary: true,
					OnClick: c.openCreate,
				},
				Search:       c.query,
				SearchPrompt: c.app.TLoc(loc, i18n.KeySnippetsSearch),
			}

			theme.PageScaffold("", tb, true, func() {
				theme.PageTitle(c.app.TLoc(loc, i18n.KeyNavSnippets), "")
				ui.Show(func() bool { return len(groupsMemo.Get()) > 1 && isCompact.Get() }, func() {
					c.groupTabs(groupsMemo, effectiveGroup)
				})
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
						ui.DynamicOn(gridCols.Get, func(cols int) {
							ui.Column().Style(
								s.Width(s.Fill),
								s.Columns(s.Repeat(cols, s.Fr(1))),
								s.Gap(theme.S4),
							).Children(func() {
								ui.For(filteredMemo, func(sn domain.Snippet) uuid.UUID { return sn.ID }, func(sn domain.Snippet) {
									c.snippetTile(sn)
								})
							})
						})
					})
				})
			})
		})

		c.editorDialog()
		c.batchDialog()
	})
}

func (c *snippetsController) groupTabs(groupsMemo *ui.Memo[[]string], effectiveGroup *ui.Memo[string]) {
	ui.Row().Style(
		s.Align(s.Center),
		s.Padding(2),
		s.Gap(2),
		s.Radius(8),
		s.Background(theme.CTabTrack),
		s.Wrap(true),
	).Children(func() {
		ui.For(groupsMemo, func(g string) string { return g }, func(g string) {
			grp := g
			ui.ButtonBase().Style(
				s.MinWidth(44),
				s.Height(24),
				s.PaddingX(10),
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
				s.TextColor(s.Palette.Text),
			).OnClick(func() {
				c.selectedGroup.Set(grp)
			}).Children(func() {
				ui.Text(grp).Style(
					s.FontSize(12.5),
					s.FontWeight(func() s.Weight {
						if effectiveGroup.Get() == grp {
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

func (c *snippetsController) snippetTile(sn domain.Snippet) {
	item := sn
	icon := resolveSnippetIcon(item)

	card := theme.Card(func() {
		// Header: SymbolTile + Name + Group Tag + Comment
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S3)).Children(func() {
			theme.SymbolTile(icon, 32, true)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Text(item.Name).Style(theme.FBodyStrong, s.SingleLine(true))
					if item.Group != "" {
						theme.Tag(item.Group, "", theme.TagAccent)
					}
				})
				if item.Comment != "" {
					ui.Text(item.Comment).Style(theme.FHelp, s.SingleLine(true))
				}
			})
		})

		// Command preview on Tamio terminal surface (radius 10, max 3 lines)
		ui.Box().Style(
			s.Width(s.Fill),
			s.Padding(theme.S3),
			s.Radius(theme.RadiusLG),
			s.Background(theme.CTerminalBg),
		).Children(func() {
			ui.Text(strings.TrimSpace(item.Code)).Style(
				s.Font("monospace"),
				s.FontSize(theme.FontCode),
				s.TextColor(theme.CTerminalFg),
				s.MaxLines(3),
			)
		})

		// Footer actions: Batch Run + Run in Terminal + Copy + Edit + Delete
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
			theme.ButtonWith(func() string { return c.app.T(i18n.KeySnippetsBatchRun) }, theme.IconPlay, theme.ButtonSecondary, theme.ButtonSmall, func() {
				c.openBatch(item)
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
				theme.IconButton(theme.IconSquareTerminal, "Run in Terminal", theme.ButtonGhost, theme.ButtonSmall, func() {
					c.runInTerminal(item)
				})
				theme.IconButton(theme.IconCopy, "Copy Command", theme.ButtonGhost, theme.ButtonSmall, func() {
					ui.Current().WriteClipboard(item.Code)
					c.app.ShowToast("Copied command", theme.ToneOK)
				})
				theme.IconButton(theme.IconPencil, "Edit", theme.ButtonGhost, theme.ButtonSmall, func() {
					c.openEdit(item)
				})
				theme.IconButton(theme.IconTrash, "Delete", theme.ButtonGhost, theme.ButtonSmall, func() {
					if err := c.app.DeleteSnippet(item.ID); err != nil {
						c.app.ShowToast("Delete failed: "+err.Error(), theme.ToneDanger)
						return
					}
					c.app.ShowToast("Deleted snippet "+item.Name, theme.ToneOK)
				})
			})
		})
	})

	card.ContextMenu(func(m *ui.Menu) {
		m.Item("Batch Run…").Icon(theme.MenuIcon(theme.IconPlay)).OnClick(func() {
			c.openBatch(item)
		})
		m.Item("Run in Terminal").Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(func() {
			c.runInTerminal(item)
		})
		m.Item("Copy Command").Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
			ui.Current().WriteClipboard(item.Code)
			c.app.ShowToast("Copied command", theme.ToneOK)
		})
		m.Separator()
		m.Item("Edit…").Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
			c.openEdit(item)
		})
		m.Item("Duplicate").Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() {
			c.duplicateSnippet(item)
		})
		m.Separator()
		m.Item("Delete").Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() {
			if err := c.app.DeleteSnippet(item.ID); err != nil {
				c.app.ShowToast("Delete failed: "+err.Error(), theme.ToneDanger)
				return
			}
			c.app.ShowToast("Deleted snippet "+item.Name, theme.ToneOK)
		})
	})
}

func (c *snippetsController) editorDialog() {
	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompact(winSize.Get().Width)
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
				return s.Auto
			}),
			s.MaxHeight(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(740)
			}),
			s.Overflow(s.Clip),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Opacity: true, Pose: true}),
			s.Enter(s.Opacity(0), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Scale(0.96)),
		)

		loc := c.app.Locale.Peek()
		title := c.app.TLoc(loc, i18n.KeySnippetsNew)
		if c.editingID.Peek() != uuid.Nil {
			title = c.app.TLoc(loc, i18n.KeySnippetsEdit)
		}
		theme.Sheet(
			title,
			c.app.TLoc(loc, i18n.KeySnippetsLead),
			func() {
				ui.ScrollView().Style(
					s.Width(s.Fill),
					s.Grow(1),
					s.MinHeight(0),
					s.MaxHeight(func() s.Length {
						if isCompact.Get() {
							return s.Fill
						}
						return s.Px(480)
					}),
				).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
						ui.Show(func() bool { return c.editorErr.Get() != "" }, func() {
							ui.Row().Style(errorBannerStyle).Children(func() {
								theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
								ui.Text(c.editorErr).Style(theme.FHelp, s.TextColor(theme.CDanger))
							})
						})

						ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
								fieldBlock("Name", func() {
									theme.TextField(c.name, "Restart nginx", false).Label("Snippet name")
								})
							})
							ui.Column().Style(s.Width(160), s.Shrink(0)).Children(func() {
								fieldBlock("Group", func() {
									theme.TextField(c.group, "Diagnostics", false).Label("Snippet group")
								})
							})
						})

						fieldBlock("Icon", func() {
							ui.Row().Style(
								s.Width(s.Fill),
								s.Padding(theme.S2),
								s.Gap(theme.S1),
								s.Wrap(true),
								s.Radius(theme.RadiusLG),
								s.Background(theme.CFill6),
							).Children(func() {
								for _, ic := range curatedSnippetIcons {
									iconName := ic
									ui.ButtonBase().Style(
										s.Size(30, 30),
										s.Radius(6),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Cursor(s.CursorPointer),
										s.Background(func() s.Color {
											if c.iconChoice.Get() == iconName {
												return theme.CAccentSolid
											}
											return s.Transparent
										}),
										s.TextColor(func() s.Color {
											if c.iconChoice.Get() == iconName {
												return theme.COnAccent
											}
											return s.Palette.TextMuted
										}),
									).Tooltip(string(iconName)).OnClick(func() {
										c.iconChoice.Set(iconName)
									}).Children(func() {
										theme.Icon(iconName, 14, s.Color{})
									})
								}
							})
						})

						fieldBlock("Command", func() {
							ui.TextArea(c.code).
								Placeholder("df -h && free -m").
								Lines(4, 9).
								Label("Snippet command").
								Style(
									s.Width(s.Fill),
									s.Font("monospace"),
									s.FontSize(theme.FontCode),
									s.Radius(theme.RadiusLG),
									s.Background(theme.CTerminalBg),
									s.TextColor(theme.CTerminalFg),
									s.PlaceholderColor(theme.CTerminalMuted),
								)
						})

						fieldBlock("Comment", func() {
							theme.TextField(c.comment, "Optional description", false).Label("Snippet comment")
						})
					})
				})
			},
			func() {
				theme.Button(func() string { return c.app.T(i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
					c.editorOpen.Set(false)
				})
				theme.Button(func() string { return c.app.T(i18n.KeyCommonSave) }, theme.ButtonPrimary, c.save)
			},
		)
	})
}

func (c *snippetsController) batchDialog() {
	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompact(winSize.Get().Width)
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
				return s.Px(740)
			}),
			s.Height(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Auto
			}),
			s.MaxHeight(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(760)
			}),
			s.Overflow(s.Clip),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Opacity: true, Pose: true}),
			s.Enter(s.Opacity(0), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Scale(0.96)),
		)

		loc := c.app.Locale.Peek()
		title := c.app.TLoc(loc, i18n.KeySnippetsBatchRun) + ": " + c.batchTitle.Peek()
		theme.Sheet(
			title,
			c.app.TLoc(loc, i18n.KeySnippetsBatchLead),
			func() {
				ui.ScrollView().Style(
					s.Width(s.Fill),
					s.Grow(1),
					s.MinHeight(0),
					s.MaxHeight(func() s.Length {
						if isCompact.Get() {
							return s.Fill
						}
						return s.Px(500)
					}),
				).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
						// Command preview
						ui.Box().Style(
							s.Width(s.Fill),
							s.Padding(theme.S3),
							s.Radius(theme.RadiusLG),
							s.Background(theme.CTerminalBg),
						).Children(func() {
							ui.Text(c.batchCode).Style(
								s.Font("monospace"),
								s.FontSize(theme.FontCode),
								s.TextColor(theme.CTerminalFg),
								s.MaxLines(3),
							)
						})

						ui.Show(func() bool { return c.batchErr.Get() != "" }, func() {
							ui.Row().Style(errorBannerStyle).Children(func() {
								theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
								ui.Text(c.batchErr).Style(theme.FHelp, s.TextColor(theme.CDanger))
							})
						})

						// Multi-host target selector
						theme.Box(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
								theme.CapsLabel("Target Hosts", s.Color{})
								ui.Show(func() bool { return len(c.batchTargets.Get()) > 0 }, func() {
									ui.Row().Style(s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
										theme.SmallButton("Select All", theme.ButtonGhost, func() {
											for _, t := range c.batchTargets.Peek() {
												t.Selected.Set(true)
											}
										})
										theme.SmallButton("None", theme.ButtonGhost, func() {
											for _, t := range c.batchTargets.Peek() {
												t.Selected.Set(false)
											}
										})
									})
								})
							})

							ui.Show(func() bool { return len(c.batchTargets.Get()) == 0 }, func() {
								theme.HelpText("No servers available to target. Add a server first.", false)
							}, func() {
								ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S1)).Children(func() {
									ui.For(c.batchTargets, func(t batchTarget) uuid.UUID { return t.Machine.ID }, func(t batchTarget) {
										target := t
										flag := theme.Flag(target.Machine.Name)
										label := target.Machine.Name
										if flag != "" {
											label = flag + " " + label
										}
										ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
											ui.Checkbox(target.Selected, label)
											ui.Text(fmt.Sprintf("%s:%s", target.Machine.RemoteAddress, target.Machine.RemotePort)).
												Style(theme.FCode, s.TextColor(s.Palette.TextMuted))
										})
									})
								})
							})
						})

						// Live running status
						ui.Show(c.batchRunning, func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
								ui.Spinner()
								ui.Text("Executing across selected hosts…").Style(theme.FHelp)
							})
						})

						// Live per-host output cards
						ui.Show(func() bool { return len(c.batchResults.Get()) > 0 }, func() {
							ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
								theme.CapsLabel("Execution Results", s.Color{})
								ui.For(c.batchResults, func(r state.SnippetRunResult) uuid.UUID { return r.MachineID }, func(r state.SnippetRunResult) {
									res := r
									tagStyle := theme.TagSuccess
									tagIcon := theme.IconCheck
									badge := fmt.Sprintf("Exit %d", res.ExitCode)
									if res.Err != "" || res.ExitCode != 0 {
										tagStyle = theme.TagDanger
										tagIcon = theme.IconX
										if res.Err != "" {
											badge = "Error"
										}
									}
									theme.Box(func() {
										ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
											ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
												if flag := theme.Flag(res.MachineName); flag != "" {
													ui.Text(flag).Style(s.FontSize(13))
												}
												ui.Text(res.MachineName).Style(theme.FBodyStrong)
											})
											ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
												ui.Text(formatDurationShort(res.Duration)).Style(theme.FHelp, theme.FTabular)
												theme.Tag(badge, tagIcon, tagStyle)
											})
										})
										if res.Err != "" {
											ui.Text(res.Err).Style(theme.FHelp, s.TextColor(theme.CDanger))
										}
										if out := strings.TrimSpace(res.Stdout); out != "" {
											ui.Box().Style(
												s.Width(s.Fill),
												s.Padding(theme.S2),
												s.Radius(theme.RadiusMD),
												s.Background(theme.CTerminalBg),
											).Children(func() {
												ui.Text(out).Style(
													s.Font("monospace"),
													s.FontSize(theme.FontCode),
													s.TextColor(theme.CTerminalFg),
												)
											})
										}
										if errOut := strings.TrimSpace(res.Stderr); errOut != "" {
											ui.Text("stderr: "+errOut).Style(theme.FCode, s.TextColor(theme.CWarning))
										}
									})
								})
							})
						})
					})
				})
			},
			func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
					ui.Text(func() string {
						results := c.batchResults.Get()
						if len(results) == 0 {
							return ""
						}
						okCount := 0
						for _, r := range results {
							if r.Err == "" && r.ExitCode == 0 {
								okCount++
							}
						}
						return fmt.Sprintf("%d of %d succeeded", okCount, len(results))
					}).Style(theme.FHelp, theme.FTabular)

					ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						theme.Button("Close", theme.ButtonSecondary, func() {
							c.batchOpen.Set(false)
						})
						theme.Button(func() string {
							if c.batchRunning.Get() {
								return "Running…"
							}
							return "Execute Batch"
						}, theme.ButtonPrimary, c.executeBatch)
					})
				})
			},
		)
	})
}

func resolveSnippetIcon(sn domain.Snippet) theme.IconName {
	raw := strings.TrimSpace(sn.Icon())
	if raw != "" && theme.HasIcon(theme.IconName(raw)) {
		return theme.IconName(raw)
	}
	// Map legacy SF Symbol names from Tamio v2 backups onto vendored Lucide icons.
	switch raw {
	case "chevron.left.forwardslash.chevron.right":
		return theme.IconCodeXML
	case "arrow.clockwise":
		return theme.IconRefreshCW
	case "externaldrive":
		return theme.IconHardDrive
	case "memorychip":
		return theme.IconMemoryStick
	case "shippingbox":
		return theme.IconPackage
	case "doc.text":
		return theme.IconFileText
	case "bolt":
		return theme.IconZap
	case "server.rack":
		return theme.IconServer
	case "magnifyingglass":
		return theme.IconSearch
	default:
		return theme.IconTerminal
	}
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
