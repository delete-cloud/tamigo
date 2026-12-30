package files

import (
	"fmt"
	"math"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const (
	desktopNameMinW = 120
	desktopRowMinW  = 422
)

var (
	filesRootStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.MinHeight(0),
	)
	workspaceSurfaceStyle = s.Of(
		s.Width(s.Fill),
		s.Grow(1),
		s.MinWidth(0),
		s.MinHeight(0),
		s.Background(s.Palette.Surface.Alpha(0.40)),
	)
	paneColStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.MinHeight(0),
		s.Gap(0),
	)
	paneHeaderStyle = s.Of(
		s.Width(s.Fill),
		s.Height(44),
		s.Shrink(0),
		s.PaddingX(theme.S3),
		s.Align(s.Center),
		s.Gap(theme.S2),
	)
	sourceMenuBtnStyle = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(theme.S2),
		s.PaddingRight(6),
		s.Radius(theme.RadiusMD),
		s.Background(s.Transparent),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(theme.CFill6)),
		theme.PressMotion, s.Pressed(s.Background(theme.CFill10)),
	)
	sourceTileStyle = s.Of(
		s.Size(26, 26),
		s.Shrink(0),
		s.Radius(theme.RadiusMD),
		s.Background(theme.CAccentSolid),
		s.Align(s.Center),
		s.Justify(s.Center),
	)
	breadcrumbBarStyle = s.Of(
		s.Width(s.Fill),
		s.Height(34),
		s.Shrink(0),
		s.PaddingX(theme.S2),
		s.Align(s.Center),
		s.Gap(theme.S1),
	)
	crumbBtnStyle = s.Of(
		s.Height(24),
		s.PaddingX(5),
		s.Radius(6),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(4),
		s.Shrink(0),
		s.Background(s.Transparent),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(theme.CAccentFill)),
		theme.PressMotion, s.Pressed(s.Background(theme.CFill16)),
	)
	columnHeaderStyle = s.Of(
		s.Width(s.Fill),
		s.MinWidth(desktopRowMinW),
		s.Height(28),
		s.Shrink(0),
		s.PaddingX(4),
		s.Align(s.Center),
		s.Gap(0),
		s.Background(s.Palette.Surface),
	)
	fileRowStyle = s.Of(
		s.Width(s.Fill),
		s.MinHeight(38),
		s.PaddingX(theme.S3),
		s.PaddingY(4),
		s.Radius(theme.RadiusMD),
		s.Align(s.Center),
		s.Gap(theme.S2),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(theme.CRowHover)),
		theme.PressMotion, s.Pressed(s.Background(theme.CFill12)),
	)
	desktopRowStyle = s.Of(
		s.Width(s.Fill),
		s.MinWidth(desktopRowMinW),
		s.Height(38),
		s.Shrink(0),
		s.PaddingX(4),
		s.Radius(7),
		s.Align(s.Center),
		s.Gap(0),
		s.Cursor(s.CursorPointer),
	)
	transferBarSummaryStyle = s.Of(
		s.Width(s.Fill),
		s.Height(44),
		s.Shrink(0),
		s.PaddingX(theme.S4),
		s.Align(s.Center),
		s.Gap(theme.S3),
		s.Background(s.Palette.Surface),
	)
	transferRowStyle = s.Of(
		s.Width(s.Fill),
		s.MinHeight(50),
		s.PaddingX(theme.S4),
		s.PaddingY(theme.S2),
		s.Align(s.Center),
		s.Gap(theme.S3),
	)
)

func tr(app *state.AppState, key i18n.Key) string {
	if app != nil {
		return app.T(key)
	}
	return i18n.Default().T(key)
}

func trf(app *state.AppState, key i18n.Key, args ...any) string {
	if app != nil {
		return app.Tf(key, args...)
	}
	return i18n.Default().Tf(key, args...)
}

func trLoc(app *state.AppState, loc i18n.Locale, key i18n.Key) string {
	if app != nil {
		return app.TLoc(loc, key)
	}
	val, err := i18n.Default().Lookup(loc, key)
	if err != nil {
		return i18n.Default().T(key)
	}
	return val
}

func trPeek(app *state.AppState, key i18n.Key) string {
	if app != nil {
		return app.TPeek(key)
	}
	return i18n.Default().T(key)
}

func trfPeek(app *state.AppState, key i18n.Key, args ...any) string {
	if app != nil {
		return app.TfPeek(key, args...)
	}
	return i18n.Default().Tf(key, args...)
}

func currentLocale(app *state.AppState) i18n.Locale {
	if app != nil {
		return app.Locale.Get()
	}
	return i18n.CurrentLocale()
}

func localizedCollisionOptions(app *state.AppState, loc i18n.Locale) []theme.Option[sftp.CollisionPolicy] {
	return []theme.Option[sftp.CollisionPolicy]{
		{Value: sftp.CollisionAsk, Label: trLoc(app, loc, i18n.KeyFilesCollisionAsk)},
		{Value: sftp.CollisionKeepBoth, Label: trLoc(app, loc, i18n.KeyFilesKeepBoth)},
		{Value: sftp.CollisionReplace, Label: trLoc(app, loc, i18n.KeyFilesReplace)},
		{Value: sftp.CollisionSkip, Label: trLoc(app, loc, i18n.KeyFilesSkip)},
	}
}

func localizedCompactPaneOptions(app *state.AppState, loc i18n.Locale) []theme.Option[string] {
	return []theme.Option[string]{
		{Value: "left", Label: trLoc(app, loc, i18n.KeyFilesLeftPane), Icon: theme.IconLaptop},
		{Value: "right", Label: trLoc(app, loc, i18n.KeyFilesRightPane), Icon: theme.IconServer},
	}
}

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

// Page renders Tamigo's Dual-Pane SFTP Browser, Transfer Queue Bar, and Remote Text Editor.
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
	// The compact switcher, file actions and desktop sidebar share one focus.
	// Choose the initial pane only on first open, never on a resize or reuse.
	if ctrl.ActivePaneID.Peek() == "" {
		if theme.IsCompactSize(uiCtx.Size().Peek()) {
			ctrl.ShowPane(ctrl.Left)
		} else {
			ctrl.ShowPane(ctrl.Right)
		}
	}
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
					if req.ReuseExisting && req.InitialPath == "" {
						if ctrl.Right.Kind.Peek() == PaneRemote && ctrl.Right.MachineID.Peek() == req.MachineID && app.MatchesMachine(ctrl.Right.snapshot) {
							ctrl.ShowPane(ctrl.Right)
							continue
						}
						if ctrl.Left.Kind.Peek() == PaneRemote && ctrl.Left.MachineID.Peek() == req.MachineID && app.MatchesMachine(ctrl.Left.snapshot) {
							ctrl.ShowPane(ctrl.Left)
							continue
						}
					}
					ctrl.SetPaneRemoteSnapshot(ctrl.Right, req.Target(), req.InitialPath)
				}
			})
		}, nil)

		// Keep ShowHidden reactive with Settings -> Preferences.ShowHiddenFiles.
		ui.Watch(func() bool {
			return app.Preferences.Get().ShowHiddenFiles
		}, func(next, _ bool) {
			if ctrl.ShowHidden.Peek() != next {
				ctrl.ShowHidden.Set(next)
			}
		})
	}

	toolSig := ui.NewSignal(state.ToolFiles)
	if app != nil {
		ui.Watch(toolSig.Get, func(next, _ state.ServerTool) {
			if next == state.ToolFiles {
				return
			}
			mid := resolveSessionMachineIDPeek(app, ctrl)
			uiCtx.Post(func() {
				toolSig.Set(state.ToolFiles)
				if mid != uuid.Nil {
					app.SwitchServerTool(mid, next)
				}
			})
		})
	}

	isCompact := func() bool {
		return theme.IsCompactSize(uiCtx.Size().Get())
	}

	return ui.ZStack().Style(filesRootStyle).Children(func() {
		ui.Show(func() bool {
			return !isCompact() && (app == nil || !app.Locked.Get()) && !ctrl.Editor.Open.Get() && !ctrl.GoToFolderOpen.Get() && ctrl.PendingConflict.Get() == nil
		}, func() {
			preview := ui.NewSignal((*theme.Preview)(nil))
			theme.QuickLook(preview, ui.Untrack(func() i18n.Locale { return currentLocale(app) }) == i18n.LocaleZHCN)
			ui.Shortcut(0, ui.KeySpace, func() {
				if uiCtx.FocusTakesText() {
					return
				}
				p := ctrl.ActivePane()
				if p.Loading.Peek() || len(p.SelectedPaths.Peek()) != 1 {
					return
				}
				entries := filterSelectedEntries(ctrl.VisibleEntriesFor(p), p.SelectedPaths.Peek())
				if len(entries) != 1 {
					return
				}
				e := entries[0]
				icon, detail := theme.IconFile, e.Mode.String()
				if e.IsDir {
					icon = theme.IconFolder
				} else {
					detail = FormatBytes(e.Size) + "  ·  " + detail
				}
				if !e.ModTime.IsZero() {
					detail += "  ·  " + e.ModTime.Format("2006-01-02 15:04")
				}
				look := &theme.Preview{Icon: icon, Title: e.Name, Value: e.Path, Detail: detail}
				look.Body = ctrl.previewBody(p, e, look, preview)
				preview.Set(look)
			})
		})
		// Native macOS Edit > Paste is routed to a window shortcut. Editable
		// fields and the remote editor keep their own text paste behavior.
		ui.Shortcut(ui.Cmd, ui.KeyV, func() {
			if uiCtx.FocusTakesText() || ctrl.Editor.Open.Peek() || ctrl.GoToFolderOpen.Peek() || ctrl.PendingConflict.Peek() != nil || app != nil && app.Locked.Peek() {
				return
			}
			pane := ctrl.ActivePane()
			if pane.Kind.Peek() == PaneRemote && pane.MachineID.Peek() != uuid.Nil {
				ctrl.requestUpload(pane, ctrl.readClipboard)
			}
		})

		ui.Column().Style(filesRootStyle).Children(func() {
			renderFilesToolbar(app, ctrl, toolSig, uiCtx, isCompact)
			theme.Hairline(false)

			ui.Column().Style(workspaceSurfaceStyle).Children(func() {
				// Desktop: resizable side-by-side SplitPercent; Mobile: full-width Segmented switcher.
				ui.Show(isCompact, func() {
					ui.Watch(ctrl.ActivePaneID.Get, func(_, _ string) {
						ctrl.syncFocusedMachine()
					})
					ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
						ui.Box().Style(s.Width(s.Fill), s.PaddingX(theme.S3), s.PaddingY(theme.S2)).Children(func() {
							ui.DynamicOn(func() i18n.Locale { return currentLocale(app) }, func(loc i18n.Locale) {
								theme.Segmented(ctrl.ActivePaneID, localizedCompactPaneOptions(app, loc), true)
							})
						})
						theme.Hairline(false)
						ui.Show(func() bool { return ctrl.ActivePaneID.Get() == "left" }, func() {
							renderPane(app, ctrl, ctrl.Left, ctrl.Right, uiCtx, isCompact)
						}, func() {
							renderPane(app, ctrl, ctrl.Right, ctrl.Left, uiCtx, isCompact)
						})
					})
				}, func() {
					ui.SplitPercent(
						ctrl.SplitRatio,
						func() { renderPane(app, ctrl, ctrl.Left, ctrl.Right, uiCtx, isCompact) },
						func() { renderPane(app, ctrl, ctrl.Right, ctrl.Left, uiCtx, isCompact) },
					).Limits(ui.SplitLimits{FirstMin: 260, SecondMin: 260}).Reset(50).Style(
						s.Width(s.Fill),
						s.Grow(1),
						s.MinHeight(0),
					)
				})

				renderTransferBar(ctrl)
			})
		})

		// Modal remote text editor.
		renderEditorSheet(ctrl)

		// Per-transfer file conflict resolution dialog (Keep Both / Replace / Skip / Cancel).
		renderConflictSheet(app, ctrl)

		renderGoToFolderSheet(app, ctrl)
	})
}

func renderConflictSheet(app *state.AppState, ctrl *Controller) {
	ui.DynamicOn(ctrl.PendingConflict.Get, func(conflict *TransferConflict) {
		if conflict == nil {
			return
		}
		applyAllSig := ui.NewSignal(false)
		loc := currentLocale(app)
		title := "File Already Exists"
		lead := fmt.Sprintf("%q already exists in %s. Choose how to handle this item.", conflict.FileName, conflict.Destination)
		cancelLabel := "Cancel"
		applyAllLabel := fmt.Sprintf("Apply to all %d remaining items", conflict.Remaining)
		if loc == i18n.LocaleZHCN {
			title = "目标文件已存在"
			lead = fmt.Sprintf("“%s”已存在于 %s，请选择处理方式。", conflict.FileName, conflict.Destination)
			cancelLabel = "取消"
			applyAllLabel = fmt.Sprintf("应用到剩余全部 %d 项", conflict.Remaining)
		}
		var body func()
		if conflict.Remaining > 0 {
			body = func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
					ui.Switch(applyAllSig, "").Label("Apply to remaining")
					ui.Text(applyAllLabel).Style(theme.FBody)
				})
			}
		}
		ui.Box().Style(
			s.Position(s.Absolute),
			s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			s.ZIndex(75),
			s.Background(theme.CScrim),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Padding(theme.S5),
		).Children(func() {
			ui.Box().Style(theme.DialogMotion(), s.Width(s.Fill), s.MaxWidth(520), s.MaxHeight(s.Fill)).Children(func() {
				theme.Sheet(
					title,
					lead,
					body,
					func() {
						theme.Button(cancelLabel, theme.ButtonGhost, func() {
							ctrl.CancelConflict()
						})
						theme.Button(trLoc(app, loc, i18n.KeyFilesSkip), theme.ButtonSecondary, func() {
							ctrl.ResolveConflict(sftp.CollisionSkip, applyAllSig.Peek())
						})
						theme.Button(trLoc(app, loc, i18n.KeyFilesKeepBoth), theme.ButtonSecondary, func() {
							ctrl.ResolveConflict(sftp.CollisionKeepBoth, applyAllSig.Peek())
						})
						theme.Button(trLoc(app, loc, i18n.KeyFilesReplace), theme.ButtonDanger, func() {
							ctrl.ResolveConflict(sftp.CollisionReplace, applyAllSig.Peek())
						})
					},
				)
			})
		})
	})
}

func resolveSessionMachineIDReactive(app *state.AppState, ctrl *Controller, compact bool) uuid.UUID {
	first, second := ctrl.Right, ctrl.Left
	if ctrl.ActivePaneID.Get() == "left" {
		first, second = second, first
	}
	if compact {
		// Never label a visible local pane with the hidden remote's name.
		return first.MachineID.Get()
	}
	for _, pane := range []*PaneState{first, second} {
		if pane.Kind.Get() == PaneRemote {
			if id := pane.MachineID.Get(); id != uuid.Nil {
				return id
			}
		}
	}
	if app != nil {
		if id := app.ActiveSessionMachineID.Get(); id != nil && *id != uuid.Nil {
			return *id
		}
	}
	return uuid.Nil
}

func resolveSessionMachineIDPeek(app *state.AppState, ctrl *Controller) uuid.UUID {
	first, second := ctrl.Right, ctrl.Left
	if ctrl.ActivePaneID.Peek() == "left" {
		first, second = second, first
	}
	for _, pane := range []*PaneState{first, second} {
		if pane.Kind.Peek() == PaneRemote {
			if id := pane.MachineID.Peek(); id != uuid.Nil {
				return id
			}
		}
	}
	if app != nil {
		if id := app.ActiveSessionMachineID.Peek(); id != nil && *id != uuid.Nil {
			return *id
		}
	}
	return uuid.Nil
}

func serverToolOptions(app *state.AppState, loc i18n.Locale) []theme.Option[state.ServerTool] {
	return []theme.Option[state.ServerTool]{
		{Value: state.ToolTerminal, Label: app.TLoc(loc, i18n.KeyNavTerminal), Icon: theme.IconSquareTerminal},
		{Value: state.ToolFiles, Label: app.TLoc(loc, i18n.KeyNavFiles), Icon: theme.IconFolder},
		{Value: state.ToolMonitor, Label: app.TLoc(loc, i18n.KeyNavMonitor), Icon: theme.IconActivity},
	}
}

func renderFilesToolbar(app *state.AppState, ctrl *Controller, toolSig *ui.Signal[state.ServerTool], uiCtx *ui.Context, isCompact func() bool) {
	theme.Toolbar(theme.ToolbarSpec{
		Compact: compactFilesBar(app, ctrl, toolSig, uiCtx),
		Leading: func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.MinWidth(0)).Children(func() {
				theme.Icon(theme.IconFolder, 15, theme.CFolder)
				ui.Text(func() string {
					mid := resolveSessionMachineIDReactive(app, ctrl, isCompact())
					if mid == uuid.Nil {
						return tr(app, i18n.KeyNavFiles)
					}
					return formatNameWithFlag(ctrl.MachineName(mid))
				}).Style(theme.FBodyStrong, s.SingleLine(true))
			})
		},
		Center: func() {
			if app == nil {
				return
			}
			ui.Show(func() bool {
				return !isCompact() && resolveSessionMachineIDReactive(app, ctrl, false) != uuid.Nil
			}, func() {
				ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
					theme.Segmented(toolSig, serverToolOptions(app, loc), false)
				})
			})
		},
	})
}

func fileLabel(app *state.AppState, en, zh string) string {
	if currentLocale(app) == i18n.LocaleZHCN {
		return zh
	}
	return en
}

func deletePrompt(app *state.AppState, p *PaneState) string {
	entries := p.ConfirmDelete.Get()
	if len(entries) == 0 {
		return ""
	}
	subject := entries[0].Name
	if len(entries) > 1 {
		subject = fmt.Sprintf(fileLabel(app, "%d items", "%d 项"), len(entries))
	}
	if p.Kind.Get() == PaneLocal {
		return fmt.Sprintf(fileLabel(app, "Move %s to Trash?", "将%s移到废纸篓？"), subject)
	}
	return fmt.Sprintf(fileLabel(app, "Permanently delete %s?", "永久删除%s？"), subject)
}

// After spring-loading a folder, the row underneath a stationary pointer
// can be a different child (or ".."). Keep the opened directory as the
// destination until the user moves again, including on immediate release.
type springTarget struct {
	opened paneLocation
	point  ui.Point
}

// Native drags belong to the scroll view. A row disappears when it
// spring-loads a directory, so it cannot receive the subsequent OS leave.
// A stable target sees that leave and a new drag at the very same pixel.
type folderHit struct {
	row  ui.Element
	dir  func() string
	move func(ui.Point, *springTarget, paneLocation)
	stop func()
}
type folderHits map[*folderHit]struct{}

func trackFileDrops(view ui.Element, c *Controller, p *PaneState) folderHits {
	rows := make(folderHits)
	var active *folderHit
	var at paneLocation
	var dir string
	var spring springTarget
	stop := func() {
		if active != nil {
			active.stop()
			active = nil
		}
	}
	ui.OnCleanup(stop)
	// The OS sends no move when the list scrolls beneath a stationary
	// pointer. Follow each presented layout, without requesting frames.
	var dragging bool
	var pos ui.Point
	update := func() {
		if !dragging {
			return
		}
		if !at.current() || !view.Bounds().Contains(pos) {
			stop()
			return
		}
		hit := active
		if hit == nil || !hit.row.Bounds().Contains(pos) {
			hit = nil
			for r := range rows {
				if r.row.Bounds().Contains(pos) {
					hit = r
					break
				}
			}
		}
		if hit != active {
			stop()
			active = hit
		}
		dir = ""
		if active != nil {
			dir = active.dir()
			active.move(pos, &spring, paneLocation{})
		}
	}
	ui.AfterFrame(update)
	view.OnFileDragOver(func(inside bool) {
		if !inside {
			// MyGo leaves before drop. Only an intentional spring-load
			// may change directory without another pointer move.
			update()
			if spring.opened.current() {
				at = spring.opened
			}
			dragging = false
			stop()
			spring = springTarget{}
		}
	}).OnFileDragMove(func(point ui.Point) {
		dragging, pos, at = true, point, p.location()
		update()
	}).OnFileDrop(func(paths []string) {
		if !at.current() {
			c.report(p, fmt.Errorf("file list changed, drag again"))
		} else if dir != "" {
			c.report(p, c.externalDrop(p, dir, paths))
		} else {
			c.report(p, c.HandleFileDrop(p, paths))
		}
	})
	return rows
}

func dropFolder(rows folderHits, row ui.Element, c *Controller, p *PaneState, dir func() string) {
	over := ui.NewSignal(false)
	var cancel func()
	var point ui.Point
	var held *springTarget
	var dropHere bool
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if held != nil {
			*held = springTarget{}
			held = nil
		}
		over.Set(false)
	}
	ui.OnCleanup(stop)
	ctx := ui.Current()
	move := func(pos ui.Point, spring *springTarget, source paneLocation) {
		point = pos
		if over.Peek() {
			return
		}
		at, target := p.location(), dir()
		dropHere = spring != nil && spring.opened == at && spring.point == pos
		if dropHere {
			held = spring
			return
		}
		if spring != nil {
			*spring = springTarget{}
		}
		held = nil
		over.Set(true)
		if spring == nil || source.pane == p || target == parentDirPath(p) || target == at.dir {
			return
		}
		cancel = ctx.After(750*time.Millisecond, func() {
			cancel = nil
			if !over.Peek() || !at.current() || target != dir() || source.pane == nil && !row.Bounds().Contains(point) || c.app != nil && c.app.Locked.Peek() || source.pane != nil && !source.current() {
				return
			}
			at.dir = target
			*spring = springTarget{opened: at, point: point}
			c.Navigate(p, target)
		})
	}
	// MyGo signals leave before delivering a drop. Retain the resolved
	// destination through leave, and recompute on the next drag move.
	destination := func() string {
		if dropHere {
			return p.CurrentPath.Peek()
		}
		return dir()
	}
	row.Style(s.When(over.Get, s.Background(theme.CAccentFill), s.BorderColor(theme.CAccent), s.BorderWidth(1), s.Radius(6)))
	row.OnDragMove(func(item paneDragItem, pos ui.Point) { move(pos, item.spring, item.source) }).OnDragOver(func(_ paneDragItem, inside bool) {
		if !inside {
			stop()
		}
	})
	hit := &folderHit{row, dir, move, stop}
	rows[hit] = struct{}{}
	ui.OnCleanup(func() { delete(rows, hit) })
	row.OnDrop(func(item paneDragItem, _ ui.Point) { stop(); c.report(p, c.drop(item, p, destination())) })
}

func renderPane(app *state.AppState, ctrl *Controller, pane, other *PaneState, uiCtx *ui.Context, isCompact func() bool) {
	paneTitle := "Left"
	if pane.ID == "right" {
		paneTitle = "Right"
	}

	paneCol := ui.Column().Style(paneColStyle).
		OnFileDrop(func(paths []string) { ctrl.report(pane, ctrl.HandleFileDrop(pane, paths)) }).
		OnDrop(func(item paneDragItem, _ ui.Point) { ctrl.report(pane, ctrl.drop(item, pane, pane.CurrentPath.Peek())) })
	compact := compactNow() // the page mounts its panes again when this changes
	paneCol.Children(func() {
		if compact {
			ui.Show(func() bool {
				return pane.Kind.Get() == PaneRemote && pane.MachineID.Get() == uuid.Nil
			}, func() {
				renderCompactPicker(ctrl, pane, paneTitle)
			}, func() {
				renderCompactPathBar(ctrl, pane)
				renderPaneInlineBars(ctrl, pane)
				renderPaneEntries(app, ctrl, pane, other, uiCtx)
				renderSelectionBar(ctrl, pane, other)
			})
			return
		}

		// 1. Pane Header (44pt): SourceMenu + spinner + Filter field + Actions menu.
		ui.Row().Style(paneHeaderStyle).Children(func() {
			renderSourceMenu(ctrl, pane, paneTitle)
			ui.Show(func() bool { return pane.Loading.Get() }, func() {
				ui.Spinner()
			})
			ui.Spacer()
			ui.Show(func() bool {
				return pane.Kind.Get() == PaneLocal || pane.MachineID.Get() != uuid.Nil
			}, func() {
				ui.DynamicOn(func() i18n.Locale { return currentLocale(app) }, func(loc i18n.Locale) {
					theme.SearchField(pane.Filter, trLoc(app, loc, i18n.KeyFilesFilter), 140)
				})
				renderPaneActionsMenu(app, ctrl, pane, other, paneTitle, uiCtx)
			})
		})

		// 2. Empty "Connect to host" state when Remote pane has no server selected.
		ui.Show(func() bool {
			return pane.Kind.Get() == PaneRemote && pane.MachineID.Get() == uuid.Nil
		}, func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Grow(1),
				s.Padding(theme.S6),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Gap(theme.S4),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.MaxWidth(400), s.Gap(theme.S3), s.Align(s.Center)).Children(func() {
					theme.EmptyStateIcon(
						theme.IconFolder,
						func() string { return tr(app, i18n.KeyFilesConnectHost) },
						func() string { return tr(app, i18n.KeyFilesConnectHostDesc) },
						"",
						nil,
					)
					ui.Show(func() bool { return len(ctrl.Machines()) > 0 }, func() {
						ui.Row().Style(s.Gap(theme.S2), s.Wrap(true), s.Justify(s.Center)).Children(func() {
							ui.For(func() []domain.Machine { return ctrl.Machines() }, func(m domain.Machine) string {
								return pane.ID + "-pick-" + m.ID.String()
							}, func(m domain.Machine) {
								mach := m
								lbl := mach.Name
								if lbl == "" {
									lbl = mach.RemoteAddress
								}
								btn := theme.ButtonWith(formatNameWithFlag(lbl), theme.IconServer, theme.ButtonSecondary, theme.ButtonSmall, func() {
									ctrl.SetPaneRemote(pane, mach.ID, "")
								})
								btn.Label(paneTitle + " " + lbl)
							})
						})
					})
				})
			})
		}, func() {
			// 3. Breadcrumb navigation row (34pt): Back / Forward + scrollable folder crumbs.
			renderBreadcrumbBar(ctrl, pane, paneTitle)
			theme.Hairline(false)

			// 4. Sortable column header.
			renderColumnHeader(ctrl, pane)
			theme.Hairline(false)

			// 5. Inline New Folder / Rename / Confirm Delete / Error bars.
			renderPaneInlineBars(ctrl, pane)

			// 6. Scrollable directory listing.
			renderPaneEntries(app, ctrl, pane, other, uiCtx)
		})
	})
}

// sourceItems lists what pane can show: this device or one of the servers.
func sourceItems(ctrl *Controller, pane *PaneState, m *ui.Menu) {
	if pane.AllowLocal {
		m.Item(trPeek(ctrl.app, i18n.KeyFilesLocal)).
			Icon(theme.MenuIcon(theme.IconLaptop)).
			Checked(pane.Kind.Peek() == PaneLocal).
			OnClick(func() {
				ctrl.SetPaneLocal(pane, "")
				ctrl.focusPane(pane)
			})
	}
	machines := ctrl.Machines()
	if len(machines) > 0 {
		if pane.AllowLocal {
			m.Separator()
		}
		curKind := pane.Kind.Peek()
		curMID := pane.MachineID.Peek()
		for _, mach := range machines {
			mc := mach
			lbl := mc.Name
			if lbl == "" {
				lbl = mc.RemoteAddress
			}
			m.Item(formatNameWithFlag(lbl)).
				Icon(theme.MenuIcon(theme.IconServer)).
				Checked(curKind == PaneRemote && curMID == mc.ID).
				OnClick(func() {
					ctrl.SetPaneRemote(pane, mc.ID, "")
				})
		}
	}
	if pane.Kind.Peek() == PaneRemote && pane.MachineID.Peek() != uuid.Nil {
		m.Separator()
		m.Item(trPeek(ctrl.app, i18n.KeyCommonDisconnect)).Icon(theme.MenuIcon(theme.IconLogOut)).OnClick(func() {
			ctrl.DisconnectPane(pane)
		})
	}
}

func renderSourceMenu(ctrl *Controller, pane *PaneState, paneTitle string) {
	ui.ButtonBase().
		Label(paneTitle + " Source").
		Tooltip("Show this device or another server").
		Style(sourceMenuBtnStyle).
		Menu(theme.MotionMenu(func(m *ui.Menu) { sourceItems(ctrl, pane, m) })).
		Children(func() {
			ui.Box().Style(sourceTileStyle).Children(func() {
				ui.Show(func() bool { return pane.Kind.Get() == PaneLocal }, func() {
					theme.Icon(theme.IconLaptop, 13, theme.COnAccent)
				}, func() {
					theme.Icon(theme.IconServer, 13, theme.COnAccent)
				})
			})
			ui.Text(func() string { return paneSourceName(ctrl, pane) }).Style(theme.FBodyStrong, s.SingleLine(true))
			theme.Icon(theme.IconChevronDown, 10, s.Palette.TextMuted)
		})
}

// paneActionItems lists what can be done in the folder pane shows.
func paneActionItems(app *state.AppState, ctrl *Controller, pane *PaneState, uiCtx *ui.Context, m *ui.Menu) {
	m.Item(trPeek(app, i18n.KeyFilesNewFolderEllipsis)).Icon(theme.MenuIcon(theme.IconFolderPlus)).OnClick(func() {
		ctrl.focusPane(pane)
		pane.NewFolderOpen.Set(true)
	})
	m.Item(trPeek(app, i18n.KeyCommonRefresh)).Icon(theme.MenuIcon(theme.IconRefreshCW)).OnClick(func() {
		ctrl.RefreshPane(pane)
	})
	m.Separator()
	addShowHiddenItem(app, ctrl, m)
	m.Item(trPeek(app, i18n.KeyFilesCopyPath)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
		copyPathToClipboard(app, uiCtx, pane.CurrentPath.Peek())
	})
	addGoToFolderItem(app, ctrl, pane, m)
	if pane.Kind.Peek() == PaneRemote && pane.MachineID.Peek() != uuid.Nil && app != nil {
		mid := pane.MachineID.Peek()
		dir := pane.CurrentPath.Peek()
		m.Separator()
		upload := trPeek(app, i18n.KeyFilesUploadFiles)
		m.Item(upload).OnClick(func() { ctrl.chooseUpload(pane, upload) })
		m.Item(trPeek(app, i18n.KeyFilesPasteFiles)).OnClick(func() { ctrl.requestUpload(pane, ctrl.readClipboard) })
		m.Separator()
		m.Item(trPeek(app, i18n.KeyFilesOpenTerminalHere)).Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(func() {
			app.OpenTerminalWithSnippet(mid, "cd "+shellQuote(dir))
		})
	}
}

func renderPaneActionsMenu(app *state.AppState, ctrl *Controller, pane, other *PaneState, paneTitle string, uiCtx *ui.Context) {
	ui.ButtonBase().
		Label(paneTitle+" Actions").
		Tooltip(trPeek(app, i18n.KeyFilesActions)).
		Style(
			s.Height(24),
			s.PaddingX(8),
			s.Radius(theme.RadiusPill),
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Gap(4),
			s.Shrink(0),
			s.Background(s.Transparent),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(theme.CFill7)),
			theme.PressMotion, s.Pressed(s.Background(theme.CFill12)),
		).
		Menu(theme.MotionMenu(func(m *ui.Menu) { desktopPaneActionItems(app, ctrl, pane, other, uiCtx, m) })).
		Children(func() {
			theme.Icon(theme.IconChevronDown, 11, s.Palette.TextMuted)
			ui.Text(func() string { return tr(app, i18n.KeyFilesActions) }).Style(
				s.FontSize(12),
				s.TextColor(s.Palette.Text),
				s.SingleLine(true),
			)
		})
}

func renderBreadcrumbBar(ctrl *Controller, pane *PaneState, paneTitle string) {
	ui.Row().Style(breadcrumbBarStyle).Children(func() {
		backBtn := theme.IconButton(theme.IconChevronLeft, paneTitle+" Back", theme.ButtonGhost, theme.ButtonSmall, func() {
			ctrl.focusPane(pane)
			ctrl.GoBack(pane)
		})
		backBtn.Style(s.Opacity(func() float32 {
			if len(pane.BackStack.Get()) == 0 {
				return 0.35
			}
			return 1
		}))

		fwdBtn := theme.IconButton(theme.IconChevronRight, paneTitle+" Forward", theme.ButtonGhost, theme.ButtonSmall, func() {
			ctrl.focusPane(pane)
			ctrl.GoForward(pane)
		})
		fwdBtn.Style(s.Opacity(func() float32 {
			if len(pane.ForwardStack.Get()) == 0 {
				return 0.35
			}
			return 1
		}))

		renderCrumbs(ctrl, pane)
	})
}

// renderCrumbs renders the folders down to the current one, scrolling sideways.
func renderCrumbs(ctrl *Controller, pane *PaneState) {
	compact := compactNow()
	ui.Row().Scrollbars(false).Style(
		s.Grow(1),
		s.MinWidth(0),
		s.Align(s.Center),
		s.Gap(2),
		s.Overflow(s.ScrollX),
	).Children(func() {
		ui.For(func() []Breadcrumb {
			return SplitBreadcrumbs(pane.CurrentPath.Get(), pane.Kind.Get() == PaneLocal)
		}, func(b Breadcrumb) string {
			return pane.ID + ":" + b.Path
		}, func(b Breadcrumb) {
			crumb := b
			ui.Row().Style(s.Align(s.Center), s.Gap(2), s.Shrink(0)).Children(func() {
				if crumb.Path != "/" && crumb.Label != "/" {
					theme.Icon(theme.IconChevronRight, 9, theme.CInkTertiary)
				}
				btn := ui.ButtonBase().Label(crumb.Label).Style(crumbBtnStyle)
				if compact {
					btn.Style(s.Height(theme.TouchTarget), s.MinWidth(theme.TouchTarget), s.Justify(s.Center))
				}
				btn.OnClick(func() {
					ctrl.focusPane(pane)
					ctrl.Navigate(pane, crumb.Path)
				}).Children(func() {
					theme.Icon(theme.IconFolder, 12, theme.CFolder)
					ui.Text(crumb.Label).Style(theme.FBody, s.SingleLine(true))
				})
			})
		})
	})
}

func renderColumnHeader(ctrl *Controller, pane *PaneState) {
	colBtn := func(key i18n.Key, a11ySuffix string, col SortColumn, extra ...s.Attr) {
		attrs := []s.Attr{
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Gap(3),
			s.Height(28),
			s.Background(s.Transparent),
			s.Cursor(s.CursorPointer),
		}
		attrs = append(attrs, extra...)
		ui.ButtonBase().Label(pane.ID + " Sort " + a11ySuffix).Style(attrs...).OnClick(func() {
			ctrl.ToggleSort(pane, col)
		}).Children(func() {
			ui.Text(func() string { return tr(ctrl.app, key) }).Style(
				s.FontSize(12),
				s.FontWeight(s.Semibold),
				s.TextColor(s.Palette.Text),
				s.SingleLine(true),
			)
			ui.Show(func() bool { return pane.SortBy.Get() == col }, func() {
				ui.Show(func() bool { return pane.SortAsc.Get() }, func() {
					theme.Icon(theme.IconChevronUp, 9, s.Palette.TextMuted)
				}, func() {
					theme.Icon(theme.IconChevronDown, 9, s.Palette.TextMuted)
				})
			})
		})
	}
	sep := func() {
		ui.Row().Style(s.Width(8), s.Height(28), s.Shrink(0)).Children(func() {
			ui.Box().Style(s.Width(1), s.Height(28), s.Shrink(0), s.MarginLeft(3.5), s.Background(theme.CHairlineSolid))
		})
	}

	ui.Box().Style(s.Width(s.Fill), s.Height(28), s.Shrink(0), s.Overflow(s.Clip)).Children(func() {
		ui.Row().Style(columnHeaderStyle).Children(func() {
			colBtn(i18n.KeyFilesColName, "Name", SortName, s.Grow(1), s.MinWidth(desktopNameMinW), s.Shrink(1), s.Justify(s.Start), s.PaddingLeft(2.5))
			sep()
			colBtn(i18n.KeyFilesColModified, "Date Modified", SortModified, s.Width(132), s.MinWidth(0), s.Shrink(0), s.Justify(s.Start), s.PaddingLeft(3))
			sep()
			colBtn(i18n.KeyFilesColSize, "Size", SortSize, s.Width(70), s.MinWidth(0), s.Shrink(0), s.Justify(s.Start), s.PaddingLeft(2.5))
			sep()
			colBtn(i18n.KeyFilesColKind, "Kind", SortKind, s.Width(68), s.MinWidth(0), s.Shrink(0), s.Justify(s.Start), s.PaddingLeft(3))
		})
	})
}

func renderInlineInputBar(
	ctrl *Controller,
	compact bool,
	open func() bool,
	icon theme.IconName,
	value *ui.Signal[string],
	placeholderKey, submitKey i18n.Key,
	onSubmit, onCancel func(),
) {
	ui.Show(open, func() {
		ui.Box().Style(inlineBarStyle(theme.CSurfaceSunken)).Children(func() {
			if !compact {
				theme.Icon(icon, 14, theme.CAccent)
			}
			theme.TextField(value, trPeek(ctrl.app, placeholderKey), false).OnSubmit(onSubmit).Style(s.Grow(1))
			inlineBarButtons(func() {
				theme.SmallButton(func() string { return tr(ctrl.app, submitKey) }, theme.ButtonPrimary, onSubmit)
				theme.SmallButton(func() string { return tr(ctrl.app, i18n.KeyCommonCancel) }, theme.ButtonGhost, onCancel)
			})
		})
		theme.Hairline(false)
	})
}

func renderPaneInlineBars(ctrl *Controller, pane *PaneState) {
	compact := compactNow()

	// Inline New Folder bar.
	renderInlineInputBar(
		ctrl, compact,
		func() bool { return pane.NewFolderOpen.Get() },
		theme.IconFolderPlus,
		pane.NewFolderName,
		i18n.KeyFilesNewFolderPlace,
		i18n.KeyCommonCreate,
		func() { ctrl.CreateFolder(pane, pane.NewFolderName.Peek()) },
		func() {
			pane.NewFolderOpen.Set(false)
			pane.NewFolderName.Set("")
		},
	)

	// Inline Rename bar.
	renderInlineInputBar(
		ctrl, compact,
		func() bool { return pane.RenameTarget.Get() != "" },
		theme.IconPencil,
		pane.RenameName,
		i18n.KeyFilesNewNamePlace,
		i18n.KeyFilesApplyRename,
		func() { ctrl.RenameEntry(pane, pane.RenameTarget.Peek(), pane.RenameName.Peek()) },
		func() {
			pane.RenameTarget.Set("")
			pane.RenameName.Set("")
		},
	)

	// Inline Delete confirmation bar.
	ui.Show(func() bool { return len(pane.ConfirmDelete.Get()) > 0 }, func() {
		ui.Box().Style(inlineBarStyle(theme.CDangerFill)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.Grow(1), s.MinWidth(0)).Children(func() {
				theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
				// A phone wraps the name: what is deleted must be readable.
				ui.Text(func() string {
					return deletePrompt(ctrl.app, pane)
				}).Style(theme.FBodyStrong, s.TextColor(theme.CDanger), s.Grow(1), s.MinWidth(0), s.SingleLine(!compact))
			})
			inlineBarButtons(func() {
				delBtn := theme.SmallButton(func() string {
					if pane.Kind.Get() == PaneLocal {
						return fileLabel(ctrl.app, "Move to Trash", "移至废纸篓")
					}
					return tr(ctrl.app, i18n.KeyFilesConfirmDelete)
				}, theme.ButtonDanger, func() {
					if pane.Loading.Peek() {
						return
					}
					ctrl.deleteEntries(pane, pane.ConfirmDelete.Peek())
				})
				delBtn.Disabled(pane.Loading.Get)
				theme.SmallButton(func() string { return tr(ctrl.app, i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
					pane.ConfirmDelete.Set(nil)
				})
			})
		})
		theme.Hairline(false)
	})

	// Strict TOFU host-key verification / MITM refusal strip for SFTP connections.
	ui.Show(func() bool { return pane.HostKeyPrompt.Get() != nil }, func() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(theme.S3),
			s.Gap(theme.S2),
			s.Background(func() s.Color {
				if p := pane.HostKeyPrompt.Get(); p != nil && p.Mismatch {
					return theme.CDangerFill
				}
				return theme.CSurfaceSunken
			}),
		).Children(func() {
			ui.Show(func() bool {
				p := pane.HostKeyPrompt.Get()
				return p != nil && p.Mismatch
			}, func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
					theme.Icon(theme.IconTriangleAlert, 15, theme.CDanger)
					ui.Text(func() string { return tr(ctrl.app, i18n.KeyFilesHostKeyChanged) }).Style(theme.FBodyStrong, s.TextColor(theme.CDanger), s.Grow(1))
				})
				ui.Text(func() string {
					p := pane.HostKeyPrompt.Get()
					if p == nil {
						return ""
					}
					return trf(ctrl.app, i18n.KeyFilesMITMDetail, p.Offered.Type, p.Offered.Fingerprint(), p.Host, p.Port)
				}).Style(theme.FHelp)
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.S2)).Children(func() {
					theme.SmallButton(func() string { return tr(ctrl.app, i18n.KeyCommonDisconnect) }, theme.ButtonSecondary, func() {
						ctrl.DisconnectPane(pane)
					})
				})
			}, func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
					theme.Icon(theme.IconShieldCheck, 15, theme.CAccent)
					ui.Text(func() string { return tr(ctrl.app, i18n.KeyFilesVerifySFTPHostKey) }).Style(theme.FBodyStrong, s.Grow(1))
				})
				ui.Text(func() string {
					p := pane.HostKeyPrompt.Get()
					if p == nil {
						return ""
					}
					return fmt.Sprintf("%s:%d · %s %s", p.Host, p.Port, p.Offered.Type, p.Offered.Fingerprint())
				}).Style(theme.FCode)
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.S2)).Children(func() {
					theme.SmallButton(func() string { return tr(ctrl.app, i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
						ctrl.DisconnectPane(pane)
					})
					theme.SmallButton(func() string { return tr(ctrl.app, i18n.KeyTerminalTrustConnect) }, theme.ButtonPrimary, func() {
						if err := ctrl.TrustHostKeyAndReconnect(pane); err != nil {
							pane.Error.Set(err.Error())
						}
					})
				})
			})
		})
		theme.Hairline(false)
	})

	// Error alert strip.
	ui.Show(func() bool { return pane.Error.Get() != "" }, func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.PaddingX(theme.S3),
			s.PaddingY(theme.S2),
			s.Background(theme.CDangerFill),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(theme.S2),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.Grow(1), s.MinWidth(0)).Children(func() {
				theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
				ui.Text(func() string { return pane.Error.Get() }).Style(theme.FHelp, s.TextColor(theme.CDanger))
			})
			theme.IconButton(theme.IconX, "Dismiss error", theme.ButtonGhost, theme.ButtonSmall, func() {
				pane.Error.Set("")
			})
		})
		theme.Hairline(false)
	})
}

func parentDirPath(pane *PaneState) string {
	if pane.Kind.Peek() == PaneLocal {
		return filepath.Dir(pane.CurrentPath.Peek())
	}
	return path.Dir(pane.CurrentPath.Peek())
}

func renderPaneEntries(app *state.AppState, ctrl *Controller, pane, other *PaneState, uiCtx *ui.Context) {
	if !compactNow() {
		renderDesktopPaneEntries(app, ctrl, pane, other, uiCtx)
		return
	}
	renderCompactPaneEntries(app, ctrl, pane)
}

func desktopColSpacer() {
	ui.Box().Style(s.Width(8), s.Height(1), s.Shrink(0))
}

func renderDesktopPaneEntries(app *state.AppState, ctrl *Controller, pane, other *PaneState, uiCtx *ui.Context) {
	nameCellAttrs := []s.Attr{
		s.Grow(1),
		s.MinWidth(desktopNameMinW),
		s.Shrink(1),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.PaddingLeft(3.5),
		s.Gap(9.5),
		s.Overflow(s.Clip),
	}

	view := ui.ScrollView().Focusable().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	rows := trackFileDrops(view, ctrl, pane)
	view.
		ContextMenu(theme.MotionMenu(func(m *ui.Menu) { blankAreaMenu(app, ctrl, pane, uiCtx, m) })).
		Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.PaddingBottom(theme.S6), s.Gap(0)).Children(func() {
				ui.Show(func() bool {
					p := pane.CurrentPath.Get()
					return p != "" && p != "/"
				}, func() {
					parentRow := ui.Row().Label("..").Style(desktopRowStyle, theme.PressMotion, s.Hover(s.Background(theme.CRowHover)), s.Pressed(s.Background(theme.CFill12))).Children(func() {
						ui.Row().Label("..").Style(nameCellAttrs...).Children(func() {
							ui.Box().Style(s.Width(18), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
								theme.Icon(theme.IconFolder, 15, theme.CFolder)
							})
							ui.Text("..").Style(theme.FBody, s.Height(16), s.SingleLine(true))
						})
						desktopColSpacer()
						desktopMetaCells("", "", "")
					})
					dropFolder(rows, parentRow, ctrl, pane, func() string { return parentDirPath(pane) })
					parentRow.OnPointer(func(ev ui.PointerEvent) {
						if ev.Button != 0 || ev.Kind != ui.PointerPress {
							return
						}
						ctrl.focusPane(pane)
						if ev.Clicks == 2 {
							ctrl.NavigateUp(pane)
						}
					})
				})

				ui.Show(func() bool { return len(ctrl.VisibleEntriesFor(pane)) == 0 && !pane.Loading.Get() }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(theme.S6), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						theme.Icon(theme.IconFolderOpen, 24, theme.CInkTertiary)
						ui.Text(func() string { return tr(app, i18n.KeyFilesEmptyDir) }).Style(theme.FHelp)
					})
				}, func() {
					ui.For(func() []sftp.FileEntry { return ctrl.VisibleEntriesFor(pane) }, func(e sftp.FileEntry) string {
						return fmt.Sprintf("%s:%s:%d:%d", pane.ID, e.Path, e.Size, e.ModTime.UnixNano())
					}, func(e sftp.FileEntry) {
						entry := e
						var heldMulti bool
						iconName := FileIcon(entry)
						iconColor := s.Palette.TextMuted
						if entry.IsDir {
							iconColor = theme.CFolder
						}
						sizeText := "- -"
						if !entry.IsDir {
							sizeText = FormatBytes(entry.Size)
						}
						dateText := ""
						if !entry.ModTime.IsZero() {
							dateText = entry.ModTime.Format("2006/01/02 15:04")
						}
						permText := entry.Mode.String()

						dragging := ui.NewSignal(false)
						row := ui.Row().OnDragging(dragging.Set).Style(
							desktopRowStyle, s.When(dragging.Get, s.Opacity(.58)),
							theme.SelectionMotion,
							s.When(func() bool { return !pane.SelectedPaths.Get()[entry.Path] }, s.Hover(s.Background(theme.CRowHover))),
							s.Background(func() s.Color {
								if pane.SelectedPaths.Get()[entry.Path] {
									return theme.CRowSelected
								}
								return s.Transparent
							}),
						).DragFrom(func() any {
							entries := ctrl.actionEntries(pane, entry)
							if len(entries) == 0 {
								return nil
							}
							return paneDragItem{source: pane.location(), entries: entries, spring: new(springTarget)}
						}).ContextMenu(theme.MotionMenu(func(m *ui.Menu) {
							desktopRowMenu(app, ctrl, pane, other, entry, uiCtx, m)
						})).OnMenuPress(func(_ ui.Point) {
							ctrl.focusPane(pane)
							if !pane.SelectedPaths.Peek()[entry.Path] {
								ctrl.selectEntry(pane, entry, 0)
							}
						}).OnPointer(func(ev ui.PointerEvent) {
							if ev.Button != 0 {
								return
							}
							switch ev.Kind {
							case ui.PointerPress:
								ctrl.focusPane(pane)
								if ev.Mods == 0 && ev.Clicks < 2 && len(pane.SelectedPaths.Peek()) > 1 && pane.SelectedPaths.Peek()[entry.Path] {
									heldMulti = true
								} else {
									heldMulti = false
									ctrl.selectEntry(pane, entry, ev.Mods)
								}
								if ev.Clicks == 2 {
									heldMulti = false
									ctrl.OpenEntry(pane, entry)
								}
							case ui.PointerRelease:
								if heldMulti {
									heldMulti = false
									ctrl.selectEntry(pane, entry, 0)
								}
							case ui.PointerCancel:
								heldMulti = false
							}
						}).Children(func() {
							ui.Row().Label(entry.Name).Style(nameCellAttrs...).Children(func() {
								ui.Box().Style(s.Width(18), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
									theme.Icon(iconName, 15, iconColor)
								})
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Justify(s.Center)).Children(func() {
									ui.Text(entry.Name).Style(theme.FBody, s.Height(16), s.SingleLine(true)).TruncateMiddle().Tooltip(entry.Name)
									if permText != "" {
										ui.Text(permText).Style(
											s.Height(12),
											s.FontSize(10),
											s.Font("monospace"),
											s.TextColor(s.Palette.TextMuted),
											s.SingleLine(true),
										)
									}
								})
							})
							desktopColSpacer()
							desktopMetaCells(dateText, sizeText, entryKindText(entry))
						})
						if entry.IsDir {
							dropFolder(rows, row, ctrl, pane, func() string { return entry.Path })
						}
					})
				})
			})
		})
}

func desktopMetaCell(text string, width, padLeft float32, extra ...s.Attr) {
	attrs := []s.Attr{
		s.Width(width),
		s.MinWidth(0),
		s.Shrink(0),
		s.PaddingLeft(padLeft),
		s.FontSize(12),
		s.TextColor(s.Palette.TextMuted),
		s.SingleLine(true),
	}
	attrs = append(attrs, extra...)
	ui.Text(text).Style(attrs...)
}

func desktopMetaCells(dateText, sizeText, kindText string) {
	desktopMetaCell(dateText, 132, 3)
	desktopColSpacer()
	desktopMetaCell(sizeText, 70, 2.5, theme.FTabular)
	desktopColSpacer()
	desktopMetaCell(kindText, 68, 3)
}

func renderCompactPaneEntries(app *state.AppState, ctrl *Controller, pane *PaneState) {
	view := ui.ScrollView().Focusable().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	rows := trackFileDrops(view, ctrl, pane)
	view.Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.PaddingX(theme.S1), s.PaddingY(theme.S1), s.PaddingBottom(theme.S6), s.Gap(1)).Children(func() {
			ui.Show(func() bool {
				p := pane.CurrentPath.Get()
				return p != "" && p != "/"
			}, func() {
				parentRow := ui.Row().Style(fileRowStyle).Children(func() {
					theme.Icon(theme.IconFolder, 16, theme.CFolder)
					ui.Text("..").Style(theme.FBody, s.SingleLine(true))
				})
				parentRow.Label(ctrl.editorLabel("Parent Folder", "上级目录")).Style(s.MinHeight(48), s.Gap(theme.S3))
				dropFolder(rows, parentRow, ctrl, pane, func() string { return parentDirPath(pane) })
				parentRow.OnClick(func() {
					ctrl.focusPane(pane)
					ctrl.NavigateUp(pane)
				})
			})

			ui.Show(func() bool { return len(ctrl.VisibleEntriesFor(pane)) == 0 && !pane.Loading.Get() }, func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(theme.S6), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
					theme.Icon(theme.IconFolderOpen, 24, theme.CInkTertiary)
					ui.Text(func() string { return tr(app, i18n.KeyFilesEmptyDir) }).Style(theme.FHelp)
				})
			}, func() {
				ui.For(func() []sftp.FileEntry { return ctrl.VisibleEntriesFor(pane) }, func(e sftp.FileEntry) string {
					return fmt.Sprintf("%s:%s:%d:%d", pane.ID, e.Path, e.Size, e.ModTime.UnixNano())
				}, func(e sftp.FileEntry) {
					renderCompactEntry(app, ctrl, pane, e)
				})
			})
		})
	})
}

func renderTransferBar(ctrl *Controller) {
	compact := ui.NewMemo(theme.Compact)
	wide := func() bool { return !compact.Get() }
	ui.Show(func() bool { return len(ctrl.QueueJobs.Get()) > 0 || ctrl.QueueOpen.Get() }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Shrink(0), s.Background(s.Palette.Surface)).Children(func() {
			theme.Hairline(false)

			// Expanded Transfer Queue list.
			ui.Show(func() bool { return ctrl.QueueOpen.Get() }, func() {
				ui.Show(func() bool { return len(ctrl.QueueJobs.Get()) == 0 }, func() {
					ui.Row().Style(s.Width(s.Fill), s.PaddingX(theme.S4), s.PaddingY(theme.S3), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						theme.Icon(theme.IconArrowUpDown, 14, theme.CInkTertiary)
						ui.Text(func() string { return tr(ctrl.app, i18n.KeyFilesNoTransfers) }).Style(theme.FHelp)
					})
				}, func() {
					ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(220)).Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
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

								ui.Row().Style(transferRowStyle).Children(func() {
									// Semantic state icon (18pt).
									ui.Box().Style(s.Width(18), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
										ui.Show(func() bool { return lookup().State == sftp.StateDone }, func() {
											theme.Icon(theme.IconCircleCheck, 16, theme.CSuccess)
										}, func() {
											ui.Show(func() bool { return lookup().State == sftp.StateFailed }, func() {
												theme.Icon(theme.IconTriangleAlert, 16, theme.CDanger)
											}, func() {
												ui.Show(func() bool { return lookup().State == sftp.StateCancelled }, func() {
													theme.Icon(theme.IconCircleX, 16, theme.CInkTertiary)
												}, func() {
													ui.Show(func() bool { return lookup().Direction == sftp.DirectionDownload }, func() {
														theme.Icon(theme.IconCircleArrowDown, 16, theme.CAccent)
													}, func() {
														theme.Icon(theme.IconCircleArrowUp, 16, theme.CAccent)
													})
												})
											})
										})
									})

									// Filename + status/speed/ETA subtitle.
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
										ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
											ui.Text(func() string {
												cur := lookup()
												if cur.CurrentFile != "" {
													return cur.CurrentFile
												}
												return string(cur.Direction)
											}).Style(theme.FBody, s.FontWeight(s.Medium), s.SingleLine(true))
											ui.Show(func() bool { return lookup().State == sftp.StateDone }, func() {
												ui.Box().Style(theme.NoticeMotion()).Children(func() { theme.Icon(theme.IconCheck, 14, theme.CSuccess) })
											})
											theme.Tag(func() string { return string(lookup().State) }, "", theme.TagNeutral)
										})
										ui.Text(func() string {
											cur := lookup()
											if cur.Error != "" {
												return cur.Error
											}
											return transferSubtitle(ctrl.app, cur)
										}).Style(
											theme.FHelp,
											theme.FTabular,
											s.TextColor(func() s.Color {
												if lookup().Error != "" {
													return theme.CDanger
												}
												return s.Palette.TextMuted
											}),
											s.SingleLine(wide),
										)
										ui.Show(func() bool {
											st := lookup().State
											return compact.Get() && (st == sftp.StateQueued || st == sftp.StateRunning)
										}, func() {
											theme.UsageBar(func() float64 { return lookup().Fraction() }, theme.CAccent, false, 4)
										})
									})

									// Progress bar + Cancel / Retry action.
									ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.Shrink(0)).Children(func() {
										ui.Show(func() bool {
											st := lookup().State
											return st == sftp.StateQueued || st == sftp.StateRunning
										}, func() {
											ui.Show(wide, func() {
												ui.Box().Style(s.Width(120), s.Shrink(0)).Children(func() {
													theme.UsageBar(func() float64 { return lookup().Fraction() }, theme.CAccent, false, 4)
												})
											})
											theme.SmallButton(func() string { return tr(ctrl.app, i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
												ctrl.CancelJob(jobID)
											})
										})
										ui.Show(func() bool {
											st := lookup().State
											return st == sftp.StateFailed || st == sftp.StateCancelled
										}, func() {
											theme.SmallButton(func() string { return tr(ctrl.app, i18n.KeyFilesRetry) }, theme.ButtonPrimary, func() {
												ctrl.RetryJob(jobID)
											})
										})
									})
								})
								theme.Hairline(false)
							})
						})
					})
				})
				theme.Hairline(false)
			})

			// 44pt Summary Bar (Tamio TransferBar summary).
			ui.Row().Style(transferBarSummaryStyle).Children(func() {
				ui.ButtonBase().Label("Transfer Queue").Style(
					s.Direction(s.Horizontal),
					s.Align(s.Center),
					s.Gap(5),
					s.Background(s.Transparent),
					s.Cursor(s.CursorPointer),
					s.Shrink(0),
				).OnClick(func() {
					ctrl.QueueOpen.Set(!ctrl.QueueOpen.Peek())
				}).Children(func() {
					ui.Show(func() bool { return ctrl.QueueOpen.Get() }, func() {
						theme.Icon(theme.IconChevronDown, 10, s.Palette.TextMuted)
					}, func() {
						theme.Icon(theme.IconChevronUp, 10, s.Palette.TextMuted)
					})
					ui.Text(func() string {
						return trf(ctrl.app, i18n.KeyFilesTransferQueueCount, len(ctrl.QueueJobs.Get()))
					}).Style(theme.FBodyStrong, theme.FTabular, s.SingleLine(true))
				})

				runningFn := func() *sftp.TransferProgress {
					for _, j := range ctrl.QueueJobs.Get() {
						if j.State == sftp.StateRunning {
							cp := j
							return &cp
						}
					}
					return nil
				}

				ui.Show(func() bool { return runningFn() != nil }, func() {
					ui.Row().Style(theme.HUDMotion(), s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.S3)).Children(func() {
						ui.Show(func() bool {
							j := runningFn()
							return j != nil && j.Direction == sftp.DirectionDownload
						}, func() {
							theme.Icon(theme.IconArrowDown, 12, theme.CAccent)
						}, func() {
							theme.Icon(theme.IconArrowUp, 12, theme.CAccent)
						})
						ui.Text(func() string {
							j := runningFn()
							if j == nil {
								return ""
							}
							if j.CurrentFile != "" {
								return j.CurrentFile
							}
							return string(j.Direction)
						}).Style(theme.FBody, s.SingleLine(true), s.MinWidth(0), s.MaxWidth(200))
						ui.Show(wide, func() {
							ui.Box().Style(s.Grow(1), s.MinWidth(80)).Children(func() {
								theme.UsageBar(func() float64 {
									if j := runningFn(); j != nil {
										return j.Fraction()
									}
									return 0
								}, theme.CAccent, false, 4)
							})
						}, func() {
							ui.Spacer()
						})
						ui.Text(func() string {
							if j := runningFn(); j != nil {
								return fmt.Sprintf("%d%%", int(math.Round(j.Fraction()*100)))
							}
							return "0%"
						}).Style(s.FontSize(theme.FontCode), s.FontWeight(s.Semibold), theme.FTabular, s.TextColor(s.Palette.Text), s.Shrink(0))
						ui.Show(wide, func() {
							ui.Text(func() string {
								if j := runningFn(); j != nil && j.BytesPerSecond > 0 {
									return fmt.Sprintf("%s/s", FormatBytes(int64(math.Round(j.BytesPerSecond))))
								}
								return ""
							}).Style(s.FontSize(theme.FontCode), theme.FTabular, s.TextColor(s.Palette.TextMuted), s.Shrink(0))
							ui.Text(func() string {
								if j := runningFn(); j != nil && j.ETASeconds > 0 {
									return fmt.Sprintf(fileLabel(ctrl.app, "%.0fs left", "剩余 %.0f 秒"), j.ETASeconds)
								}
								return ""
							}).Style(s.FontSize(theme.FontCode), theme.FTabular, s.TextColor(s.Palette.TextMuted), s.Shrink(0))
						})
						theme.IconButton(theme.IconCircleX, "Cancel Active Transfer", theme.ButtonGhost, theme.ButtonSmall, func() {
							for _, j := range ctrl.QueueJobs.Peek() {
								if j.State == sftp.StateRunning {
									ctrl.CancelJob(j.JobID)
									break
								}
							}
						})
					})
				}, func() {
					ui.Text(func() string {
						jobs := ctrl.QueueJobs.Get()
						if len(jobs) == 0 {
							return tr(ctrl.app, i18n.KeyFilesQueueIdle)
						}
						for _, j := range jobs {
							if j.State == sftp.StateFailed {
								return tr(ctrl.app, i18n.KeyFilesQueueSomeFailed)
							}
						}
						return tr(ctrl.app, i18n.KeyFilesQueueAllDone)
					}).Style(theme.FBody, s.TextColor(s.Palette.TextMuted))
					ui.Spacer()
					ui.Show(func() bool { return len(ctrl.QueueJobs.Get()) > 0 }, func() {
						theme.SmallButton(func() string { return tr(ctrl.app, i18n.KeyFilesClearFinished) }, theme.ButtonSecondary, func() {
							ctrl.ClearFinishedJobs()
						})
					})
					theme.IconButton(theme.IconX, "Close Queue", theme.ButtonGhost, theme.ButtonSmall, func() {
						ctrl.QueueOpen.Set(false)
					})
				})
			})
		})
	})
}

func transferSubtitle(app *state.AppState, cur sftp.TransferProgress) string {
	switch cur.State {
	case sftp.StateQueued:
		return tr(app, i18n.KeyFilesStatusWaiting)
	case sftp.StateRunning:
		detail := fmt.Sprintf("%s of %s", FormatBytes(cur.DoneBytes), FormatBytes(cur.TotalBytes))
		if cur.BytesPerSecond > 0 {
			detail += fmt.Sprintf(" · %s/s", FormatBytes(int64(math.Round(cur.BytesPerSecond))))
		}
		if cur.ETASeconds > 0 {
			detail += fmt.Sprintf(" · %.0fs left", cur.ETASeconds)
		}
		return detail
	case sftp.StateDone:
		return trf(app, i18n.KeyFilesStatusDone, FormatBytes(cur.TotalBytes))
	case sftp.StateCancelled:
		return tr(app, i18n.KeyFilesStatusCancelled)
	case sftp.StateFailed:
		return tr(app, i18n.KeyFilesStatusFailed)
	default:
		return string(cur.State)
	}
}

func shellQuote(p string) string {
	return "'" + strings.ReplaceAll(p, "'", "'\\''") + "'"
}

func formatNameWithFlag(name string) string {
	if flag := theme.Flag(name); flag != "" {
		return flag + " " + name
	}
	return name
}

// A dismiss request can be declined, for example when the editor has unsaved changes.
func controlledDialogVisible(open *ui.Signal[bool], onClose func()) *ui.Signal[bool] {
	visible := ui.NewSignal(open.Peek())
	ui.Watch(open.Get, func(isOpen, _ bool) { visible.Set(isOpen) })
	ui.Watch(visible.Get, func(show, _ bool) {
		if !show && open.Peek() {
			onClose()
			visible.Set(open.Peek())
		}
	})
	return visible
}
