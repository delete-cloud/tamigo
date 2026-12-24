package files

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// Each open, including a retry of the same path, owns a distinct target.
// Only the UI thread reads signals. Workers receive immutable snapshots.
type editorTarget struct {
	pane             *PaneState
	machine, session uuid.UUID
	file             string
}

func (t *editorTarget) connected() bool {
	return t != nil && t.pane.Kind.Peek() == PaneRemote &&
		t.pane.MachineID.Peek() == t.machine && t.pane.SessionID.Peek() == t.session
}

type EditorState struct {
	Open, Loading, Loaded, Saving, ConfirmClose, Wrap   *ui.Signal[bool]
	MachineID                                           *ui.Signal[uuid.UUID]
	FilePath, Content, OriginalContent, Error, Language *ui.Signal[string]

	target, pending *editorTarget
	client          RemoteClient
	cancelLoad      context.CancelFunc
	resolved        string
}

func newEditorState() *EditorState {
	return &EditorState{
		Open: ui.NewSignal(false), Loading: ui.NewSignal(false),
		Loaded: ui.NewSignal(false), Saving: ui.NewSignal(false),
		ConfirmClose: ui.NewSignal(false), Wrap: ui.NewSignal(false),
		MachineID: ui.NewSignal(uuid.Nil), FilePath: ui.NewSignal(""),
		Content: ui.NewSignal(""), OriginalContent: ui.NewSignal(""),
		Error: ui.NewSignal(""), Language: ui.NewSignal(""),
	}
}

func (e *EditorState) IsDirty() bool {
	return e.Loaded.Get() && e.Content.Get() != e.OriginalContent.Get()
}

func (e *EditorState) dirty() bool {
	return e.Loaded.Peek() && e.Content.Peek() != e.OriginalContent.Peek()
}

func (e *EditorState) current(t *editorTarget) bool {
	return t != nil && e.Open.Peek() && e.target == t &&
		e.MachineID.Peek() == t.machine && e.FilePath.Peek() == t.file
}

func (c *Controller) editorLabel(en, zh string) string {
	if c.app != nil && c.app.Locale.Peek() == i18n.LocaleZHCN ||
		c.app == nil && i18n.CurrentLocale() == i18n.LocaleZHCN {
		return zh
	}
	return en
}

var errEditorDisconnected = errors.New("editor session changed")
var errEditorChanged = errors.New("remote file changed")

func (c *Controller) editorError(err error) string {
	switch {
	case errors.Is(err, sftp.ErrNotText):
		return c.editorLabel("Only UTF-8 text files can be edited.", "只能编辑 UTF-8 文本文件。")
	case errors.Is(err, sftp.ErrFileTooLarge):
		return c.editorLabel("The editor limit is 2 MiB.", "编辑器仅支持不超过 2 MiB 的文件。")
	case errors.Is(err, errEditorDisconnected):
		return c.editorLabel("Session unavailable. Copy your changes before closing.", "会话已失效，请在关闭前复制你的修改。")
	case errors.Is(err, errEditorChanged):
		return c.editorLabel("The remote file changed. Copy your edits and reopen it.", "远程文件已变更，请复制修改后重新打开。")
	}
	return err.Error()
}

// OpenRemoteEditor never replaces an unsaved draft without confirmation.
func (c *Controller) OpenRemoteEditor(pane *PaneState, file string) {
	e := c.Editor
	if pane == nil || pane.Kind.Peek() != PaneRemote || pane.MachineID.Peek() == uuid.Nil ||
		strings.TrimSpace(file) == "" || e.Saving.Peek() || e.ConfirmClose.Peek() {
		return
	}
	// A completed transfer refreshes the listing asynchronously. Keep
	// displayed files actionable on that same session, without dialing
	// over an in-flight navigation or opening a row from a prior listing.
	if pane.Loading.Peek() {
		if pane.connectedClient() == nil || !slices.ContainsFunc(pane.Entries.Peek(), func(e sftp.FileEntry) bool {
			return !e.IsDir && e.Path == file && pane.validChild(e)
		}) {
			return
		}
	}
	t := &editorTarget{pane, pane.MachineID.Peek(), pane.SessionID.Peek(), file}
	if e.Open.Peek() && e.dirty() {
		e.pending = t
		e.ConfirmClose.Set(true)
		return
	}
	c.loadEditor(t)
}

func (c *Controller) loadEditor(t *editorTarget) {
	e := c.Editor
	if e.cancelLoad != nil {
		e.cancelLoad()
	}
	ctx, cancel := context.WithTimeout(context.Background(), remoteOpTimeout)
	e.cancelLoad = cancel
	e.Loaded.Set(false)
	e.target, e.client = t, nil
	e.MachineID.Set(t.machine)
	e.FilePath.Set(t.file)
	e.Loading.Set(true)
	e.Content.Set("")
	e.OriginalContent.Set("")
	e.Error.Set("")
	e.Language.Set("")
	e.Wrap.Set(false)
	e.Open.Set(true)

	// Prefer the pane's existing connection. A slow open must never replace
	// a newer connection or populate a pane that has since disconnected.
	p := t.pane
	m := p.snapshot
	if c.app != nil && !c.app.MatchesMachine(m) {
		cancel()
		e.Loading.Set(false)
		e.Error.Set(c.editorError(errEditorDisconnected))
		return
	}
	m.ID = t.machine
	p.mu.Lock()
	rc, mid, gen := p.remoteClient, p.remoteID, p.navGen
	p.mu.Unlock()
	go func() {
		defer cancel()
		var err error
		if rc == nil || mid != t.machine {
			rc, err = c.openSnapshot(ctx, m)
			if err == nil && rc != nil {
				p.mu.Lock()
				if p.navGen == gen && p.remoteClient == nil && ctx.Err() == nil {
					p.remoteClient, p.remoteID = rc, t.machine
					p.mu.Unlock()
				} else {
					p.mu.Unlock()
					_ = rc.Close()
					err = errEditorDisconnected
				}
			}
		}
		var data []byte
		resolved := t.file
		if remote, ok := rc.(*sftp.Client); ok && err == nil && remote != nil {
			resolved, err = remote.TextTarget(t.file)
		}
		if err == nil && rc == nil {
			err = errEditorDisconnected
		}
		if err == nil {
			data, err = rc.ReadTextFile(resolved, sftp.DefaultMaxEditFileBytes)
		}
		if rc != nil && err != nil && !isFilesystemErr(err) && ctx.Err() == nil &&
			!errors.Is(err, sftp.ErrNotText) && !errors.Is(err, sftp.ErrFileTooLarge) {
			p.evictRemoteClient(rc)
		}
		if err == nil {
			err = sftp.ValidateTextFile(data, sftp.DefaultMaxEditFileBytes)
		}
		c.post(func() {
			if !e.current(t) {
				return
			}
			if !t.connected() || (err == nil && !t.hasClient(rc)) {
				err = errEditorDisconnected
			}
			if err != nil {
				e.Error.Set(c.editorError(err))
			} else {
				text := string(data)
				e.client = rc
				e.resolved = resolved
				e.OriginalContent.Set(text)
				e.Content.Set(text)
				e.Language.Set(detectEditorLanguage(t.file, text))
				e.Loaded.Set(true)
			}
			e.Loading.Set(false)
		})
	}()
}

// A save is pinned to the exact SFTP connection that supplied the draft.
// Never silently reopen on a replacement session.
func (t *editorTarget) hasClient(rc RemoteClient) bool {
	t.pane.mu.Lock()
	defer t.pane.mu.Unlock()
	return rc != nil && t.pane.remoteClient == rc && t.pane.remoteID == t.machine
}

func (e *EditorState) available() bool {
	t := e.target
	return e.current(t) && t.connected() && t.hasClient(e.client)
}

func (c *Controller) SaveEditor() {
	e := c.Editor
	if e.Loading.Peek() || e.Saving.Peek() || !e.Open.Peek() || !e.dirty() {
		return
	}
	closeAfter, next := e.ConfirmClose.Peek(), e.pending
	e.ConfirmClose.Set(false)
	e.pending = nil
	if !e.available() {
		e.Error.Set(c.editorError(errEditorDisconnected))
		return
	}
	text, original := e.Content.Peek(), e.OriginalContent.Peek()
	data := []byte(text)
	if err := sftp.ValidateTextFile(data, sftp.DefaultMaxEditFileBytes); err != nil {
		e.Error.Set(c.editorError(err))
		return
	}
	t, rc, resolved := e.target, e.client, e.resolved
	e.Saving.Set(true)
	e.Error.Set("")
	finish := func(err error) {
		if !e.current(t) {
			return
		}
		e.Saving.Set(false)
		if !e.available() {
			err = errEditorDisconnected
		}
		if err != nil {
			e.Error.Set(c.editorError(err))
			return
		}
		e.OriginalContent.Set(text)
		if c.app != nil {
			c.app.ShowToast(c.editorLabel("Saved ", "已保存 ")+path.Base(t.file), theme.ToneOK)
		}
		c.RefreshPane(t.pane)
		if closeAfter && !e.dirty() {
			c.finishEditor(next)
		}
	}
	go func() {
		// Best-effort conflict check. SFTP has no atomic compare-and-write.
		current, err := rc.ReadTextFile(t.file, sftp.DefaultMaxEditFileBytes)
		if err == nil && string(current) != original {
			err = errEditorChanged
		}
		c.post(func() {
			if !e.current(t) {
				return
			}
			if err != nil || !e.available() {
				finish(err)
				return
			}
			go func() {
				var writeErr error
				if remote, ok := rc.(*sftp.Client); ok {
					writeErr = remote.ReplaceTextTarget(t.file, resolved, data, original)
				} else {
					writeErr = rc.WriteTextFile(t.file, data)
				}
				c.post(func() { finish(writeErr) })
			}()
		})
	}()
}

func (c *Controller) RevertEditor() {
	e := c.Editor
	if e.Open.Peek() && e.dirty() && !e.Saving.Peek() && !e.ConfirmClose.Peek() {
		e.Content.Set(e.OriginalContent.Peek())
		e.Error.Set("")
	}
}

func (c *Controller) CloseEditor() {
	e := c.Editor
	if e.Saving.Peek() || e.ConfirmClose.Peek() {
		return
	}
	if e.dirty() {
		e.pending = nil
		e.ConfirmClose.Set(true)
		return
	}
	c.finishEditor(nil)
}

func (c *Controller) finishEditor(next *editorTarget) {
	e := c.Editor
	if e.cancelLoad != nil {
		e.cancelLoad()
		e.cancelLoad = nil
	}
	e.target, e.pending, e.client = nil, nil, nil
	e.ConfirmClose.Set(false)
	e.Loaded.Set(false)
	e.Loading.Set(false)
	e.Open.Set(false)
	e.Content.Set("")
	e.OriginalContent.Set("")
	e.Error.Set("")
	if next.connected() {
		c.loadEditor(next)
	}
}
