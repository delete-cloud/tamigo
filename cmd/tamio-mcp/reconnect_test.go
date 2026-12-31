//go:build !ios && !android

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/mcp"
)

const initLine = `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"relay-test"}}}`
const readyLine = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
const hostsLine = `{"jsonrpc":"2.0","id":1234567890123456789,"method":"tools/call","params":{"name":"list_hosts","arguments":{}}}`

type testRelay struct {
	t    *testing.T
	in   *io.PipeWriter
	out  chan string
	done chan int
}

func startRelay(t *testing.T, args ...string) *testRelay {
	t.Helper()
	stdin, in := io.Pipe()
	stdout, out := io.Pipe()
	r := &testRelay{t, in, make(chan string, 16), make(chan int, 1)}
	go func() {
		defer close(r.out)
		lines := bufio.NewScanner(stdout)
		for lines.Scan() {
			r.out <- lines.Text()
		}
	}()
	go func() {
		code := run(args, stdin, out, io.Discard)
		stdin.Close()
		out.Close()
		r.done <- code
	}()
	t.Cleanup(func() { in.Close(); stdout.Close() })
	return r
}

func (r *testRelay) send(line string) {
	r.t.Helper()
	if _, err := fmt.Fprintln(r.in, line); err != nil {
		r.t.Fatal("client pipe closed:", err)
	}
}

func (r *testRelay) expect(parts ...string) {
	r.t.Helper()
	select {
	case line, ok := <-r.out:
		if !ok {
			r.t.Fatal("relay closed stdout")
		}
		if !json.Valid([]byte(line)) {
			r.t.Fatalf("invalid RPC: %q", line)
		}
		for _, part := range parts {
			if !strings.Contains(line, part) {
				r.t.Fatalf("missing %q in %s", part, line)
			}
		}
	case <-time.After(5 * time.Second):
		r.t.Fatal("response timeout")
	}
}

func (r *testRelay) finish() {
	r.t.Helper()
	r.in.Close()
	select {
	case code := <-r.done:
		if code != 0 {
			r.t.Fatalf("exit %d", code)
		}
	case <-time.After(3 * time.Second):
		r.t.Fatal("relay did not exit on stdin EOF")
	}
}

// macOS limits Unix socket paths to 104 bytes, including the test name.
func relayTestPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "tm-relay-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "mcp")
}

func TestRelayRestart(t *testing.T) {
	for _, kind := range []string{"socket", "endpoint"} {
		t.Run(kind, func(t *testing.T) {
			if kind == "socket" && runtime.GOOS == "windows" {
				t.Skip("Unix only")
			}
			path := relayTestPath(t)
			start := func() io.Closer {
				srv := newRelayServer(t)
				if kind == "endpoint" {
					tr, err := mcp.StartLoopbackTransport(srv, path)
					if err != nil {
						t.Fatal(err)
					}
					return tr
				}
				tr, err := mcp.StartTransport(srv, path)
				if err != nil {
					t.Fatal(err)
				}
				return tr
			}
			tr := start()
			defer func() { tr.Close() }()
			r := startRelay(t, "--no-launch", "--"+kind, path)
			r.send(initLine)
			r.expect(`"id":"init"`, `"serverInfo"`)
			r.send(readyLine)
			for i := 0; i < 2; i++ {
				r.send(hostsLine)
				r.expect(`"id":1234567890123456789`, "relay-test-box")
				if err := tr.Close(); err != nil {
					t.Fatal(err)
				}
				r.send(`{"jsonrpc":"2.0","id":"down","method":"ping"}`)
				r.expect(`"id":"down"`, `"error"`)
				tr = start()
			}
			r.send(hostsLine)
			r.expect(`"id":1234567890123456789`, "relay-test-box")
			tr.Close()
			r.finish()
		})
	}
}

// A full server can stop reading new calls until its handlers finish writing.
// net.Pipe makes this backpressure deterministic without relying on socket sizes.
func TestRelayDrainsRepliesDuringBlockedWrite(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	if err := server.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	input := make(chan frame)
	var out strings.Builder
	r := relay{input: input, output: &out, pending: make(map[string]bool)}
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() { done <- r.serve(ctx, client, bufio.NewReader(client), "") }()
	rd := bufio.NewReader(server)
	const batch = 18
	for i := 0; i <= batch; i++ {
		line := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call"}`, i)
		select {
		case input <- frame{line: line}:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if i == batch {
			// The last write cannot finish until we drain all previous replies.
			for id := range batch {
				if _, err := fmt.Fprintf(server, "{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":{}}\n", id); err != nil {
					t.Fatal("reply blocked:", err)
				}
			}
		}
		if got, err := rd.ReadString('\n'); err != nil || got != line+"\n" {
			t.Fatalf("request %d: %q, %v", i, got, err)
		}
	}
	if _, err := fmt.Fprintf(server, "{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":{}}\n", batch); err != nil {
		t.Fatal(err)
	}
	close(input)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), `"result"`) != batch+1 {
		t.Fatal("missing replies")
	}
}

func TestRelayHandshakeLongID(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	if err := client.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	id := `"` + strings.Repeat("a", 70000) + `"`
	r := relay{initLine: strings.Replace(initLine, `"init"`, id, 1), initID: id, version: "2025-06-18"}
	go func() {
		defer server.Close()
		if _, err := bufio.NewReader(server).ReadString('\n'); err == nil {
			fmt.Fprintf(server, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"tamigo"}}}`+"\n", id)
		}
	}()
	if !r.handshake(client, bufio.NewReaderSize(client, 64<<10)) {
		t.Fatal("handshake rejected a valid long request ID")
	}
}
