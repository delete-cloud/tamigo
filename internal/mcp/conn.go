//go:build !ios && !android

package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	maxRPCMessageBytes  = 4 * 1024 * 1024 // 4 MiB per JSON-RPC line
	initialAcceptDelay  = 5 * time.Millisecond
	maxAcceptRetryDelay = time.Second
)

// serveConn serves newline-delimited JSON-RPC 2.0 messages on conn using server.
// Session handshake (initialize), notifications, and pings run synchronously so pipelined
// initialize -> tools/call is strictly ordered. Tool/resource requests run concurrently
// up to server.maxConnConcurrency so long-running approvals/commands do not block reads
// while preventing unbounded goroutine creation; writes are serialized per connection.
func serveConn(ctx context.Context, conn net.Conn, server *Server) {
	session := NewSession()
	reader := bufio.NewReaderSize(conn, 64*1024)

	maxConc := DefaultMaxConnConcurrentRequests
	if server != nil && server.maxConnConcurrency > 0 {
		maxConc = server.maxConnConcurrency
	}
	connSem := make(chan struct{}, maxConc)

	var (
		writeMu sync.Mutex
		wg      sync.WaitGroup
	)
	defer wg.Wait()

	writeLine := func(reply string) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_, _ = io.WriteString(conn, reply+"\n")
	}

	for {
		line, err := readBoundedLine(reader, maxRPCMessageBytes)
		if len(line) > 0 {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" {
				if isSynchronousRPC(trimmed) {
					if reply, ok := server.HandleLine(ctx, trimmed, session); ok {
						writeLine(reply)
					}
				} else {
					select {
					case connSem <- struct{}{}:
					case <-ctx.Done():
						return
					}
					wg.Add(1)
					go func(payload string) {
						defer wg.Done()
						defer func() { <-connSem }()
						if reply, ok := server.HandleLine(ctx, payload, session); ok {
							writeLine(reply)
						}
					}(trimmed)
				}
			}
		}
		if err != nil {
			if errors.Is(err, errLineTooLarge) {
				writeLine(encodeRPCError(nil, rpcCodeInvalidRequest, "Message exceeds maximum size"))
			}
			return
		}
	}
}

func isSynchronousRPC(payload string) bool {
	var peek struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal([]byte(payload), &peek); err != nil {
		return true
	}
	switch peek.Method {
	case "initialize", "ping", "notifications/initialized", "notifications/cancelled":
		return true
	default:
		return false
	}
}

// waitAcceptBackoff sleeps with exponential backoff (5ms -> 1s) after a transient Accept error,
// returning false immediately if ctx is canceled.
func waitAcceptBackoff(ctx context.Context, prevDelay time.Duration) (time.Duration, bool) {
	delay := prevDelay * 2
	if delay < initialAcceptDelay {
		delay = initialAcceptDelay
	}
	if delay > maxAcceptRetryDelay {
		delay = maxAcceptRetryDelay
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return 0, false
	case <-timer.C:
		return delay, true
	}
}

var errLineTooLarge = errors.New("mcp: json-rpc line exceeds maximum allowed size")

func readBoundedLine(r *bufio.Reader, limit int) (string, error) {
	var buf bytes.Buffer
	for {
		frag, isPrefix, err := r.ReadLine()
		if buf.Len()+len(frag) > limit {
			return "", errLineTooLarge
		}
		buf.Write(frag)
		if err != nil {
			return buf.String(), err
		}
		if !isPrefix {
			return buf.String(), nil
		}
	}
}
