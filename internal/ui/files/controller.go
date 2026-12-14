package files

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/sftp"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// PaneKind distinguishes a local filesystem pane from a remote SFTP pane.
type PaneKind string

const (
	PaneLocal  PaneKind = "local"
	PaneRemote PaneKind = "remote"
)

// RemoteClient is the SFTP file-operations interface used by remote panes and the editor.
// *sftp.Client satisfies this interface directly.
type RemoteClient interface {
	WorkingDir() (string, error)
	ListDir(remotePath string) ([]sftp.FileEntry, error)
	Mkdir(remotePath string) error
	Remove(remotePath string) error
	Rename(oldPath, newPath string) error
	ReadTextFile(remotePath string, maxBytes int64) ([]byte, error)
	WriteTextFile(remotePath string, data []byte) error
	Close() error
}

// RemoteOpener opens a RemoteClient for a machine (defaults to app.OpenSFTPClient).
type RemoteOpener func(ctx context.Context, machineID uuid.UUID) (RemoteClient, error)

// PaneState holds reactive browser state for one pane (left or right).
type PaneState struct {
	ID         string
	AllowLocal bool

	Kind          *ui.Signal[PaneKind]
	MachineID     *ui.Signal[uuid.UUID]
	CurrentPath   *ui.Signal[string]
	Entries       *ui.Signal[[]sftp.FileEntry]
	SelectedPath  *ui.Signal[string]
	Loading       *ui.Signal[bool]
	Error         *ui.Signal[string]
	NewFolderOpen *ui.Signal[bool]
	NewFolderName *ui.Signal[string]
	RenameTarget  *ui.Signal[string]
	RenameName    *ui.Signal[string]
	ConfirmDelete *ui.Signal[string]

	mu           sync.Mutex
	remoteClient RemoteClient
	remoteID     uuid.UUID
}

func newPaneState(id string, allowLocal bool, initialKind PaneKind, initialLocalDir string) *PaneState {
	return &PaneState{
		ID:            id,
		AllowLocal:    allowLocal,
		Kind:          ui.NewSignal(initialKind),
		MachineID:     ui.NewSignal(uuid.Nil),
		CurrentPath:   ui.NewSignal(initialLocalDir),
		Entries:       ui.NewSignalFunc([]sftp.FileEntry{}, nil),
		SelectedPath:  ui.NewSignal(""),
		Loading:       ui.NewSignal(false),
		Error:         ui.NewSignal(""),
		NewFolderOpen: ui.NewSignal(false),
		NewFolderName: ui.NewSignal(""),
		RenameTarget:  ui.NewSignal(""),
		RenameName:    ui.NewSignal(""),
		ConfirmDelete: ui.NewSignal(""),
	}
}

func (p *PaneState) closeRemote() {
	p.mu.Lock()
	rc := p.remoteClient
	p.remoteClient = nil
	p.remoteID = uuid.Nil
	p.mu.Unlock()
	if rc != nil {
		_ = rc.Close()
	}
}

// EditorState holds reactive state for the remote text file editor.
type EditorState struct {
	Open            *ui.Signal[bool]
	MachineID       *ui.Signal[uuid.UUID]
	FilePath        *ui.Signal[string]
	Content         *ui.Signal[string]
	OriginalContent *ui.Signal[string]
	Loading         *ui.Signal[bool]
	Saving          *ui.Signal[bool]
	Error           *ui.Signal[string]

	pane *PaneState
}

func newEditorState() *EditorState {
	return &EditorState{
		Open:            ui.NewSignal(false),
		MachineID:       ui.NewSignal(uuid.Nil),
		FilePath:        ui.NewSignal(""),
		Content:         ui.NewSignal(""),
		OriginalContent: ui.NewSignal(""),
		Loading:         ui.NewSignal(false),
		Saving:          ui.NewSignal(false),
		Error:           ui.NewSignal(""),
	}
}

// IsDirty reports whether the editor buffer differs from the loaded remote file.
func (e *EditorState) IsDirty() bool {
	return e.Content.Get() != e.OriginalContent.Get()
}

// Option customizes a Controller (primarily for deterministic tests).
type Option func(*Controller)

// WithRemoteOpener overrides how remote panes open SFTP clients.
func WithRemoteOpener(fn RemoteOpener) Option {
	return func(c *Controller) {
		if fn != nil {
			c.remoteOpener = fn
		}
	}
}

// WithLocalRoot overrides the initial local directory for the left pane.
func WithLocalRoot(dir string) Option {
	return func(c *Controller) {
		if dir != "" {
			c.localRoot = dir
		}
	}
}

// WithPostFn overrides how background goroutines marshal UI signal updates.
func WithPostFn(fn func(func())) Option {
	return func(c *Controller) {
		if fn != nil {
			c.postFn = fn
		}
	}
}

// Controller manages the dual-pane SFTP browser, transfer queue drawer, and remote editor.
type Controller struct {
	app          *state.AppState
	remoteOpener RemoteOpener
	localRoot    string
	postFn       func(func())

	Left        *PaneState
	Right       *PaneState
	Editor      *EditorState
	ShowHidden  *ui.Signal[bool]
	Collision   *ui.Signal[sftp.CollisionPolicy]
	QueueOpen   *ui.Signal[bool]
	QueueJobs   *ui.Signal[[]sftp.TransferProgress]
	CompactPane *ui.Signal[string]

	mu     sync.Mutex
	closed bool
}

// NewController creates a Files page controller bound to app.
func NewController(app *state.AppState, opts ...Option) *Controller {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "/"
	}
	showHidden := false
	if app != nil {
		showHidden = app.Preferences.Peek().ShowHiddenFiles
	}

	initialJobs := []sftp.TransferProgress{}
	if app != nil && app.Transfers() != nil {
		initialJobs = app.Transfers().Snapshot()
	}

	c := &Controller{
		app:         app,
		localRoot:   home,
		Editor:      newEditorState(),
		ShowHidden:  ui.NewSignal(showHidden),
		Collision:   ui.NewSignal(sftp.CollisionReplace),
		QueueOpen:   ui.NewSignal(false),
		QueueJobs:   ui.NewSignalFunc(initialJobs, nil),
		CompactPane: ui.NewSignal("left"),
	}
	c.remoteOpener = func(ctx context.Context, machineID uuid.UUID) (RemoteClient, error) {
		if c.app == nil {
			return nil, fmt.Errorf("files: app state is nil")
		}
		return c.app.OpenSFTPClient(ctx, machineID)
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}

	initDir, initEntries, initErr := readLocalDir(c.localRoot)
	c.Left = newPaneState("left", true, PaneLocal, initDir)
	c.Left.Entries = ui.NewSignalFunc(initEntries, nil)
	c.Left.Error = ui.NewSignal(initErr)
	c.Right = newPaneState("right", false, PaneRemote, "/")
	return c
}

// BindUIContext attaches the MyGo UI context for safe off-thread signal posting
// and subscribes to live TransferQueue updates.
func (c *Controller) BindUIContext(ctx *ui.Context) {
	if c.postFn == nil && ctx != nil {
		c.postFn = func(fn func()) { ctx.Post(fn) }
	}
	if c.app != nil && c.app.Transfers() != nil {
		tq := c.app.Transfers()
		tq.SetOnUpdate(func(_ sftp.TransferProgress) {
			snap := tq.Snapshot()
			c.post(func() { c.QueueJobs.Set(snap) })
		})
		tq.SetOnFinish(func(_ sftp.TransferProgress) {
			snap := tq.Snapshot()
			c.post(func() {
				c.QueueJobs.Set(snap)
				c.RefreshPane(c.Left)
				c.RefreshPane(c.Right)
			})
		})
	}
}

func (c *Controller) post(fn func()) {
	if c.postFn != nil {
		c.postFn(fn)
		return
	}
	fn()
}

// CloseAll releases cached SFTP clients and detaches transfer queue listeners.
func (c *Controller) CloseAll() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.mu.Unlock()

	if c.app != nil && c.app.Transfers() != nil {
		c.app.Transfers().SetOnUpdate(nil)
		c.app.Transfers().SetOnFinish(nil)
	}
	c.Left.closeRemote()
	c.Right.closeRemote()
}

// SetPaneLocal switches a pane (if allowed) to local filesystem browsing.
func (c *Controller) SetPaneLocal(pane *PaneState, dir string) {
	if !pane.AllowLocal {
		return
	}
	pane.closeRemote()
	if dir == "" {
		dir = c.localRoot
	}
	pane.Kind.Set(PaneLocal)
	pane.MachineID.Set(uuid.Nil)
	pane.SelectedPath.Set("")
	pane.ConfirmDelete.Set("")
	pane.RenameTarget.Set("")
	c.refreshLocalSync(pane, dir)
}

// SetPaneRemote connects a pane to machineID and loads initialPath (or remote home dir).
func (c *Controller) SetPaneRemote(pane *PaneState, machineID uuid.UUID, initialPath string) {
	if machineID == uuid.Nil {
		return
	}
	if initialPath == "" && c.app != nil {
		if m, ok := c.app.MachineByID(machineID); ok {
			initialPath = strings.TrimSpace(m.FileTransferLoginPath())
		}
	}
	pane.Kind.Set(PaneRemote)
	pane.MachineID.Set(machineID)
	pane.SelectedPath.Set("")
	pane.ConfirmDelete.Set("")
	pane.RenameTarget.Set("")
	pane.Error.Set("")
	pane.Loading.Set(true)

	go c.loadRemoteDir(pane, machineID, initialPath)
}

func (c *Controller) ensureRemoteClient(ctx context.Context, pane *PaneState, machineID uuid.UUID) (RemoteClient, error) {
	pane.mu.Lock()
	if pane.remoteClient != nil && pane.remoteID == machineID {
		rc := pane.remoteClient
		pane.mu.Unlock()
		return rc, nil
	}
	old := pane.remoteClient
	pane.remoteClient = nil
	pane.remoteID = uuid.Nil
	pane.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}

	rc, err := c.remoteOpener(ctx, machineID)
	if err != nil {
		return nil, err
	}
	pane.mu.Lock()
	pane.remoteClient = rc
	pane.remoteID = machineID
	pane.mu.Unlock()
	return rc, nil
}

func (c *Controller) loadRemoteDir(pane *PaneState, machineID uuid.UUID, targetPath string) {
	ctx := context.Background()
	rc, err := c.ensureRemoteClient(ctx, pane, machineID)
	if err != nil {
		c.post(func() {
			pane.Loading.Set(false)
			pane.Error.Set(err.Error())
			pane.Entries.Set([]sftp.FileEntry{})
		})
		return
	}

	resolved := strings.TrimSpace(targetPath)
	if resolved == "" {
		wd, wdErr := rc.WorkingDir()
		if wdErr != nil || wd == "" {
			resolved = "/"
		} else {
			resolved = wd
		}
	}
	entries, err := rc.ListDir(resolved)
	if err != nil {
		c.post(func() {
			pane.Loading.Set(false)
			pane.Error.Set(err.Error())
		})
		return
	}
	c.post(func() {
		pane.CurrentPath.Set(resolved)
		pane.Entries.Set(entries)
		pane.Error.Set("")
		pane.Loading.Set(false)
	})
}

func readLocalDir(dir string) (string, []sftp.FileEntry, string) {
	cleaned := filepath.Clean(dir)
	dirEntries, err := os.ReadDir(cleaned)
	if err != nil {
		return cleaned, []sftp.FileEntry{}, err.Error()
	}
	out := make([]sftp.FileEntry, 0, len(dirEntries))
	for _, de := range dirEntries {
		info, infoErr := de.Info()
		if infoErr != nil {
			continue
		}
		full := filepath.Join(cleaned, de.Name())
		out = append(out, sftp.FileEntry{
			Name:    de.Name(),
			Path:    full,
			Size:    info.Size(),
			Mode:    info.Mode(),
			ModTime: info.ModTime().UTC(),
			IsDir:   info.IsDir(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return cleaned, out, ""
}

func (c *Controller) refreshLocalSync(pane *PaneState, dir string) {
	cleaned, entries, errMsg := readLocalDir(dir)
	pane.CurrentPath.Set(cleaned)
	pane.Entries.Set(entries)
	pane.Error.Set(errMsg)
	pane.Loading.Set(false)
}

// Navigate opens targetPath in pane.
func (c *Controller) Navigate(pane *PaneState, targetPath string) {
	if pane.Kind.Peek() == PaneLocal {
		c.refreshLocalSync(pane, targetPath)
		return
	}
	mid := pane.MachineID.Peek()
	if mid == uuid.Nil {
		return
	}
	pane.Loading.Set(true)
	go c.loadRemoteDir(pane, mid, targetPath)
}

// NavigateUp moves pane up to its parent directory.
func (c *Controller) NavigateUp(pane *PaneState) {
	cur := pane.CurrentPath.Peek()
	if cur == "" {
		return
	}
	if pane.Kind.Peek() == PaneLocal {
		parent := filepath.Dir(cur)
		if parent != cur {
			c.Navigate(pane, parent)
		}
		return
	}
	parent := path.Dir(path.Clean(cur))
	if parent == "" {
		parent = "/"
	}
	c.Navigate(pane, parent)
}

// RefreshPane reloads the current directory of pane.
func (c *Controller) RefreshPane(pane *PaneState) {
	if pane.Kind.Peek() == PaneLocal {
		c.refreshLocalSync(pane, pane.CurrentPath.Peek())
		return
	}
	mid := pane.MachineID.Peek()
	if mid == uuid.Nil {
		return
	}
	pane.Loading.Set(true)
	go c.loadRemoteDir(pane, mid, pane.CurrentPath.Peek())
}

// CreateFolder creates a new folder inside pane's CurrentPath.
func (c *Controller) CreateFolder(pane *PaneState, name string) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || strings.ContainsAny(trimmed, "/\\") {
		pane.Error.Set("Folder name must be non-empty and contain no path separators")
		return
	}
	if pane.Kind.Peek() == PaneLocal {
		target := filepath.Join(pane.CurrentPath.Peek(), trimmed)
		if err := os.MkdirAll(target, 0o755); err != nil {
			pane.Error.Set(err.Error())
			return
		}
		pane.NewFolderOpen.Set(false)
		pane.NewFolderName.Set("")
		c.RefreshPane(pane)
		return
	}
	mid := pane.MachineID.Peek()
	target := path.Join(pane.CurrentPath.Peek(), trimmed)
	go func() {
		rc, err := c.ensureRemoteClient(context.Background(), pane, mid)
		if err != nil {
			c.post(func() { pane.Error.Set(err.Error()) })
			return
		}
		if err := rc.Mkdir(target); err != nil {
			c.post(func() { pane.Error.Set(err.Error()) })
			return
		}
		c.post(func() {
			pane.NewFolderOpen.Set(false)
			pane.NewFolderName.Set("")
			c.RefreshPane(pane)
		})
	}()
}

// RenameEntry renames oldPath inside pane to newBaseName.
func (c *Controller) RenameEntry(pane *PaneState, oldPath, newBaseName string) {
	trimmed := strings.TrimSpace(newBaseName)
	if trimmed == "" || strings.ContainsAny(trimmed, "/\\") {
		pane.Error.Set("New name must be non-empty and contain no path separators")
		return
	}
	if pane.Kind.Peek() == PaneLocal {
		newPath := filepath.Join(filepath.Dir(oldPath), trimmed)
		if err := os.Rename(oldPath, newPath); err != nil {
			pane.Error.Set(err.Error())
			return
		}
		pane.RenameTarget.Set("")
		pane.RenameName.Set("")
		c.RefreshPane(pane)
		return
	}
	mid := pane.MachineID.Peek()
	newPath := path.Join(path.Dir(oldPath), trimmed)
	go func() {
		rc, err := c.ensureRemoteClient(context.Background(), pane, mid)
		if err != nil {
			c.post(func() { pane.Error.Set(err.Error()) })
			return
		}
		if err := rc.Rename(oldPath, newPath); err != nil {
			c.post(func() { pane.Error.Set(err.Error()) })
			return
		}
		c.post(func() {
			pane.RenameTarget.Set("")
			pane.RenameName.Set("")
			c.RefreshPane(pane)
		})
	}()
}

// DeleteEntry deletes targetPath from pane (recursively for directories).
func (c *Controller) DeleteEntry(pane *PaneState, targetPath string) {
	if targetPath == "" {
		return
	}
	if pane.Kind.Peek() == PaneLocal {
		if err := os.RemoveAll(targetPath); err != nil {
			pane.Error.Set(err.Error())
			return
		}
		pane.ConfirmDelete.Set("")
		c.RefreshPane(pane)
		return
	}
	mid := pane.MachineID.Peek()
	go func() {
		rc, err := c.ensureRemoteClient(context.Background(), pane, mid)
		if err != nil {
			c.post(func() { pane.Error.Set(err.Error()) })
			return
		}
		if err := rc.Remove(targetPath); err != nil {
			c.post(func() { pane.Error.Set(err.Error()) })
			return
		}
		c.post(func() {
			pane.ConfirmDelete.Set("")
			c.RefreshPane(pane)
		})
	}()
}

// TransferEntry enqueues an Upload, Download, or Remote<->Remote Relay transfer
// from srcPane to dstPane through app.Transfers().
func (c *Controller) TransferEntry(srcPane, dstPane *PaneState, entry sftp.FileEntry) (uuid.UUID, error) {
	if c.app == nil || c.app.Transfers() == nil {
		return uuid.Nil, fmt.Errorf("files: transfer queue unavailable")
	}

	srcKind := srcPane.Kind.Peek()
	dstKind := dstPane.Kind.Peek()
	dstDir := dstPane.CurrentPath.Peek()
	policy := c.Collision.Peek()

	var req sftp.TransferRequest
	switch {
	case srcKind == PaneLocal && dstKind == PaneRemote:
		m, ok := c.app.MachineByID(dstPane.MachineID.Peek())
		if !ok {
			return uuid.Nil, fmt.Errorf("files: select a destination server first")
		}
		req = sftp.TransferRequest{
			Direction:   sftp.DirectionUpload,
			Sources:     []string{entry.Path},
			To:          &m,
			Destination: dstDir,
			Collision:   policy,
		}
	case srcKind == PaneRemote && dstKind == PaneLocal:
		m, ok := c.app.MachineByID(srcPane.MachineID.Peek())
		if !ok {
			return uuid.Nil, fmt.Errorf("files: source server not found")
		}
		req = sftp.TransferRequest{
			Direction:   sftp.DirectionDownload,
			Sources:     []string{entry.Path},
			From:        &m,
			Destination: dstDir,
			Collision:   policy,
		}
	case srcKind == PaneRemote && dstKind == PaneRemote:
		srcM, ok1 := c.app.MachineByID(srcPane.MachineID.Peek())
		dstM, ok2 := c.app.MachineByID(dstPane.MachineID.Peek())
		if !ok1 || !ok2 {
			return uuid.Nil, fmt.Errorf("files: both source and destination servers must be selected for relay")
		}
		req = sftp.TransferRequest{
			Direction:   sftp.DirectionRelay,
			Sources:     []string{entry.Path},
			From:        &srcM,
			To:          &dstM,
			Destination: dstDir,
			Collision:   policy,
		}
	default:
		return uuid.Nil, fmt.Errorf("files: select a remote server in one of the panes to transfer")
	}

	id, err := c.app.Transfers().Enqueue(req)
	if err != nil {
		c.app.ShowToast(err.Error(), theme.ToneDanger)
		return uuid.Nil, err
	}
	c.QueueOpen.Set(true)
	c.QueueJobs.Set(c.app.Transfers().Snapshot())
	return id, nil
}

// OpenRemoteEditor loads remotePath via SFTP ReadTextFile (with size cap) into the editor.
func (c *Controller) OpenRemoteEditor(pane *PaneState, remotePath string) {
	if pane.Kind.Peek() != PaneRemote {
		return
	}
	mid := pane.MachineID.Peek()
	c.Editor.pane = pane
	c.Editor.Open.Set(true)
	c.Editor.MachineID.Set(mid)
	c.Editor.FilePath.Set(remotePath)
	c.Editor.Error.Set("")
	c.Editor.Loading.Set(true)
	c.Editor.Content.Set("")
	c.Editor.OriginalContent.Set("")

	go func() {
		rc, err := c.ensureRemoteClient(context.Background(), pane, mid)
		if err != nil {
			c.post(func() {
				c.Editor.Loading.Set(false)
				c.Editor.Error.Set(err.Error())
			})
			return
		}
		data, err := rc.ReadTextFile(remotePath, sftp.DefaultMaxEditFileBytes)
		if err != nil {
			c.post(func() {
				c.Editor.Loading.Set(false)
				c.Editor.Error.Set(err.Error())
			})
			return
		}
		text := string(data)
		c.post(func() {
			c.Editor.Content.Set(text)
			c.Editor.OriginalContent.Set(text)
			c.Editor.Error.Set("")
			c.Editor.Loading.Set(false)
		})
	}()
}

// SaveEditor writes the editor buffer back to the remote SFTP file.
func (c *Controller) SaveEditor() {
	pane := c.Editor.pane
	if pane == nil || !c.Editor.Open.Peek() {
		return
	}
	mid := c.Editor.MachineID.Peek()
	filePath := c.Editor.FilePath.Peek()
	content := c.Editor.Content.Peek()

	c.Editor.Saving.Set(true)
	c.Editor.Error.Set("")

	go func() {
		rc, err := c.ensureRemoteClient(context.Background(), pane, mid)
		if err != nil {
			c.post(func() {
				c.Editor.Saving.Set(false)
				c.Editor.Error.Set(err.Error())
			})
			return
		}
		if err := rc.WriteTextFile(filePath, []byte(content)); err != nil {
			c.post(func() {
				c.Editor.Saving.Set(false)
				c.Editor.Error.Set(err.Error())
			})
			return
		}
		c.post(func() {
			c.Editor.OriginalContent.Set(content)
			c.Editor.Saving.Set(false)
			c.Editor.Error.Set("")
			if c.app != nil {
				c.app.ShowToast("Saved "+path.Base(filePath), theme.ToneOK)
			}
			c.RefreshPane(pane)
		})
	}()
}

// RevertEditor restores the editor text to the last loaded/saved content.
func (c *Controller) RevertEditor() {
	c.Editor.Content.Set(c.Editor.OriginalContent.Peek())
	c.Editor.Error.Set("")
}

// CloseEditor dismisses the remote text file editor.
func (c *Controller) CloseEditor() {
	c.Editor.Open.Set(false)
	c.Editor.Error.Set("")
}

// CancelJob cancels a queued or running transfer job.
func (c *Controller) CancelJob(id uuid.UUID) {
	if c.app == nil || c.app.Transfers() == nil {
		return
	}
	_ = c.app.Transfers().Cancel(id)
	c.QueueJobs.Set(c.app.Transfers().Snapshot())
}

// RetryJob re-queues a failed or cancelled transfer job.
func (c *Controller) RetryJob(id uuid.UUID) {
	if c.app == nil || c.app.Transfers() == nil {
		return
	}
	if _, err := c.app.Transfers().Retry(id); err != nil {
		c.app.ShowToast(err.Error(), theme.ToneDanger)
	}
	c.QueueJobs.Set(c.app.Transfers().Snapshot())
}

// ClearFinishedJobs removes completed and cancelled transfer entries.
func (c *Controller) ClearFinishedJobs() {
	if c.app == nil || c.app.Transfers() == nil {
		return
	}
	c.app.Transfers().ClearFinished()
	c.QueueJobs.Set(c.app.Transfers().Snapshot())
}

// Breadcrumb represents one clickable ancestor segment in a directory path.
type Breadcrumb struct {
	Label string
	Path  string
}

// SplitBreadcrumbs turns a Unix or local filesystem path into clickable breadcrumbs.
func SplitBreadcrumbs(p string, isLocal bool) []Breadcrumb {
	if p == "" {
		return []Breadcrumb{{Label: "/", Path: "/"}}
	}
	sep := "/"
	if isLocal {
		sep = string(filepath.Separator)
		p = filepath.Clean(p)
	} else {
		p = path.Clean(p)
	}
	if p == sep || p == "." {
		return []Breadcrumb{{Label: sep, Path: p}}
	}

	var crumbs []Breadcrumb
	if strings.HasPrefix(p, sep) {
		crumbs = append(crumbs, Breadcrumb{Label: sep, Path: sep})
	}
	trimmed := strings.TrimPrefix(p, sep)
	acc := sep
	if !strings.HasPrefix(p, sep) {
		acc = ""
	}
	for _, seg := range strings.Split(trimmed, sep) {
		if seg == "" {
			continue
		}
		if acc == "" || acc == sep {
			acc += seg
		} else {
			acc += sep + seg
		}
		crumbs = append(crumbs, Breadcrumb{Label: seg, Path: acc})
	}
	return crumbs
}

// FormatBytes renders a human-readable byte size ("1.4 MB", "512 B").
func FormatBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 4; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// MachineName resolves a friendly label for machineID from app.Machines.
func (c *Controller) MachineName(id uuid.UUID) string {
	if id == uuid.Nil {
		return "Select Server"
	}
	if c.app != nil {
		if m, ok := c.app.MachineByID(id); ok {
			if m.Name != "" {
				return m.Name
			}
			return m.RemoteAddress
		}
	}
	return id.String()
}

// FilterEntries returns entries filtered according to ShowHidden.
func FilterEntries(entries []sftp.FileEntry, showHidden bool) []sftp.FileEntry {
	if showHidden {
		return entries
	}
	out := make([]sftp.FileEntry, 0, len(entries))
	for _, e := range entries {
		if strings.HasPrefix(e.Name, ".") {
			continue
		}
		out = append(out, e)
	}
	return out
}

// VisibleEntriesFor returns the filtered slice for pane, subscribing to Entries & ShowHidden.
func (c *Controller) VisibleEntriesFor(pane *PaneState) []sftp.FileEntry {
	return FilterEntries(pane.Entries.Get(), c.ShowHidden.Get())
}

// MachineOption is a small helper for listing saved servers.
func (c *Controller) Machines() []domain.Machine {
	if c.app == nil {
		return nil
	}
	return c.app.Machines.Get()
}
