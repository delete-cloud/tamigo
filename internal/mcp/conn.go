//go:build !ios && !android

package mcp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
)

const maxRPCMessageBytes = 4 * 1024 * 1024 // 4 MiB per JSON-RPC line

// serveConn serves newline-delimited JSON-RPC 2.0 messages on conn using server.
// Each request runs in its own goroutine so long-running approvals/commands do not
// block pings or read tools on the same connection; writes are serialized per connection.
func serveConn(ctx context.Context, conn net.Conn, server *Server) {
	session := NewSession()
	reader := bufio.NewReaderSize(conn, 64*1024)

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
				wg.Add(1)
				go func(payload string) {
					defer wg.Done()
					if reply, ok := server.HandleLine(ctx, payload, session); ok {
						writeLine(reply)
					}
				}(trimmed)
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
