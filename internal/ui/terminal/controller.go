package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// SessionStatus tracks the connection lifecycle of a terminal tab.
type SessionStatus string

const (
	StatusConnecting    SessionStatus = "connecting"
	StatusConnected     SessionStatus = "connected"
	StatusDisconnected  SessionStatus = "disconnected"
	StatusHostKeyPrompt SessionStatus = "host_key_prompt"
	StatusError         SessionStatus = "error"
)

// StatusTone maps SessionStatus to a semantic theme.Tone for status indicators.
func StatusTone(st SessionStatus) theme.Tone {
	switch st {
	case StatusConnected:
		return theme.ToneOK
	case StatusConnecting:
		return theme.ToneAccent
	case StatusHostKeyPrompt:
		return theme.ToneWarn
	case StatusError:
		return theme.ToneDanger
	default:
		return theme.ToneNeutral
	}
}

// HostKeyPrompt captures strict TOFU host-key verification details for UI display.
type HostKeyPrompt struct {
	Host     string
	Port     int
	Mismatch bool
	Saved    *domain.HostKey
	Offered  domain.HostKey
	Message  string
}

// DialPTYFunc opens a remote PTY connection and optional underlying closer (SSH client).
type DialPTYFunc func(ctx context.Context, machineID uuid.UUID) (PTYConn, io.Closer, error)

// Tab represents one interactive SSH terminal tab.
type Tab struct {
	ID             string
	MachineID      uuid.UUID
	IsLocal        bool
	HostLabel      string
	PendingSnippet string
	// Captured from the vault at tab creation. A UUID alone can be
	// reassigned to a different host while a command is waiting.
	machine domain.Machine

	Title         *ui.Signal[string]
	Status        *ui.Signal[SessionStatus]
	StatusMessage *ui.Signal[string]
	hasConnected  bool // UI thread. Survives viewport changes during reconnect.
	CurrentDir    *ui.Signal[string]
	HostKeyPrompt *ui.Signal[*HostKeyPrompt]
	Renderer      *ui.Signal[TerminalRenderer]

	mu         sync.Mutex
	dialSeq    uint64
	cancelDial context.CancelFunc
	sshCloser  io.Closer
	ptyConn    PTYConn
	renderer   TerminalRenderer
	closed     bool
}

func (t *Tab) closeActiveResources(seq uint64) {
	t.mu.Lock()
	if seq != 0 && t.dialSeq != seq {
		t.mu.Unlock()
		return
	}
	cancel := t.cancelDial
	t.cancelDial = nil
	rend := t.renderer
	t.renderer = nil
	pty := t.ptyConn
	t.ptyConn = nil
	sshCl := t.sshCloser
	t.sshCloser = nil
	t.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if rend != nil {
		_ = rend.Close()
	}
	if pty != nil {
		_ = pty.Close()
	}
	if sshCl != nil {
		_ = sshCl.Close()
	}
}

// SendBytes writes raw terminal bytes to the active renderer/PTY.
func (t *Tab) SendBytes(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	t.mu.Lock()
	rend := t.renderer
	pty := t.ptyConn
	t.mu.Unlock()

	if rend != nil {
		return rend.Write(data)
	}
	if pty != nil {
		_, err := pty.Write(data)
		return err
	}
	return fmt.Errorf("terminal: tab %s is not connected", t.ID)
}

// Option customizes a Controller (primarily for headless tests).
type Option func(*Controller)

// WithRendererFactory overrides the platform terminal renderer constructor.
func WithRendererFactory(fn RendererFactory) Option {
	return func(c *Controller) {
		if fn != nil {
			c.rendererFactory = fn
		}
	}
}

// WithDialPTY overrides how tabs establish an SSH PTY connection.
func WithDialPTY(fn DialPTYFunc) Option {
	return func(c *Controller) {
		if fn != nil {
			c.dialPTY = fn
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

// Controller manages multi-tab terminal sessions, TOFU prompts, snippet drawer,
// and OSC 7 SFTP sync for the Terminal workspace.
type Controller struct {
	app             *state.AppState
	rendererFactory RendererFactory
	dialPTY         DialPTYFunc
	postFn          func(func())
	retryDelay      time.Duration

	DirectoryReports *ui.Signal[map[uuid.UUID]DirectoryReport]

	Tabs              *ui.Signal[[]*Tab]
	ActiveTabID       *ui.Signal[string]
	PendingCloseTabID *ui.Signal[string]
	SnippetDrawer     *ui.Signal[bool]
	SnippetQuery      *ui.Signal[string]
	QuickConnect      *ui.Signal[bool]

	SnippetEditor        *ui.Signal[*SnippetEditorDraft]
	SnippetDeleteConfirm *ui.Signal[*theme.Confirm]
	BatchRun             *ui.Signal[*BatchRunDraft]
	FindBarOpen          *ui.Signal[bool]
	FindQuery            *ui.Signal[string]
	FindStatus           *ui.Signal[TerminalSearchStatus]

	seq               atomic.Uint64
	mu                sync.Mutex
	closed            bool
	offMachineDeleted func()
	pendingCloseAfter func()
}

// NewController constructs a Terminal page controller bound to app.
func NewController(app *state.AppState, opts ...Option) *Controller {
	c := &Controller{
		app:                  app,
		rendererFactory:      newPlatformRenderer,
		retryDelay:           10 * time.Second,
		DirectoryReports:     ui.NewSignalFunc(map[uuid.UUID]DirectoryReport{}, nil),
		Tabs:                 ui.NewSignalFunc([]*Tab{}, nil),
		ActiveTabID:          ui.NewSignal(""),
		PendingCloseTabID:    ui.NewSignal(""),
		SnippetDrawer:        ui.NewSignal(false),
		SnippetQuery:         ui.NewSignal(""),
		QuickConnect:         ui.NewSignal(false),
		SnippetEditor:        ui.NewSignal[*SnippetEditorDraft](nil),
		SnippetDeleteConfirm: ui.NewSignal[*theme.Confirm](nil),
		BatchRun:             ui.NewSignal[*BatchRunDraft](nil),
		FindBarOpen:          ui.NewSignal(false),
		FindQuery:            ui.NewSignal(""),
		FindStatus:           ui.NewSignal(TerminalSearchStatus{}),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	if c.app != nil {
		c.offMachineDeleted = c.app.OnMachineDeleted(c.CloseTabsForMachine)
	}
	return c
}

// BindUIContext wires background-to-UI signal marshaling to the active MyGo UI context.
func (c *Controller) BindUIContext(ctx *ui.Context) {
	if ctx == nil {
		return
	}
	c.mu.Lock()
	if c.postFn == nil {
		c.postFn = func(fn func()) {
			ctx.Post(fn)
		}
	}
	c.mu.Unlock()
}

func (c *Controller) post(fn func()) {
	c.mu.Lock()
	p := c.postFn
	c.mu.Unlock()
	if p != nil {
		p(fn)
		return
	}
	fn()
}

func (c *Controller) defaultDialPTY(ctx context.Context, machine domain.Machine, automatic bool) (PTYConn, io.Closer, error) {
	if c.app == nil {
		return nil, nil, fmt.Errorf("terminal: app state is nil")
	}
	client, err := c.app.DialTerminalSnapshot(ctx, machine, automatic)
	if err != nil {
		return nil, nil, err
	}
	pty, err := client.OpenPTY(ctx, tssh.PTYOptions{
		Term: "xterm-256color",
		Cols: 80,
		Rows: 24,
	})
	if err != nil {
		_ = client.Close()
		return nil, nil, err
	}
	return pty, client, nil
}

// OpenLocalTab opens a new native local shell terminal tab (desktop only).
func (c *Controller) OpenLocalTab() *Tab {
	label := "Local Terminal"
	if c.app != nil && c.app.Locale.Peek() == "zh-CN" {
		label = "本地终端"
	}
	tab := &Tab{
		ID:            fmt.Sprintf("tab-%d", c.seq.Add(1)),
		MachineID:     uuid.Nil,
		IsLocal:       true,
		HostLabel:     label,
		Title:         ui.NewSignal(label),
		Status:        ui.NewSignal(StatusConnecting),
		StatusMessage: ui.NewSignal("Starting local shell…"),
		CurrentDir:    ui.NewSignal(""),
		HostKeyPrompt: ui.NewSignal[*HostKeyPrompt](nil),
		Renderer:      ui.NewSignal[TerminalRenderer](nil),
	}

	cur := append([]*Tab(nil), c.Tabs.Peek()...)
	cur = append(cur, tab)
	c.Tabs.Set(cur)
	c.ActiveTabID.Set(tab.ID)
	c.QuickConnect.Set(false)

	if c.app != nil {
		c.app.SetActiveSessionMachine(nil)
	}

	go c.connectTab(tab)
	return tab
}

// OpenTab creates a new terminal tab for machineID, activates it, and begins connecting.
func (c *Controller) OpenTab(machineID uuid.UUID, snippetCode string) *Tab {
	return c.OpenOrFocusTab(machineID, snippetCode, false)
}

// OpenOrFocusTab opens a terminal tab for machineID, or selects an already-open tab
// for machineID when reuseExisting is true and snippetCode is empty.
func (c *Controller) OpenOrFocusTab(machineID uuid.UUID, snippetCode string, reuseExisting bool) *Tab {
	m := domain.Machine{ID: machineID}
	if c.app != nil {
		var ok bool
		m, ok = c.app.MachineByID(machineID)
		if !ok {
			return nil
		}
	}
	return c.openTarget(m, snippetCode, reuseExisting)
}

// OpenRequest must not re-resolve a queued command against a new host.
func (c *Controller) OpenRequest(req state.TerminalRequest) *Tab {
	if req.Local {
		return c.OpenLocalTab()
	}
	return c.openTarget(req.Target(), req.SnippetCode, req.ReuseExisting)
}

func (c *Controller) openTarget(machine domain.Machine, snippetCode string, reuseExisting bool) *Tab {
	machineID := machine.ID
	if c.app != nil && !c.app.MatchesMachine(machine) {
		return nil
	}
	if reuseExisting && snippetCode == "" && machineID != uuid.Nil {
		for _, existing := range c.Tabs.Peek() {
			if existing.MachineID == machineID && c.matchesTarget(existing) {
				c.SelectTab(existing.ID)
				return existing
			}
		}
	}
	label := machineID.String()
	initialDir := ""
	startup := ""
	if c.app != nil {
		m := machine
		if report, ok := c.DirectoryReports.Peek()[machineID]; ok && !c.IsCurrentDirectory(machineID, report) {
			c.forgetDirectory(machineID)
		}
		if m.Name != "" {
			label = m.Name
		} else {
			label = m.RemoteAddress
		}
		initialDir = m.FileTransferLoginPath()
		if sid, hasStartup := m.StartupSnippet(); hasStartup {
			for _, sn := range c.app.Snippets.Peek() {
				if sn.ID == sid {
					startup = sn.Code
					break
				}
			}
		}
	}

	tab := &Tab{
		ID:             fmt.Sprintf("tab-%d", c.seq.Add(1)),
		MachineID:      machineID,
		machine:        machine,
		HostLabel:      label,
		PendingSnippet: shellInput(startup, snippetCode),
		Title:          ui.NewSignal(label),
		Status:         ui.NewSignal(StatusConnecting),
		StatusMessage:  ui.NewSignal("Connecting…"),
		CurrentDir:     ui.NewSignal(initialDir),
		HostKeyPrompt:  ui.NewSignal[*HostKeyPrompt](nil),
		Renderer:       ui.NewSignal[TerminalRenderer](nil),
	}

	cur := append([]*Tab(nil), c.Tabs.Peek()...)
	cur = append(cur, tab)
	c.Tabs.Set(cur)
	c.ActiveTabID.Set(tab.ID)
	c.QuickConnect.Set(false)

	if c.app != nil && machineID != uuid.Nil {
		mid := machineID
		c.app.SetActiveSessionMachine(&mid)
	}

	go c.connectTab(tab)
	return tab
}

func (c *Controller) connectTab(tab *Tab) {
	c.connect(tab, 0, 0)
}

func (c *Controller) connect(tab *Tab, previousSeq uint64, attempt int) {
	tab.mu.Lock()
	// A manual reconnect or a close wins even if the timer just fired.
	if tab.closed || (attempt > 0 && tab.dialSeq != previousSeq) {
		tab.mu.Unlock()
		return
	}
	tab.dialSeq++
	mySeq := tab.dialSeq
	prevCancel := tab.cancelDial
	prevRend := tab.renderer
	prevPTY := tab.ptyConn
	prevSSH := tab.sshCloser
	tab.renderer = nil
	tab.ptyConn = nil
	tab.sshCloser = nil
	dialCtx, cancel := context.WithCancel(context.Background())
	tab.cancelDial = cancel
	tab.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if prevRend != nil {
		_ = prevRend.Close()
	}
	if prevPTY != nil {
		_ = prevPTY.Close()
	}
	if prevSSH != nil {
		_ = prevSSH.Close()
	}

	isCurrent := func() bool {
		tab.mu.Lock()
		ok := !tab.closed && tab.dialSeq == mySeq
		tab.mu.Unlock()
		return ok
	}

	c.post(func() {
		if !isCurrent() {
			return
		}
		if mySeq > 1 && !tab.IsLocal {
			c.forgetTabDirectory(tab)
			tab.CurrentDir.Set(tab.machine.FileTransferLoginPath())
		}
		tab.Renderer.Set(nil)
		tab.HostKeyPrompt.Set(nil)
		tab.Status.Set(StatusConnecting)
		tab.StatusMessage.Set("Connecting…")
	})

	var (
		ptyConn   PTYConn
		sshCloser io.Closer
		err       error
	)
	if !tab.IsLocal {
		if c.dialPTY != nil {
			if !c.matchesTarget(tab) {
				err = errTargetChanged
			} else {
				ptyConn, sshCloser, err = c.dialPTY(dialCtx, tab.MachineID)
			}
		} else {
			ptyConn, sshCloser, err = c.defaultDialPTY(dialCtx, tab.machine, attempt > 0)
		}
		if err == nil && !c.matchesTarget(tab) {
			if ptyConn != nil {
				_ = ptyConn.Close()
			}
			if sshCloser != nil {
				_ = sshCloser.Close()
			}
			err = errTargetChanged
		}
		if err != nil {
			if dialCtx.Err() != nil || !isCurrent() {
				return
			}
			var hkErr *tssh.HostKeyError
			if errors.As(err, &hkErr) {
				mismatch := errors.Is(err, tssh.ErrHostKeyMismatch)
				prompt := &HostKeyPrompt{
					Host:     hkErr.Host,
					Port:     hkErr.Port,
					Mismatch: mismatch,
					Saved:    hkErr.Saved,
					Offered:  hkErr.Offered,
					Message:  hkErr.Error(),
				}
				c.post(func() {
					if !isCurrent() {
						return
					}
					tab.HostKeyPrompt.Set(prompt)
					tab.Status.Set(StatusHostKeyPrompt)
					if mismatch {
						tab.StatusMessage.Set("Host key mismatch — connection refused")
					} else {
						tab.StatusMessage.Set("Verify server host key fingerprint")
					}
				})
				return
			}
			c.post(func() {
				if !isCurrent() {
					return
				}
				tab.Status.Set(StatusError)
				tab.StatusMessage.Set(c.retryMessage(dialCtx, tab, mySeq, attempt, err))
			})
			return
		}
	}

	tab.mu.Lock()
	if tab.closed || tab.dialSeq != mySeq {
		tab.mu.Unlock()
		if ptyConn != nil {
			_ = ptyConn.Close()
		}
		if sshCloser != nil {
			_ = sshCloser.Close()
		}
		return
	}
	tab.ptyConn = ptyConn
	tab.sshCloser = sshCloser
	tab.mu.Unlock()

	var prefs domain.Preferences
	if c.app != nil {
		prefs = c.app.Preferences.Peek()
	}

	// Renderers report EOF (often code 0) for both a clean exit and a
	// broken connection. SSH's exit status distinguishes the two.
	waiter, hasWait := ptyConn.(interface{ Wait() error })
	// The mobile WebView bridge routes input by renderer session ID. Late
	// messages or cleanup from an old page must not target its replacement.
	sessionID := tab.ID
	if mySeq > 1 {
		sessionID = fmt.Sprintf("%s.%d", tab.ID, mySeq)
	}
	rend, err := c.rendererFactory(ptyConn, RendererCallbacks{
		SessionID: sessionID,
		Local:     tab.IsLocal,
		Prefs:     prefs,
		PostFn:    c.post,
		OnDirChange: func(dir string) {
			if !isCurrent() {
				return
			}
			c.post(func() {
				c.reportSessionDirectory(tab, mySeq, dir)
			})
		},
		OnTitle: func(title string) {
			if title != "" && isCurrent() {
				c.post(func() {
					if isCurrent() {
						tab.Title.Set(title)
					}
				})
			}
		},
		OnExit: func(code int) {
			if hasWait || !isCurrent() {
				return
			}
			c.post(func() {
				if isCurrent() && tab.Status.Peek() != StatusError {
					tab.Status.Set(StatusDisconnected)
					tab.StatusMessage.Set(fmt.Sprintf("Session ended (exit %d)", code))
				}
			})
		},
		OnZoom: func(steps int, reset bool) {
			c.post(func() {
				if isCurrent() {
					c.handleZoom(steps, reset)
				}
			})
		},
		OnSearch: func(st TerminalSearchStatus) {
			c.post(func() {
				if isCurrent() {
					c.FindStatus.Set(st)
				}
			})
		},
		ContextMenu: func(m *ui.Menu) {
			c.buildTerminalContextMenu(m, tab)
		},
	})
	// Renderer initialization can block. Check again before publishing it
	// and sending the hook, startup snippet or initial command.
	if err == nil && !c.matchesTarget(tab) {
		_ = rend.Close()
		err = errTargetChanged
	}
	if err != nil {
		if isCurrent() {
			tab.closeActiveResources(mySeq)
			c.post(func() {
				if isCurrent() {
					tab.Status.Set(StatusError)
					tab.StatusMessage.Set(err.Error())
				}
			})
		} else {
			if ptyConn != nil {
				_ = ptyConn.Close()
			}
			if sshCloser != nil {
				_ = sshCloser.Close()
			}
		}
		return
	}

	tab.mu.Lock()
	if tab.closed || tab.dialSeq != mySeq {
		tab.mu.Unlock()
		_ = rend.Close()
		if ptyConn != nil {
			_ = ptyConn.Close()
		}
		if sshCloser != nil {
			_ = sshCloser.Close()
		}
		return
	}
	tab.renderer = rend
	// Snippets may have side effects. Consume once, even if the connection
	// drops mid-write. The session-scoped hook is safe to repeat.
	pending := tab.PendingSnippet
	tab.PendingSnippet = ""
	tab.mu.Unlock()

	if tab.machine.ShellIntegration() {
		pending = shellInput(shellDirectoryHook) + pending
	}
	if pending != "" && isCurrent() {
		// Address this renderer directly, never a newer connection on this tab.
		_ = rend.Write([]byte(pending))
	}
	c.post(func() {
		if !isCurrent() {
			return
		}
		tab.Renderer.Set(rend)
		tab.hasConnected = true
		tab.Status.Set(StatusConnected)
		tab.StatusMessage.Set("Connected")
	})

	if hasWait {
		go func() {
			exitErr := waiter.Wait()
			c.post(func() {
				if !isCurrent() || dialCtx.Err() != nil {
					return
				}
				tab.Status.Set(StatusDisconnected)
				if exitErr == nil {
					tab.StatusMessage.Set("Session ended (exit 0)")
					return
				}
				// A successful connection resets the retry budget.
				tab.StatusMessage.Set(c.retryMessage(dialCtx, tab, mySeq, 0, exitErr))
			})
		}()
	}
}

// SelectTab switches the active terminal tab and updates AppState's active session server.
func (c *Controller) SelectTab(tabID string) {
	c.ActiveTabID.Set(tabID)
	if c.app == nil {
		return
	}
	tab := c.FindTab(tabID)
	if tab != nil && !tab.IsLocal && tab.MachineID != uuid.Nil {
		mid := tab.MachineID
		c.app.SetActiveSessionMachine(&mid)
		return
	}
	c.app.SetActiveSessionMachine(nil)
}

// FindTab returns the tab matching tabID, if open.
func (c *Controller) FindTab(tabID string) *Tab {
	for _, t := range c.Tabs.Peek() {
		if t.ID == tabID {
			return t
		}
	}
	return nil
}

// ActiveTab returns the currently selected tab, or nil when no tabs are open.
func (c *Controller) ActiveTab() *Tab {
	return c.FindTab(c.ActiveTabID.Peek())
}

// DuplicateActiveTab opens another terminal session on the active tab's server
// (or another local shell tab when the active tab is local).
func (c *Controller) DuplicateActiveTab() *Tab {
	return c.DuplicateTab(c.ActiveTab())
}

// DuplicateTab opens an independent session on the same server (reuseExisting=false).
func (c *Controller) DuplicateTab(tab *Tab) *Tab {
	if tab == nil {
		return nil
	}
	if tab.IsLocal {
		if c.app != nil {
			c.app.Navigate(state.RouteTerminal)
		}
		return c.OpenLocalTab()
	}
	if tab.MachineID == uuid.Nil {
		return nil
	}
	if c.app != nil {
		m, ok := c.app.MachineByID(tab.MachineID)
		if !ok {
			return nil
		}
		c.app.Navigate(state.RouteTerminal)
		c.app.OpenTerminalSnapshot(m, "", false)
		return tab
	}
	return c.OpenTab(tab.MachineID, "")
}

// ReconnectTab restarts the SSH connection for tabID.
func (c *Controller) ReconnectTab(tabID string) {
	tab := c.FindTab(tabID)
	if tab == nil {
		return
	}
	go c.connectTab(tab)
}

// TrustUnknownAndReconnect saves an unseen host key (STRICTLY refusing mismatch prompts)
// and reconnects tabID.
func (c *Controller) TrustUnknownAndReconnect(tabID string) error {
	tab := c.FindTab(tabID)
	if tab == nil {
		return fmt.Errorf("terminal: tab %s not found", tabID)
	}
	prompt := tab.HostKeyPrompt.Peek()
	if prompt == nil {
		return fmt.Errorf("terminal: no host key prompt pending for tab %s", tabID)
	}
	if prompt.Mismatch {
		return fmt.Errorf("terminal: refusing to auto-trust mismatched host key for %s:%d", prompt.Host, prompt.Port)
	}
	if !c.matchesTarget(tab) {
		return errTargetChanged
	}
	if c.app != nil {
		if err := c.app.TrustHostKey(prompt.Host, prompt.Port, prompt.Offered.Line()); err != nil {
			return err
		}
	}
	tab.HostKeyPrompt.Set(nil)
	go c.connectTab(tab)
	return nil
}

// RequestCloseTab closes tabID immediately unless it is actively connected and
// session close confirmation is enabled in Preferences, in which case it raises
// PendingCloseTabID for the confirmation sheet.
func (c *Controller) RequestCloseTab(tabID string) {
	c.RequestCloseTabThen(tabID, nil)
}

// RequestCloseTabThen behaves like RequestCloseTab, and runs onClosed once the
// tab is actually closed (immediately if no confirmation is needed, or after the
// user confirms). Canceling the prompt discards onClosed.
func (c *Controller) RequestCloseTabThen(tabID string, onClosed func()) {
	tab := c.FindTab(tabID)
	if tab == nil {
		return
	}
	needsConfirm := c.app != nil &&
		!c.app.Preferences.Peek().DisableConfirmation &&
		tab.Status.Peek() == StatusConnected
	if needsConfirm {
		c.mu.Lock()
		c.pendingCloseAfter = onClosed
		c.mu.Unlock()
		c.PendingCloseTabID.Set(tabID)
		return
	}
	c.CloseTab(tabID)
	if onClosed != nil {
		onClosed()
	}
}

// ConfirmCloseTab closes the tab awaiting confirmation, clears the prompt, and
// executes any registered continuation callback.
func (c *Controller) ConfirmCloseTab() {
	id := c.PendingCloseTabID.Peek()
	c.mu.Lock()
	after := c.pendingCloseAfter
	c.pendingCloseAfter = nil
	c.mu.Unlock()
	c.PendingCloseTabID.Set("")
	if id != "" {
		c.CloseTab(id)
		if after != nil {
			after()
		}
	}
}

// CancelCloseTab dismisses the session close confirmation prompt without closing.
func (c *Controller) CancelCloseTab() {
	c.mu.Lock()
	c.pendingCloseAfter = nil
	c.mu.Unlock()
	c.PendingCloseTabID.Set("")
}

// CloseTab closes resources for tabID and removes it from the open session list.
func (c *Controller) CloseTab(tabID string) {
	if c.PendingCloseTabID.Peek() == tabID {
		c.mu.Lock()
		c.pendingCloseAfter = nil
		c.mu.Unlock()
		c.PendingCloseTabID.Set("")
	}
	tabs := c.Tabs.Peek()
	idx := -1
	var closing *Tab
	for i, t := range tabs {
		if t.ID == tabID {
			idx = i
			closing = t
			break
		}
	}
	if closing == nil {
		return
	}

	closing.mu.Lock()
	closing.closed = true
	closing.mu.Unlock()
	if c.FindBarOpen.Peek() && c.ActiveTabID.Peek() == tabID {
		c.CloseFindBar()
	}
	closing.closeActiveResources(0)
	closing.Renderer.Set(nil)

	next := make([]*Tab, 0, len(tabs)-1)
	next = append(next, tabs[:idx]...)
	next = append(next, tabs[idx+1:]...)
	c.forgetTabDirectory(closing)
	c.Tabs.Set(next)

	if c.ActiveTabID.Peek() == tabID {
		nextID := ""
		if len(next) > 0 {
			nextID = next[min(idx, len(next)-1)].ID
		}
		// A sidebar close can target a background terminal. Publishing its
		// successor as the active machine would remount the foreground tool.
		if c.app != nil && c.app.ActiveRoute.Peek() != state.RouteTerminal {
			c.ActiveTabID.Set(nextID)
		} else {
			c.SelectTab(nextID)
		}
	}
}

// SendSnippet writes snippet code to the active tab using Tamio's run encoding
// (trimmed, CR line breaks, trailing CR).
func (c *Controller) SendSnippet(code string) error {
	b := encodeSnippetInput(code, true)
	if len(b) == 0 {
		return nil
	}
	return c.sendEncodedSnippet(b)
}

// InsertSnippet writes snippet code without running it (no trailing CR).
func (c *Controller) InsertSnippet(code string) error {
	b := encodeSnippetInput(code, false)
	if len(b) == 0 {
		return nil
	}
	return c.sendEncodedSnippet(b)
}

func (c *Controller) sendEncodedSnippet(b []byte) error {
	tab := c.ActiveTab()
	if tab == nil {
		return fmt.Errorf("terminal: no active tab")
	}
	if err := tab.SendBytes(b); err != nil {
		if c.app != nil {
			c.app.ShowToast(err.Error(), theme.ToneDanger)
		}
		return err
	}
	return nil
}

// AdjustFontSize steps the persisted terminal font size within [8, 48] and applies
// it to any active terminal renderer that implements FontSizeSetter.
func (c *Controller) AdjustFontSize(delta int) {
	c.handleZoom(delta, false)
}

// ResetFontSize restores the default 13pt terminal font size.
func (c *Controller) ResetFontSize() {
	c.handleZoom(0, true)
}

// handleZoom implements Tamio's zoom clamp [8, 48] with Reset returning to 13.
func (c *Controller) handleZoom(steps int, reset bool) {
	if c.app == nil {
		return
	}
	cur := c.app.Preferences.Peek().TerminalFontSize
	if cur <= 0 {
		cur = 13
	}
	next := 13
	if !reset {
		next = cur + steps
	}
	if next < 8 {
		next = 8
	}
	if next > 48 {
		next = 48
	}
	if next == cur {
		return
	}
	if err := c.app.UpdatePreferences(func(p *domain.Preferences) {
		p.TerminalFontSize = next
	}); err != nil {
		c.app.ShowToast(err.Error(), theme.ToneDanger)
		return
	}
	c.ApplyFontSize(next)
}

// ApplyFontSize propagates size to all open terminal renderers supporting FontSizeSetter.
func (c *Controller) ApplyFontSize(size int) {
	if size < 8 || size > 48 {
		return
	}
	for _, tab := range c.Tabs.Peek() {
		tab.mu.Lock()
		rend := tab.renderer
		tab.mu.Unlock()
		if fs, ok := rend.(FontSizeSetter); ok {
			fs.SetFontSize(float32(size))
		}
	}
}

// ApplyPreferences pushes live terminal preference changes (font size, color
// theme, copy-on-select) to every open renderer.
func (c *Controller) ApplyPreferences(prefs domain.Preferences) {
	for _, tab := range c.Tabs.Peek() {
		tab.mu.Lock()
		rend := tab.renderer
		tab.mu.Unlock()
		if pa, ok := rend.(PreferencesApplier); ok {
			pa.ApplyPreferences(prefs)
		} else if fs, ok := rend.(FontSizeSetter); ok && prefs.TerminalFontSize >= 8 && prefs.TerminalFontSize <= 48 {
			fs.SetFontSize(float32(prefs.TerminalFontSize))
		}
	}
}

// OpenSFTPForActiveTab jumps to the Files page rooted at the active tab's OSC 7 directory.
func (c *Controller) OpenSFTPForActiveTab() {
	tab := c.ActiveTab()
	if tab == nil || tab.IsLocal || tab.MachineID == uuid.Nil || c.app == nil {
		return
	}
	if !c.matchesTarget(tab) {
		c.forgetTabDirectory(tab)
		c.app.ShowToast(errTargetChanged.Error(), theme.ToneWarn)
		return
	}
	c.app.OpenSFTPSnapshot(tab.machine, tab.CurrentDir.Peek(), false)
}

// CloseTabsForMachine closes every open remote terminal tab targeting machineID.
func (c *Controller) CloseTabsForMachine(machineID uuid.UUID) {
	if machineID == uuid.Nil {
		return
	}
	c.post(func() {
		c.forgetDirectory(machineID)
		var toClose []string
		for _, tab := range c.Tabs.Peek() {
			if !tab.IsLocal && tab.MachineID == machineID {
				toClose = append(toClose, tab.ID)
			}
		}
		for _, id := range toClose {
			c.CloseTab(id)
		}
	})
}

// CloseAll tears down every open terminal tab (called on page unmount).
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
	for _, t := range c.Tabs.Peek() {
		t.mu.Lock()
		t.closed = true
		t.mu.Unlock()
		t.closeActiveResources(0)
	}
	c.DirectoryReports.Set(map[uuid.UUID]DirectoryReport{})
}
