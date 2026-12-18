//go:build !ios && !android

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/mcp"
	"github.com/google/uuid"
)

type relayHostStore struct {
	machines []domain.Machine
}

func (s *relayHostStore) ListMachines(_ context.Context) ([]domain.Machine, error) {
	return s.machines, nil
}
func (s *relayHostStore) GetMachine(_ context.Context, id uuid.UUID) (domain.Machine, bool, error) {
	for _, m := range s.machines {
		if m.ID == id {
			return m, true, nil
		}
	}
	return domain.Machine{}, false, nil
}
func (s *relayHostStore) SaveMachine(_ context.Context, _ domain.Machine) error { return nil }
func (s *relayHostStore) DeleteMachine(_ context.Context, _ uuid.UUID) error    { return nil }

func newRelayServer(t *testing.T) *mcp.Server {
	t.Helper()
	srv, err := mcp.NewServer(mcp.Backend{
		Hosts: &relayHostStore{
			machines: []domain.Machine{
				{
					ID:            uuid.New(),
					RemoteAddress: "10.20.30.40",
					RemotePort:    "22",
					Name:          "relay-test-box",
					Attachment:    map[string]string{"auth": "none"},
				},
			},
		},
		ServerVersion: "0.9.0",
		DeviceName:    "relay-host",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func TestRelayOverUnixSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket relay test runs on unix platforms")
	}
	dir, err := os.MkdirTemp("", "tm-relay-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	sockPath := filepath.Join(dir, "agent.sock")
	tr, err := mcp.StartTransport(newRelayServer(t), sockPath)
	if err != nil {
		t.Fatalf("StartTransport: %v", err)
	}
	defer func() { _ = tr.Close() }()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"relay-test"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_hosts","arguments":{}}}`,
	}, "\n") + "\n"

	var stdout, stderr bytes.Buffer
	code := run([]string{"--socket", sockPath}, strings.NewReader(input), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("relay exited %d, stderr=%q", code, stderr.String())
	}

	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSON-RPC replies (init + list_hosts), got %d:\n%s", len(lines), stdout.String())
	}
	foundHost := false
	foundServerInfo := false
	for _, line := range lines {
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("invalid JSON line %q: %v", line, err)
		}
		if res, ok := msg["result"].(map[string]any); ok {
			if info, ok := res["serverInfo"].(map[string]any); ok && info["name"] == mcp.ServerName {
				foundServerInfo = true
			}
		}
		if strings.Contains(line, "relay-test-box") {
			foundHost = true
		}
	}
	if !foundServerInfo {
		t.Fatalf("expected serverInfo.name=%q in relayed output:\n%s", mcp.ServerName, stdout.String())
	}
	if !foundHost {
		t.Fatalf("expected relay-test-box in relayed output:\n%s", stdout.String())
	}
}

func TestRelayOverLoopbackTokenEndpoint(t *testing.T) {
	epPath := filepath.Join(t.TempDir(), "agent.endpoint")
	tr, err := mcp.StartLoopbackTransport(newRelayServer(t), epPath)
	if err != nil {
		t.Fatalf("StartLoopbackTransport: %v", err)
	}
	defer func() { _ = tr.Close() }()

	input := `{"jsonrpc":"2.0","id":10,"method":"ping"}` + "\n"
	var stdout, stderr bytes.Buffer
	code := run([]string{"--endpoint", epPath}, strings.NewReader(input), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("loopback relay exited %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"id":10`) || !strings.Contains(stdout.String(), `"result":{}`) {
		t.Fatalf("unexpected loopback relay stdout: %q", stdout.String())
	}
}

func TestRelayUnreachableEndpointReturnsClearError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.sock")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--socket", missing}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("expected exit code 1 for missing socket, got %d", code)
	}
	if !strings.Contains(stderr.String(), "Tamigo's MCP server is not running") {
		t.Fatalf("expected actionable stderr message, got %q", stderr.String())
	}
}

func TestRelayAutoLaunchesWhenDefaultSocketMissing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket relay test runs on unix platforms")
	}
	dir, err := os.MkdirTemp("", "tm-autolaunch-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	sockPath := filepath.Join(dir, "agent.sock")
	srv := newRelayServer(t)
	var (
		trMu sync.Mutex
		tr   *mcp.Transport
	)
	t.Cleanup(func() {
		trMu.Lock()
		defer trMu.Unlock()
		if tr != nil {
			_ = tr.Close()
		}
	})

	var launchCalls int
	origDefault := defaultSocketPathFn
	origLaunch := launchAppFn
	origWait := defaultAutoLaunchWait
	defaultSocketPathFn = func() (string, error) { return sockPath, nil }
	launchAppFn = func(_ context.Context) error {
		launchCalls++
		go func() {
			started, err := mcp.StartTransport(srv, sockPath)
			if err == nil {
				trMu.Lock()
				tr = started
				trMu.Unlock()
			}
		}()
		return nil
	}
	defaultAutoLaunchWait = 2 * time.Second
	t.Cleanup(func() {
		defaultSocketPathFn = origDefault
		launchAppFn = origLaunch
		defaultAutoLaunchWait = origWait
	})

	t.Setenv("TAMIGO_MCP_SOCKET", "")
	t.Setenv("TAMIGO_SOCKET", "")
	t.Setenv("TAMIO_MCP_SOCKET", "")
	t.Setenv("TAMIO_SOCKET", "")
	t.Setenv("TAMIGO_MCP_ENDPOINT", "")
	t.Setenv("TAMIO_MCP_ENDPOINT", "")

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"autolaunch-test"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_hosts","arguments":{}}}`,
	}, "\n") + "\n"

	var stdout, stderr bytes.Buffer
	code := run([]string{"--socket", sockPath}, strings.NewReader(input), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("relay exited %d, stderr=%q", code, stderr.String())
	}
	if launchCalls != 1 {
		t.Fatalf("launchCalls = %d, want 1", launchCalls)
	}
	if !strings.Contains(stdout.String(), "relay-test-box") {
		t.Fatalf("expected relay-test-box in output, got:\n%s", stdout.String())
	}
}

func TestRelaySkipsAutoLaunchForCustomSocketOrNoLaunchFlag(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket relay test runs on unix platforms")
	}
	dir, err := os.MkdirTemp("", "tm-nolaunch-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	defaultSock := filepath.Join(dir, "default.sock")
	customSock := filepath.Join(dir, "custom.sock")

	var launchCalls int
	origDefault := defaultSocketPathFn
	origLaunch := launchAppFn
	defaultSocketPathFn = func() (string, error) { return defaultSock, nil }
	launchAppFn = func(_ context.Context) error {
		launchCalls++
		return nil
	}
	t.Cleanup(func() {
		defaultSocketPathFn = origDefault
		launchAppFn = origLaunch
	})

	var stdout, stderr bytes.Buffer
	if code := run([]string{"--socket", customSock}, strings.NewReader(""), &stdout, &stderr); code == 0 {
		t.Fatal("expected failure for missing custom socket")
	}
	if launchCalls != 0 {
		t.Fatalf("custom socket triggered launchCalls = %d, want 0", launchCalls)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--socket", defaultSock, "--no-launch"}, strings.NewReader(""), &stdout, &stderr); code == 0 {
		t.Fatal("expected failure for missing default socket with --no-launch")
	}
	if launchCalls != 0 {
		t.Fatalf("--no-launch triggered launchCalls = %d, want 0", launchCalls)
	}
}

func TestTamigoSkillDocumentsAllMCPTools(t *testing.T) {
	skillPath := filepath.Join("..", "..", "skills", "tamigo", "SKILL.md")
	raw, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatalf("read %s: %v", skillPath, err)
	}
	content := string(raw)
	for _, td := range mcp.ToolDefinitions() {
		if !strings.Contains(content, "`"+td.Name+"`") {
			t.Errorf("skills/tamigo/SKILL.md is missing MCP tool %q", td.Name)
		}
	}
	if !strings.Contains(content, "name: tamigo") {
		t.Error("skills/tamigo/SKILL.md missing frontmatter name: tamigo")
	}
	if !strings.Contains(content, "tamigo://hosts") {
		t.Error("skills/tamigo/SKILL.md missing resource tamigo://hosts")
	}
}
