//go:build unix && !ios && !android

package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

// Script a restart between two out-of-order replies. Only the handshake
// should reach the new server, even when a response was cut off mid-line.
func TestRelayIdleReconnectDoesNotReplayCalls(t *testing.T) {
	path := relayTestPath(t)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accept := func() (*net.UnixConn, *bufio.Reader) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		ln.SetDeadline(deadline)
		c, err := ln.AcceptUnix()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		c.SetDeadline(deadline)
		return c, bufio.NewReader(c)
	}
	expect := func(rd *bufio.Reader, want string) {
		t.Helper()
		got, err := rd.ReadString('\n')
		if err != nil || got != want+"\n" {
			t.Fatalf("got %q (%v), want %q", got, err, want)
		}
	}
	const ack = `{"jsonrpc":"2.0","id":"init","result":{"protocolVersion":"2025-06-18","serverInfo":{"name":"tamigo"}}}`
	const call = `{"jsonrpc":"2.0","id":"job","method":"tools/call","params":{"name":"mock_write"}}`
	const ping = `{"jsonrpc":"2.0","id":2,"method":"ping"}`
	const pong = `{"jsonrpc":"2.0","id":2,"result":{}}`

	r := startRelay(t, "--socket", path)
	old, rd := accept()
	r.send(initLine)
	expect(rd, initLine)
	fmt.Fprintln(old, ack)
	r.expect(ack)
	r.send(readyLine)
	expect(rd, readyLine)
	r.send(call)
	r.send(ping)
	expect(rd, call)
	expect(rd, ping)
	fmt.Fprintln(old, pong)
	fmt.Fprint(old, `{"jsonrpc":"2.0","id":"job","result":`)
	old.Close()
	r.expect(pong)
	r.expect(`"id":"job"`, `"error"`, "unknown")

	// The server comes back before the next client request. A rejected
	// handshake must not leak to stdout or admit requests.
	rejecting, rd := accept()
	expect(rd, initLine)
	fmt.Fprintln(rejecting, `{"jsonrpc":"2.0","id":"init","error":{"code":-32600,"message":"not ready"}}`)
	if b, err := rd.ReadByte(); err != io.EOF {
		t.Fatalf("forwarded data after failed handshake: %q", b)
	}
	rejecting.Close()
	next, rd := accept()
	expect(rd, initLine)
	fmt.Fprintln(next, ack)
	expect(rd, readyLine)
	r.send(ping)
	expect(rd, ping)
	fmt.Fprintln(next, pong)
	r.expect(pong)
	r.finish()
}
