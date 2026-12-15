package mcp

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

type memHostStore struct {
	mu       sync.RWMutex
	machines map[uuid.UUID]domain.Machine
	order    []uuid.UUID
	saveErr  error
	listErr  error
}

func newMemHostStore() *memHostStore {
	return &memHostStore{machines: make(map[uuid.UUID]domain.Machine)}
}

func (s *memHostStore) ListMachines(_ context.Context) ([]domain.Machine, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	out := make([]domain.Machine, 0, len(s.order))
	for _, id := range s.order {
		if m, ok := s.machines[id]; ok {
			out = append(out, m)
		}
	}
	return out, nil
}

func (s *memHostStore) GetMachine(_ context.Context, id uuid.UUID) (domain.Machine, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.machines[id]
	return m, ok, nil
}

func (s *memHostStore) SaveMachine(_ context.Context, m domain.Machine) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	if _, exists := s.machines[m.ID]; !exists {
		s.order = append(s.order, m.ID)
	}
	s.machines[m.ID] = m
	return nil
}

func (s *memHostStore) DeleteMachine(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.machines, id)
	return nil
}

type memIdentityStore struct {
	mu         sync.RWMutex
	identities map[uuid.UUID]domain.Identity
	order      []uuid.UUID
	saveErr    error
}

func newMemIdentityStore() *memIdentityStore {
	return &memIdentityStore{identities: make(map[uuid.UUID]domain.Identity)}
}

func (s *memIdentityStore) ListIdentities(_ context.Context) ([]domain.Identity, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Identity, 0, len(s.order))
	for _, id := range s.order {
		if ident, ok := s.identities[id]; ok {
			out = append(out, ident)
		}
	}
	return out, nil
}

func (s *memIdentityStore) GetIdentity(_ context.Context, id uuid.UUID) (domain.Identity, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ident, ok := s.identities[id]
	return ident, ok, nil
}

func (s *memIdentityStore) SaveIdentity(_ context.Context, ident domain.Identity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	if _, exists := s.identities[ident.ID]; !exists {
		s.order = append(s.order, ident.ID)
	}
	s.identities[ident.ID] = ident
	return nil
}

func (s *memIdentityStore) DeleteIdentity(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.identities, id)
	return nil
}

type memSnippetStore struct {
	mu       sync.RWMutex
	snippets map[uuid.UUID]domain.Snippet
	order    []uuid.UUID
}

func newMemSnippetStore() *memSnippetStore {
	return &memSnippetStore{snippets: make(map[uuid.UUID]domain.Snippet)}
}

func (s *memSnippetStore) ListSnippets(_ context.Context) ([]domain.Snippet, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Snippet, 0, len(s.order))
	for _, id := range s.order {
		if sn, ok := s.snippets[id]; ok {
			out = append(out, sn)
		}
	}
	return out, nil
}

func (s *memSnippetStore) GetSnippet(_ context.Context, id uuid.UUID) (domain.Snippet, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sn, ok := s.snippets[id]
	return sn, ok, nil
}

func (s *memSnippetStore) SaveSnippet(_ context.Context, sn domain.Snippet) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.snippets[sn.ID]; !exists {
		s.order = append(s.order, sn.ID)
	}
	s.snippets[sn.ID] = sn
	return nil
}

func (s *memSnippetStore) DeleteSnippet(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.snippets, id)
	return nil
}

type memPortForwardStore struct {
	mu       sync.RWMutex
	forwards map[uuid.UUID]domain.PortForward
	order    []uuid.UUID
}

func newMemPortForwardStore() *memPortForwardStore {
	return &memPortForwardStore{forwards: make(map[uuid.UUID]domain.PortForward)}
}

func (s *memPortForwardStore) ListPortForwards(_ context.Context) ([]domain.PortForward, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.PortForward, 0, len(s.order))
	for _, id := range s.order {
		if pf, ok := s.forwards[id]; ok {
			out = append(out, pf)
		}
	}
	return out, nil
}

func (s *memPortForwardStore) GetPortForward(_ context.Context, id uuid.UUID) (domain.PortForward, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	pf, ok := s.forwards[id]
	return pf, ok, nil
}

func (s *memPortForwardStore) SavePortForward(_ context.Context, pf domain.PortForward) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.forwards[pf.ID]; !exists {
		s.order = append(s.order, pf.ID)
	}
	s.forwards[pf.ID] = pf
	return nil
}

func (s *memPortForwardStore) DeletePortForward(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.forwards, id)
	return nil
}

type fakeForwardController struct {
	mu      sync.Mutex
	running map[uuid.UUID]bool
	stopped []uuid.UUID
}

func newFakeForwardController() *fakeForwardController {
	return &fakeForwardController{running: make(map[uuid.UUID]bool)}
}

func (c *fakeForwardController) IsForwarding(id uuid.UUID) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running[id]
}

func (c *fakeForwardController) StartForward(_ context.Context, id uuid.UUID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.running[id] = true
	return nil
}

func (c *fakeForwardController) StopForward(_ context.Context, id uuid.UUID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.running[id] = false
	c.stopped = append(c.stopped, id)
	return nil
}

type fakeRunner struct {
	mu       sync.Mutex
	requests []RunCommandRequest
	fn       func(ctx context.Context, req RunCommandRequest) ([]RunResult, error)
}

func (r *fakeRunner) RunCommand(ctx context.Context, req RunCommandRequest) ([]RunResult, error) {
	r.mu.Lock()
	r.requests = append(r.requests, req)
	fn := r.fn
	r.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	out := make([]RunResult, len(req.Machines))
	for i, m := range req.Machines {
		code := 0
		out[i] = RunResult{
			Host:     m.Name,
			HostID:   m.ID.String(),
			ExitCode: &code,
			Output:   "ok: " + req.Command,
			Seconds:  0.12,
		}
	}
	return out, nil
}

type fakeMetrics struct {
	mu       sync.Mutex
	prepared [][]uuid.UUID
	data     map[uuid.UUID]*domain.ServerStatusInfo
}

func newFakeMetrics() *fakeMetrics {
	return &fakeMetrics{data: make(map[uuid.UUID]*domain.ServerStatusInfo)}
}

func (m *fakeMetrics) PrepareMetrics(_ context.Context, ids []uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prepared = append(m.prepared, append([]uuid.UUID(nil), ids...))
	return nil
}

func (m *fakeMetrics) GetMetrics(_ context.Context, id uuid.UUID) (*domain.ServerStatusInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.data[id], nil
}

type fakeApprover struct {
	mu       sync.Mutex
	requests []domain.MCPApprovalRequest
	fn       func(ctx context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error)
}

func (a *fakeApprover) Approve(ctx context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
	a.mu.Lock()
	a.requests = append(a.requests, req)
	fn := a.fn
	a.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return domain.MCPApprovalDecision{
		RequestID: req.ID,
		Approved:  true,
		Scope:     domain.ApprovalOnce,
	}, nil
}

func (a *fakeApprover) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.requests)
}

type memApprovalStore struct {
	mu        sync.Mutex
	approvals []domain.MCPApproval
	saveErr   error
}

func (s *memApprovalStore) LoadApprovals(_ context.Context) ([]domain.MCPApproval, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]domain.MCPApproval(nil), s.approvals...), nil
}

func (s *memApprovalStore) SaveApprovals(_ context.Context, approvals []domain.MCPApproval) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	s.approvals = append([]domain.MCPApproval(nil), approvals...)
	return nil
}

type testHarness struct {
	hosts      *memHostStore
	identities *memIdentityStore
	snippets   *memSnippetStore
	forwards   *memPortForwardStore
	fwdCtrl    *fakeForwardController
	runner     *fakeRunner
	metrics    *fakeMetrics
	approver   *fakeApprover
	appStore   *memApprovalStore
	now        time.Time
	server     *Server
	session    *Session
}

func newTestHarness(t *testing.T) *testHarness {
	t.Helper()
	h := &testHarness{
		hosts:      newMemHostStore(),
		identities: newMemIdentityStore(),
		snippets:   newMemSnippetStore(),
		forwards:   newMemPortForwardStore(),
		fwdCtrl:    newFakeForwardController(),
		runner:     &fakeRunner{},
		metrics:    newFakeMetrics(),
		approver:   &fakeApprover{},
		appStore:   &memApprovalStore{},
		now:        time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC),
		session:    NewSession(),
	}
	h.session.TryInitialize("claude-code", "")
	srv, err := NewServer(Backend{
		Hosts:              h.hosts,
		Identities:         h.identities,
		Snippets:           h.snippets,
		PortForwards:       h.forwards,
		PortForwardControl: h.fwdCtrl,
		Runner:             h.runner,
		Metrics:            h.metrics,
		Approver:           h.approver,
		Approvals:          h.appStore,
		ServerVersion:      "1.2.3",
		DeviceName:         "test-mac",
		ApprovalTimeout:    2 * time.Second,
		Now:                func() time.Time { return h.now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	h.server = srv
	return h
}

func rpcCall(t *testing.T, s *Server, sess *Session, id any, method string, params any) map[string]any {
	t.Helper()
	req := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	}
	if id != nil {
		req["id"] = id
	}
	if params != nil {
		req["params"] = params
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal rpc request: %v", err)
	}
	reply, ok := s.HandleLine(context.Background(), string(raw), sess)
	if !ok {
		t.Fatalf("expected reply for method %q, got none", method)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(reply), &out); err != nil {
		t.Fatalf("unmarshal rpc reply %q: %v", reply, err)
	}
	return out
}

func callTool(t *testing.T, s *Server, sess *Session, name string, args map[string]any) (text string, isError bool) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	resp := rpcCall(t, s, sess, 1, "tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	})
	if resp["error"] != nil {
		t.Fatalf("unexpected protocol error for tool %s: %v", name, resp["error"])
	}
	res := resp["result"].(map[string]any)
	isErr, _ := res["isError"].(bool)
	content := res["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("expected 1 content item for tool %s, got %d", name, len(content))
	}
	item := content[0].(map[string]any)
	return item["text"].(string), isErr
}
