package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/delete-cloud/tamigo/internal/mcp"
)

// The client owns stdio for the lifetime of the relay. Each Tamigo connection
// owns a separate MCP session. Never retain tool arguments for replay.
type relay struct {
	input       <-chan frame
	pending     map[string]bool
	output      io.Writer
	initLine    string
	initID      string
	version     string
	initialized bool
}

type frame struct {
	line string
	err  error
}

func clientFrames(ctx context.Context, in io.Reader) <-chan frame {
	ch := make(chan frame)
	go func() {
		defer close(ch)
		scan := bufio.NewScanner(in)
		scan.Buffer(nil, (4<<20)+2) // Tamigo accepts 4 MiB plus CRLF.
		for scan.Scan() {
			select {
			case ch <- frame{line: scan.Text()}:
			case <-ctx.Done():
				return
			}
		}
		if err := scan.Err(); err != nil {
			select {
			case ch <- frame{err: err}:
			case <-ctx.Done():
			}
		}
	}()
	return ch
}

func bridge(ctx context.Context, cfg config, conn net.Conn, stdin io.Reader, stdout io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r := relay{input: clientFrames(ctx, stdin), output: stdout, pending: make(map[string]bool)}
	reader := bufio.NewReaderSize(conn, 64<<10)
	var first string
	for {
		err := r.serve(ctx, conn, reader, first)
		if err != nil || ctx.Err() != nil || r.input == nil || r.version == "" {
			return err
		}
		conn, reader, first, err = r.reconnect(ctx, cfg)
		if err != nil || conn == nil {
			return err
		}
	}
}

type envelope struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
}

func (e envelope) key() string {
	if len(e.ID) == 0 {
		return ""
	}
	// Match the server's JSON encoding without losing integer precision.
	id, _ := json.Marshal(e.ID)
	return string(id)
}

func (r *relay) unavailable(id string, reason string) error {
	if id == "" {
		return nil
	}
	_, err := fmt.Fprintf(r.output, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":%q}}`+"\n", id, reason)
	return err
}

// The reader is scoped to one connection. Discard a partial JSON line at EOF
// rather than joining it to the next server's first reply.
func serverReplies(ctx context.Context, reader *bufio.Reader) <-chan string {
	replies := make(chan string)
	go func() {
		defer close(replies)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			select {
			case replies <- line:
			case <-ctx.Done():
				return
			}
		}
	}()
	return replies
}

// Register pending requests on the event loop before starting the write.
// Only the socket write runs asynchronously. Closing conn unblocks it on exit.
func (r *relay) send(conn net.Conn, line string) <-chan error {
	var req envelope
	if json.Unmarshal([]byte(line), &req) == nil {
		if id := req.key(); id != "" {
			r.pending[id] = true
			if req.Method == "initialize" && r.initID == "" {
				r.initLine, r.initID = line, id
			}
		} else if req.Method == "notifications/initialized" {
			r.initialized = true
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := io.WriteString(conn, line+"\n")
		done <- err
	}()
	return done
}

func (r *relay) reply(line string) error {
	var resp envelope
	if json.Unmarshal([]byte(line), &resp) == nil && resp.Method == "" {
		id := resp.key()
		delete(r.pending, id)
		if r.initID != "" && id == r.initID && r.version == "" {
			r.version = r.initVersion(line)
			if r.version == "" {
				r.initLine, r.initID = "", ""
			}
		}
	}
	_, err := io.WriteString(r.output, line)
	return err
}

// Only this loop writes to the client. A request that triggered a successful
// on-demand reconnect hasn't been sent yet and must precede later input.
func (r *relay) serve(ctx context.Context, conn net.Conn, reader *bufio.Reader, first string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	replies := serverReplies(ctx, reader)
	var writing <-chan error
	if first != "" {
		writing = r.send(conn, first)
	}
	for r.input != nil || len(r.pending) > 0 {
		// Serialize requests without blocking replies. The server may need to
		// finish writing a response before it can accept the next request.
		input := r.input
		if writing != nil {
			input = nil
		}
		select {
		case err := <-writing:
			if err != nil {
				return r.disconnected(ctx)
			}
			writing = nil
		case <-ctx.Done():
			return ctx.Err()
		case f, ok := <-input:
			if !ok {
				r.input = nil
				if cw, ok := conn.(interface{ CloseWrite() error }); ok {
					cw.CloseWrite()
				}
				continue // drain pending replies, but never reconnect after stdin EOF
			}
			if f.err != nil {
				return f.err
			}
			writing = r.send(conn, f.line)
		case line, ok := <-replies:
			if !ok {
				return r.disconnected(ctx)
			}
			if err := r.reply(line); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *relay) disconnected(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for id := range r.pending {
		if err := r.unavailable(id, "Tamigo disconnected. The outcome is unknown. Check before retrying."); err != nil {
			return err
		}
	}
	clear(r.pending)
	return nil
}

func (r *relay) initVersion(line string) string {
	var reply struct {
		envelope
		Result struct {
			ProtocolVersion string
			ServerInfo      struct{ Name string }
		}
		Error json.RawMessage
	}
	if json.Unmarshal([]byte(line), &reply) != nil || reply.key() != r.initID || reply.Method != "" || len(reply.Error) > 0 || reply.Result.ServerInfo.Name != mcp.ServerName {
		return ""
	}
	return reply.Result.ProtocolVersion
}

// Retry in the background during an update (including a Keychain prompt).
// After extended downtime, only dial on demand. Never relaunch a closed app.
func (r *relay) reconnect(ctx context.Context, cfg config) (net.Conn, *bufio.Reader, string, error) {
	start := time.Now()
	delay := 100 * time.Millisecond
	for {
		var retry <-chan time.Time
		if time.Since(start) < 10*time.Minute {
			retry = time.After(delay)
		}
		var first string
		select {
		case <-ctx.Done():
			return nil, nil, "", ctx.Err()
		case f, ok := <-r.input:
			if !ok || f.err != nil {
				return nil, nil, "", f.err
			}
			first = f.line
		case <-retry:
			delay = min(2*delay, 5*time.Second)
		}
		if conn, reader := r.restore(ctx, cfg); conn != nil {
			return conn, reader, first, nil
		}
		var req envelope
		if first != "" && json.Unmarshal([]byte(first), &req) == nil {
			if req.Method == "notifications/initialized" && len(req.ID) == 0 {
				r.initialized = true
			}
			if err := r.unavailable(req.key(), "Tamigo is unavailable. This request was not sent."); err != nil {
				return nil, nil, "", err
			}
		}
	}
}

func (r *relay) restore(ctx context.Context, cfg config) (net.Conn, *bufio.Reader) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := dialTarget(ctx, cfg)
	if err != nil {
		return nil, nil
	}
	deadline, _ := ctx.Deadline()
	reader := bufio.NewReaderSize(conn, 64<<10)
	if conn.SetDeadline(deadline) != nil || !r.handshake(conn, reader) || conn.SetDeadline(time.Time{}) != nil {
		conn.Close()
		return nil, nil
	}
	return conn, reader
}

// Consume the new server's acknowledgement privately. The stdio client has
// already negotiated its protocol version and must not see a second reply.
func (r *relay) handshake(conn net.Conn, reader *bufio.Reader) bool {
	if _, err := io.WriteString(conn, r.initLine+"\n"); err != nil {
		return false
	}
	// An initialize response echoes the client ID, which may exceed the
	// reader's 64 KiB buffer. Keep the same framing as the initial reply.
	ack, err := reader.ReadString('\n')
	if err != nil || r.initVersion(ack) != r.version {
		return false
	}
	if r.initialized {
		_, err = io.WriteString(conn, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
	}
	return err == nil
}
