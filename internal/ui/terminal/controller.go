package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	tssh "github.com/delete-cloud/tamio-mygo/internal/ssh"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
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
	HostLabel      string
	PendingSnippet string

	Title         *ui.Signal[string]
	Status        *ui.Signal[SessionStatus]
	StatusMessage *ui.Signal[string]
	CurrentDir    *ui.Signal[string]
	HostKeyPrompt *ui.Signal[*HostKeyPrompt]
	Renderer      *ui.Signal[TerminalRenderer]

	mu         sync.Mutex
	cancelDial context.CancelFunc
	sshCloser  io.Closer
	ptyConn    PTYConn
	renderer   TerminalRenderer
	closed     bool
}

func (t *Tab) setCancel(fn context.CancelFunc) {
	t.mu.Lock()
	if t.cancelDial != nil {
		t.cancelDial()
	}
	t.cancelDial = fn
	t.mu.Unlock()
}

func (t *Tab) closeActiveResources() {
	t.mu.Lock()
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

	Tabs          *ui.Signal[[]*Tab]
	ActiveTabID   *ui.Signal[string]
	SnippetDrawer *ui.Signal[bool]
	SnippetQuery  *ui.Signal[string]
	QuickConnect  *ui.Signal[bool]

	seq    atomic.Uint64
	mu     sync.Mutex
	closed bool
}

// NewController constructs a Terminal page controller bound to app.
func NewController(app *state.AppState, opts ...Option) *Controller {
	c := &Controller{
		app:             app,
		rendererFactory: newPlatformRenderer,
		Tabs:            ui.NewSignalFunc([]*Tab{}, nil),
		ActiveTabID:     ui.NewSignal(""),
		SnippetDrawer:   ui.NewSignal(false),
		SnippetQuery:    ui.NewSignal(""),
		QuickConnect:    ui.NewSignal(false),
	}
	c.dialPTY = c.defaultDialPTY
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// BindUIContext wires background-to-UI signal marshaling to the active MyGo UI context.
func (c *Controller) BindUIContext(ctx *ui.Context) {
	if c.postFn != nil || ctx == nil {
		return
	}
	c.postFn = func(fn func()) {
		ctx.Post(fn)
	}
}

func (c *Controller) post(fn func()) {
	if c.postFn != nil {
		c.postFn(fn)
		return
	}
	fn()
}

func (c *Controller) defaultDialPTY(ctx context.Context, machineID uuid.UUID) (PTYConn, io.Closer, error) {
	if c.app == nil {
		return nil, nil, fmt.Errorf("terminal: app state is nil")
	}
	client, err := c.app.DialMachine(ctx, machineID)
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

// OpenTab creates a new terminal tab for machineID, activates it, and begins connecting.
func (c *Controller) OpenTab(machineID uuid.UUID, snippetCode string) *Tab {
	label := machineID.String()
	initialDir := ""
	if c.app != nil {
		if m, ok := c.app.MachineByID(machineID); ok {
			if m.Name != "" {
				label = m.Name
			} else {
				label = m.RemoteAddress
			}
			initialDir = m.FileTransferLoginPath()
			if snippetCode == "" {
				if sid, hasStartup := m.StartupSnippet(); hasStartup {
					for _, sn := range c.app.Snippets.Peek() {
						if sn.ID == sid {
							snippetCode = sn.Code
							break
						}
					}
				}
			}
		}
	}

	tab := &Tab{
		ID:             fmt.Sprintf("tab-%d", c.seq.Add(1)),
		MachineID:      machineID,
		HostLabel:      label,
		PendingSnippet: snippetCode,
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

	go c.connectTab(tab)
	return tab
}

func (c *Controller) connectTab(tab *Tab) {
	tab.closeActiveResources()
	tab.mu.Lock()
	if tab.closed {
		tab.mu.Unlock()
		return
	}
	dialCtx, cancel := context.WithCancel(context.Background())
	tab.cancelDial = cancel
	tab.mu.Unlock()

	c.post(func() {
		tab.Renderer.Set(nil)
		tab.HostKeyPrompt.Set(nil)
		tab.Status.Set(StatusConnecting)
		tab.StatusMessage.Set("Connecting…")
	})

	ptyConn, sshCloser, err := c.dialPTY(dialCtx, tab.MachineID)
	if err != nil {
		if dialCtx.Err() != nil {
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
			tab.Status.Set(StatusError)
			tab.StatusMessage.Set(err.Error())
		})
		return
	}

	tab.mu.Lock()
	if tab.closed {
		tab.mu.Unlock()
		_ = ptyConn.Close()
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

	rend, err := c.rendererFactory(ptyConn, RendererCallbacks{
		SessionID: tab.ID,
		Prefs:     prefs,
		OnDirChange: func(dir string) {
			c.post(func() { tab.CurrentDir.Set(dir) })
		},
		OnTitle: func(title string) {
			if title != "" {
				c.post(func() { tab.Title.Set(title) })
			}
		},
		OnExit: func(code int) {
			c.post(func() {
				if tab.Status.Peek() != StatusError {
					tab.Status.Set(StatusDisconnected)
					tab.StatusMessage.Set(fmt.Sprintf("Session ended (exit %d)", code))
				}
			})
		},
	})
	if err != nil {
		tab.closeActiveResources()
		c.post(func() {
			tab.Status.Set(StatusError)
			tab.StatusMessage.Set(err.Error())
		})
		return
	}

	tab.mu.Lock()
	if tab.closed {
		tab.mu.Unlock()
		_ = rend.Close()
		tab.closeActiveResources()
		return
	}
	tab.renderer = rend
	pending := tab.PendingSnippet
	tab.PendingSnippet = ""
	tab.mu.Unlock()

	c.post(func() {
		tab.Renderer.Set(rend)
		tab.Status.Set(StatusConnected)
		tab.StatusMessage.Set("Connected")
	})

	if pending != "" {
		_ = tab.SendBytes([]byte(pending + "\n"))
	}
}

// SelectTab switches the active terminal tab.
func (c *Controller) SelectTab(tabID string) {
	c.ActiveTabID.Set(tabID)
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
	if c.app != nil && c.app.Vault() != nil {
		name := domain.KnownHostName(prompt.Host, prompt.Port)
		entry := domain.NewKnownHost(name, prompt.Offered.Line())
		if err := c.app.Vault().UpsertKnownHost(entry); err != nil {
			return err
		}
		c.app.KnownHosts.Set(c.app.Vault().KnownHosts())
	}
	tab.HostKeyPrompt.Set(nil)
	go c.connectTab(tab)
	return nil
}

// CloseTab closes resources for tabID and removes it from the tab strip.
func (c *Controller) CloseTab(tabID string) {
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
	closing.closeActiveResources()
	closing.Renderer.Set(nil)

	next := make([]*Tab, 0, len(tabs)-1)
	next = append(next, tabs[:idx]...)
	next = append(next, tabs[idx+1:]...)
	c.Tabs.Set(next)

	if c.ActiveTabID.Peek() == tabID {
		if len(next) == 0 {
			c.ActiveTabID.Set("")
		} else if idx < len(next) {
			c.ActiveTabID.Set(next[idx].ID)
		} else {
			c.ActiveTabID.Set(next[len(next)-1].ID)
		}
	}
}

// SendSnippet writes snippet code followed by newline into the active tab's PTY.
func (c *Controller) SendSnippet(code string) error {
	tab := c.ActiveTab()
	if tab == nil {
		return fmt.Errorf("terminal: no active tab")
	}
	if err := tab.SendBytes([]byte(code + "\n")); err != nil {
		if c.app != nil {
			c.app.ShowToast(err.Error(), theme.ToneDanger)
		}
		return err
	}
	return nil
}

// OpenSFTPForActiveTab jumps to the Files page rooted at the active tab's OSC 7 directory.
func (c *Controller) OpenSFTPForActiveTab() {
	tab := c.ActiveTab()
	if tab == nil || c.app == nil {
		return
	}
	c.app.OpenSFTPAtPath(tab.MachineID, tab.CurrentDir.Peek())
}

// CloseAll tears down every open terminal tab (called on page unmount).
func (c *Controller) CloseAll() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.mu.Unlock()

	for _, t := range c.Tabs.Peek() {
		t.mu.Lock()
		t.closed = true
		t.mu.Unlock()
		t.closeActiveResources()
	}
}
