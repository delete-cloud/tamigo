//go:build !ios && !android

package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

func TestM1ReadLoopbackEndpointRejectsNonLoopback(t *testing.T) {
	writeEP := func(name, content string) string {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		return p
	}

	validCases := []string{
		`{"address":"127.0.0.1:1234","token":"abcdef123456","pid":1}`,
		`{"address":"[::1]:1234","token":"abcdef123456","pid":1}`,
	}
	for _, raw := range validCases {
		p := writeEP("valid.endpoint", raw)
		if _, err := ReadLoopbackEndpoint(p); err != nil {
			t.Fatalf("expected valid loopback endpoint %s to succeed, got %v", raw, err)
		}
	}

	invalidCases := []struct {
		name string
		raw  string
	}{
		{"lan-ipv4", `{"address":"192.168.1.10:1234","token":"abcdef123456","pid":1}`},
		{"hostname", `{"address":"example.com:1234","token":"abcdef123456","pid":1}`},
		{"localhost-name", `{"address":"localhost:1234","token":"abcdef123456","pid":1}`},
		{"unspecified-ipv4", `{"address":"0.0.0.0:1234","token":"abcdef123456","pid":1}`},
		{"zero-port", `{"address":"127.0.0.1:0","token":"abcdef123456","pid":1}`},
		{"bad-port", `{"address":"127.0.0.1:99999","token":"abcdef123456","pid":1}`},
		{"token-newline", `{"address":"127.0.0.1:1234","token":"abc\ndef","pid":1}`},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			p := writeEP(tc.name+".endpoint", tc.raw)
			if ep, err := ReadLoopbackEndpoint(p); err == nil {
				t.Fatalf("expected ReadLoopbackEndpoint to reject %s, got %+v", tc.raw, ep)
			}
			if conn, err := DialLoopbackEndpoint(context.Background(), p); err == nil {
				_ = conn.Close()
				t.Fatalf("expected DialLoopbackEndpoint to reject %s", tc.raw)
			}
		})
	}
}

func TestM2RunTimeoutClampedAndNoOverflow(t *testing.T) {
	h := newTestHarness(t)
	sess := initSession(t, h.server, "claude-code", "")
	m := domain.Machine{ID: uuid.New(), RemoteAddress: "10.0.0.1", RemotePort: "22", Name: "web-1", Attachment: map[string]string{}}
	_ = h.hosts.SaveMachine(context.Background(), m)
	_ = h.snippets.SaveSnippet(context.Background(), domain.Snippet{ID: uuid.New(), Name: "ping-snip", Code: "echo hi", Attachment: map[string]string{}})

	// Invalid timeouts must be rejected.
	for _, bad := range []any{0, -5, 1.5, "60"} {
		_, isErr := callTool(t, h.server, sess, "run_command", map[string]any{
			"targets": map[string]any{"hosts": []string{"web-1"}},
			"command": "echo hi",
			"timeout": bad,
		})
		if !isErr {
			t.Fatalf("expected error for invalid timeout=%v", bad)
		}
	}

	// Boundary and overflow timeouts must clamp strictly to [1, 3600] seconds.
	cases := []struct {
		tool    string
		timeout any
		want    time.Duration
	}{
		{"run_command", 1, 1 * time.Second},
		{"run_command", 3600, 3600 * time.Second},
		{"run_command", 7200, 3600 * time.Second},
		{"run_command", int64(9223372037), 3600 * time.Second}, // would overflow time.Duration!
		{"run_command", float64(1e20), 3600 * time.Second},     // exceeds int64!
		{"run_snippet", 99999999999, 3600 * time.Second},
	}
	for _, tc := range cases {
		args := map[string]any{
			"targets": map[string]any{"hosts": []string{"web-1"}},
			"timeout": tc.timeout,
		}
		if tc.tool == "run_command" {
			args["command"] = "echo ok"
		} else {
			args["snippet"] = "ping-snip"
		}
		txt, isErr := callTool(t, h.server, sess, tc.tool, args)
		if isErr {
			t.Fatalf("%s timeout=%v failed unexpectedly: %s", tc.tool, tc.timeout, txt)
		}
		last := h.runner.requests[len(h.runner.requests)-1]
		if last.Timeout != tc.want {
			t.Fatalf("%s timeout=%v => got %v, want %v", tc.tool, tc.timeout, last.Timeout, tc.want)
		}
	}
}

func TestM2RunOutputCappedAndUTF8Safe(t *testing.T) {
	h := newTestHarness(t)
	sess := initSession(t, h.server, "claude-code", "")

	const hostPass = "TailEndSecretPassword-999!"
	id := domain.Identity{ID: uuid.New(), Password: hostPass, Attachment: map[string]string{"private": "1"}}
	_ = h.identities.SaveIdentity(context.Background(), id)
	idStr := id.ID.String()
	m := domain.Machine{
		ID: uuid.New(), RemoteAddress: "10.0.0.1", RemotePort: "22", Name: "big-out",
		AssociatedIdentity: &idStr, Attachment: map[string]string{},
	}
	_ = h.hosts.SaveMachine(context.Background(), m)

	// Return 200 KiB of multi-byte UTF-8 ("世" = 3 bytes) + hostPass right near the truncation boundary.
	bigPrefix := strings.Repeat("世", 25000) // 75,000 bytes (> 64 KiB)
	h.runner.fn = func(_ context.Context, req RunCommandRequest) ([]RunResult, error) {
		code := 0
		return []RunResult{{
			Host:     req.Machines[0].Name,
			HostID:   req.Machines[0].ID.String(),
			ExitCode: &code,
			Output:   hostPass + "\n" + bigPrefix + hostPass,
		}}, nil
	}

	txt, isErr := callTool(t, h.server, sess, "run_command", map[string]any{
		"targets": map[string]any{"hosts": []string{"big-out"}},
		"command": "cat huge.log",
	})
	if isErr {
		t.Fatalf("run_command failed: %s", txt)
	}
	var runs []RunResult
	if err := json.Unmarshal([]byte(txt), &runs); err != nil {
		t.Fatalf("unmarshal run_command: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected 1 run result, got %d", len(runs))
	}
	if !runs[0].Truncated {
		t.Fatalf("expected Truncated=true for 75KB output")
	}
	if len(runs[0].Output) > DefaultMaxRunOutputBytes {
		t.Fatalf("output len %d exceeds cap %d", len(runs[0].Output), DefaultMaxRunOutputBytes)
	}
	if !utf8.ValidString(runs[0].Output) {
		t.Fatalf("truncated output is not valid UTF-8")
	}
	if strings.Contains(runs[0].Output, hostPass) {
		t.Fatalf("secret leaked in capped output")
	}
}

func TestM2BoundedConcurrencyPerConnAndGlobal(t *testing.T) {
	var (
		inFlight    atomic.Int32
		maxInFlight atomic.Int32
		started     = make(chan struct{}, 32)
		release     = make(chan struct{})
	)
	recordInFlight := func() {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		started <- struct{}{}
	}

	hosts := newMemHostStore()
	_ = hosts.SaveMachine(context.Background(), domain.Machine{
		ID: uuid.New(), RemoteAddress: "10.0.0.1", RemotePort: "22", Name: "c-host", Attachment: map[string]string{},
	})
	runner := &fakeRunner{
		fn: func(_ context.Context, req RunCommandRequest) ([]RunResult, error) {
			recordInFlight()
			defer inFlight.Add(-1)
			<-release
			code := 0
			return []RunResult{{Host: req.Machines[0].Name, HostID: req.Machines[0].ID.String(), ExitCode: &code, Output: "ok"}}, nil
		},
	}

	// Global limit = 3, per-conn limit = 2.
	srv, err := NewServer(Backend{
		Hosts:                     hosts,
		Runner:                    runner,
		Approver:                  &fakeApprover{},
		MaxConnConcurrentRequests: 2,
		MaxConcurrentTools:        3,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	epPath := filepath.Join(t.TempDir(), "conc.endpoint")
	tr, err := StartLoopbackTransport(srv, epPath)
	if err != nil {
		t.Fatalf("StartLoopbackTransport: %v", err)
	}
	defer func() { _ = tr.Close() }()

	// Phase 1: Single connection pipelines 5 blocking run_command calls -> max concurrent MUST be <= 2.
	c1, err := DialLoopbackEndpoint(context.Background(), epPath)
	if err != nil {
		t.Fatalf("Dial c1: %v", err)
	}
	defer func() { _ = c1.Close() }()

	_, _ = io.WriteString(c1, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"c1"}}}`+"\n")
	r1 := bufio.NewReader(c1)
	_ = c1.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := r1.ReadString('\n'); err != nil {
		t.Fatalf("read init c1: %v", err)
	}

	for i := 0; i < 5; i++ {
		req := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"run_command","arguments":{"targets":{"hosts":["c-host"]},"command":"sleep 1"}}}`+"\n", 10+i)
		_, _ = io.WriteString(c1, req)
	}

	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for first 2 per-conn calls to start")
		}
	}
	time.Sleep(60 * time.Millisecond)
	if got := maxInFlight.Load(); got > 2 {
		t.Fatalf("per-connection concurrency exceeded limit 2: maxInFlight=%d", got)
	}

	// Phase 2: Open 2 MORE connections (each sending 2 calls) while c1 still holds 2 slots.
	// Global limit is 3 -> only 1 more call should enter runner!
	var extraConns []net.Conn
	var extraReaders []*bufio.Reader
	for idx := 2; idx <= 3; idx++ {
		c, err := DialLoopbackEndpoint(context.Background(), epPath)
		if err != nil {
			t.Fatalf("Dial c%d: %v", idx, err)
		}
		extraConns = append(extraConns, c)
		r := bufio.NewReader(c)
		extraReaders = append(extraReaders, r)
		_, _ = io.WriteString(c, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"c%d"}}}`+"\n", idx))
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		if _, err := r.ReadString('\n'); err != nil {
			t.Fatalf("read init c%d: %v", idx, err)
		}
		for j := 0; j < 2; j++ {
			req := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"run_command","arguments":{"targets":{"hosts":["c-host"]},"command":"sleep 1"}}}`+"\n", 20+j)
			_, _ = io.WriteString(c, req)
		}
	}
	defer func() {
		for _, c := range extraConns {
			_ = c.Close()
		}
	}()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for 3rd global call to start")
	}
	time.Sleep(60 * time.Millisecond)
	if got := maxInFlight.Load(); got > 3 {
		t.Fatalf("global concurrency exceeded limit 3: maxInFlight=%d", got)
	}

	// Release all blocked tool calls and verify all 9 responses arrive cleanly.
	close(release)
	var readWG sync.WaitGroup
	readN := func(name string, conn net.Conn, r *bufio.Reader, n int) {
		defer readWG.Done()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		for i := 0; i < n; i++ {
			line, err := r.ReadString('\n')
			if err != nil {
				t.Errorf("%s read reply %d: %v", name, i, err)
				return
			}
			if !strings.Contains(line, `"isError":false`) {
				t.Errorf("%s unexpected reply %d: %s", name, i, line)
			}
		}
	}
	readWG.Add(3)
	go readN("c1", c1, r1, 5)
	go readN("c2", extraConns[0], extraReaders[0], 2)
	go readN("c3", extraConns[1], extraReaders[1], 2)
	readWG.Wait()

	if got := maxInFlight.Load(); got > 3 {
		t.Fatalf("global concurrency ever exceeded limit 3: maxInFlight=%d", got)
	}
}

type flakyAcceptListener struct {
	mu          sync.Mutex
	inner       net.Listener
	transient   []error
	acceptCalls int
}

func (l *flakyAcceptListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	l.acceptCalls++
	if len(l.transient) > 0 {
		err := l.transient[0]
		l.transient = l.transient[1:]
		l.mu.Unlock()
		return nil, err
	}
	l.mu.Unlock()
	return l.inner.Accept()
}

func (l *flakyAcceptListener) Close() error   { return l.inner.Close() }
func (l *flakyAcceptListener) Addr() net.Addr { return l.inner.Addr() }

func TestM2AcceptLoopRetriesTransientErrors(t *testing.T) {
	h := newTestHarness(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	flaky := &flakyAcceptListener{
		inner:     ln,
		transient: []error{syscall.EMFILE, errors.New("temporary accept failure")},
	}

	ctx, cancel := context.WithCancel(context.Background())
	tr := &LoopbackTransport{
		server:       h.server,
		endpointPath: filepath.Join(t.TempDir(), "flaky.endpoint"),
		address:      ln.Addr().String(),
		token:        "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		listener:     flaky,
		ctx:          ctx,
		cancel:       cancel,
		running:      true,
		conns:        make(map[net.Conn]struct{}),
	}
	tr.wg.Add(1)
	go tr.acceptLoop()
	defer func() { _ = tr.Close() }()

	// Wait briefly for the 2 transient Accept errors to be retried, then connect and ping!
	conn, err := net.DialTimeout("tcp", tr.address, 3*time.Second)
	if err != nil {
		t.Fatalf("dial flaky loopback transport: %v", err)
	}
	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = io.WriteString(conn, "AUTH "+tr.token+"\n")
	r := bufio.NewReader(conn)
	authLine, err := r.ReadString('\n')
	if err != nil || strings.TrimSpace(authLine) != loopbackAuthOK {
		t.Fatalf("auth after transient accept errors failed: line=%q err=%v", authLine, err)
	}
	_, _ = io.WriteString(conn, `{"jsonrpc":"2.0","id":77,"method":"ping"}`+"\n")
	pingLine, err := r.ReadString('\n')
	if err != nil || !strings.Contains(pingLine, `"id":77`) {
		t.Fatalf("ping after transient accept errors failed: line=%q err=%v", pingLine, err)
	}

	// Verify Close() exits promptly even if acceptLoop is mid-backoff on continuous transient errors.
	alwaysFailLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen 2: %v", err)
	}
	failCtx, failCancel := context.WithCancel(context.Background())
	manyErrs := make([]error, 100)
	for i := range manyErrs {
		manyErrs[i] = syscall.EMFILE
	}
	tr2 := &LoopbackTransport{
		server:       h.server,
		endpointPath: filepath.Join(t.TempDir(), "flaky2.endpoint"),
		address:      alwaysFailLn.Addr().String(),
		token:        "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		listener:     &flakyAcceptListener{inner: alwaysFailLn, transient: manyErrs},
		ctx:          failCtx,
		cancel:       failCancel,
		running:      true,
		conns:        make(map[net.Conn]struct{}),
	}
	tr2.wg.Add(1)
	go tr2.acceptLoop()
	time.Sleep(25 * time.Millisecond)

	closeDone := make(chan error, 1)
	go func() { closeDone <- tr2.Close() }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close during backoff returned error: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("Close hung while acceptLoop was in backoff")
	}
}

func TestH11LoopbackMaxConnectionsCapEnforced(t *testing.T) {
	h := newTestHarness(t)
	epPath := filepath.Join(t.TempDir(), "cap.endpoint")
	tr, err := StartLoopbackTransport(h.server, epPath)
	if err != nil {
		t.Fatalf("StartLoopbackTransport: %v", err)
	}
	defer func() { _ = tr.Close() }()

	// Open 64 idle authenticated connections (filling the cap).
	const capLimit = 64
	conns := make([]net.Conn, 0, capLimit)
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()
	for i := 0; i < capLimit; i++ {
		c, err := DialLoopbackEndpoint(context.Background(), epPath)
		if err != nil {
			t.Fatalf("Dial #%d failed before reaching cap %d: %v", i, capLimit, err)
		}
		conns = append(conns, c)
	}

	// The 65th connection MUST be rejected/closed immediately because the cap is full.
	extra, err := DialLoopbackEndpoint(context.Background(), epPath)
	if err == nil {
		// Even if TCP accept raced before auth, sending ping MUST fail (closed connection).
		_ = extra.SetDeadline(time.Now().Add(500 * time.Millisecond))
		_, _ = io.WriteString(extra, `{"jsonrpc":"2.0","id":999,"method":"ping"}`+"\n")
		line, rerr := bufio.NewReader(extra).ReadString('\n')
		_ = extra.Close()
		if rerr == nil && strings.Contains(line, `"id":999`) {
			t.Fatalf("65th connection succeeded despite max connection cap %d: %s", capLimit, line)
		}
	}

	// Closing one idle connection MUST free a slot so a new connection succeeds!
	_ = conns[0].Close()
	conns = conns[1:]

	var recovered net.Conn
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, derr := DialLoopbackEndpoint(context.Background(), epPath)
		if derr == nil {
			recovered = c
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if recovered == nil {
		t.Fatal("failed to connect after freeing a slot below max connection cap")
	}
	defer recovered.Close()

	_ = recovered.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = io.WriteString(recovered, `{"jsonrpc":"2.0","id":1000,"method":"ping"}`+"\n")
	line, err := bufio.NewReader(recovered).ReadString('\n')
	if err != nil || !strings.Contains(line, `"id":1000`) {
		t.Fatalf("recovered connection ping failed: line=%q err=%v", line, err)
	}
}
