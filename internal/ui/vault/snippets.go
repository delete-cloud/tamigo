package vault

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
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

	// Editor signals.
	editorOpen *ui.Signal[bool]
	editingID  *ui.Signal[uuid.UUID]
	name       *ui.Signal[string]
	group      *ui.Signal[string]
	code       *ui.Signal[string]
	comment    *ui.Signal[string]
	editorErr  *ui.Signal[string]

	// Batch Run signals.
	batchOpen      *ui.Signal[bool]
	batchSnippetID *ui.Signal[uuid.UUID]
	batchTitle     *ui.Signal[string]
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
		code:           ui.NewSignal(""),
		comment:        ui.NewSignal(""),
		editorErr:      ui.NewSignal(""),
		batchOpen:      ui.NewSignal(false),
		batchSnippetID: ui.NewSignal(uuid.Nil),
		batchTitle:     ui.NewSignal(""),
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

func (c *snippetsController) view() {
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

	filteredMemo := ui.NewMemoFunc(func() []domain.Snippet {
		q := strings.TrimSpace(c.query.Get())
		grp := c.selectedGroup.Get()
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
		return out
	}, nil)

	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Gap(theme.SpaceMD)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
			ui.SearchField(c.query).Placeholder("Search snippets…").Label("Search snippets").Style(s.Grow(1))
			theme.Button("Add Snippet", theme.ButtonPrimary, c.openCreate)
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.SpaceXS), s.Wrap(true)).Children(func() {
			ui.For(groupsMemo, func(g string) string { return g }, func(g string) {
				grp := g
				ui.Button(grp).Style(
					s.PaddingX(theme.SpaceMD),
					s.PaddingY(theme.SpaceXS),
					s.Radius(theme.RadiusPill),
					s.FontSize(theme.FontSM),
					s.BorderWidth(1),
					s.BorderColor(func() s.Color {
						if c.selectedGroup.Get() == grp {
							return s.Palette.Accent
						}
						return s.Palette.Border
					}),
					s.Background(func() s.Color {
						if c.selectedGroup.Get() == grp {
							return s.Palette.Accent
						}
						return s.Palette.Surface
					}),
					s.TextColor(func() s.Color {
						if c.selectedGroup.Get() == grp {
							return s.Palette.AccentText
						}
						return s.Palette.TextMuted
					}),
				).OnClick(func() { c.selectedGroup.Set(grp) })
			})
		})

		ui.Show(c.editorOpen, func() { c.editorPanel() })
		ui.Show(c.batchOpen, func() { c.batchPanel() })

		ui.ScrollView().Style(scrollFillStyle).Children(func() {
			ui.Show(func() bool { return len(filteredMemo.Get()) == 0 }, func() {
				theme.EmptyState(
					"No snippets yet",
					"Save reusable shell commands and run them in a terminal or across multiple hosts at once.",
					func() {
						theme.Button("Add Snippet", theme.ButtonPrimary, c.openCreate)
					},
				)
			}, func() {
				ui.Column().Style(listColStyle).Children(func() {
					ui.For(filteredMemo, func(sn domain.Snippet) uuid.UUID { return sn.ID }, func(sn domain.Snippet) {
						c.snippetRow(sn)
					})
				})
			})
		})
	})
}

func (c *snippetsController) snippetRow(sn domain.Snippet) {
	item := sn
	theme.Card(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(theme.SpaceSM), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
					ui.Text(item.Name).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
					if item.Group != "" {
						theme.Badge(item.Group, theme.ToneAccent)
					}
				})
				ui.Text(item.Code).Style(theme.MonoStyle)
				if item.Comment != "" {
					ui.Text(item.Comment).Style(theme.MutedStyle)
				}
			})
			ui.Row().Style(s.Gap(theme.SpaceXS), s.Align(s.Center), s.Wrap(true)).Children(func() {
				theme.Button("Run in Terminal", theme.ButtonSecondary, func() {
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
					c.app.OpenTerminalWithSnippet(targetID, item.Code)
				})
				theme.Button("Batch Run", theme.ButtonPrimary, func() { c.openBatch(item) })
				theme.Button("Edit", theme.ButtonGhost, func() { c.openEdit(item) })
				theme.Button("Delete", theme.ButtonDanger, func() {
					if err := c.app.DeleteSnippet(item.ID); err != nil {
						c.app.ShowToast("Delete failed: "+err.Error(), theme.ToneDanger)
						return
					}
					c.app.ShowToast("Deleted snippet "+item.Name, theme.ToneOK)
				})
			})
		})
	})
}

func (c *snippetsController) editorPanel() {
	theme.Card(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				if c.editingID.Get() == uuid.Nil {
					return "New Snippet"
				}
				return "Edit Snippet"
			}).Style(theme.SectionTitleStyle)
			theme.Button("Close", theme.ButtonGhost, func() { c.editorOpen.Set(false) })
		})

		ui.Show(func() bool { return c.editorErr.Get() != "" }, func() {
			ui.Row().Style(errorBannerStyle).Children(func() {
				ui.Text(c.editorErr).Style(s.FontSize(theme.FontSM), s.TextColor(s.Palette.Danger))
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM), s.Wrap(true)).Children(func() {
			labeledField("Name", c.name, "Disk Usage", 200)
			labeledField("Group", c.group, "Diagnostics", 160)
		})

		ui.Field("Command", func() {
			ui.TextArea(c.code).Placeholder("df -h && free -m").Lines(3, 8).Style(s.Width(s.Fill))
		}).Style(s.Width(s.Fill))

		labeledField("Comment", c.comment, "Optional description", 200)

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.SpaceSM)).Children(func() {
			theme.Button(func() string { return c.app.T(i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
				c.editorOpen.Set(false)
			})
			theme.Button(func() string { return c.app.T(i18n.KeyCommonSave) }, theme.ButtonPrimary, c.save)
		})
	})
}

func (c *snippetsController) batchPanel() {
	theme.Card(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Text(func() string { return "Batch Run: " + c.batchTitle.Get() }).Style(theme.SectionTitleStyle)
			theme.Button("Close", theme.ButtonGhost, func() { c.batchOpen.Set(false) })
		})

		ui.Show(func() bool { return c.batchErr.Get() != "" }, func() {
			ui.Row().Style(errorBannerStyle).Children(func() {
				ui.Text(c.batchErr).Style(s.FontSize(theme.FontSM), s.TextColor(s.Palette.Danger))
			})
		})

		ui.Show(func() bool { return len(c.batchTargets.Get()) == 0 }, func() {
			ui.Text("No servers available to target.").Style(theme.MutedStyle)
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceXS)).Children(func() {
				ui.Text("Target Hosts").Style(theme.MutedStyle)
				ui.For(c.batchTargets, func(t batchTarget) uuid.UUID { return t.Machine.ID }, func(t batchTarget) {
					target := t
					label := fmt.Sprintf("%s (%s:%s)", target.Machine.Name, target.Machine.RemoteAddress, target.Machine.RemotePort)
					ui.Checkbox(target.Selected, label)
				})
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.SpaceSM)).Children(func() {
					theme.Button(func() string {
						if c.batchRunning.Get() {
							return "Running…"
						}
						return "Execute Batch"
					}, theme.ButtonPrimary, c.executeBatch)
				})
			})
		})

		ui.Show(func() bool { return len(c.batchResults.Get()) > 0 }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM), s.MarginTop(theme.SpaceSM)).Children(func() {
				ui.Text("Execution Results").Style(theme.BodyStyle, s.FontWeight(s.Semibold))
				ui.For(c.batchResults, func(r state.SnippetRunResult) uuid.UUID { return r.MachineID }, func(r state.SnippetRunResult) {
					res := r
					tone := theme.ToneOK
					badge := fmt.Sprintf("Exit %d", res.ExitCode)
					if res.Err != "" || res.ExitCode != 0 {
						tone = theme.ToneDanger
						if res.Err != "" {
							badge = "Error"
						}
					}
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(theme.SpaceSM),
						s.Gap(4),
						s.Background(s.Palette.Background),
						s.BorderWidth(1),
						s.BorderColor(s.Palette.Border),
						s.Radius(theme.RadiusSM),
					).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
							ui.Text(res.MachineName).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
							theme.Badge(badge, tone)
						})
						if res.Err != "" {
							ui.Text(res.Err).Style(s.FontSize(theme.FontSM), s.TextColor(s.Palette.Danger))
						}
						if strings.TrimSpace(res.Stdout) != "" {
							ui.Text(strings.TrimSpace(res.Stdout)).Style(theme.MonoStyle)
						}
						if strings.TrimSpace(res.Stderr) != "" {
							ui.Text("stderr: " + strings.TrimSpace(res.Stderr)).Style(s.FontSize(theme.FontSM), s.TextColor(s.Palette.Warning))
						}
					})
				})
			})
		})
	})
}
