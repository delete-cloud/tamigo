package files

import (
	"fmt"
	"math"
	"sync"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/sftp"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

var (
	filesRootStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
		s.Gap(0),
	)
	topBarStyle = s.Of(
		s.Width(s.Fill),
		s.PaddingX(theme.SpaceLG),
		s.PaddingY(theme.SpaceSM),
		s.Gap(theme.SpaceMD),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(s.Palette.Border),
		s.Wrap(true),
	)
	panesRowStyle = s.Of(
		s.Width(s.Fill),
		s.Grow(1),
		s.Padding(theme.SpaceMD),
		s.Gap(theme.SpaceMD),
	)
	paneCardStyle = s.Of(
		s.Grow(1),
		s.Height(s.Fill),
		s.Padding(theme.SpaceMD),
		s.Gap(theme.SpaceSM),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(theme.RadiusLG),
	)
	entryRowStyle = s.Of(
		s.Width(s.Fill),
		s.PaddingX(theme.SpaceSM),
		s.PaddingY(theme.SpaceXS),
		s.Radius(theme.RadiusSM),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(theme.SpaceSM),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	)
	drawerStyle = s.Of(
		s.Width(s.Fill),
		s.MaxHeight(240),
		s.Padding(theme.SpaceMD),
		s.Gap(theme.SpaceSM),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
	)
	editorPanelStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(theme.SpaceMD),
		s.Gap(theme.SpaceSM),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(s.Palette.Accent),
	)
)

var sharedControllers sync.Map // *state.AppState -> *Controller

// Shared returns the memoized SFTP Controller associated with app so the
// sidebar Sessions section and Files page share live session state across routes.
func Shared(app *state.AppState) *Controller {
	if app == nil {
		return NewController(nil)
	}
	if existing, ok := sharedControllers.Load(app); ok {
		return existing.(*Controller)
	}
	created := NewController(app)
	actual, _ := sharedControllers.LoadOrStore(app, created)
	return actual.(*Controller)
}

// CloseShared closes and removes the memoized Controller for app (call on app quit).
func CloseShared(app *state.AppState) {
	if app == nil {
		return
	}
	if existing, ok := sharedControllers.LoadAndDelete(app); ok {
		existing.(*Controller).CloseAll()
	}
}

// Page renders Tamio's Dual-Pane SFTP Browser, Transfer Queue Drawer, and Remote Text Editor
// (exact Wave 2B contract).
func Page(app *state.AppState) ui.Element {
	ctrl := Shared(app)
	return pageWithController(app, ctrl, false)
}

// PageWithController renders the Files page bound to an explicit Controller (for headless tests).
func PageWithController(app *state.AppState, ctrl *Controller) ui.Element {
	return pageWithController(app, ctrl, true)
}

func pageWithController(app *state.AppState, ctrl *Controller, closeOnCleanup bool) ui.Element {
	uiCtx := ui.Current()
	ctrl.BindUIContext(uiCtx)
	if closeOnCleanup {
		ui.OnCleanup(func() {
			ctrl.CloseAll()
		})
	}

	// Consume SFTP launch requests from Home, Servers, or Terminal (OSC 7 CWD sync).
	// Dispatch via uiCtx.Post so synchronous signal drains never re-enter AppState.post().
	if app != nil {
		ui.WatchFunc(func() []state.SFTPRequest {
			return app.SFTPRequests.Get()
		}, func(reqs, _ []state.SFTPRequest) {
			if len(reqs) == 0 {
				return
			}
			uiCtx.Post(func() {
				for _, req := range app.ConsumeSFTPRequests() {
					ctrl.SetPaneRemote(ctrl.Right, req.MachineID, req.InitialPath)
					ctrl.CompactPane.Set("right")
				}
			})
		}, nil)
	}

	return ui.Column().Style(filesRootStyle).Children(func() {
		renderTopBar(app, ctrl)

		// Desktop: side-by-side dual panes; Mobile: segmented Left / Right switcher.
		ui.Show(func() bool {
			return theme.IsCompact(ui.Current().Size().Get().Width)
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Padding(theme.SpaceSM), s.Gap(theme.SpaceSM)).Children(func() {
				theme.TabStrip([]theme.TabItem{
					{ID: "left", Label: "Left Pane"},
					{ID: "right", Label: "Right Pane"},
				}, ctrl.CompactPane, nil)
				ui.Show(func() bool { return ctrl.CompactPane.Get() == "left" }, func() {
					renderPane(app, ctrl, ctrl.Left, ctrl.Right)
				}, func() {
					renderPane(app, ctrl, ctrl.Right, ctrl.Left)
				})
			})
		}, func() {
			ui.Row().Style(panesRowStyle).Children(func() {
				renderPane(app, ctrl, ctrl.Left, ctrl.Right)
				renderPane(app, ctrl, ctrl.Right, ctrl.Left)
			})
		})

		renderEditorPanel(ctrl)
		renderTransferDrawer(ctrl)
	})
}

func renderTopBar(app *state.AppState, ctrl *Controller) {
	ui.Row().Style(topBarStyle).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
			ui.Text(func() string {
				if app != nil {
					return app.T(i18n.KeyNavFiles)
				}
				return "Files"
			}).Style(theme.SectionTitleStyle)
			ui.Text("Dual-Pane SFTP").Style(theme.SubtitleStyle)
		})

		ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceSM), s.Wrap(true)).Children(func() {
			ui.Checkbox(ctrl.ShowHidden, "Hidden files")

			ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceXS)).Children(func() {
				ui.Text("Collision:").Style(theme.MutedStyle)
				collisionBtn := func(label string, policy sftp.CollisionPolicy) {
					ui.Button(label).Style(
						s.PaddingX(theme.SpaceSM),
						s.PaddingY(4),
						s.Radius(theme.RadiusSM),
						s.FontSize(theme.FontXS),
						s.BorderWidth(1),
						s.BorderColor(func() s.Color {
							if ctrl.Collision.Get() == policy {
								return s.Palette.Accent
							}
							return s.Palette.Border
						}),
						s.Background(func() s.Color {
							if ctrl.Collision.Get() == policy {
								return s.Palette.Accent
							}
							return s.Palette.Background
						}),
						s.TextColor(func() s.Color {
							if ctrl.Collision.Get() == policy {
								return s.Palette.AccentText
							}
							return s.Palette.Text
						}),
					).OnClick(func() {
						ctrl.Collision.Set(policy)
					})
				}
				collisionBtn("Replace", sftp.CollisionReplace)
				collisionBtn("Keep Both", sftp.CollisionKeepBoth)
				collisionBtn("Skip", sftp.CollisionSkip)
			})

			theme.Button(func() string {
				n := len(ctrl.QueueJobs.Get())
				if ctrl.QueueOpen.Get() {
					return fmt.Sprintf("Hide Transfers (%d)", n)
				}
				return fmt.Sprintf("Transfers (%d)", n)
			}, theme.ButtonSecondary, func() {
				ctrl.QueueOpen.Set(!ctrl.QueueOpen.Peek())
			})
		})
	})
}

func renderPane(app *state.AppState, ctrl *Controller, pane, other *PaneState) {
	paneTitle := "Left"
	copyVerb := "→ Copy"
	if pane.ID == "right" {
		paneTitle = "Right"
		copyVerb = "← Copy"
	}

	ui.Column().Style(paneCardStyle).Children(func() {
		// Target selector bar (Local on left pane + all saved SSH servers on both panes).
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.SpaceXS), s.Wrap(true)).Children(func() {
			theme.Badge(paneTitle, theme.ToneAccent)
			if pane.AllowLocal {
				ui.Button("Local").Label(paneTitle + " Local").Style(
					s.PaddingX(theme.SpaceSM),
					s.PaddingY(4),
					s.Radius(theme.RadiusSM),
					s.FontSize(theme.FontXS),
					s.BorderWidth(1),
					s.Background(func() s.Color {
						if pane.Kind.Get() == PaneLocal {
							return s.Palette.Accent
						}
						return s.Palette.Background
					}),
					s.TextColor(func() s.Color {
						if pane.Kind.Get() == PaneLocal {
							return s.Palette.AccentText
						}
						return s.Palette.Text
					}),
				).OnClick(func() {
					ctrl.SetPaneLocal(pane, "")
				})
			}

			ui.For(func() []domain.Machine { return ctrl.Machines() }, func(m domain.Machine) string {
				return pane.ID + "-" + m.ID.String()
			}, func(m domain.Machine) {
				mach := m
				label := mach.Name
				if label == "" {
					label = mach.RemoteAddress
				}
				ui.Button(label).Label(paneTitle + " " + label).Style(
					s.PaddingX(theme.SpaceSM),
					s.PaddingY(4),
					s.Radius(theme.RadiusSM),
					s.FontSize(theme.FontXS),
					s.BorderWidth(1),
					s.Background(func() s.Color {
						if pane.Kind.Get() == PaneRemote && pane.MachineID.Get() == mach.ID {
							return s.Palette.Accent
						}
						return s.Palette.Background
					}),
					s.TextColor(func() s.Color {
						if pane.Kind.Get() == PaneRemote && pane.MachineID.Get() == mach.ID {
							return s.Palette.AccentText
						}
						return s.Palette.Text
					}),
				).OnClick(func() {
					ctrl.SetPaneRemote(pane, mach.ID, "")
				})
			})
		})

		// Breadcrumbs + Up / Refresh / New Folder toolbar.
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.SpaceXS), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Grow(1), s.Align(s.Center), s.Gap(2), s.Wrap(true)).Children(func() {
				ui.For(func() []Breadcrumb {
					return SplitBreadcrumbs(pane.CurrentPath.Get(), pane.Kind.Get() == PaneLocal)
				}, func(b Breadcrumb) string {
					return pane.ID + ":" + b.Path
				}, func(b Breadcrumb) {
					crumb := b
					ui.Button(crumb.Label).Style(
						s.PaddingX(6),
						s.PaddingY(2),
						s.Radius(theme.RadiusSM),
						s.FontSize(theme.FontXS),
						s.Background(s.Palette.Background),
						s.BorderWidth(1),
						s.BorderColor(s.Palette.Border),
						s.TextColor(s.Palette.Text),
					).OnClick(func() {
						ctrl.Navigate(pane, crumb.Path)
					})
				})
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceXS)).Children(func() {
				ui.Button("Up").Label(paneTitle + " Up").Style(
					s.PaddingX(theme.SpaceSM), s.PaddingY(4), s.Radius(theme.RadiusSM), s.FontSize(theme.FontXS),
				).OnClick(func() { ctrl.NavigateUp(pane) })
				ui.Button("Refresh").Label(paneTitle + " Refresh").Style(
					s.PaddingX(theme.SpaceSM), s.PaddingY(4), s.Radius(theme.RadiusSM), s.FontSize(theme.FontXS),
				).OnClick(func() { ctrl.RefreshPane(pane) })
				ui.Button("+ Folder").Label(paneTitle + " New Folder").Style(
					s.PaddingX(theme.SpaceSM), s.PaddingY(4), s.Radius(theme.RadiusSM), s.FontSize(theme.FontXS),
				).OnClick(func() {
					pane.NewFolderOpen.Set(!pane.NewFolderOpen.Peek())
				})
			})
		})

		// Inline New Folder creation bar.
		ui.Show(func() bool { return pane.NewFolderOpen.Get() }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.SpaceXS)).Children(func() {
				ui.TextInput(pane.NewFolderName).Placeholder("New folder name…").Style(s.Grow(1))
				theme.Button("Create", theme.ButtonPrimary, func() {
					ctrl.CreateFolder(pane, pane.NewFolderName.Peek())
				})
				theme.Button("Cancel", theme.ButtonGhost, func() {
					pane.NewFolderOpen.Set(false)
					pane.NewFolderName.Set("")
				})
			})
		})

		// Inline Rename bar.
		ui.Show(func() bool { return pane.RenameTarget.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.SpaceXS)).Children(func() {
				ui.TextInput(pane.RenameName).Placeholder("New name…").Style(s.Grow(1))
				theme.Button("Apply Rename", theme.ButtonPrimary, func() {
					ctrl.RenameEntry(pane, pane.RenameTarget.Peek(), pane.RenameName.Peek())
				})
				theme.Button("Cancel", theme.ButtonGhost, func() {
					pane.RenameTarget.Set("")
					pane.RenameName.Set("")
				})
			})
		})

		// Inline Delete confirmation bar.
		ui.Show(func() bool { return pane.ConfirmDelete.Get() != "" }, func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(theme.SpaceSM),
				s.Radius(theme.RadiusMD),
				s.Background(s.Palette.Background),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Danger),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(theme.SpaceSM),
			).Children(func() {
				ui.Text(func() string {
					return "Delete " + pane.ConfirmDelete.Get() + "?"
				}).Style(theme.BodyStyle, s.TextColor(s.Palette.Danger))
				ui.Row().Style(s.Gap(theme.SpaceXS)).Children(func() {
					theme.Button("Confirm Delete", theme.ButtonDanger, func() {
						ctrl.DeleteEntry(pane, pane.ConfirmDelete.Peek())
					})
					theme.Button("Cancel", theme.ButtonSecondary, func() {
						pane.ConfirmDelete.Set("")
					})
				})
			})
		})

		// Error alert bar.
		ui.Show(func() bool { return pane.Error.Get() != "" }, func() {
			ui.Text(func() string { return pane.Error.Get() }).Style(
				theme.BodyStyle,
				s.TextColor(s.Palette.Danger),
			)
		})

		// Directory listing.
		ui.Show(func() bool {
			return pane.Kind.Get() == PaneRemote && pane.MachineID.Get() == uuid.Nil
		}, func() {
			theme.EmptyState("No Server Selected", "Choose a server above to browse remote files over SFTP.", nil)
		}, func() {
			ui.Show(func() bool { return pane.Loading.Get() }, func() {
				ui.Text("Loading directory…").Style(theme.MutedStyle)
			}, func() {
				ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						ui.Show(func() bool { return len(ctrl.VisibleEntriesFor(pane)) == 0 }, func() {
							ui.Text("Empty directory.").Style(theme.MutedStyle, s.Padding(theme.SpaceMD))
						}, func() {
							ui.For(func() []sftp.FileEntry { return ctrl.VisibleEntriesFor(pane) }, func(e sftp.FileEntry) string {
								return fmt.Sprintf("%s:%s:%d:%d", pane.ID, e.Path, e.Size, e.ModTime.UnixNano())
							}, func(e sftp.FileEntry) {
								entry := e
								kindBadge := "FILE"
								badgeTone := theme.ToneNeutral
								if entry.IsDir {
									kindBadge = "DIR"
									badgeTone = theme.ToneAccent
								} else if entry.IsSymlink {
									kindBadge = "LINK"
									badgeTone = theme.ToneWarn
								}
								sizeText := "—"
								if !entry.IsDir {
									sizeText = FormatBytes(entry.Size)
								}
								metaText := fmt.Sprintf("%s · %s · %s", sizeText, entry.Mode.String(), entry.ModTime.Format("2006-01-02 15:04"))

								ui.Row().Style(
									entryRowStyle,
									s.Background(func() s.Color {
										if pane.SelectedPath.Get() == entry.Path {
											return s.Palette.Selection
										}
										return s.Transparent
									}),
								).Children(func() {
									ui.Row().Style(s.Grow(1), s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
										theme.Badge(kindBadge, badgeTone)
										ui.Button(entry.Name).Style(
											s.PaddingX(4),
											s.PaddingY(2),
											s.Background(s.Transparent),
											s.BorderWidth(0),
											s.FontSize(theme.FontSM),
											s.FontWeight(s.Medium),
											s.TextColor(s.Palette.Text),
										).OnClick(func() {
											pane.SelectedPath.Set(entry.Path)
											if entry.IsDir {
												ctrl.Navigate(pane, entry.Path)
											}
										})
										ui.Text(metaText).Style(theme.MutedStyle, s.FontSize(theme.FontXS))
									})

									ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
										ui.Button(copyVerb).Label("Transfer " + entry.Name).Style(
											s.PaddingX(6), s.PaddingY(2), s.Radius(theme.RadiusSM), s.FontSize(theme.FontXS),
										).OnClick(func() {
											_, _ = ctrl.TransferEntry(pane, other, entry)
										})
										if !entry.IsDir {
											ui.Show(func() bool { return pane.Kind.Get() == PaneRemote }, func() {
												ui.Button("Edit").Label("Edit " + entry.Name).Style(
													s.PaddingX(6), s.PaddingY(2), s.Radius(theme.RadiusSM), s.FontSize(theme.FontXS),
												).OnClick(func() {
													ctrl.OpenRemoteEditor(pane, entry.Path)
												})
											})
										}
										ui.Button("Rename").Label("Rename " + entry.Name).Style(
											s.PaddingX(6), s.PaddingY(2), s.Radius(theme.RadiusSM), s.FontSize(theme.FontXS),
										).OnClick(func() {
											pane.RenameTarget.Set(entry.Path)
											pane.RenameName.Set(entry.Name)
										})
										ui.Button("Del").Label("Delete " + entry.Name).Style(
											s.PaddingX(6), s.PaddingY(2), s.Radius(theme.RadiusSM), s.FontSize(theme.FontXS),
											s.TextColor(s.Palette.Danger),
										).OnClick(func() {
											pane.ConfirmDelete.Set(entry.Path)
										})
									})
								})
							})
						})
					})
				})
			})
		})
	})
}

func renderEditorPanel(ctrl *Controller) {
	ed := ctrl.Editor
	ui.Show(func() bool { return ed.Open.Get() }, func() {
		ui.Column().Style(editorPanelStyle).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
					ui.Text("Remote File Editor").Style(theme.SectionTitleStyle)
					ui.Text(func() string { return ed.FilePath.Get() }).Style(theme.MonoStyle, s.TextColor(s.Palette.TextMuted))
					ui.Show(func() bool { return ed.IsDirty() }, func() {
						theme.Badge("Modified", theme.ToneWarn)
					})
				})
				ui.Row().Style(s.Gap(theme.SpaceXS)).Children(func() {
					theme.Button(func() string {
						if ed.Saving.Get() {
							return "Saving…"
						}
						return "Save File"
					}, theme.ButtonPrimary, func() {
						ctrl.SaveEditor()
					})
					theme.Button("Revert", theme.ButtonSecondary, func() {
						ctrl.RevertEditor()
					})
					theme.Button("Close Editor", theme.ButtonGhost, func() {
						ctrl.CloseEditor()
					})
				})
			})

			ui.Show(func() bool { return ed.Error.Get() != "" }, func() {
				ui.Text(func() string { return ed.Error.Get() }).Style(theme.BodyStyle, s.TextColor(s.Palette.Danger))
			})

			ui.Show(func() bool { return ed.Loading.Get() }, func() {
				ui.Text("Loading remote file…").Style(theme.MutedStyle)
			}, func() {
				ui.TextArea(ed.Content).Placeholder("Remote file content…").Style(
					s.Width(s.Fill),
					s.Height(180),
					s.FontSize(theme.FontSM),
				)
			})
		})
	})
}

func renderTransferDrawer(ctrl *Controller) {
	ui.Show(func() bool { return ctrl.QueueOpen.Get() }, func() {
		ui.Column().Style(drawerStyle).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
					ui.Text("Transfer Queue").Style(theme.SectionTitleStyle)
					theme.Badge(func() string {
						return fmt.Sprintf("%d jobs", len(ctrl.QueueJobs.Get()))
					}, theme.ToneNeutral)
				})
				ui.Row().Style(s.Gap(theme.SpaceXS)).Children(func() {
					theme.Button("Clear Finished", theme.ButtonSecondary, func() {
						ctrl.ClearFinishedJobs()
					})
					theme.Button("Close Queue", theme.ButtonGhost, func() {
						ctrl.QueueOpen.Set(false)
					})
				})
			})

			ui.Show(func() bool { return len(ctrl.QueueJobs.Get()) == 0 }, func() {
				ui.Text("No file transfers yet.").Style(theme.MutedStyle)
			}, func() {
				ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM)).Children(func() {
						ui.For(func() []sftp.TransferProgress { return ctrl.QueueJobs.Get() }, func(j sftp.TransferProgress) string {
							return j.JobID.String()
						}, func(j sftp.TransferProgress) {
							jobID := j.JobID
							lookup := func() sftp.TransferProgress {
								for _, cur := range ctrl.QueueJobs.Get() {
									if cur.JobID == jobID {
										return cur
									}
								}
								return j
							}

							ui.Column().Style(
								s.Width(s.Fill),
								s.Padding(theme.SpaceSM),
								s.Gap(4),
								s.Radius(theme.RadiusMD),
								s.Background(s.Palette.Background),
								s.BorderWidth(1),
								s.BorderColor(s.Palette.Border),
							).Children(func() {
								ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
									ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
										theme.Badge(func() string { return string(lookup().Direction) }, theme.ToneAccent)
										ui.Text(func() string {
											cur := lookup()
											if cur.CurrentFile != "" {
												return cur.CurrentFile
											}
											return string(cur.Direction)
										}).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
										theme.Badge(func() string { return string(lookup().State) }, theme.ToneNeutral)
									})
									ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceXS)).Children(func() {
										ui.Text(func() string {
											cur := lookup()
											detail := fmt.Sprintf("%s / %s", FormatBytes(cur.DoneBytes), FormatBytes(cur.TotalBytes))
											if cur.BytesPerSecond > 0 {
												detail += fmt.Sprintf(" · %s/s", FormatBytes(int64(math.Round(cur.BytesPerSecond))))
											}
											if cur.ETASeconds > 0 {
												detail += fmt.Sprintf(" · ETA %.0fs", cur.ETASeconds)
											}
											if cur.Error != "" {
												detail += " · " + cur.Error
											}
											return detail
										}).Style(theme.MutedStyle, s.FontSize(theme.FontXS))
										ui.Show(func() bool {
											st := lookup().State
											return st == sftp.StateQueued || st == sftp.StateRunning
										}, func() {
											theme.Button("Cancel", theme.ButtonSecondary, func() {
												ctrl.CancelJob(jobID)
											})
										})
										ui.Show(func() bool {
											st := lookup().State
											return st == sftp.StateFailed || st == sftp.StateCancelled
										}, func() {
											theme.Button("Retry", theme.ButtonPrimary, func() {
												ctrl.RetryJob(jobID)
											})
										})
									})
								})
								ui.ProgressBar(func() float64 { return lookup().Fraction() }).Style(s.Width(s.Fill))
							})
						})
					})
				})
			})
		})
	})
}
