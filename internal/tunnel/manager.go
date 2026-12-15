package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	tssh "github.com/delete-cloud/tamio-mygo/internal/ssh"
)

const (
	// AttachmentKeyBindHost optionally overrides the bind interface (defaults to 127.0.0.1).
	AttachmentKeyBindHost = "bind.host"
	defaultBindHost       = "127.0.0.1"
)

var (
	// ErrAlreadyRunning is returned when Start is called for a forward ID that is already active.
	ErrAlreadyRunning = errors.New("tunnel: port forward already running")
	// ErrNotRunning is returned when Stop is called for an unknown or inactive forward ID.
	ErrNotRunning = errors.New("tunnel: port forward not running")
)

// TunnelState represents the lifecycle state of a managed SSH port forward.
type TunnelState string

const (
	StateStarting TunnelState = "starting"
	StateActive   TunnelState = "active"
	StateStopping TunnelState = "stopping"
	StateStopped  TunnelState = "stopped"
	StateError    TunnelState = "error"
)

// TunnelStatus is an immutable snapshot of a port forward's runtime state.
type TunnelStatus struct {
	ID          uuid.UUID          `json:"id"`
	Forward     domain.PortForward `json:"forward"`
	State       TunnelState        `json:"state"`
	ListenAddr  string             `json:"listenAddr,omitempty"`
	ActiveConns int64              `json:"activeConns"`
	TotalConns  int64              `json:"totalConns"`
	BytesIn     int64              `json:"bytesIn"`
	BytesOut    int64              `json:"bytesOut"`
	Error       string             `json:"error,omitempty"`
	StartedAt   time.Time          `json:"startedAt,omitempty"`
}

// SSHDialer establishes a dedicated SSH client for a port-forwarding rule's machine.
type SSHDialer func(ctx context.Context, machineID uuid.UUID) (*tssh.Client, error)

type activeTunnel struct {
	id         uuid.UUID
	forward    domain.PortForward
	listenAddr string
	startedAt  time.Time

	sshClient *tssh.Client
	listener  net.Listener
	cancel    context.CancelFunc

	activeConns atomic.Int64
	totalConns  atomic.Int64
	bytesIn     atomic.Int64
	bytesOut    atomic.Int64

	mu       sync.Mutex
	state    TunnelState
	lastErr  string
	closed   bool
	conns    map[net.Conn]struct{}
	stopOnce sync.Once
	doneCh   chan struct{}
}

func (t *activeTunnel) snapshot() TunnelStatus {
	t.mu.Lock()
	state := t.state
	lastErr := t.lastErr
	listenAddr := t.listenAddr
	startedAt := t.startedAt
	t.mu.Unlock()
	return TunnelStatus{
		ID:          t.id,
		Forward:     t.forward,
		State:       state,
		ListenAddr:  listenAddr,
		ActiveConns: t.activeConns.Load(),
		TotalConns:  t.totalConns.Load(),
		BytesIn:     t.bytesIn.Load(),
		BytesOut:    t.bytesOut.Load(),
		Error:       lastErr,
		StartedAt:   startedAt,
	}
}

func (t *activeTunnel) trackConn(c net.Conn) bool {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		_ = c.Close()
		return false
	}
	t.conns[c] = struct{}{}
	t.mu.Unlock()
	return true
}

func (t *activeTunnel) untrackConn(c net.Conn) {
	t.mu.Lock()
	delete(t.conns, c)
	t.mu.Unlock()
}

func (t *activeTunnel) closeAllConns() {
	t.mu.Lock()
	t.closed = true
	conns := make([]net.Conn, 0, len(t.conns))
	for c := range t.conns {
		conns = append(conns, c)
	}
	clear(t.conns)
	t.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func (t *activeTunnel) cancelAndAbortTransport() {
	t.cancel()
	t.mu.Lock()
	sshClient := t.sshClient
	t.mu.Unlock()
	if sshClient != nil {
		_ = sshClient.Close()
	}
}

func validateBindHost(raw string) (string, error) {
	host := strings.TrimSpace(raw)
	if host == "" {
		return defaultBindHost, nil
	}
	if strings.EqualFold(host, "localhost") {
		return "localhost", nil
	}
	if ip := net.ParseIP(host); ip != nil {
		return host, nil
	}
	return "", fmt.Errorf("tunnel: invalid bind host %q (must be localhost or IP address)", raw)
}

// Manager manages the lifecycle of Local (-L) and Remote (-R) SSH port forwards.
type Manager struct {
	dialer SSHDialer

	mu       sync.Mutex
	tunnels  map[uuid.UUID]*activeTunnel
	history  map[uuid.UUID]TunnelStatus
	onChange func(TunnelStatus)
}

// NewManager creates a Manager using dialer to open SSH connections for forwards.
func NewManager(dialer SSHDialer) (*Manager, error) {
	if dialer == nil {
		return nil, fmt.Errorf("tunnel: ssh dialer must not be nil")
	}
	return &Manager{
		dialer:  dialer,
		tunnels: make(map[uuid.UUID]*activeTunnel),
		history: make(map[uuid.UUID]TunnelStatus),
	}, nil
}

// SetOnStatusChange registers a callback invoked whenever a tunnel changes state.
func (m *Manager) SetOnStatusChange(fn func(TunnelStatus)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onChange = fn
}

func (m *Manager) notify(st TunnelStatus) {
	m.mu.Lock()
	m.history[st.ID] = st
	cb := m.onChange
	m.mu.Unlock()
	if cb != nil {
		cb(st)
	}
}

// Start validates pf, establishes the SSH connection and listener (-L or -R),
// and begins forwarding connections until Stop(pf.ID), StopAll(), or ctx cancellation.
func (m *Manager) Start(ctx context.Context, pf domain.PortForward) error {
	if err := pf.Validate(); err != nil {
		return fmt.Errorf("tunnel: invalid port forward: %w", err)
	}
	bindHost, err := validateBindHost(pf.Attachment[AttachmentKeyBindHost])
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	m.mu.Lock()
	if _, exists := m.tunnels[pf.ID]; exists {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrAlreadyRunning, pf.ID)
	}
	// Reserve the slot immediately so concurrent Start calls for the same ID fail fast.
	tunCtx, cancel := context.WithCancel(ctx)
	tun := &activeTunnel{
		id:      pf.ID,
		forward: pf.SyncContent(),
		cancel:  cancel,
		state:   StateStarting,
		conns:   make(map[net.Conn]struct{}),
		doneCh:  make(chan struct{}),
	}
	m.tunnels[pf.ID] = tun
	m.mu.Unlock()
	m.notify(tun.snapshot())

	cleanupReservation := func(startErr error) error {
		wasCancelled := tunCtx.Err() != nil
		cancel()
		tun.mu.Lock()
		if wasCancelled {
			tun.state = StateStopped
			tun.lastErr = ""
		} else {
			tun.state = StateError
			tun.lastErr = startErr.Error()
		}
		tun.mu.Unlock()
		snap := tun.snapshot()
		m.mu.Lock()
		delete(m.tunnels, pf.ID)
		m.mu.Unlock()
		close(tun.doneCh)
		m.notify(snap)
		return startErr
	}

	sshClient, err := m.dialer(tunCtx, *pf.UsingMachine)
	if err != nil {
		return cleanupReservation(fmt.Errorf("tunnel: dial ssh for forward %s: %w", pf.ID, err))
	}
	tun.mu.Lock()
	tun.sshClient = sshClient
	tun.mu.Unlock()
	if err := tunCtx.Err(); err != nil {
		_ = sshClient.Close()
		return cleanupReservation(err)
	}

	bindAddr := net.JoinHostPort(bindHost, strconv.Itoa(pf.BindPort))

	listenDone := make(chan struct{})
	go func() {
		select {
		case <-tunCtx.Done():
			_ = sshClient.Close()
		case <-listenDone:
		}
	}()

	var listener net.Listener
	switch pf.ForwardOrientation {
	case domain.ForwardLocal:
		listener, err = net.Listen("tcp", bindAddr)
		if err != nil {
			close(listenDone)
			_ = sshClient.Close()
			return cleanupReservation(fmt.Errorf("tunnel: listen local %s: %w", bindAddr, err))
		}
	case domain.ForwardRemote:
		listener, err = sshClient.RawClient().Listen("tcp", bindAddr)
		if err != nil {
			close(listenDone)
			_ = sshClient.Close()
			if tunCtx.Err() != nil {
				return cleanupReservation(tunCtx.Err())
			}
			return cleanupReservation(fmt.Errorf("tunnel: listen remote %s: %w", bindAddr, err))
		}
	default:
		close(listenDone)
		_ = sshClient.Close()
		return cleanupReservation(fmt.Errorf("tunnel: unsupported orientation %q", pf.ForwardOrientation))
	}
	close(listenDone)
	if err := tunCtx.Err(); err != nil {
		_ = sshClient.Close()
		_ = listener.Close()
		return cleanupReservation(err)
	}

	tun.mu.Lock()
	tun.listener = listener
	tun.listenAddr = listener.Addr().String()
	tun.startedAt = time.Now().UTC()
	tun.state = StateActive
	tun.mu.Unlock()
	m.notify(tun.snapshot())

	go m.serve(tunCtx, tun)
	return nil
}

func (m *Manager) serve(ctx context.Context, tun *activeTunnel) {
	defer close(tun.doneCh)

	shutdownTransport := func() {
		tun.stopOnce.Do(func() {
			tun.mu.Lock()
			if tun.state == StateActive || tun.state == StateStarting {
				tun.state = StateStopping
			}
			sshClient := tun.sshClient
			listener := tun.listener
			tun.mu.Unlock()
			// Close the SSH transport FIRST before listener.Close() and connWG.Wait() so a
			// hung remote-forward cancel-tcpip-forward request or stalled dial cannot deadlock Stop().
			if sshClient != nil {
				_ = sshClient.Close()
			}
			if listener != nil {
				_ = listener.Close()
			}
			tun.closeAllConns()
		})
	}

	// Shut down listener, active connections, and SSH transport immediately when ctx is cancelled.
	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			shutdownTransport()
		case <-stopWatch:
		}
	}()

	targetAddr := net.JoinHostPort(tun.forward.TargetHost, strconv.Itoa(tun.forward.TargetPort))
	var connWG sync.WaitGroup
	var acceptErr error

	for {
		incoming, err := tun.listener.Accept()
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
				acceptErr = err
			}
			break
		}

		if !tun.trackConn(incoming) {
			break
		}
		tun.totalConns.Add(1)
		tun.activeConns.Add(1)
		connWG.Add(1)

		go func(src net.Conn) {
			defer connWG.Done()
			defer func() {
				tun.untrackConn(src)
				_ = src.Close()
				tun.activeConns.Add(-1)
			}()

			var dst net.Conn
			var dialErr error
			dialCtx, dialCancel := context.WithTimeout(ctx, 10*time.Second)
			switch tun.forward.ForwardOrientation {
			case domain.ForwardLocal:
				dst, dialErr = tun.sshClient.RawClient().DialContext(dialCtx, "tcp", targetAddr)
			case domain.ForwardRemote:
				d := net.Dialer{Timeout: 10 * time.Second}
				dst, dialErr = d.DialContext(dialCtx, "tcp", targetAddr)
			}
			dialCancel()
			if dialErr != nil {
				return
			}
			if !tun.trackConn(dst) {
				return
			}
			defer func() {
				tun.untrackConn(dst)
				_ = dst.Close()
			}()

			pipeBidirectional(src, dst, &tun.bytesIn, &tun.bytesOut)
		}(incoming)
	}

	close(stopWatch)
	shutdownTransport()
	connWG.Wait()

	tun.mu.Lock()
	if acceptErr != nil && ctx.Err() == nil {
		tun.state = StateError
		tun.lastErr = acceptErr.Error()
	} else {
		tun.state = StateStopped
		tun.lastErr = ""
	}
	tun.mu.Unlock()

	snap := tun.snapshot()
	m.mu.Lock()
	delete(m.tunnels, tun.id)
	m.mu.Unlock()
	m.notify(snap)
}

func pipeBidirectional(a, b net.Conn, bytesAtoB, bytesBtoA *atomic.Int64) {
	var wg sync.WaitGroup
	wg.Add(2)

	copyHalf := func(dst, src net.Conn, counter *atomic.Int64) {
		defer wg.Done()
		n, _ := io.Copy(dst, src)
		if n > 0 {
			counter.Add(n)
		}
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			_ = dst.Close()
		}
	}

	go copyHalf(b, a, bytesAtoB)
	go copyHalf(a, b, bytesBtoA)
	wg.Wait()
}

// Stop terminates an active or starting port forward and waits until all resources are released.
func (m *Manager) Stop(id uuid.UUID) error {
	m.mu.Lock()
	tun, ok := m.tunnels[id]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotRunning, id)
	}
	tun.cancelAndAbortTransport()
	<-tun.doneCh
	return nil
}

// StopAll terminates all active and starting port forwards and waits for clean shutdown.
func (m *Manager) StopAll() {
	m.mu.Lock()
	active := make([]*activeTunnel, 0, len(m.tunnels))
	for _, tun := range m.tunnels {
		active = append(active, tun)
	}
	m.mu.Unlock()

	for _, tun := range active {
		tun.cancelAndAbortTransport()
	}
	for _, tun := range active {
		<-tun.doneCh
	}
}

// Status returns the live status of an active tunnel or its last recorded terminal status.
func (m *Manager) Status(id uuid.UUID) (TunnelStatus, bool) {
	m.mu.Lock()
	tun, active := m.tunnels[id]
	if !active {
		hist, ok := m.history[id]
		m.mu.Unlock()
		return hist, ok
	}
	m.mu.Unlock()
	return tun.snapshot(), true
}

// ListStatuses returns snapshots for all known tunnels (active and recently stopped), sorted by ID.
func (m *Manager) ListStatuses() []TunnelStatus {
	m.mu.Lock()
	combined := make(map[uuid.UUID]TunnelStatus, len(m.history)+len(m.tunnels))
	for id, st := range m.history {
		combined[id] = st
	}
	active := make([]*activeTunnel, 0, len(m.tunnels))
	for _, tun := range m.tunnels {
		active = append(active, tun)
	}
	m.mu.Unlock()

	for _, tun := range active {
		combined[tun.id] = tun.snapshot()
	}

	out := make([]TunnelStatus, 0, len(combined))
	for _, st := range combined {
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID.String() < out[j].ID.String()
	})
	return out
}
