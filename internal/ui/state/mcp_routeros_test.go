package state

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/mcp"
	"github.com/google/uuid"
	xssh "golang.org/x/crypto/ssh"
)

// execServer answers exec requests and records exactly what was sent.
type execServer struct {
	host, port string
	mu         sync.Mutex
	commands   []string
}

func (s *execServer) received() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...)
}

func startExecServer(t *testing.T, version string, reply func(command string) (string, uint32)) *execServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := xssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	config := &xssh.ServerConfig{NoClientAuth: true, ServerVersion: version}
	config.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s := &execServer{}
	s.host, s.port, _ = net.SplitHostPort(ln.Addr().String())

	session := func(ch xssh.Channel, reqs <-chan *xssh.Request) {
		defer ch.Close()
		for req := range reqs {
			var exec struct{ Command string }
			if req.Type != "exec" || xssh.Unmarshal(req.Payload, &exec) != nil {
				_ = req.Reply(false, nil)
				continue
			}
			s.mu.Lock()
			s.commands = append(s.commands, exec.Command)
			s.mu.Unlock()
			_ = req.Reply(true, nil)
			output, status := reply(exec.Command)
			_, _ = ch.Write([]byte(output))
			_, _ = ch.SendRequest("exit-status", false, xssh.Marshal(struct{ Status uint32 }{status}))
			return
		}
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, chans, reqs, err := xssh.NewServerConn(conn, config)
				if err != nil {
					return
				}
				go xssh.DiscardRequests(reqs)
				for nc := range chans {
					if ch, chReqs, err := nc.Accept(); err == nil {
						go session(ch, chReqs)
					}
				}
			}()
		}
	}()
	return s
}

func startRouterOS(t *testing.T) *execServer {
	return startExecServer(t, "SSH-2.0-ROSSSH", func(command string) (string, uint32) {
		switch {
		case strings.Contains(command, "sh -c '"):
			return "syntax error (line 1 column 7)\r\n", 1
		case command == "nosuchcommand":
			return "bad command name nosuchcommand (line 1 column 1)\r\n", 1
		}
		return "line 1\r\nline 2\r\n", 0
	})
}

func startPOSIX(t *testing.T) *execServer {
	return startExecServer(t, "SSH-2.0-OpenSSH_9.9", func(string) (string, uint32) {
		return "hi\n\n" + mcp.ExitMarker + "3\n", 0
	})
}

func saveExecMachine(t *testing.T, st *AppState, s *execServer) domain.Machine {
	t.Helper()
	m := domain.Machine{ID: uuid.New(), Name: s.port, RemoteAddress: s.host, RemotePort: s.port}
	m.SetSignsInWithoutCredentials(true)
	if err := st.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	return m
}

func runMCP(t *testing.T, st *AppState, command string, sudo bool, machines ...domain.Machine) []mcp.RunResult {
	t.Helper()
	results, err := (&mcpAdapter{state: st}).RunCommand(context.Background(), mcp.RunCommandRequest{
		Machines: machines, Command: command, Sudo: sudo, Timeout: 20 * time.Second,
	})
	if err != nil || len(results) != len(machines) {
		t.Fatalf("RunCommand = %+v, %v", results, err)
	}
	return results
}

func TestMCPRunCommandSendsRouterOSCommandsUnchanged(t *testing.T) {
	st := newTestAppState(t, nil)
	server := startRouterOS(t)
	m := saveExecMachine(t, st, server)
	command := `:put "it's"; /ip/dhcp-server/lease/print count-only`

	got := runMCP(t, st, command, false, m)[0]
	if got.Error != nil || got.ExitCode == nil || *got.ExitCode != 0 || got.Output != "line 1\nline 2\n" {
		t.Fatalf("result = %+v", got)
	}
	if sent := server.received(); !reflect.DeepEqual(sent, []string{command}) {
		t.Fatalf("sent %q, want the command unchanged", sent)
	}

	got = runMCP(t, st, "nosuchcommand", false, m)[0]
	if got.Error != nil || got.ExitCode == nil || *got.ExitCode != 1 || !strings.HasPrefix(got.Output, "bad command name") {
		t.Fatalf("failing command = %+v, want the router's exit code 1 and message", got)
	}
}

func TestMCPRunCommandRefusesSudoOnRouterOS(t *testing.T) {
	st := newTestAppState(t, nil)
	server := startRouterOS(t)
	m := saveExecMachine(t, st, server)

	got := runMCP(t, st, "/system/resource/print", true, m)[0]
	if got.ExitCode != nil || got.Error == nil || *got.Error != errRouterOSSudo.Error() {
		t.Fatalf("result = %+v, want %v", got, errRouterOSSudo)
	}
	if sent := server.received(); len(sent) != 0 {
		t.Fatalf("sent %q after refusing sudo", sent)
	}
}

func TestMCPRunCommandPicksTheFormPerServer(t *testing.T) {
	st := newTestAppState(t, nil)
	router, linux := startRouterOS(t), startPOSIX(t)
	command := ":put 1"

	got := runMCP(t, st, command, false, saveExecMachine(t, st, router), saveExecMachine(t, st, linux))
	if got[0].ExitCode == nil || *got[0].ExitCode != 0 {
		t.Fatalf("RouterOS result = %+v", got[0])
	}
	if got[1].ExitCode == nil || *got[1].ExitCode != 3 || got[1].Output != "hi\n" {
		t.Fatalf("POSIX result = %+v, want the marker's exit code 3", got[1])
	}
	if sent := router.received(); !reflect.DeepEqual(sent, []string{command}) {
		t.Fatalf("RouterOS was sent %q", sent)
	}
	if sent := linux.received(); !reflect.DeepEqual(sent, []string{mcp.WrapCommand(command, false)}) {
		t.Fatalf("POSIX was sent %q", sent)
	}
}

func TestMCPRunCommandReportsConnectionFailure(t *testing.T) {
	st := newTestAppState(t, nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	got := runMCP(t, st, "true", false, saveExecMachine(t, st, &execServer{host: host, port: port}))[0]
	if got.ExitCode != nil || got.Error == nil {
		t.Fatalf("result = %+v, want an error and no exit code", got)
	}
}
