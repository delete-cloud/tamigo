package terminal

import (
	"fmt"
	"net"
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

func tf(app *state.AppState, key i18n.Key, args ...any) string {
	if app != nil {
		return app.Tf(key, args...)
	}
	return fmt.Sprintf(i18n.Default().T(key), args...)
}

func tfPeek(app *state.AppState, key i18n.Key, args ...any) string {
	if app != nil {
		return app.TfPeek(key, args...)
	}
	return fmt.Sprintf(i18n.Default().T(key), args...)
}

// iconChoicesFor mirrors Tamio's icon picker choices: the 24 SF Symbols in order,
// or when a custom icon is set, that icon followed by the first 23 defaults.
func iconChoicesFor(symbol string) []string {
	symbol = strings.TrimSpace(symbol)
	for _, c := range snippetSymbolChoices {
		if c == symbol {
			return append([]string(nil), snippetSymbolChoices...)
		}
	}
	out := make([]string, 0, len(snippetSymbolChoices))
	if symbol != "" {
		out = append(out, symbol)
	}
	limit := snippetSymbolChoices[:23]
	if len(out) == 0 {
		return append(out, snippetSymbolChoices...)
	}
	return append(out, limit...)
}

func renderFindBar(app *state.AppState, ctrl *Controller) {
	ui.Column().Style(s.Width(s.Fill), s.Shrink(0)).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(36),
			s.Shrink(0),
			s.PaddingX(theme.S3),
			s.Align(s.Center),
			s.Gap(theme.S2),
			s.Background(theme.CSurfaceSolid),
		).Children(func() {
			ui.DynamicOn(appLocaleGet(app).Get, func(loc i18n.Locale) {
				in := ui.SearchField(ctrl.FindQuery).Placeholder(trLoc(app, loc, i18n.KeyTerminalFindPlaceholder))
				in.OnChange(func() {
					ctrl.SetFindQuery(ctrl.FindQuery.Peek())
				})
				in.OnSubmit(func() {
					ctrl.FindNext()
				})
				in.Style(
					s.Width(220),
					s.Height(26),
					s.Radius(theme.RadiusSM),
					s.Background(theme.CFill6),
					s.FontSize(theme.FontBody),
					s.TextColor(s.Palette.Text),
					s.PlaceholderColor(s.Palette.TextMuted),
				)
				in.Label("Terminal Find Input")
			})

			ui.Text(func() string {
				st := ctrl.FindStatus.Get()
				if st.Text == "" && ctrl.FindQuery.Get() == "" {
					return ""
				}
				if st.Total > 0 && st.Selected > 0 {
					return fmt.Sprintf("%d/%d", st.Selected, st.Total)
				}
				if st.Searching {
					return "…"
				}
				if ctrl.FindQuery.Get() != "" {
					return "0/0"
				}
				return ""
			}).Style(theme.FHelp, theme.FTabular, s.MinWidth(36), s.TextAlign(s.Center))

			ui.Spacer()

			prevLabel := func() string { return tr(app, i18n.KeyTerminalFindPrevious) }
			nextLabel := func() string { return tr(app, i18n.KeyTerminalFindNext) }
			closeLabel := func() string { return tr(app, i18n.KeyTerminalFindClose) }

			theme.IconButton(theme.IconChevronUp, "", theme.ButtonGhost, theme.ButtonSmall, func() {
				ctrl.FindPrevious()
			}).Label(prevLabel).Tooltip(prevLabel)

			theme.IconButton(theme.IconChevronDown, "", theme.ButtonGhost, theme.ButtonSmall, func() {
				ctrl.FindNext()
			}).Label(nextLabel).Tooltip(nextLabel)

			theme.IconButton(theme.IconX, "", theme.ButtonGhost, theme.ButtonSmall, func() {
				ctrl.CloseFindBar()
			}).Label(closeLabel).Tooltip(closeLabel)
		})
		theme.Hairline(false)
	})
}

func buildSnippetContextMenu(m *ui.Menu, app *state.AppState, ctrl *Controller, uiCtx *ui.Context, snippet domain.Snippet, run, insert func()) {
	sn := snippet
	tab := ctrl.ActiveTab()
	connected := tab != nil && tab.Status.Peek() == StatusConnected

	m.Item(trPeek(app, i18n.KeyTerminalRun)).
		Icon(theme.MenuIcon(theme.IconPlay)).
		Disabled(!connected).
		OnClick(run)
	m.Item(trPeek(app, i18n.KeyTerminalInsertOnly)).
		Icon(theme.MenuIcon(theme.IconTerminal)).
		Disabled(!connected).
		OnClick(insert)
	m.Item(trPeek(app, i18n.KeySnippetsCopyCmd)).
		Icon(theme.MenuIcon(theme.IconCopy)).
		OnClick(func() {
			if uiCtx != nil {
				uiCtx.Clipboard().SetText(sn.Code)
			} else if c := ui.Current(); c != nil {
				c.Clipboard().SetText(sn.Code)
			}
			if app != nil {
				app.ShowToast(trPeek(app, i18n.KeyTerminalCopiedSnippet), theme.ToneOK)
			}
		})

	m.Separator()

	m.Item(trPeek(app, i18n.KeyTerminalEditSnippetEllipsis)).
		Icon(theme.MenuIcon(theme.IconPencil)).
		OnClick(func() { ctrl.OpenSnippetEditor(&sn) })

	m.Separator()

	m.Item(trPeek(app, i18n.KeyTerminalBatchRunEllipsis)).
		Icon(theme.MenuIcon(theme.IconServer)).
		OnClick(func() { ctrl.OpenBatchRun(&sn) })

	m.Item(trPeek(app, i18n.KeyTerminalDeleteSnippetEllipsis)).
		Icon(theme.MenuIcon(theme.IconTrash)).
		Danger().
		OnClick(func() { ctrl.RequestDeleteSnippet(sn) })
}

func renderSnippetEditorDialog(app *state.AppState, ctrl *Controller) {
	ui.DialogFor(ctrl.SnippetEditor, func(d *SnippetEditorDraft, panel ui.Element) {
		renderSnippetEditorPanel(app, ctrl, d, panel)
	})
}

func renderSnippetEditorPanel(app *state.AppState, ctrl *Controller, d *SnippetEditorDraft, panel ui.Element) {
	panel.Style(
		s.Width(560),
		s.MaxWidth(560),
		s.Height(560),
		s.Shrink(0),
		s.Padding(0),
		s.Gap(0),
		s.Background(theme.CSurfaceSolid),
		s.Radius(theme.RadiusCard),
	)
	panel.Label("Snippet Editor")

	ui.Row().Style(s.Width(s.Fill), s.Height(52), s.Shrink(0), s.PaddingX(theme.S5), s.Align(s.Center)).Children(func() {
		ui.Text(func() string {
			if d.IsNew {
				return tr(app, i18n.KeySnippetsNew)
			}
			return tr(app, i18n.KeySnippetsEdit)
		}).Style(theme.FSheetTitle)
		ui.Spacer()
		theme.IconButton(theme.IconX, "Close Snippet Editor", theme.ButtonGhost, theme.ButtonSmall, ctrl.CloseSnippetEditor)
	})
	theme.Hairline(false)

	ui.Column().Style(
		s.Width(s.Fill),
		s.Shrink(0),
		s.PaddingX(theme.S5),
		s.PaddingY(theme.S3),
		s.Gap(10),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S4)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
				ui.DynamicOn(appLocaleGet(app).Get, func(loc i18n.Locale) {
					theme.CapsLabel(trLoc(app, loc, i18n.KeyCommonName), s.Color{})
					theme.TextField(d.Name, "Restart nginx", false).Label("Snippet Name Input")
				})
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
				ui.DynamicOn(appLocaleGet(app).Get, func(loc i18n.Locale) {
					theme.CapsLabel(trLoc(app, loc, i18n.KeyCommonGroup), s.Color{})
					theme.TextField(d.Group, trLoc(app, loc, i18n.KeyCommonDefault), false).Label("Snippet Group Input")
				})
			})
		})

		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.DynamicOn(appLocaleGet(app).Get, func(loc i18n.Locale) {
				theme.CapsLabel(trLoc(app, loc, i18n.KeySnippetsIcon), s.Color{})
			})
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(theme.S2),
				s.Gap(4),
				s.Radius(theme.RadiusLG),
				s.Background(theme.CFill6),
			).Children(func() {
				ui.DynamicOn(d.Symbol.Get, func(symbol string) {
					choices := iconChoicesFor(symbol)
					for row := 0; row < 2; row++ {
						ui.Row().Style(s.Gap(4)).Children(func() {
							for col := 0; col < 12; col++ {
								idx := row*12 + col
								if idx >= len(choices) {
									continue
								}
								sym := choices[idx]
								symVal := sym
								selected := symVal == d.Symbol.Peek()
								bg := s.Transparent
								var fg s.Color
								if selected {
									bg = theme.CAccentSolid
									fg = theme.COnAccent
								}
								ui.ButtonBase().Style(
									s.Width(22),
									s.Height(22),
									s.Padding(0),
									s.Shrink(0),
									s.Radius(5),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Background(bg),
									s.Cursor(s.CursorPointer),
								).Label(symVal).Tooltip(symVal).OnClick(func() {
									d.Symbol.Set(symVal)
								}).Children(func() {
									theme.Icon(snippetSymbolIcon(symVal), 13, fg)
								})
							}
						})
					}
				})
			})
		})

		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.DynamicOn(appLocaleGet(app).Get, func(loc i18n.Locale) {
				theme.CapsLabel(trLoc(app, loc, i18n.KeySnippetsCommand), s.Color{})
			})
			ui.Column().Style(
				s.Width(s.Fill),
				s.Height(170),
				s.Padding(theme.S2),
				s.Radius(theme.RadiusMD),
				s.Background(theme.CTerminalBg),
			).Children(func() {
				ta := ui.TextArea(d.Code).Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Background(s.Transparent),
					s.Font("monospace"),
					s.FontSize(theme.FontCode),
					s.TextColor(theme.CTerminalFg),
				)
				ta.Label("Snippet Command Input")
			})
		})

		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.DynamicOn(appLocaleGet(app).Get, func(loc i18n.Locale) {
				theme.CapsLabel(trLoc(app, loc, i18n.KeyCommonComment), s.Color{})
				theme.TextField(d.Comment, trLoc(app, loc, i18n.KeyTerminalOptional), false).Label("Snippet Comment Input")
			})
		})
	})

	ui.Spacer()

	theme.Hairline(false)
	ui.Row().Style(
		s.Width(s.Fill),
		s.Height(56),
		s.Shrink(0),
		s.PaddingX(theme.S5),
		s.PaddingBottom(theme.S3),
		s.Align(s.Center),
		s.Gap(theme.S2),
	).Children(func() {
		if !d.IsNew {
			theme.Button(func() string { return tr(app, i18n.KeyTerminalDeleteSnippetEllipsis) }, theme.ButtonSecondary, func() {
				ctrl.RequestDeleteSnippetFromEditor()
			})
		}
		ui.Spacer()
		theme.Button(func() string { return tr(app, i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
			ctrl.CloseSnippetEditor()
		})
		theme.Button(func() string {
			if d.IsNew {
				return tr(app, i18n.KeyCommonCreate)
			}
			return tr(app, i18n.KeyCommonSave)
		}, theme.ButtonPrimary, func() {
			_ = ctrl.SaveSnippetEditor()
		}).Disabled(func() bool {
			return strings.TrimSpace(d.Name.Get()) == ""
		})
	})
}

func appLocaleGet(app *state.AppState) *ui.Signal[i18n.Locale] {
	if app != nil {
		return app.Locale
	}
	return fallbackLocaleSignal()
}

func fallbackLocaleSignal() *ui.Signal[i18n.Locale] {
	return localeFallback
}

var localeFallback = ui.NewSignal(i18n.CurrentLocale())

func renderBatchRunDialog(app *state.AppState, ctrl *Controller) {
	ui.DialogFor(ctrl.BatchRun, func(d *BatchRunDraft, panel ui.Element) {
		ui.OnCleanup(func() {
			ctrl.resetBatchRun(d)
		})
		renderBatchRunPanel(app, ctrl, d, panel)
	})
}

func renderBatchRunPanel(app *state.AppState, ctrl *Controller, d *BatchRunDraft, panel ui.Element) {
	panel.Style(
		s.Width(640),
		s.MaxWidth(640),
		s.Height(620),
		s.Shrink(0),
		s.Padding(0),
		s.Gap(0),
		s.Background(theme.CSurfaceSolid),
		s.Radius(theme.RadiusCard),
	)
	panel.Label("Batch Run Modal")

	ui.Row().Style(s.Width(s.Fill), s.Height(52), s.Shrink(0), s.PaddingX(theme.S5), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
		theme.Icon(theme.IconServer, 15, theme.CAccent)
		ui.Text(func() string { return d.Title }).Style(theme.FSheetTitle)
		ui.Spacer()
		theme.IconButton(theme.IconX, "Close Batch Run", theme.ButtonGhost, theme.ButtonSmall, func() {
			ctrl.CloseBatchRun()
		})
	})
	theme.Hairline(false)

	ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(theme.S5), s.Gap(theme.S4)).Children(func() {
			ui.Box().Style(
				s.Width(s.Fill),
				s.Padding(theme.S3),
				s.Radius(theme.RadiusMD),
				s.Background(theme.CTerminalBg),
			).Children(func() {
				ui.Text(d.Code).Style(s.Font("monospace"), s.FontSize(theme.FontCode), s.TextColor(theme.CTerminalFg))
			})

			ui.Show(func() bool { return d.Run.Get() == nil }, func() {
				renderBatchPicker(app, d)
			}, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
					run := d.Run.Peek()
					if run == nil {
						return
					}
					ui.For(func() []*ui.Signal[state.SnippetProgress] { return run.rows },
						func(row *ui.Signal[state.SnippetProgress]) uuid.UUID { return row.Peek().MachineID },
						func(row *ui.Signal[state.SnippetProgress]) {
							renderBatchRow(app, row)
						})
				})
			})

			ui.Show(func() bool { return d.Err.Get() != "" }, func() {
				ui.Text(func() string { return d.Err.Get() }).Style(theme.FBody, s.TextColor(theme.CDanger))
			})
		})
	})

	theme.Hairline(false)
	ui.Row().Style(
		s.Width(s.Fill),
		s.MinHeight(60),
		s.Shrink(0),
		s.PaddingX(theme.S5),
		s.PaddingY(theme.S3),
		s.Align(s.Center),
		s.Gap(theme.S2),
		s.Wrap(true),
	).Children(func() {
		renderBatchFooter(app, ctrl, d)
	})
}

func renderBatchPicker(app *state.AppState, d *BatchRunDraft) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
		ui.DynamicOn(appLocaleGet(app).Get, func(loc i18n.Locale) {
			theme.CapsLabel(trLoc(app, loc, i18n.KeySnippetsTargetHosts), s.Color{})
		})
		ui.Show(func() bool { return len(d.Targets) == 0 }, func() {
			theme.HelpText(func() string { return tr(app, i18n.KeyTerminalAddServerFirst) }, false)
		}, func() {
			ui.DynamicOn(appLocaleGet(app).Get, func(loc i18n.Locale) {
				tf := theme.TextField(d.Query, trLoc(app, loc, i18n.KeyTerminalBatchSearchPlaceholder), false)
				tf.Label("Batch Target Search")
			})

			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
				theme.SmallButton(func() string {
					if strings.TrimSpace(d.Query.Get()) != "" {
						return tr(app, i18n.KeyTerminalSelectMatches)
					}
					return tr(app, i18n.KeyCommonSelectAll)
				}, theme.ButtonGhost, func() {
					q := d.Query.Peek()
					for _, t := range d.Targets {
						if matchesBatchTarget(t.Machine, q) {
							t.Selected.Set(true)
						}
					}
				}).Disabled(func() bool { return visibleBatchCount(d) == 0 })

				theme.SmallButton(func() string { return tr(app, i18n.KeyTerminalClearAll) }, theme.ButtonGhost, func() {
					for _, t := range d.Targets {
						t.Selected.Set(false)
					}
				})

				ui.Show(func() bool { return d.Query.Get() != "" }, func() {
					theme.SmallButton(func() string { return tr(app, i18n.KeyTerminalShowAll) }, theme.ButtonGhost, func() {
						d.Query.Set("")
					})
				})
			})

			ui.Show(func() bool { return visibleBatchCount(d) == 0 }, func() {
				theme.HelpText(func() string { return tr(app, i18n.KeyCommonNoMatches) }, false)
			})

			ui.For(func() []*batchTargetItem { return visibleBatchTargets(d) },
				func(t *batchTargetItem) uuid.UUID { return t.Machine.ID },
				func(t *batchTargetItem) {
					m := t.Machine
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
						ui.Checkbox(t.Selected, m.Name)
						ui.Text(net.JoinHostPort(m.RemoteAddress, m.RemotePort)).Style(theme.FCode, s.TextColor(s.Palette.TextMuted))
					})
				})
		})
	})
}

func visibleBatchTargets(d *BatchRunDraft) []*batchTargetItem {
	q := d.Query.Get()
	out := make([]*batchTargetItem, 0, len(d.Targets))
	for _, t := range d.Targets {
		if matchesBatchTarget(t.Machine, q) {
			out = append(out, t)
		}
	}
	return out
}

func visibleBatchCount(d *BatchRunDraft) int {
	q := d.Query.Get()
	n := 0
	for _, t := range d.Targets {
		if matchesBatchTarget(t.Machine, q) {
			n++
		}
	}
	return n
}

func renderBatchRow(app *state.AppState, row *ui.Signal[state.SnippetProgress]) {
	theme.Box(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(theme.S2), s.Radius(theme.RadiusMD), s.Background(theme.CFill6), s.Gap(4)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
				ui.Text(func() string { return row.Get().MachineName }).Style(theme.FBodyStrong)
				ui.Text(func() string { return row.Get().Address }).Style(theme.FHelp)
				ui.Text(func() string {
					d := row.Get().Duration
					if d <= 0 {
						return ""
					}
					return d.Round(time.Millisecond).String()
				}).Style(theme.FHelp)
				ui.DynamicOn(func() string {
					p := row.Get()
					switch {
					case p.Canceled:
						return tr(app, i18n.KeyTerminalBatchCanceled)
					case p.Running:
						return tr(app, i18n.KeyTerminalBatchRunning)
					case !p.Done:
						return tr(app, i18n.KeyTerminalBatchWaiting)
					case p.Err != "":
						return tr(app, i18n.KeyTerminalBatchError)
					default:
						return tf(app, i18n.KeyTerminalBatchExitCode, p.ExitCode)
					}
				}, func(label string) {
					p := row.Peek()
					switch {
					case !p.Done || p.Canceled:
						theme.Tag(label, "", theme.TagNeutral)
					case p.Err != "" || p.ExitCode != 0:
						theme.Tag(label, theme.IconX, theme.TagDanger)
					default:
						theme.Tag(label, theme.IconCheck, theme.TagSuccess)
					}
				})
			})
			ui.Show(func() bool { return row.Get().Err != "" }, func() {
				ui.Text(func() string { return row.Get().Err }).Style(theme.FHelp, s.TextColor(theme.CDanger))
			})
			ui.Show(func() bool { return row.Get().Truncated }, func() {
				theme.HelpText(func() string { return tr(app, i18n.KeyTerminalBatchTruncated) }, false)
			})
			ui.Show(func() bool { return row.Get().Stdout != "" }, func() {
				ui.Box().Style(s.Width(s.Fill), s.Padding(theme.S2), s.Radius(theme.RadiusSM), s.Background(theme.CTerminalBg)).Children(func() {
					ui.Text(func() string { return strings.TrimRight(row.Get().Stdout, "\r\n") }).Style(s.Font("monospace"), s.FontSize(theme.FontCode), s.TextColor(theme.CTerminalFg))
				})
			})
			ui.Show(func() bool { return row.Get().Stderr != "" }, func() {
				ui.Text(func() string { return "stderr: " + strings.TrimRight(row.Get().Stderr, "\r\n") }).Style(s.Font("monospace"), s.FontSize(theme.FontCode), s.TextColor(theme.CWarning))
			})
		})
	})
}

func renderBatchFooter(app *state.AppState, ctrl *Controller, d *BatchRunDraft) {
	ui.DynamicOn(d.Run.Get, func(run *batchRunState) {
		if run == nil {
			type selection struct{ total, hidden int }
			sel := ui.NewMemo(func() selection {
				q := d.Query.Get()
				var out selection
				for _, t := range d.Targets {
					if t.Selected.Get() {
						out.total++
						if !matchesBatchTarget(t.Machine, q) {
							out.hidden++
						}
					}
				}
				return out
			})
			ui.Text(func() string {
				c := sel.Get()
				if c.hidden > 0 {
					return tf(app, i18n.KeyTerminalBatchSelectedHiddenFmt, c.total, c.hidden)
				}
				return tf(app, i18n.KeyTerminalBatchSelectedFmt, c.total)
			}).Style(theme.FHelp, theme.FTabular)
			ui.Spacer()
			theme.Button(func() string { return tr(app, i18n.KeyCommonClose) }, theme.ButtonSecondary, func() {
				ctrl.CloseBatchRun()
			})
			theme.Button(func() string { return tr(app, i18n.KeyTerminalExecuteBatch) }, theme.ButtonPrimary, func() {
				ctrl.executeBatchRun(d)
			}).Disabled(func() bool {
				c := sel.Get()
				return c.total == 0 || c.hidden != 0
			})
			return
		}

		ui.Show(d.ConfirmClose, func() {
			ui.Text(func() string { return tr(app, i18n.KeyTerminalBatchMayContinue) }).Style(theme.FHelp, s.TextColor(theme.CWarning))
			ui.Spacer()
			theme.Button(func() string { return tr(app, i18n.KeyTerminalKeepOpen) }, theme.ButtonSecondary, func() {
				d.ConfirmClose.Set(false)
			})
			theme.Button(func() string { return tr(app, i18n.KeyTerminalStopAndClose) }, theme.ButtonDanger, func() {
				ctrl.CloseBatchRun()
			})
		}, func() {
			ui.Text(func() string {
				finished, success := 0, 0
				for _, row := range run.rows {
					p := row.Get()
					if p.Done {
						finished++
						if !p.Canceled && p.Err == "" && p.ExitCode == 0 {
							success++
						}
					}
				}
				if run.running.Get() {
					return tf(app, i18n.KeyTerminalBatchFinishedFmt, finished, len(run.rows))
				}
				return tf(app, i18n.KeyTerminalBatchSucceededFmt, success, len(run.rows))
			}).Style(theme.FHelp, theme.FTabular)
			ui.Spacer()
			theme.Button(func() string { return tr(app, i18n.KeyCommonClose) }, theme.ButtonSecondary, func() {
				if run.running.Peek() {
					d.ConfirmClose.Set(true)
				} else {
					ctrl.CloseBatchRun()
				}
			})
			ui.Show(run.running, func() {
				theme.Button(func() string { return tr(app, i18n.KeyCommonStop) }, theme.ButtonDanger, func() {
					if run.stopTimer != nil {
						run.stopTimer()
						run.stopTimer = nil
					}
					run.stopping.Set(true)
					run.cancel()
					run.running.Set(false)
				}).Disabled(run.stopping.Get)
			})
		})
	})
}
