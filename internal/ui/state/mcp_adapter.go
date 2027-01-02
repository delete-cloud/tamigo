package state

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/mcp"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/tunnel"
	"github.com/google/uuid"
)

// MCPBackend returns a fully wired mcp.Backend backed by AppState so cmd/tamio
// can run the 23-tool MCP server with zero extra glue.
func (s *AppState) MCPBackend() mcp.Backend {
	a := &mcpAdapter{state: s}
	return mcp.Backend{
		Hosts:              a,
		Identities:         a,
		KeyGen:             mcp.DefaultKeyGenerator{},
		Snippets:           a,
		PortForwards:       a,
		PortForwardControl: a,
		Runner:             a,
		Metrics:            a,
		Activities:         a,
		Approver:           a,
		Approvals:          a,
		ServerVersion:      s.serverVer,
		DeviceName:         s.deviceName,
		ApprovalTimeout:    s.approvalTO,
		OnActivityRecorded: func(_ domain.AgentActivity) {
			acts := s.vault.Activity()
			s.post(func() { s.Activities.Set(acts) })
			s.scheduleAutoSyncIfEnabled()
		},
	}
}

type pendingApprovalItem struct {
	req domain.MCPApprovalRequest
	ch  chan domain.MCPApprovalDecision
}

// StartMCPServer starts the local MCP server transport on desktop platforms.
// On iOS/Android this returns mcp.ErrUnsupportedPlatform cleanly.
func (s *AppState) StartMCPServer() error {
	s.mcpMu.Lock()
	if s.mcpTransport != nil && s.mcpTransport.IsRunning() {
		s.mcpMu.Unlock()
		s.publishMCPStatus("")
		return nil
	}
	endpoint, err := mcp.DefaultEndpointPath()
	if err != nil {
		s.mcpLastErr = err.Error()
		s.mcpMu.Unlock()
		s.publishMCPStatus("start failed")
		return err
	}
	tr, err := mcp.StartTransport(s.mcpServer, endpoint)
	if err != nil {
		s.mcpLastErr = err.Error()
		s.mcpMu.Unlock()
		s.publishMCPStatus("start failed")
		return err
	}
	s.mcpTransport = tr
	s.mcpEndpoint = tr.Endpoint()
	s.mcpLastErr = ""
	s.mcpMu.Unlock()
	s.publishMCPStatus("started")
	return nil
}

// StopMCPServer stops the local MCP server transport if running.
func (s *AppState) StopMCPServer() error {
	s.mcpMu.Lock()
	tr := s.mcpTransport
	s.mcpTransport = nil
	s.mcpLastErr = ""
	s.mcpMu.Unlock()
	s.publishMCPStatus("")
	if tr == nil {
		return nil
	}
	return tr.Close()
}

// Read the current transport on the UI dispatcher, so delayed callbacks
// cannot restore a stale failure after a successful retry.
func (s *AppState) publishMCPStatus(event string) {
	s.post(func() {
		s.MCPState.Set(s.MCPStatus())
		if event != "" {
			s.recordDiagnostic("MCP", event)
		}
	})
}

// MCPStatus reports whether the local MCP server is supported and running.
func (s *AppState) MCPStatus() MCPStatusInfo {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	info := MCPStatusInfo{
		Supported: true,
		Endpoint:  s.mcpEndpoint,
		Error:     s.mcpLastErr,
	}
	if _, err := mcp.DefaultEndpointPath(); errors.Is(err, mcp.ErrUnsupportedPlatform) {
		info.Supported = false
		info.Error = ""
		return info
	}
	if s.mcpTransport != nil && s.mcpTransport.IsRunning() {
		info.Running = true
		info.Endpoint = s.mcpTransport.Endpoint()
	}
	return info
}

// MCPApprovals returns all currently active (non-revoked, non-expired) device-local MCP approvals.
func (s *AppState) MCPApprovals() []domain.MCPApproval {
	if s.mcpServer == nil {
		return nil
	}
	now := time.Now().UTC()
	all := s.mcpServer.Approvals().ListApprovals()
	active := make([]domain.MCPApproval, 0, len(all))
	for _, a := range all {
		if a.IsActive(now) {
			active = append(active, a)
		}
	}
	return active
}

func (s *AppState) refreshMCPApprovals() {
	list := s.MCPApprovals()
	s.post(func() { s.MCPApprovalsSig.Set(list) })
}

// RevokeMCPApproval revokes an MCP client's approval by approval UUID or client name.
func (s *AppState) RevokeMCPApproval(idOrClient string) error {
	if s.mcpServer == nil {
		return errors.New("state: MCP server not initialized")
	}
	target := strings.TrimSpace(idOrClient)
	if target == "" {
		return errors.New("state: approval id or client name must not be empty")
	}
	clientName := target
	if parsed, err := uuid.Parse(target); err == nil {
		for _, a := range s.mcpServer.Approvals().ListApprovals() {
			if a.ID == parsed {
				clientName = a.Client
				break
			}
		}
	}
	err := s.mcpServer.Approvals().Revoke(context.Background(), clientName)
	s.refreshMCPApprovals()
	return err
}

func (s *AppState) nextPendingApprovalLocked() *domain.MCPApprovalRequest {
	if len(s.pendingQueue) == 0 {
		return nil
	}
	cp := s.pendingQueue[0].req
	return &cp
}

func (s *AppState) removePendingLocked(id uuid.UUID) (chan domain.MCPApprovalDecision, bool) {
	ch, ok := s.pendingWait[id]
	if ok {
		delete(s.pendingWait, id)
	}
	for i := range s.pendingQueue {
		if s.pendingQueue[i].req.ID == id {
			s.pendingQueue = append(s.pendingQueue[:i], s.pendingQueue[i+1:]...)
			break
		}
	}
	return ch, ok
}

func (s *AppState) publishPendingApprovalHead() {
	s.post(func() {
		s.pendingMu.Lock()
		head := s.nextPendingApprovalLocked()
		s.pendingMu.Unlock()
		s.PendingApproval.Set(head)
	})
}

// ResolveMCPApproval answers a pending MCP approval prompt from the UI and promotes
// the next queued approval request if any remain.
func (s *AppState) ResolveMCPApproval(decision domain.MCPApprovalDecision) error {
	s.pendingMu.Lock()
	ch, ok := s.removePendingLocked(decision.RequestID)
	s.pendingMu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %s", ErrApprovalNotPending, decision.RequestID)
	}
	s.publishPendingApprovalHead()
	ch <- decision
	return nil
}

// CurrentPendingApproval safely returns the active head pending MCP approval request (if any).
func (s *AppState) CurrentPendingApproval() *domain.MCPApprovalRequest {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	return s.nextPendingApprovalLocked()
}

// ClearActivity clears device-local agent activity and records ActivityClearedAt.
func (s *AppState) ClearActivity() error {
	now := time.Now().UTC()
	if err := s.vault.ClearActivity(now); err != nil {
		return err
	}
	if s.mcpServer != nil && s.mcpServer.Activity() != nil {
		_ = s.mcpServer.Activity().Clear(context.Background())
	}
	s.post(func() { s.Activities.Set([]domain.AgentActivity{}) })
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// mcpAdapter implements all internal/mcp.Backend sub-interfaces over AppState.
type mcpAdapter struct {
	state     *AppState
	preparing sync.Map // machine ID -> in-flight get_metrics refresh
}

// --- mcp.HostStore ---

func (a *mcpAdapter) ListMachines(_ context.Context) ([]domain.Machine, error) {
	return a.state.vault.Machines(), nil
}

func (a *mcpAdapter) GetMachine(_ context.Context, id uuid.UUID) (domain.Machine, bool, error) {
	m, err := a.state.vault.Machine(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return domain.Machine{}, false, nil
		}
		return domain.Machine{}, false, err
	}
	return m, true, nil
}

func (a *mcpAdapter) SaveMachine(_ context.Context, m domain.Machine) error {
	return a.state.SaveMachine(m)
}

func (a *mcpAdapter) DeleteMachine(_ context.Context, id uuid.UUID) error {
	return a.state.DeleteMachine(id)
}

// --- mcp.IdentityStore ---

func (a *mcpAdapter) ListIdentities(_ context.Context) ([]domain.Identity, error) {
	return a.state.vault.Identities(), nil
}

func (a *mcpAdapter) GetIdentity(_ context.Context, id uuid.UUID) (domain.Identity, bool, error) {
	ident, err := a.state.vault.Identity(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return domain.Identity{}, false, nil
		}
		return domain.Identity{}, false, err
	}
	return ident, true, nil
}

func (a *mcpAdapter) SaveIdentity(_ context.Context, ident domain.Identity) error {
	return a.state.SaveIdentity(ident)
}

func (a *mcpAdapter) DeleteIdentity(_ context.Context, id uuid.UUID) error {
	return a.state.DeleteIdentity(id)
}

// --- mcp.SnippetStore ---

func (a *mcpAdapter) ListSnippets(_ context.Context) ([]domain.Snippet, error) {
	return a.state.vault.Snippets(), nil
}

func (a *mcpAdapter) GetSnippet(_ context.Context, id uuid.UUID) (domain.Snippet, bool, error) {
	sn, err := a.state.vault.Snippet(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return domain.Snippet{}, false, nil
		}
		return domain.Snippet{}, false, err
	}
	return sn, true, nil
}

func (a *mcpAdapter) SaveSnippet(_ context.Context, sn domain.Snippet) error {
	return a.state.SaveSnippet(sn)
}

func (a *mcpAdapter) DeleteSnippet(_ context.Context, id uuid.UUID) error {
	return a.state.DeleteSnippet(id)
}

// --- mcp.PortForwardStore & mcp.PortForwardController ---

func (a *mcpAdapter) ListPortForwards(_ context.Context) ([]domain.PortForward, error) {
	return a.state.vault.PortForwards(), nil
}

func (a *mcpAdapter) GetPortForward(_ context.Context, id uuid.UUID) (domain.PortForward, bool, error) {
	pf, err := a.state.vault.PortForward(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return domain.PortForward{}, false, nil
		}
		return domain.PortForward{}, false, err
	}
	return pf, true, nil
}

func (a *mcpAdapter) SavePortForward(_ context.Context, pf domain.PortForward) error {
	return a.state.SavePortForward(pf)
}

func (a *mcpAdapter) DeletePortForward(_ context.Context, id uuid.UUID) error {
	return a.state.DeletePortForward(id)
}

func (a *mcpAdapter) IsForwarding(id uuid.UUID) bool {
	ts, ok := a.state.tunnels.Status(id)
	return ok && (ts.State == tunnel.StateActive || ts.State == tunnel.StateStarting)
}

func (a *mcpAdapter) StartForward(ctx context.Context, id uuid.UUID) error {
	return a.state.StartPortForward(ctx, id)
}

func (a *mcpAdapter) StopForward(_ context.Context, id uuid.UUID) error {
	return a.state.StopPortForward(id)
}

// --- mcp.CommandRunner ---

func (a *mcpAdapter) RunCommand(ctx context.Context, req mcp.RunCommandRequest) ([]mcp.RunResult, error) {
	if len(req.Machines) == 0 {
		return nil, nil
	}
	conc := req.Concurrency
	if conc <= 0 {
		conc = 4
	}
	sem := make(chan struct{}, conc)
	results := make([]mcp.RunResult, len(req.Machines))

	var wg sync.WaitGroup
	for i, m := range req.Machines {
		wg.Add(1)
		go func(idx int, machine domain.Machine) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			runCtx := ctx
			var cancel context.CancelFunc
			if req.Timeout > 0 {
				runCtx, cancel = context.WithTimeout(ctx, req.Timeout)
				defer cancel()
			}
			start := time.Now()
			output, exitCode, err := a.runOne(runCtx, machine.ID, req)
			res := mcp.RunResult{
				Host:     machine.Name,
				HostID:   machine.ID.String(),
				ExitCode: exitCode,
				Output:   output,
				Seconds:  time.Since(start).Seconds(),
			}
			if err != nil {
				msg := err.Error()
				res.Error = &msg
			}
			results[idx] = res
		}(i, m)
	}
	wg.Wait()
	return results, nil
}

var (
	errRouterOSSudo = errors.New("RouterOS has no sudo; the command was not run. Run it again without sudo")
	errWindowsSudo  = errors.New("Windows has no sudo; the command was not run. Run it again without sudo")
	errShellWindows = errors.New("shell works only on Windows servers; the command was not run. Run it again without shell")
)

// runOne picks how to send the command from the server it actually connected
// to, so a machine needs no setting and a retargeted one is never misjudged.
func (a *mcpAdapter) runOne(ctx context.Context, id uuid.UUID, req mcp.RunCommandRequest) (string, *int, error) {
	client, err := a.state.DialMachine(ctx, id)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = client.Close() }()

	routerOS, windows := client.IsRouterOS(), client.IsWindows()
	command := req.Command
	switch {
	case routerOS && req.Sudo:
		return "", nil, errRouterOSSudo
	case windows && req.Sudo:
		return "", nil, errWindowsSudo
	case req.Shell != "" && !windows:
		return "", nil, errShellWindows
	case req.Shell != "":
		if command, err = mcp.WrapPowerShell(req.Shell, command); err != nil {
			return "", nil, err
		}
	case !routerOS && !windows:
		command = mcp.WrapCommand(command, req.Sudo)
	}
	stdout, stderr, status, err := client.RunCommand(ctx, command)
	if windows {
		stdout, stderr = decodeWindowsOutput(ctx, client, stdout, stderr)
	}

	// Without a marker the SSH exit status is the result. RouterOS and the
	// Windows login shell get the command as is, so they never print one.
	// PowerShell keeps stderr apart, so its marker ends stdout alone, and exits 0
	// whenever it got to print one: otherwise it is the script's own text.
	var code *int
	if req.Shell != "" && err == nil && status == 0 {
		stdout, code = mcp.ParseExitMarker(stdout)
	}
	output := stdout
	if stderr != "" {
		if output != "" && !strings.HasSuffix(output, "\n") {
			output += "\n"
		}
		output += stderr
	}
	if routerOS || windows {
		output = strings.ReplaceAll(output, "\r\n", "\n")
	} else {
		output, code = mcp.ParseExitMarker(output)
	}
	if code == nil && err == nil {
		code = &status
	}
	return output, code, err
}

// decodeWindowsOutput converts output in the server's console code page, such
// as GBK on a Chinese Windows, to UTF-8. It asks for the code page only when
// there is something to convert, also after a timeout cut the command short,
// but not once the caller gave up waiting.
func decodeWindowsOutput(ctx context.Context, client *tssh.Client, stdout, stderr string) (string, string) {
	if mcp.IsUTF8(stdout) && mcp.IsUTF8(stderr) || errors.Is(ctx.Err(), context.Canceled) {
		return stdout, stderr
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	reply, _, status, err := client.RunCommand(ctx, "chcp.com")
	if err != nil || status != 0 {
		return stdout, stderr
	}
	codePage := mcp.ParseCodePage(reply)
	return mcp.DecodeCodePage(stdout, codePage), mcp.DecodeCodePage(stderr, codePage)
}

// --- mcp.MetricsProvider ---

func (a *mcpAdapter) PrepareMetrics(ctx context.Context, machineIDs []uuid.UUID) error {
	for _, id := range machineIDs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, active := a.preparing.LoadOrStore(id, struct{}{}); active {
			continue
		}
		a.prepareMetrics(ctx, id)
		a.preparing.Delete(id)
	}
	return nil
}

// get_host remains cache-only. get_metrics can refresh an old snapshot via
// the existing restricted dialer. Back off after failures too, so a client
// polling frequently cannot trigger repeated dials to an offline server.
func (a *mcpAdapter) prepareMetrics(ctx context.Context, id uuid.UUID) {
	const interval = 30 * time.Second
	s := a.state
	s.collectorsMu.Lock()
	cached, col := s.metricsCache[id], s.collectors[id]
	skip := s.pollingActive[id] || (cached != nil && time.Since(cached.CollectedAt) < interval) ||
		(col != nil && time.Now().Before(col.nextMCPAttempt))
	s.collectorsMu.Unlock()
	if !skip {
		if _, err := s.RefreshMetricsBackground(ctx, id, domain.MonitorScopeSummary); err != nil && ctx.Err() == nil {
			s.collectorsMu.Lock()
			if current := s.collectors[id]; current != nil && (current == col || col == nil) {
				current.nextMCPAttempt = time.Now().Add(interval)
			}
			s.collectorsMu.Unlock()
		}
	}
}

func (a *mcpAdapter) GetMetrics(_ context.Context, machineID uuid.UUID) (*domain.ServerStatusInfo, error) {
	a.state.collectorsMu.Lock()
	defer a.state.collectorsMu.Unlock()
	info := a.state.metricsCache[machineID]
	col := a.state.collectors[machineID]
	if info == nil || col == nil || !a.state.matchesCollector(col) {
		return nil, nil
	}
	cp := *info
	return &cp, nil
}

// --- mcp.ActivityStore ---

func (a *mcpAdapter) LoadActivities(_ context.Context) ([]domain.AgentActivity, *time.Time, error) {
	return a.state.vault.Activity(), a.state.vault.SyncState().ActivityClearedAt, nil
}

func (a *mcpAdapter) SaveActivities(_ context.Context, entries []domain.AgentActivity, clearedAt *time.Time) error {
	if clearedAt != nil && len(entries) == 0 {
		if err := a.state.vault.ClearActivity(*clearedAt); err != nil {
			return err
		}
	} else {
		for _, e := range entries {
			if err := a.state.vault.MergeActivity(e); err != nil {
				return err
			}
		}
	}
	acts := a.state.vault.Activity()
	a.state.post(func() { a.state.Activities.Set(acts) })
	return nil
}

// --- mcp.Approver ---

func (a *mcpAdapter) Approve(ctx context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
	ch := make(chan domain.MCPApprovalDecision, 1)
	a.state.pendingMu.Lock()
	a.state.pendingWait[req.ID] = ch
	a.state.pendingQueue = append(a.state.pendingQueue, pendingApprovalItem{req: req, ch: ch})
	a.state.pendingMu.Unlock()

	a.state.publishPendingApprovalHead()

	select {
	case dec := <-ch:
		return dec, nil
	case <-ctx.Done():
		a.state.pendingMu.Lock()
		a.state.removePendingLocked(req.ID)
		a.state.pendingMu.Unlock()
		a.state.publishPendingApprovalHead()
		return domain.MCPApprovalDecision{RequestID: req.ID, Approved: false}, ctx.Err()
	}
}

// --- mcp.ApprovalStore ---

func (a *mcpAdapter) LoadApprovals(_ context.Context) ([]domain.MCPApproval, error) {
	clients := a.state.vault.MCPAlwaysAllowed()
	out := make([]domain.MCPApproval, 0, len(clients))
	now := time.Now().UTC()
	for _, client := range clients {
		out = append(out, domain.MCPApproval{
			ID:        uuid.NewSHA1(uuid.NameSpaceOID, []byte("tamio:mcp-always:"+client)),
			Client:    client,
			Scope:     domain.ApprovalAlways,
			GrantedAt: now,
		})
	}
	return out, nil
}

func (a *mcpAdapter) SaveApprovals(_ context.Context, approvals []domain.MCPApproval) error {
	want := make([]string, 0, len(approvals))
	for _, ap := range approvals {
		if ap.Scope == domain.ApprovalAlways && !ap.Revoked {
			want = append(want, ap.Client)
		}
	}
	existing := a.state.vault.MCPAlwaysAllowed()
	for _, c := range existing {
		if !slices.Contains(want, c) {
			if err := a.state.vault.RevokeMCPClientAlways(c); err != nil {
				return err
			}
		}
	}
	for _, c := range want {
		if !slices.Contains(existing, c) {
			if err := a.state.vault.AllowMCPClientAlways(c); err != nil {
				return err
			}
		}
	}
	now := time.Now().UTC()
	active := make([]domain.MCPApproval, 0, len(approvals))
	for _, ap := range approvals {
		if ap.IsActive(now) {
			active = append(active, ap)
		}
	}
	a.state.post(func() { a.state.MCPApprovalsSig.Set(active) })
	return nil
}
