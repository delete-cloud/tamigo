//go:build !ios && !android

package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

func shortTempDir(t *testing.T) string {
	t.Helper()
	// macOS sockaddr_un.sun_path has a 104-byte cap; os.MkdirTemp("", "tm-*") stays well under it.
	dir, err := os.MkdirTemp("", "tm-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestUnixSocketRoundTripAndSecurity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket peercred test runs on unix platforms")
	}

	h := newTestHarness(t)
	// Gate approvals via channel to test concurrent non-blocking ping during approval wait.
	approvalStarted := make(chan struct{}, 1)
	approvalRelease := make(chan struct{})
	h.approver.fn = func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
		select {
		case approvalStarted <- struct{}{}:
		default:
		}
		<-approvalRelease
		return domain.MCPApprovalDecision{RequestID: req.ID, Approved: true, Scope: domain.ApprovalOnce}, nil
	}

	sockPath := filepath.Join(shortTempDir(t), "agent.sock")

	// Refuse to overwrite an existing regular file
	regularFile := filepath.Join(shortTempDir(t), "not-a-socket")
	if err := os.WriteFile(regularFile, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write regular file: %v", err)
	}
	if _, err := StartTransport(h.server, regularFile); err == nil {
		t.Fatalf("expected error when socketPath points to an existing regular file")
	}

	tr, err := StartTransport(h.server, sockPath)
	if err != nil {
		t.Fatalf("StartTransport: %v", err)
	}
	defer func() { _ = tr.Close() }()

	if !tr.IsRunning() || tr.Endpoint() != sockPath {
		t.Fatalf("unexpected transport state: running=%v endpoint=%q", tr.IsRunning(), tr.Endpoint())
	}

	// Verify strict 0600 permissions on socket
	info, err := os.Stat(sockPath)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected socket mode 0600, got %04o", perm)
	}

	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("dial unix socket: %v", err)
	}
	defer func() { _ = conn.Close() }()

	reader := bufio.NewReader(conn)
	send := func(msg string) {
		t.Helper()
		if _, err := io.WriteString(conn, msg+"\n"); err != nil {
			t.Fatalf("write message: %v", err)
		}
	}
	recv := func() map[string]any {
		t.Helper()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read reply: %v", err)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(line), &out); err != nil {
			t.Fatalf("unmarshal reply %q: %v", line, err)
		}
		return out
	}

	// 1. initialize + notification + list_hosts
	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"socket-client"}}}`)
	initResp := recv()
	if initResp["result"].(map[string]any)["protocolVersion"] != ProtocolVersion {
		t.Fatalf("unexpected init response: %v", initResp)
	}
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)

	// 2. Send guarded add_host (blocks on approval) AND pipeline a ping behind it;
	// ping MUST answer while add_host is still waiting for approval!
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"add_host","arguments":{"address":"10.1.2.3","name":"sock-host","auth":"none"}}}`)
	select {
	case <-approvalStarted:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for add_host approval prompt")
	}

	send(`{"jsonrpc":"2.0","id":3,"method":"ping"}`)
	pingResp := recv()
	if int(pingResp["id"].(float64)) != 3 {
		t.Fatalf("expected ping id=3 before blocked add_host, got %v", pingResp)
	}

	// Release approval and receive add_host response
	close(approvalRelease)
	addResp := recv()
	if int(addResp["id"].(float64)) != 2 {
		t.Fatalf("expected add_host id=2, got %v", addResp)
	}
	res := addResp["result"].(map[string]any)
	if res["isError"].(bool) {
		t.Fatalf("add_host over socket returned error: %v", res)
	}
	if !strings.Contains(res["content"].([]any)[0].(map[string]any)["text"].(string), "sock-host") {
		t.Fatalf("expected sock-host in add_host reply: %v", res)
	}

	// Close removes socket file
	if err := tr.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if tr.IsRunning() {
		t.Fatalf("transport should not be running after Close")
	}
	if _, err := os.Stat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("expected socket file to be removed on Close, stat err=%v", err)
	}
}

func TestLoopbackTokenTransportAuthAndRoundTrip(t *testing.T) {
	h := newTestHarness(t)
	epPath := filepath.Join(t.TempDir(), "agent.endpoint")

	tr, err := StartLoopbackTransport(h.server, epPath)
	if err != nil {
		t.Fatalf("StartLoopbackTransport: %v", err)
	}
	defer func() { _ = tr.Close() }()

	// Verify 0600 permissions on endpoint file (on Unix)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(epPath)
		if err != nil {
			t.Fatalf("stat endpoint: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected endpoint file mode 0600, got %04o", perm)
		}
	}

	ep, err := ReadLoopbackEndpoint(epPath)
	if err != nil {
		t.Fatalf("ReadLoopbackEndpoint: %v", err)
	}
	if len(ep.Token) != 64 || !strings.HasPrefix(ep.Address, "127.0.0.1:") {
		t.Fatalf("unexpected loopback endpoint: %+v", ep)
	}

	// 1. Unauthenticated JSON-RPC without AUTH must be closed without replying
	rawConn, err := net.Dial("tcp", ep.Address)
	if err != nil {
		t.Fatalf("dial raw tcp: %v", err)
	}
	_ = rawConn.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = io.WriteString(rawConn, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n")
	buf := make([]byte, 64)
	n, readErr := rawConn.Read(buf)
	_ = rawConn.Close()
	if n > 0 || readErr == nil {
		t.Fatalf("unauthenticated client should be rejected immediately, got n=%d err=%v", n, readErr)
	}

	// 2. Wrong bearer token must be rejected
	badConn, err := net.Dial("tcp", ep.Address)
	if err != nil {
		t.Fatalf("dial raw tcp bad token: %v", err)
	}
	_ = badConn.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = io.WriteString(badConn, "AUTH 0000000000000000000000000000000000000000000000000000000000000000\n")
	n, readErr = badConn.Read(buf)
	_ = badConn.Close()
	if n > 0 || readErr == nil {
		t.Fatalf("wrong bearer token should be rejected immediately, got n=%d err=%v", n, readErr)
	}

	// 3. Valid DialLoopbackEndpoint completes full JSON-RPC round-trip
	authConn, err := DialLoopbackEndpoint(context.Background(), epPath)
	if err != nil {
		t.Fatalf("DialLoopbackEndpoint: %v", err)
	}
	defer func() { _ = authConn.Close() }()

	_, err = io.WriteString(authConn, `{"jsonrpc":"2.0","id":7,"method":"ping"}`+"\n")
	if err != nil {
		t.Fatalf("write ping: %v", err)
	}
	_ = authConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	line, err := bufio.NewReader(authConn).ReadString('\n')
	if err != nil {
		t.Fatalf("read ping reply: %v", err)
	}
	if !strings.Contains(line, `"id":7`) || !strings.Contains(line, `"result":{}`) {
		t.Fatalf("unexpected loopback ping reply: %q", line)
	}

	// Close deletes endpoint file
	if err := tr.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(epPath); !os.IsNotExist(err) {
		t.Fatalf("expected endpoint file removed on Close, err=%v", err)
	}
}

func TestDefaultEndpointPathBrand(t *testing.T) {
	for _, key := range []string{
		"TAMIGO_MCP_SOCKET", "TAMIGO_SOCKET", "TAMIGO_BUNDLE_ID", "TAMIGO_MCP_ENDPOINT",
		"TAMIO_MCP_SOCKET", "TAMIO_SOCKET", "TAMIO_BUNDLE_ID", "TAMIO_MCP_ENDPOINT",
	} {
		t.Setenv(key, "")
	}

	got, err := DefaultEndpointPath()
	if err != nil {
		t.Fatalf("DefaultEndpointPath: %v", err)
	}
	switch runtime.GOOS {
	case "darwin":
		wantSuffix := filepath.Join("Library", "Application Support", "sb.moe.tamigo", "agent.sock")
		if !strings.HasSuffix(got, wantSuffix) {
			t.Fatalf("darwin DefaultEndpointPath() = %q, want suffix %q", got, wantSuffix)
		}
	case "windows":
		wantSuffix := filepath.Join("Tamigo", "agent.endpoint")
		if !strings.HasSuffix(got, wantSuffix) {
			t.Fatalf("windows DefaultEndpointPath() = %q, want suffix %q", got, wantSuffix)
		}
	default:
		wantSuffix := filepath.Join("tamigo", "agent.sock")
		if !strings.HasSuffix(got, wantSuffix) {
			t.Fatalf("unix DefaultEndpointPath() = %q, want suffix %q", got, wantSuffix)
		}
	}

	if runtime.GOOS != "windows" {
		t.Setenv("TAMIGO_MCP_SOCKET", "/tmp/custom-tamigo.sock")
		override, err := DefaultEndpointPath()
		if err != nil {
			t.Fatalf("DefaultEndpointPath override: %v", err)
		}
		if override != "/tmp/custom-tamigo.sock" {
			t.Fatalf("DefaultEndpointPath() override = %q, want /tmp/custom-tamigo.sock", override)
		}
	}
}

func TestH11UnixSocketMaxConnectionsCapEnforced(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket transport test runs on unix platforms")
	}

	srv, err := NewServer(Backend{
		MaxConnections: 4,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	sockPath := filepath.Join(shortTempDir(t), "cap.sock")
	tr, err := StartTransport(srv, sockPath)
	if err != nil {
		t.Fatalf("StartTransport: %v", err)
	}
	defer func() { _ = tr.Close() }()

	// Open 4 idle Unix socket connections (filling the configured cap of 4).
	conns := make([]net.Conn, 0, 4)
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()
	for i := 0; i < 4; i++ {
		c, err := net.Dial("unix", sockPath)
		if err != nil {
			t.Fatalf("dial unix #%d: %v", i, err)
		}
		// Send one ping to ensure the server has accepted and registered the connection.
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		_, _ = io.WriteString(c, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n")
		if _, err := bufio.NewReader(c).ReadString('\n'); err != nil {
			t.Fatalf("ping #%d: %v", i, err)
		}
		_ = c.SetDeadline(time.Time{})
		conns = append(conns, c)
	}

	// 5th connection MUST be closed immediately by the server without replying to ping.
	extra, err := net.Dial("unix", sockPath)
	if err == nil {
		_ = extra.SetDeadline(time.Now().Add(500 * time.Millisecond))
		_, _ = io.WriteString(extra, `{"jsonrpc":"2.0","id":99,"method":"ping"}`+"\n")
		line, rerr := bufio.NewReader(extra).ReadString('\n')
		_ = extra.Close()
		if rerr == nil && strings.Contains(line, `"id":99`) {
			t.Fatalf("5th unix connection succeeded despite MaxConnections=4: %s", line)
		}
	}

	// Closing one idle connection frees a slot so a new connection succeeds.
	_ = conns[0].Close()
	conns = conns[1:]

	var ok bool
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, derr := net.Dial("unix", sockPath)
		if derr != nil {
			time.Sleep(15 * time.Millisecond)
			continue
		}
		_ = c.SetDeadline(time.Now().Add(500 * time.Millisecond))
		_, _ = io.WriteString(c, `{"jsonrpc":"2.0","id":100,"method":"ping"}`+"\n")
		line, rerr := bufio.NewReader(c).ReadString('\n')
		_ = c.Close()
		if rerr == nil && strings.Contains(line, `"id":100`) {
			ok = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !ok {
		t.Fatal("failed to serve new unix connection after freeing a slot below MaxConnections")
	}
}
