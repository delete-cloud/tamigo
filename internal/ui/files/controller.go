package files

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/sftp"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// PaneKind distinguishes a local filesystem pane from a remote SFTP pane.
type PaneKind string

const (
	PaneLocal  PaneKind = "local"
	PaneRemote PaneKind = "remote"
)

// SortColumn selects the active sort key for a file pane.
type SortColumn string

const (
	SortName     SortColumn = "name"
	SortModified SortColumn = "modified"
	SortSize     SortColumn = "size"
	SortKind     SortColumn = "kind"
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

const remoteOpTimeout = 20 * time.Second

// HostKeyPrompt captures strict TOFU host-key verification details for a remote SFTP pane.
type HostKeyPrompt struct {
	MachineID uuid.UUID
	Path      string
	Host      string
	Port      int
	Mismatch  bool
	Saved     *domain.HostKey
	Offered   domain.HostKey
	Message   string
}

// PaneState holds reactive browser state for one pane (left or right).
type PaneState struct {
	ID         string
	AllowLocal bool

	Kind          *ui.Signal[PaneKind]
	MachineID     *ui.Signal[uuid.UUID]
	SessionID     *ui.Signal[uuid.UUID] // changes on remote connect, not directory navigation
	CurrentPath   *ui.Signal[string]
	Entries       *ui.Signal[[]sftp.FileEntry]
	SelectedPath  *ui.Signal[string]
	Filter        *ui.Signal[string]
	SortBy        *ui.Signal[SortColumn]
	SortAsc       *ui.Signal[bool]
	BackStack     *ui.Signal[[]string]
	ForwardStack  *ui.Signal[[]string]
	Loading       *ui.Signal[bool]
	Error         *ui.Signal[string]
	HostKeyPrompt *ui.Signal[*HostKeyPrompt]
	NewFolderOpen *ui.Signal[bool]
	NewFolderName *ui.Signal[string]
	RenameTarget  *ui.Signal[string]
	RenameName    *ui.Signal[string]
	ConfirmDelete *ui.Signal[string]

	mu           sync.Mutex
	remoteClient RemoteClient
	remoteID     uuid.UUID
	navGen       uint64
	navCancel    context.CancelFunc
}

func newPaneState(id string, allowLocal bool, initialKind PaneKind, initialLocalDir string) *PaneState {
	return &PaneState{
		ID:            id,
		AllowLocal:    allowLocal,
		Kind:          ui.NewSignal(initialKind),
		MachineID:     ui.NewSignal(uuid.Nil),
		SessionID:     ui.NewSignal(uuid.Nil),
		CurrentPath:   ui.NewSignal(initialLocalDir),
		Entries:       ui.NewSignalFunc([]sftp.FileEntry{}, nil),
		SelectedPath:  ui.NewSignal(""),
		Filter:        ui.NewSignal(""),
		SortBy:        ui.NewSignal(SortName),
		SortAsc:       ui.NewSignal(true),
		BackStack:     ui.NewSignalFunc([]string{}, nil),
		ForwardStack:  ui.NewSignalFunc([]string{}, nil),
		Loading:       ui.NewSignal(false),
		Error:         ui.NewSignal(""),
		HostKeyPrompt: ui.NewSignal[*HostKeyPrompt](nil),
		NewFolderOpen: ui.NewSignal(false),
		NewFolderName: ui.NewSignal(""),
		RenameTarget:  ui.NewSignal(""),
		RenameName:    ui.NewSignal(""),
		ConfirmDelete: ui.NewSignal(""),
	}
}

func (p *PaneState) beginNav(timeout time.Duration) (uint64, context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	p.mu.Lock()
	p.navGen++
	gen := p.navGen
	prev := p.navCancel
	p.navCancel = cancel
	p.mu.Unlock()
	if prev != nil {
		prev()
	}
	return gen, ctx, cancel
}

func (p *PaneState) isCurrentNav(gen uint64) bool {
	p.mu.Lock()
	ok := p.navGen == gen
	p.mu.Unlock()
	return ok
}

func (p *PaneState) evictRemoteClient(target RemoteClient) {
	p.mu.Lock()
	if p.remoteClient != nil && (target == nil || p.remoteClient == target) {
		rc := p.remoteClient
		p.remoteClient = nil
		p.remoteID = uuid.Nil
		p.mu.Unlock()
		_ = rc.Close()
		return
	}
	p.mu.Unlock()
}

func (p *PaneState) closeRemote() {
	p.mu.Lock()
	p.navGen++
	cancel := p.navCancel
	p.navCancel = nil
	rc := p.remoteClient
	p.remoteClient = nil
	p.remoteID = uuid.Nil
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if rc != nil {
		_ = rc.Close()
	}
}

func defaultLocalRoot() string {
	if runtime.GOOS == "ios" || runtime.GOOS == "android" {
		if docs, err := mygo.App.Path(mygo.PathDocuments); err == nil && strings.TrimSpace(docs) != "" {
			_ = os.MkdirAll(docs, 0o700)
			return docs
		}
		if userData, err := mygo.App.Path(mygo.PathUserData); err == nil && strings.TrimSpace(userData) != "" {
			_ = os.MkdirAll(userData, 0o700)
			return userData
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	return "/"
}

func isFilesystemErr(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrExist)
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

	Left         *PaneState
	Right        *PaneState
	Editor       *EditorState
	ShowHidden   *ui.Signal[bool]
	Collision    *ui.Signal[sftp.CollisionPolicy]
	QueueOpen    *ui.Signal[bool]
	QueueJobs    *ui.Signal[[]sftp.TransferProgress]
	ActivePaneID *ui.Signal[string]
	SplitRatio   *ui.Signal[float32]

	// PendingConflict pauses a transfer under sftp.CollisionAsk when the destination
	// already has a file with the same name so the user can choose Keep Both, Replace,
	// Skip, or Cancel.
	PendingConflict *ui.Signal[*TransferConflict]

	mu                 sync.Mutex
	closed             bool
	offMachineDeleted  func()
}

// TransferConflict describes a single colliding transfer waiting for user resolution.
type TransferConflict struct {
	FileName    string
	Destination string
	Remaining   int
	req         sftp.TransferRequest
	remaining   []pendingTransferItem
}

type pendingTransferItem struct {
	name  string
	isDir bool
	req   sftp.TransferRequest
	dst   *PaneState
}

// NewController creates a Files page controller bound to app.
func NewController(app *state.AppState, opts ...Option) *Controller {
	home := defaultLocalRoot()
	showHidden := false
	if app != nil {
		showHidden = app.Preferences.Peek().ShowHiddenFiles
	}

	initialJobs := []sftp.TransferProgress{}
	if app != nil && app.Transfers() != nil {
		initialJobs = app.Transfers().Snapshot()
	}

	c := &Controller{
		app:             app,
		localRoot:       home,
		Editor:          newEditorState(),
		ShowHidden:      ui.NewSignal(showHidden),
		Collision:       ui.NewSignal(sftp.CollisionAsk),
		QueueOpen:       ui.NewSignal(false),
		QueueJobs:       ui.NewSignalFunc(initialJobs, nil),
		ActivePaneID:    ui.NewSignal(""),
		SplitRatio:      ui.NewSignal[float32](50),
		PendingConflict: ui.NewSignal[*TransferConflict](nil),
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
	c.Right = newPaneState("right", true, PaneRemote, "/")
	if c.app != nil {
		c.offMachineDeleted = c.app.OnMachineDeleted(c.DisconnectMachine)
	}
	return c
}

// BindUIContext attaches the MyGo UI context for safe off-thread signal posting
// and subscribes to live TransferQueue updates.
func (c *Controller) BindUIContext(ctx *ui.Context) {
	if ctx != nil {
		c.mu.Lock()
		if c.postFn == nil {
			c.postFn = func(fn func()) { ctx.Post(fn) }
		}
		c.mu.Unlock()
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
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	p := c.postFn
	c.mu.Unlock()
	if p != nil {
		p(func() {
			c.mu.Lock()
			closed := c.closed
			c.mu.Unlock()
			if closed {
				return
			}
			fn()
		})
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
	off := c.offMachineDeleted
	c.offMachineDeleted = nil
	c.mu.Unlock()

	if off != nil {
		off()
	}
	if c.app != nil && c.app.Transfers() != nil {
		c.app.Transfers().SetOnUpdate(nil)
		c.app.Transfers().SetOnFinish(nil)
	}
	c.Left.closeRemote()
	c.Right.closeRemote()
}

// DisconnectMachine resets any remote pane, editor, or pending conflict bound to machineID.
func (c *Controller) DisconnectMachine(machineID uuid.UUID) {
	if machineID == uuid.Nil {
		return
	}
	c.post(func() {
		for _, pane := range []*PaneState{c.Left, c.Right} {
			if pane.Kind.Peek() == PaneRemote && pane.MachineID.Peek() == machineID {
				pane.closeRemote()
				pane.MachineID.Set(uuid.Nil)
				pane.CurrentPath.Set("/")
				pane.Entries.Set([]sftp.FileEntry{})
				pane.SelectedPath.Set("")
				pane.Error.Set("")
				pane.ConfirmDelete.Set("")
			}
		}
		if c.Editor.Open.Peek() && c.Editor.MachineID.Peek() == machineID {
			c.CloseEditor()
		}
		if cur := c.PendingConflict.Peek(); cur != nil && transferConflictUsesMachine(cur, machineID) {
			c.PendingConflict.Set(nil)
		}
	})
}

func transferConflictUsesMachine(c *TransferConflict, id uuid.UUID) bool {
	if c == nil || id == uuid.Nil {
		return false
	}
	if (c.req.From != nil && c.req.From.ID == id) || (c.req.To != nil && c.req.To.ID == id) {
		return true
	}
	for _, rem := range c.remaining {
		if (rem.req.From != nil && rem.req.From.ID == id) || (rem.req.To != nil && rem.req.To.ID == id) {
			return true
		}
	}
	return false
}

// Entry and toolbar clicks can move focus without opening a connection.
func (c *Controller) focusPane(pane *PaneState) {
	c.ShowPane(pane)
	c.syncFocusedMachine()
}

func (c *Controller) syncFocusedMachine() {
	pane := c.ActivePane()
	if c.app == nil || c.app.ActiveRoute.Peek() != state.RouteFiles || pane.Kind.Peek() != PaneRemote {
		return
	}
	id := pane.MachineID.Peek()
	if active := c.app.ActiveSessionMachineID.Peek(); id != uuid.Nil && (active == nil || *active != id) {
		c.app.SetActiveSessionMachine(&id)
	}
}

// ShowPane selects an already open pane in both split and compact layouts.
func (c *Controller) ShowPane(pane *PaneState) {
	c.ActivePaneID.Set(pane.ID)
}

// ActivePane returns whichever pane was most recently interacted with (default Right).
func (c *Controller) ActivePane() *PaneState {
	if c.ActivePaneID.Peek() == "left" {
		return c.Left
	}
	return c.Right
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
	pane.Filter.Set("")
	pane.BackStack.Set([]string{})
	pane.ForwardStack.Set([]string{})
	pane.ConfirmDelete.Set("")
	pane.RenameTarget.Set("")
	pane.HostKeyPrompt.Set(nil)
	c.refreshLocalSync(pane, dir)
}

// SetShowHidden updates the ShowHidden signal and persists it to AppState Preferences.
func (c *Controller) SetShowHidden(show bool) {
	c.ShowHidden.Set(show)
	if c.app != nil && c.app.Preferences.Peek().ShowHiddenFiles != show {
		_ = c.app.UpdatePreferences(func(p *domain.Preferences) {
			p.ShowHiddenFiles = show
		})
	}
}

// SetPaneRemote connects a pane to machineID and loads initialPath (or remote home dir).
func (c *Controller) SetPaneRemote(pane *PaneState, machineID uuid.UUID, initialPath string) {
	if machineID == uuid.Nil {
		return
	}
	if c.app != nil {
		m, ok := c.app.MachineByID(machineID)
		if !ok {
			return
		}
		if initialPath == "" {
			initialPath = strings.TrimSpace(m.FileTransferLoginPath())
		}
	}
	pane.Kind.Set(PaneRemote)
	pane.SessionID.Set(uuid.New())
	pane.MachineID.Set(machineID)
	pane.SelectedPath.Set("")
	pane.Filter.Set("")
	pane.BackStack.Set([]string{})
	pane.ForwardStack.Set([]string{})
	pane.ConfirmDelete.Set("")
	pane.RenameTarget.Set("")
	pane.HostKeyPrompt.Set(nil)
	pane.Error.Set("")
	pane.Loading.Set(true)
	c.ActivePaneID.Set(pane.ID)

	if c.app != nil {
		mid := machineID
		c.app.SetActiveSessionMachine(&mid)
	}

	gen, ctx, cancel := pane.beginNav(remoteOpTimeout)
	go c.loadRemoteDir(pane, machineID, initialPath, gen, ctx, cancel)
}

// TrustHostKeyAndReconnect saves an unseen TOFU host key for pane (strictly refusing
// mismatched host keys) and reconnects the pane.
func (c *Controller) TrustHostKeyAndReconnect(pane *PaneState) error {
	prompt := pane.HostKeyPrompt.Peek()
	if prompt == nil {
		return fmt.Errorf("files: no host key prompt pending for pane %s", pane.ID)
	}
	if prompt.Mismatch {
		return fmt.Errorf("files: refusing to auto-trust mismatched host key for %s:%d", prompt.Host, prompt.Port)
	}
	if c.app != nil {
		if err := c.app.TrustHostKey(prompt.Host, prompt.Port, prompt.Offered.Line()); err != nil {
			return err
		}
	}
	pane.HostKeyPrompt.Set(nil)
	pane.Error.Set("")
	c.SetPaneRemote(pane, prompt.MachineID, prompt.Path)
	return nil
}

// DisconnectPane closes a remote pane's SFTP client and returns it to the host picker state.
func (c *Controller) DisconnectPane(pane *PaneState) {
	pane.closeRemote()
	pane.Kind.Set(PaneRemote)
	pane.MachineID.Set(uuid.Nil)
	pane.CurrentPath.Set("/")
	pane.Entries.Set([]sftp.FileEntry{})
	pane.SelectedPath.Set("")
	pane.Filter.Set("")
	pane.BackStack.Set([]string{})
	pane.ForwardStack.Set([]string{})
	pane.HostKeyPrompt.Set(nil)
	pane.Error.Set("")
	pane.Loading.Set(false)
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
	if ctx.Err() != nil {
		pane.mu.Unlock()
		_ = rc.Close()
		return nil, ctx.Err()
	}
	pane.remoteClient = rc
	pane.remoteID = machineID
	pane.mu.Unlock()
	return rc, nil
}

func (c *Controller) loadRemoteDir(pane *PaneState, machineID uuid.UUID, targetPath string, gen uint64, ctx context.Context, cancel context.CancelFunc) {
	defer cancel()
	rc, err := c.ensureRemoteClient(ctx, pane, machineID)
	if err != nil {
		if !pane.isCurrentNav(gen) {
			return
		}
		var hkErr *tssh.HostKeyError
		if errors.As(err, &hkErr) {
			mismatch := errors.Is(err, tssh.ErrHostKeyMismatch)
			prompt := &HostKeyPrompt{
				MachineID: machineID,
				Path:      targetPath,
				Host:      hkErr.Host,
				Port:      hkErr.Port,
				Mismatch:  mismatch,
				Saved:     hkErr.Saved,
				Offered:   hkErr.Offered,
				Message:   hkErr.Error(),
			}
			c.post(func() {
				if !pane.isCurrentNav(gen) {
					return
				}
				pane.Loading.Set(false)
				pane.HostKeyPrompt.Set(prompt)
				pane.Error.Set("")
				pane.Entries.Set([]sftp.FileEntry{})
			})
			return
		}
		c.post(func() {
			if !pane.isCurrentNav(gen) {
				return
			}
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
			if wdErr != nil && !isFilesystemErr(wdErr) {
				pane.evictRemoteClient(rc)
			}
			resolved = "/"
		} else {
			resolved = wd
		}
	}
	entries, err := rc.ListDir(resolved)
	if err != nil {
		if !isFilesystemErr(err) {
			pane.evictRemoteClient(rc)
		}
		if !pane.isCurrentNav(gen) {
			return
		}
		c.post(func() {
			if !pane.isCurrentNav(gen) {
				return
			}
			pane.Loading.Set(false)
			pane.Error.Set(err.Error())
		})
		return
	}
	if !pane.isCurrentNav(gen) {
		return
	}
	c.post(func() {
		if !pane.isCurrentNav(gen) {
			return
		}
		pane.CurrentPath.Set(resolved)
		pane.Entries.Set(entries)
		pane.HostKeyPrompt.Set(nil)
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
		isSymlink := de.Type()&os.ModeSymlink != 0
		out = append(out, sftp.FileEntry{
			Name:      de.Name(),
			Path:      full,
			Size:      info.Size(),
			Mode:      info.Mode(),
			ModTime:   info.ModTime().UTC(),
			IsDir:     info.IsDir(),
			IsSymlink: isSymlink,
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

func (c *Controller) openPath(pane *PaneState, targetPath string, recordHistory bool) {
	cur := pane.CurrentPath.Peek()
	if recordHistory && cur != "" && cur != targetPath {
		back := append([]string(nil), pane.BackStack.Peek()...)
		back = append(back, cur)
		pane.BackStack.Set(back)
		pane.ForwardStack.Set([]string{})
	}
	pane.SelectedPath.Set("")
	if pane.Kind.Peek() == PaneLocal {
		c.refreshLocalSync(pane, targetPath)
		return
	}
	mid := pane.MachineID.Peek()
	if mid == uuid.Nil {
		return
	}
	pane.Loading.Set(true)
	gen, ctx, cancel := pane.beginNav(remoteOpTimeout)
	go c.loadRemoteDir(pane, mid, targetPath, gen, ctx, cancel)
}

// Navigate opens targetPath in pane and records the previous path on the back stack.
func (c *Controller) Navigate(pane *PaneState, targetPath string) {
	c.openPath(pane, targetPath, true)
}

// GoBack navigates to the previous directory in pane's history stack.
func (c *Controller) GoBack(pane *PaneState) {
	back := pane.BackStack.Peek()
	if len(back) == 0 {
		return
	}
	prev := back[len(back)-1]
	cur := pane.CurrentPath.Peek()
	pane.BackStack.Set(append([]string(nil), back[:len(back)-1]...))
	if cur != "" {
		fwd := append([]string(nil), pane.ForwardStack.Peek()...)
		fwd = append(fwd, cur)
		pane.ForwardStack.Set(fwd)
	}
	c.openPath(pane, prev, false)
}

// GoForward navigates to the next directory in pane's forward history stack.
func (c *Controller) GoForward(pane *PaneState) {
	fwd := pane.ForwardStack.Peek()
	if len(fwd) == 0 {
		return
	}
	next := fwd[len(fwd)-1]
	cur := pane.CurrentPath.Peek()
	pane.ForwardStack.Set(append([]string(nil), fwd[:len(fwd)-1]...))
	if cur != "" {
		back := append([]string(nil), pane.BackStack.Peek()...)
		back = append(back, cur)
		pane.BackStack.Set(back)
	}
	c.openPath(pane, next, false)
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
	if parent != cur {
		c.Navigate(pane, parent)
	}
}

// ToggleSort switches the pane's active sort column or flips ascending/descending order.
func (c *Controller) ToggleSort(pane *PaneState, col SortColumn) {
	if pane.SortBy.Peek() == col {
		pane.SortAsc.Set(!pane.SortAsc.Peek())
		return
	}
	pane.SortBy.Set(col)
	pane.SortAsc.Set(true)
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
	gen, ctx, cancel := pane.beginNav(remoteOpTimeout)
	go c.loadRemoteDir(pane, mid, pane.CurrentPath.Peek(), gen, ctx, cancel)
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
	if pane.Loading.Peek() {
		return
	}
	mid := pane.MachineID.Peek()
	target := path.Join(pane.CurrentPath.Peek(), trimmed)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), remoteOpTimeout)
		defer cancel()
		rc, err := c.ensureRemoteClient(ctx, pane, mid)
		if err != nil {
			c.post(func() {
				if pane.MachineID.Peek() == mid {
					pane.Error.Set(err.Error())
				}
			})
			return
		}
		if err := rc.Mkdir(target); err != nil {
			if !isFilesystemErr(err) {
				pane.evictRemoteClient(rc)
			}
			c.post(func() {
				if pane.MachineID.Peek() == mid {
					pane.Error.Set(err.Error())
				}
			})
			return
		}
		c.post(func() {
			if pane.MachineID.Peek() != mid {
				return
			}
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
	if pane.Loading.Peek() {
		return
	}
	mid := pane.MachineID.Peek()
	newPath := path.Join(path.Dir(oldPath), trimmed)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), remoteOpTimeout)
		defer cancel()
		rc, err := c.ensureRemoteClient(ctx, pane, mid)
		if err != nil {
			c.post(func() {
				if pane.MachineID.Peek() == mid {
					pane.Error.Set(err.Error())
				}
			})
			return
		}
		if err := rc.Rename(oldPath, newPath); err != nil {
			if !isFilesystemErr(err) {
				pane.evictRemoteClient(rc)
			}
			c.post(func() {
				if pane.MachineID.Peek() == mid {
					pane.Error.Set(err.Error())
				}
			})
			return
		}
		c.post(func() {
			if pane.MachineID.Peek() != mid {
				return
			}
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
	if pane.Loading.Peek() {
		return
	}
	mid := pane.MachineID.Peek()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), remoteOpTimeout)
		defer cancel()
		rc, err := c.ensureRemoteClient(ctx, pane, mid)
		if err != nil {
			c.post(func() {
				if pane.MachineID.Peek() == mid {
					pane.Error.Set(err.Error())
				}
			})
			return
		}
		if err := rc.Remove(targetPath); err != nil {
			if !isFilesystemErr(err) {
				pane.evictRemoteClient(rc)
			}
			c.post(func() {
				if pane.MachineID.Peek() == mid {
					pane.Error.Set(err.Error())
				}
			})
			return
		}
		c.post(func() {
			if pane.MachineID.Peek() != mid {
				return
			}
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

	id, err := c.submitTransferItem(pendingTransferItem{
		name:  entry.Name,
		isDir: entry.IsDir,
		req:   req,
		dst:   dstPane,
	}, nil)
	return id, err
}

// HandleFileDrop processes local OS filesystem paths dropped onto pane from
// Finder/Explorer. Dropping onto a connected remote pane uploads them (through
// the collision prompt); dropping a single directory onto a local pane navigates
// that pane directly to the dropped directory.
func (c *Controller) HandleFileDrop(pane *PaneState, localPaths []string) error {
	if pane == nil || len(localPaths) == 0 {
		return nil
	}
	if pane.Kind.Peek() == PaneLocal {
		if len(localPaths) == 1 {
			p := strings.TrimSpace(localPaths[0])
			if info, err := os.Stat(p); err == nil && info.IsDir() {
				c.Navigate(pane, p)
				return nil
			}
		}
		return nil
	}
	if pane.MachineID.Peek() == uuid.Nil {
		err := fmt.Errorf("files: select a destination server before dropping files")
		if c.app != nil {
			c.app.ShowToast("Select a server before dropping files", theme.ToneWarn)
		}
		return err
	}
	return c.UploadLocalPaths(pane, localPaths)
}

// UploadLocalPaths uploads one or more local filesystem paths (e.g. dropped from
// Finder/Explorer) into dstPane when dstPane is connected to a remote server,
// routing through the same collision prompt as TransferEntry.
func (c *Controller) UploadLocalPaths(dstPane *PaneState, localPaths []string) error {
	if c.app == nil || c.app.Transfers() == nil {
		return fmt.Errorf("files: transfer queue unavailable")
	}
	if c.PendingConflict.Peek() != nil {
		err := fmt.Errorf("files: resolve the current file conflict before starting another transfer")
		c.app.ShowToast("Resolve the current file conflict first", theme.ToneWarn)
		return err
	}
	if dstPane == nil || dstPane.Kind.Peek() != PaneRemote {
		return fmt.Errorf("files: drop target must be a connected remote server pane")
	}
	m, ok := c.app.MachineByID(dstPane.MachineID.Peek())
	if !ok {
		return fmt.Errorf("files: select a destination server first")
	}
	dstDir := dstPane.CurrentPath.Peek()
	policy := c.Collision.Peek()

	items := make([]pendingTransferItem, 0, len(localPaths))
	for _, raw := range localPaths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		items = append(items, pendingTransferItem{
			name:  filepath.Base(p),
			isDir: info.IsDir(),
			dst:   dstPane,
			req: sftp.TransferRequest{
				Direction:   sftp.DirectionUpload,
				Sources:     []string{p},
				To:          &m,
				Destination: dstDir,
				Collision:   policy,
			},
		})
	}
	if len(items) == 0 {
		return nil
	}
	_, err := c.submitTransferItem(items[0], items[1:])
	return err
}

func destinationCollisionKind(dstPane *PaneState, name string) (exists bool, existingIsDir bool) {
	if dstPane == nil || name == "" {
		return false, false
	}
	for _, e := range dstPane.Entries.Peek() {
		if e.Name == name {
			return true, e.IsDir
		}
	}
	if dstPane.Kind.Peek() == PaneLocal {
		if info, err := os.Stat(filepath.Join(dstPane.CurrentPath.Peek(), name)); err == nil {
			return true, info.IsDir()
		}
	}
	return false, false
}

func (c *Controller) submitTransferItem(item pendingTransferItem, rest []pendingTransferItem) (uuid.UUID, error) {
	req := item.req
	if req.Collision == sftp.CollisionAsk {
		exists, dstIsDir := destinationCollisionKind(item.dst, item.name)
		// Folder copied onto an existing folder merges cleanly without prompting (matches Tamio 0.2.21).
		if exists && !(item.isDir && dstIsDir) {
			c.PendingConflict.Set(&TransferConflict{
				FileName:    item.name,
				Destination: req.Destination,
				Remaining:   len(rest),
				req:         req,
				remaining:   rest,
			})
			return uuid.Nil, nil
		}
		// No conflict (or directory merge): enqueue safely.
		if item.isDir && dstIsDir {
			req.Collision = sftp.CollisionReplace
		} else {
			req.Collision = sftp.CollisionKeepBoth
		}
	}

	id, err := c.app.Transfers().Enqueue(req)
	if err != nil {
		c.app.ShowToast(err.Error(), theme.ToneDanger)
		return uuid.Nil, err
	}
	c.QueueOpen.Set(true)
	c.QueueJobs.Set(c.app.Transfers().Snapshot())

	if len(rest) > 0 {
		_, _ = c.submitTransferItem(rest[0], rest[1:])
	}
	return id, nil
}

// ResolveConflict resolves the active PendingConflict with choice (CollisionReplace,
// CollisionKeepBoth, or CollisionSkip) and continues any remaining batch items.
func (c *Controller) ResolveConflict(choice sftp.CollisionPolicy, applyAll bool) {
	cur := c.PendingConflict.Peek()
	if cur == nil {
		return
	}
	c.PendingConflict.Set(nil)

	if choice != sftp.CollisionSkip {
		req := cur.req
		req.Collision = choice
		if _, err := c.app.Transfers().Enqueue(req); err != nil {
			c.app.ShowToast(err.Error(), theme.ToneDanger)
			return
		}
		c.QueueOpen.Set(true)
		c.QueueJobs.Set(c.app.Transfers().Snapshot())
	}

	if len(cur.remaining) == 0 {
		return
	}
	next := make([]pendingTransferItem, len(cur.remaining))
	copy(next, cur.remaining)
	if applyAll {
		for i := range next {
			next[i].req.Collision = choice
		}
	}
	_, _ = c.submitTransferItem(next[0], next[1:])
}

// CancelConflict aborts the conflicting item and any remaining items in the batch.
func (c *Controller) CancelConflict() {
	c.PendingConflict.Set(nil)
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
		ctx, cancel := context.WithTimeout(context.Background(), remoteOpTimeout)
		defer cancel()
		rc, err := c.ensureRemoteClient(ctx, pane, mid)
		if err != nil {
			c.post(func() {
				c.Editor.Loading.Set(false)
				c.Editor.Error.Set(err.Error())
			})
			return
		}
		data, err := rc.ReadTextFile(remotePath, sftp.DefaultMaxEditFileBytes)
		if err != nil {
			if !isFilesystemErr(err) {
				pane.evictRemoteClient(rc)
			}
			c.post(func() {
				c.Editor.Loading.Set(false)
				c.Editor.Error.Set(err.Error())
			})
			return
		}
		text := string(data)
		c.post(func() {
			if !c.Editor.Open.Peek() || c.Editor.FilePath.Peek() != remotePath || c.Editor.MachineID.Peek() != mid {
				return
			}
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
		ctx, cancel := context.WithTimeout(context.Background(), remoteOpTimeout)
		defer cancel()
		rc, err := c.ensureRemoteClient(ctx, pane, mid)
		if err != nil {
			c.post(func() {
				c.Editor.Saving.Set(false)
				c.Editor.Error.Set(err.Error())
			})
			return
		}
		if err := rc.WriteTextFile(filePath, []byte(content)); err != nil {
			if !isFilesystemErr(err) {
				pane.evictRemoteClient(rc)
			}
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

// FileKind returns a concise human-readable file type label matching Tamio's Kind column.
func FileKind(entry sftp.FileEntry) string {
	if entry.IsDir {
		return "Folder"
	}
	if entry.IsSymlink {
		return "Alias"
	}
	lower := strings.ToLower(entry.Name)
	if lower == "dockerfile" || lower == "makefile" {
		return "Code"
	}
	if strings.HasPrefix(lower, "id_rsa") || strings.HasPrefix(lower, "id_ed25519") || strings.HasPrefix(lower, ".env") {
		return "Secret"
	}
	switch strings.ToLower(path.Ext(lower)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".ico", ".heic":
		return "Image"
	case ".zip", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".7z", ".rar", ".zst":
		return "Archive"
	case ".mp4", ".mov", ".mkv", ".avi", ".webm":
		return "Video"
	case ".mp3", ".wav", ".flac", ".m4a", ".ogg", ".aac":
		return "Audio"
	case ".pem", ".key", ".pub", ".crt", ".cer", ".p12", ".pfx", ".env":
		return "Secret"
	case ".go", ".rs", ".py", ".js", ".ts", ".tsx", ".jsx", ".sh", ".bash", ".zsh", ".swift", ".c", ".h", ".cpp", ".java", ".rb", ".php", ".sql":
		return "Code"
	case ".yaml", ".yml", ".json", ".toml", ".ini", ".conf", ".cfg", ".xml", ".html", ".css", ".md", ".txt", ".log", ".csv":
		return "Text"
	default:
		return "File"
	}
}

// FileIcon maps a FileEntry to its vendored Lucide icon name.
func FileIcon(entry sftp.FileEntry) theme.IconName {
	switch FileKind(entry) {
	case "Folder":
		return theme.IconFolder
	case "Alias":
		return theme.IconForward
	case "Image":
		return theme.IconImage
	case "Archive":
		return theme.IconFileArchive
	case "Video":
		return theme.IconFilm
	case "Audio":
		return theme.IconAudioWaveform
	case "Secret":
		return theme.IconLock
	case "Code":
		return theme.IconCodeXML
	case "Text":
		return theme.IconFileText
	default:
		return theme.IconFile
	}
}

// MachineName resolves a friendly label for machineID from app.Machines.
func (c *Controller) MachineName(id uuid.UUID) string {
	if id == uuid.Nil {
		return "No server"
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

// VisibleEntriesFor returns the filtered and sorted entries for pane, subscribing
// to Entries, ShowHidden, Filter, SortBy, and SortAsc.
func (c *Controller) VisibleEntriesFor(pane *PaneState) []sftp.FileEntry {
	base := FilterEntries(pane.Entries.Get(), c.ShowHidden.Get())
	needle := strings.ToLower(strings.TrimSpace(pane.Filter.Get()))
	sortCol := pane.SortBy.Get()
	asc := pane.SortAsc.Get()

	out := make([]sftp.FileEntry, 0, len(base))
	for _, e := range base {
		if needle != "" && !strings.Contains(strings.ToLower(e.Name), needle) {
			continue
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		var less bool
		switch sortCol {
		case SortModified:
			less = out[i].ModTime.Before(out[j].ModTime)
		case SortSize:
			less = out[i].Size < out[j].Size
		case SortKind:
			less = strings.ToLower(FileKind(out[i])) < strings.ToLower(FileKind(out[j]))
		default:
			less = strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		if !asc {
			return !less
		}
		return less
	})
	return out
}

// Machines returns all saved servers from app.Machines reactively.
func (c *Controller) Machines() []domain.Machine {
	if c.app == nil {
		return nil
	}
	return c.app.Machines.Get()
}
