//go:build ios || android

package terminal

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed mobile_term.html
var mobileTerminalHTML string

const (
	mobileInitPlaceholder = `/*__TAMIO_INIT__*/{ sessionId: "", fontSize: 13 }`
	maxPendingMobileChunks = 256
)

type mobileBridgeService struct{}

var (
	mobileBridgeOnce sync.Once
	mobileSessionsMu sync.RWMutex
	mobileSessions   = make(map[string]*mobileWebViewRenderer)
)

func ensureMobileBridgeBound() {
	mobileBridgeOnce.Do(func() {
		mygo.BindAs("TamioMobileTerm", &mobileBridgeService{})
	})
}

// Ready is invoked by mobile_term.html once the WebView DOM + script are ready,
// flushing any PTY output chunks that arrived while the page was loading.
func (*mobileBridgeService) Ready(_ context.Context, sessionID string) error {
	mobileSessionsMu.RLock()
	r := mobileSessions[sessionID]
	mobileSessionsMu.RUnlock()
	if r == nil {
		return nil
	}
	r.markReadyAndFlush()
	return nil
}

// Input receives base64-encoded user keystrokes / IME text from the embedded WebView.
func (*mobileBridgeService) Input(_ context.Context, sessionID, b64Data string) error {
	mobileSessionsMu.RLock()
	r := mobileSessions[sessionID]
	mobileSessionsMu.RUnlock()
	if r == nil {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(b64Data)
	if err != nil {
		return err
	}
	return r.handleWebInput(raw)
}

// Resize forwards terminal dimension updates from the embedded WebView to the SSH PTY.
func (*mobileBridgeService) Resize(_ context.Context, sessionID string, cols, rows int) error {
	mobileSessionsMu.RLock()
	r := mobileSessions[sessionID]
	mobileSessionsMu.RUnlock()
	if r == nil {
		return nil
	}
	return r.Resize(cols, rows)
}

// DirChange forwards OSC 7 working-directory changes detected in the WebView.
func (*mobileBridgeService) DirChange(_ context.Context, sessionID, dir string) error {
	mobileSessionsMu.RLock()
	r := mobileSessions[sessionID]
	mobileSessionsMu.RUnlock()
	if r != nil && r.cb.OnDirChange != nil {
		r.cb.OnDirChange(dir)
	}
	return nil
}

// Title forwards OSC 0/2 title updates detected in the WebView.
func (*mobileBridgeService) Title(_ context.Context, sessionID, title string) error {
	mobileSessionsMu.RLock()
	r := mobileSessions[sessionID]
	mobileSessionsMu.RUnlock()
	if r != nil && r.cb.OnTitle != nil {
		r.cb.OnTitle(title)
	}
	return nil
}

type mobileWebViewRenderer struct {
	id         string
	conn       PTYConn
	cb         RendererCallbacks
	wv         *mygo.WebView
	ctrlSig    *ui.Signal[bool]
	altSig     *ui.Signal[bool]
	ctrlActive atomic.Bool
	altActive  atomic.Bool

	writeMu       sync.Mutex
	ready         bool
	pendingChunks []string
	pendingFont   float32

	closeOnce sync.Once
	stopCh    chan struct{}
}

func buildMobileTerminalHTML(sessionID string, fontSize int) string {
	if fontSize < 8 || fontSize > 48 {
		fontSize = 13
	}
	cfg, err := json.Marshal(struct {
		SessionID string `json:"sessionId"`
		FontSize  int    `json:"fontSize"`
	}{
		SessionID: sessionID,
		FontSize:  fontSize,
	})
	if err != nil {
		return mobileTerminalHTML
	}
	return strings.Replace(mobileTerminalHTML, mobileInitPlaceholder, string(cfg), 1)
}

func newPlatformRenderer(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
	if conn == nil {
		return nil, fmt.Errorf("terminal: PTY connection must not be nil")
	}
	ensureMobileBridgeBound()

	var wv *mygo.WebView
	if wins := mygo.Windows(); len(wins) > 0 {
		created, err := wins[0].NewWebView(mygo.WebViewOptions{
			BackgroundColor: "#121316",
		})
		if err != nil {
			return nil, fmt.Errorf("terminal: create mobile WebView: %w", err)
		}
		wv = created
	}

	r := &mobileWebViewRenderer{
		id:      cb.SessionID,
		conn:    conn,
		cb:      cb,
		wv:      wv,
		ctrlSig: ui.NewSignal(false),
		altSig:  ui.NewSignal(false),
		stopCh:  make(chan struct{}),
	}

	mobileSessionsMu.Lock()
	mobileSessions[r.id] = r
	mobileSessionsMu.Unlock()

	if wv != nil {
		html := buildMobileTerminalHTML(r.id, cb.Prefs.TerminalFontSize)
		wv.Page().LoadHTML(html, "mygo://localhost")
	}

	go r.readLoop()
	return r, nil
}

func (r *mobileWebViewRenderer) post(fn func()) {
	if r.cb.PostFn != nil {
		r.cb.PostFn(fn)
		return
	}
	fn()
}

func (r *mobileWebViewRenderer) markReadyAndFlush() {
	r.writeMu.Lock()
	r.ready = true
	queued := r.pendingChunks
	r.pendingChunks = nil
	font := r.pendingFont
	r.pendingFont = 0
	r.writeMu.Unlock()

	if r.wv == nil || r.wv.IsDestroyed() {
		return
	}
	if font > 0 {
		_, _ = r.wv.Page().Eval(fmt.Sprintf("window.__tamioTermSetFontSize && window.__tamioTermSetFontSize(%d)", int(font)))
	}
	for _, encoded := range queued {
		if r.wv.IsDestroyed() {
			return
		}
		_, _ = r.wv.Page().Eval(fmt.Sprintf("window.__tamioTermWrite && window.__tamioTermWrite(%q)", encoded))
	}
}

func (r *mobileWebViewRenderer) enqueueOrEvalChunk(encoded string) {
	if r.wv == nil || r.wv.IsDestroyed() {
		return
	}
	r.writeMu.Lock()
	if !r.ready {
		if len(r.pendingChunks) >= maxPendingMobileChunks {
			r.pendingChunks = r.pendingChunks[1:]
		}
		r.pendingChunks = append(r.pendingChunks, encoded)
		r.writeMu.Unlock()
		return
	}
	r.writeMu.Unlock()
	_, _ = r.wv.Page().Eval(fmt.Sprintf("window.__tamioTermWrite && window.__tamioTermWrite(%q)", encoded))
}

func (r *mobileWebViewRenderer) readLoop() {
	buf := make([]byte, 4096)
	for {
		n, err := r.conn.Read(buf)
		if n > 0 {
			encoded := base64.StdEncoding.EncodeToString(buf[:n])
			r.enqueueOrEvalChunk(encoded)
		}
		if err != nil {
			if r.cb.OnExit != nil {
				r.cb.OnExit(0)
			}
			return
		}
		select {
		case <-r.stopCh:
			return
		default:
		}
	}
}

func (r *mobileWebViewRenderer) handleWebInput(raw []byte) error {
	c := r.ctrlActive.Load()
	a := r.altActive.Load()
	if (c || a) && len(raw) == 1 {
		raw = ApplyModifiers(rune(raw[0]), c, a)
		if c {
			r.ctrlActive.Store(false)
		}
		if a {
			r.altActive.Store(false)
		}
		r.post(func() {
			if c {
				r.ctrlSig.Set(false)
			}
			if a {
				r.altSig.Set(false)
			}
		})
	}
	return r.Write(raw)
}

func (r *mobileWebViewRenderer) Render() ui.Element {
	// Keep lock-free atomic mirrors synchronized with the UI modifier signals so
	// IPC bridge goroutines never read or mutate ui.Signal off the UI thread.
	ui.Effect(func() {
		r.ctrlActive.Store(r.ctrlSig.Get())
		r.altActive.Store(r.altSig.Get())
	})
	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1)).Children(func() {
		if r.wv != nil {
			ui.WebView(r.wv).Style(s.Width(s.Fill), s.Grow(1))
		} else {
			ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.Background(theme.CTerminalBg))
		}
		ExtraKeyBar(r.ctrlSig, r.altSig, func(seq []byte) {
			_ = r.Write(seq)
		}, func() {
			if text := ui.Current().Clipboard().Text(); text != "" {
				_ = r.Write([]byte(text))
			}
		})
	})
}

func (r *mobileWebViewRenderer) Write(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	_, err := r.conn.Write(data)
	return err
}

func (r *mobileWebViewRenderer) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return fmt.Errorf("terminal: invalid size %dx%d", cols, rows)
	}
	return r.conn.Resize(cols, rows)
}

func (r *mobileWebViewRenderer) SetFontSize(size float32) {
	if r.wv == nil || r.wv.IsDestroyed() || size <= 0 {
		return
	}
	r.writeMu.Lock()
	if !r.ready {
		r.pendingFont = size
		r.writeMu.Unlock()
		return
	}
	r.writeMu.Unlock()
	_, _ = r.wv.Page().Eval(fmt.Sprintf("window.__tamioTermSetFontSize && window.__tamioTermSetFontSize(%d)", int(size)))
}

func (r *mobileWebViewRenderer) Close() error {
	var err error
	r.closeOnce.Do(func() {
		close(r.stopCh)
		mobileSessionsMu.Lock()
		delete(mobileSessions, r.id)
		mobileSessionsMu.Unlock()
		if r.wv != nil {
			r.wv.Destroy()
		}
		if r.conn != nil {
			err = r.conn.Close()
		}
	})
	return err
}
