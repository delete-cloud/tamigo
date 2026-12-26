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

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed mobile_term.html
var mobileTerminalHTML string

const (
	mobileInitPlaceholder = `/*__TAMIO_INIT__*/{ sessionId: "", fontSize: 13 }`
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

// Paste receives text pasted via the WebView's native paste event. Encoding and
// paste protection live solely in Go's PasteController so bracketed paste is
// never double-wrapped and risky text is confirmed once.
func (*mobileBridgeService) Paste(_ context.Context, sessionID, b64Data string) error {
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
	return r.PasteText(string(raw))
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

// Zoom forwards two-finger pinch font-size steps from mobile_term.html.
func (*mobileBridgeService) Zoom(_ context.Context, sessionID string, steps int) error {
	mobileSessionsMu.RLock()
	r := mobileSessions[sessionID]
	mobileSessionsMu.RUnlock()
	if r == nil || r.dead.Load() || steps == 0 {
		return nil
	}
	if r.cb.OnZoom != nil {
		r.cb.OnZoom(steps, false)
	}
	return nil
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
	id            string
	conn          PTYConn
	cb            RendererCallbacks
	wv            *mygo.WebView
	sticky        *MTermParityStickyMachine
	stickySig     *ui.Signal[MTermParityStickyState]
	appCursorScan mtermParityAppCursorScanner
	appCursorKeys atomic.Bool
	dead          atomic.Bool

	outputQ    *mobileOutputQueue
	paste      *PasteController
	modeScan   bracketedModeScanner
	cbLocaleMu sync.RWMutex
	locale     i18n.Locale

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
	if cb.Local {
		return nil, fmt.Errorf("terminal: local shell is desktop only")
	}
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
		id:        cb.SessionID,
		conn:      conn,
		cb:        cb,
		wv:        wv,
		sticky:    MTermParityNewStickyMachine(),
		stickySig: ui.NewSignal(MTermParityStickyState{}),
		stopCh:    make(chan struct{}),
	}
	localeFn := func() i18n.Locale {
		r.cbLocaleMu.RLock()
		loc := r.locale
		r.cbLocaleMu.RUnlock()
		return loc
	}
	locale := i18n.LocaleEN
	if cb.Prefs.Locale == "zh-CN" {
		locale = i18n.LocaleZHCN
	}
	r.locale = locale
	r.paste = newPasteController(r.Write, r.post, localeFn)
	r.paste.SetProtectionDisabled(!parseTerminalGhosttyConfig(cb.Prefs.GhosttyConfig).pasteProtection)
	r.outputQ = newMobileOutputQueue(
		maxPendingMobileChunks,
		func(encoded string) {
			if r.wv == nil || r.wv.IsDestroyed() {
				return
			}
			_, _ = r.wv.Page().Eval(fmt.Sprintf("window.__tamioTermWrite && window.__tamioTermWrite(%q)", encoded))
		},
		func(size float32) {
			if r.wv == nil || r.wv.IsDestroyed() {
				return
			}
			_, _ = r.wv.Page().Eval(fmt.Sprintf("window.__tamioTermSetFontSize && window.__tamioTermSetFontSize(%d)", int(size)))
		},
	)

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
	if r.outputQ != nil {
		r.outputQ.MarkReadyAndFlush()
	}
}

func (r *mobileWebViewRenderer) enqueueOrEvalChunk(encoded string) {
	if r.wv == nil || r.wv.IsDestroyed() || r.outputQ == nil {
		return
	}
	r.outputQ.EnqueueChunk(encoded)
}

func (r *mobileWebViewRenderer) readLoop() {
	buf := make([]byte, 4096)
	for {
		n, err := r.conn.Read(buf)
		if n > 0 {
			// readLoop is the only goroutine feeding modeScan.
			r.modeScan.Feed(buf[:n])
			r.paste.SetBracketed(r.modeScan.Enabled())
			r.appCursorScan.Feed(buf[:n])
			r.appCursorKeys.Store(r.appCursorScan.Enabled())
			encoded := base64.StdEncoding.EncodeToString(buf[:n])
			r.enqueueOrEvalChunk(encoded)
		}
		if err != nil {
			r.dead.Store(true)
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
	if len(raw) == 0 || r.dead.Load() {
		return nil
	}
	out, _ := mtermParityProcessWebInput(r.sticky, raw)
	r.post(func() {
		// Publish the machine's state at execution time so a callback queued before
		// unmount/cleanup cannot overwrite the reset chip state with a stale snapshot.
		if r.sticky != nil && r.stickySig != nil {
			r.stickySig.Set(r.sticky.Snapshot())
		}
	})
	return r.Write(out)
}

func (r *mobileWebViewRenderer) Render() ui.Element {
	col := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1)).Children(func() {
		if r.wv != nil {
			ui.WebView(r.wv).Style(s.Width(s.Fill), s.Grow(1))
		} else {
			ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.Background(theme.CTerminalBg))
		}
		MTermParityKeyBar(MTermParityKeyBarOptions{
			Sticky:       r.sticky,
			StickySignal: r.stickySig,
			AppCursor:    func() bool { return r.appCursorKeys.Load() },
			Disabled:     func() bool { return r.dead.Load() },
			Locale:       r.currentLocale,
			OnSend:       func(b []byte) { _ = r.Write(b) },
			OnPaste:      r.pasteFromClipboardUI,
		})
		r.paste.Render()
		ui.Shortcut(ui.Cmd, ui.KeyC, r.copySelectionToClipboard)
		ui.Shortcut(ui.Cmd, ui.KeyA, r.selectAllScreen)
	})
	ui.OnCleanup(func() {
		// Render() unmounts on tab switches while the PTY session stays alive;
		// only Close() terminates the renderer and its paste controller.
		if r.sticky != nil {
			next := r.sticky.Reset()
			if r.stickySig != nil {
				r.stickySig.Set(next)
			}
		}
		if r.paste != nil {
			r.paste.CancelPaste()
		}
	})
	return col
}

func (r *mobileWebViewRenderer) currentLocale() i18n.Locale {
	r.cbLocaleMu.RLock()
	defer r.cbLocaleMu.RUnlock()
	return r.locale
}

func (r *mobileWebViewRenderer) pasteFromClipboardUI() {
	if ui.Current() == nil || r.dead.Load() {
		return
	}
	text := ui.Current().Clipboard().Text()
	if text == "" {
		return
	}
	_ = r.PasteText(text)
}

func (r *mobileWebViewRenderer) selectAllScreen() {
	if r.wv == nil || r.wv.IsDestroyed() || r.dead.Load() {
		return
	}
	page := r.wv.Page()
	go func() {
		_, _ = page.Eval("window.__tamioTermSelectAll && window.__tamioTermSelectAll()")
	}()
}

func (r *mobileWebViewRenderer) copySelectionToClipboard() {
	if r.wv == nil || r.wv.IsDestroyed() || r.dead.Load() {
		return
	}
	page := r.wv.Page()
	go func() {
		text, err := mygo.EvalAs[string](page, "window.__tamioTermGetSelection ? window.__tamioTermGetSelection() : ''")
		if err != nil || text == "" {
			return
		}
		r.post(func() {
			if ctx := ui.Current(); ctx != nil {
				ctx.Clipboard().SetText(text)
			}
		})
	}()
}

// PasteText is the single entry point for pasting text into the mobile terminal:
// newline normalization, bracketed paste wrapping, and risk confirmation.
func (r *mobileWebViewRenderer) PasteText(text string) error {
	if r.paste == nil {
		return r.Write([]byte(text))
	}
	return r.paste.PasteText(text)
}

func (r *mobileWebViewRenderer) ApplyPreferences(prefs domain.Preferences) {
	if prefs.TerminalFontSize >= 8 && prefs.TerminalFontSize <= 48 {
		r.SetFontSize(float32(prefs.TerminalFontSize))
	}
	if r.paste != nil {
		r.paste.SetProtectionDisabled(!parseTerminalGhosttyConfig(prefs.GhosttyConfig).pasteProtection)
		loc := i18n.LocaleEN
		if prefs.Locale == "zh-CN" {
			loc = i18n.LocaleZHCN
		}
		r.cbLocaleMu.Lock()
		r.locale = loc
		r.cbLocaleMu.Unlock()
	}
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
	if r.wv == nil || r.wv.IsDestroyed() || size <= 0 || r.outputQ == nil {
		return
	}
	r.outputQ.SetFontSize(size)
}

func (r *mobileWebViewRenderer) Close() error {
	var err error
	r.closeOnce.Do(func() {
		r.dead.Store(true)
		r.sticky.Reset()
		if r.paste != nil {
			r.paste.Close()
		}
		if r.outputQ != nil {
			r.outputQ.Close()
		}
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
