package terminal

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	xssh "golang.org/x/crypto/ssh"
)

type mockPTY struct {
	mu      sync.Mutex
	written bytes.Buffer
	cols    int
	rows    int
	closed  bool
}

func (m *mockPTY) Read(_ []byte) (int, error) {
	return 0, io.EOF
}

func (m *mockPTY) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.written.Write(p)
}

func (m *mockPTY) Resize(cols, rows int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cols = cols
	m.rows = rows
	return nil
}

func (m *mockPTY) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

func (m *mockPTY) WrittenString() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.written.String()
}

type mockRenderer struct {
	mu          sync.Mutex
	conn        PTYConn
	cb          RendererCallbacks
	label       string
	fontSize    float32
	closed      bool
	searches    []string
	searchNext  int
	searchPrev  int
	endSearch   int
	searchState TerminalSearchStatus
	pasted      []string
}

func (r *mockRenderer) Render() ui.Element {
	return ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Padding(theme.SpaceMD)).Children(func() {
		ui.Text("MOCK-PTY:" + r.label).Style(theme.MonoStyle)
	})
}

func (r *mockRenderer) Write(data []byte) error {
	_, err := r.conn.Write(data)
	return err
}

func (r *mockRenderer) Resize(cols, rows int) error {
	return r.conn.Resize(cols, rows)
}

func (r *mockRenderer) SetFontSize(size float32) {
	r.mu.Lock()
	r.fontSize = size
	r.mu.Unlock()
}

func (r *mockRenderer) FontSize() float32 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fontSize
}

func (r *mockRenderer) PasteText(text string) error {
	r.mu.Lock()
	r.pasted = append(r.pasted, text)
	r.mu.Unlock()
	return r.Write([]byte(text))
}

func (r *mockRenderer) Search(text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.searches = append(r.searches, text)
	r.searchState.Text = text
	if text == "" {
		r.searchState.Total = 0
		r.searchState.Selected = 0
		return
	}
	if r.searchState.Total == 0 {
		r.searchState.Total = 3
	}
	if r.searchState.Selected == 0 {
		r.searchState.Selected = 2
	}
}

func (r *mockRenderer) SearchNext() {
	r.mu.Lock()
	r.searchNext++
	if r.searchState.Total > 0 {
		r.searchState.Selected = r.searchState.Selected%r.searchState.Total + 1
	}
	r.mu.Unlock()
}

func (r *mockRenderer) SearchPrevious() {
	r.mu.Lock()
	r.searchPrev++
	if r.searchState.Total > 0 {
		r.searchState.Selected--
		if r.searchState.Selected < 1 {
			r.searchState.Selected = r.searchState.Total
		}
	}
	r.mu.Unlock()
}

func (r *mockRenderer) EndSearch() {
	r.mu.Lock()
	r.endSearch++
	r.searchState = TerminalSearchStatus{}
	r.mu.Unlock()
}

func (r *mockRenderer) SearchStatus() TerminalSearchStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.searchState
}

func (r *mockRenderer) Close() error {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	return r.conn.Close()
}

func newTestAppState(t *testing.T) (*state.AppState, domain.Machine, domain.Machine) {
	t.Helper()
	vault, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	t.Cleanup(func() { _ = vault.Close() })

	app, err := state.NewAppState(state.Options{Vault: vault})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	m1 := domain.Machine{
		ID:            uuid.New(),
		Name:          "JP prod-tokyo",
		RemoteAddress: "10.0.0.10",
		RemotePort:    "22",
		Attachment:    map[string]string{},
	}
	m1.SetUsername("deploy")
	m2 := domain.Machine{
		ID:            uuid.New(),
		Name:          "DE staging-eu",
		RemoteAddress: "10.0.0.20",
		RemotePort:    "2222",
		Attachment:    map[string]string{},
	}
	m2.SetUsername("ops")

	if err := app.SaveMachine(m1); err != nil {
		t.Fatalf("SaveMachine m1: %v", err)
	}
	if err := app.SaveMachine(m2); err != nil {
		t.Fatalf("SaveMachine m2: %v", err)
	}
	if err := app.SaveSnippet(domain.Snippet{
		ID:    uuid.New(),
		Name:  "Check Disk",
		Group: "Ops",
		Code:  "df -h",
	}); err != nil {
		t.Fatalf("SaveSnippet: %v", err)
	}
	return app, m1, m2
}

func waitFrames(tt *ui.Tester, cond func() bool) bool {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	tt.Frame()
	return cond()
}

func TestTabsSwitchCloseSnippetsAndOSC7Sync(t *testing.T) {
	app, m1, m2 := newTestAppState(t)

	var (
		mu        sync.Mutex
		ptys      = make(map[uuid.UUID]*mockPTY)
		renderers = make(map[string]*mockRenderer)
	)

	ctrl := NewController(app,
		WithDialPTY(func(_ context.Context, mid uuid.UUID) (PTYConn, io.Closer, error) {
			p := &mockPTY{}
			mu.Lock()
			ptys[mid] = p
			mu.Unlock()
			return p, nil, nil
		}),
		WithRendererFactory(func(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
			r := &mockRenderer{conn: conn, cb: cb, label: cb.SessionID, fontSize: float32(cb.Prefs.TerminalFontSize)}
			mu.Lock()
			renderers[cb.SessionID] = r
			mu.Unlock()
			return r, nil
		}),
	)

	tt := ui.NewTester(func() {
		if uiCtx := ui.Current(); uiCtx != nil {
			app.SetPostFn(uiCtx.Post)
		}
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			PageWithController(app, ctrl)
		})
	}, 1280, 820)
	defer tt.Close()
	tt.Frame()

	// Request a tab with a startup snippet via AppState launch hook.
	app.OpenTerminalWithSnippet(m1.ID, "uname -a")
	if !waitFrames(tt, func() bool {
		return len(ctrl.Tabs.Peek()) == 1 && ctrl.Tabs.Peek()[0].Status.Peek() == StatusConnected
	}) {
		t.Fatalf("tab 1 did not connect; tabs=%d", len(ctrl.Tabs.Peek()))
	}

	tab1 := ctrl.Tabs.Peek()[0]
	mu.Lock()
	p1 := ptys[m1.ID]
	r1 := renderers[tab1.ID]
	mu.Unlock()
	if got := p1.WrittenString(); got != "uname -a\n" {
		t.Fatalf("startup snippet written = %q, want %q", got, "uname -a\n")
	}

	// Verify centered Terminal | Files | Monitor tool switcher switches server tool.
	if err := tt.Click("Monitor"); err != nil {
		t.Fatalf("Click(Monitor): %v", err)
	}
	if !waitFrames(tt, func() bool {
		return app.ActiveRoute.Peek() == state.RouteMonitor
	}) {
		t.Fatalf("ActiveRoute = %s, want RouteMonitor", app.ActiveRoute.Peek())
	}

	// Open second tab via context menu Quick Connect… -> Quick Connect panel.
	if err := tt.RightClick("MOCK-PTY:" + tab1.ID); err != nil {
		t.Fatalf("RightClick(MOCK-PTY): %v", err)
	}
	if err := tt.ChooseMenuItem(trPeek(app, i18n.KeyTerminalQuickConnect)); err != nil {
		t.Fatalf("ChooseMenuItem(Quick Connect): %v", err)
	}
	tt.Frame()
	if err := tt.Click("DE staging-eu"); err != nil {
		t.Fatalf("Click(DE staging-eu): %v", err)
	}
	if !waitFrames(tt, func() bool {
		return len(ctrl.Tabs.Peek()) == 2 && ctrl.Tabs.Peek()[1].Status.Peek() == StatusConnected
	}) {
		t.Fatalf("tab 2 did not connect; tabs=%d", len(ctrl.Tabs.Peek()))
	}

	// Switch back to tab 1 via Quick Connect session selector panel.
	if err := tt.RightClick("MOCK-PTY:" + ctrl.ActiveTabID.Peek()); err != nil {
		t.Fatalf("RightClick(active MOCK-PTY): %v", err)
	}
	if err := tt.ChooseMenuItem(trPeek(app, i18n.KeyTerminalQuickConnect)); err != nil {
		t.Fatalf("ChooseMenuItem(Quick Connect to switch): %v", err)
	}
	tt.Frame()
	if err := tt.Click("JP prod-tokyo"); err != nil {
		t.Fatalf("Click(JP prod-tokyo session): %v", err)
	}
	tt.Frame()
	if ctrl.ActiveTabID.Peek() != tab1.ID {
		t.Fatalf("ActiveTabID = %q, want %q", ctrl.ActiveTabID.Peek(), tab1.ID)
	}

	// Test live font size toolbar controls (Larger Text / Smaller Text).
	baseFont := app.Preferences.Peek().TerminalFontSize
	if err := tt.Click("Larger Text"); err != nil {
		t.Fatalf("Click(Larger Text): %v", err)
	}
	tt.Frame()
	if got := app.Preferences.Peek().TerminalFontSize; got != baseFont+1 {
		t.Fatalf("TerminalFontSize = %d, want %d", got, baseFont+1)
	}
	if got := r1.FontSize(); got != float32(baseFont+1) {
		t.Fatalf("renderer FontSize = %v, want %v", got, float32(baseFont+1))
	}
	if err := tt.Click("Smaller Text"); err != nil {
		t.Fatalf("Click(Smaller Text): %v", err)
	}
	tt.Frame()
	if got := app.Preferences.Peek().TerminalFontSize; got != baseFont {
		t.Fatalf("TerminalFontSize after Smaller = %d, want %d", got, baseFont)
	}

	// Open Snippet Drawer and run snippet into active tab.
	if err := tt.Click("Snippets"); err != nil {
		t.Fatalf("Click(Snippets): %v", err)
	}
	tt.Frame()
	texts := tt.Texts()
	if !slices.Contains(texts, "Check Disk") || !slices.Contains(texts, "OPS") {
		t.Fatalf("expected snippet 'Check Disk' and group 'OPS' in drawer, got %v", texts)
	}
	if err := tt.Click("Run Check Disk"); err != nil {
		t.Fatalf("Click(Run Check Disk): %v", err)
	}
	tt.Frame()
	if !strings.Contains(p1.WrittenString(), "df -h\r") {
		t.Fatalf("expected snippet 'df -h' written to PTY, got %q", p1.WrittenString())
	}

	// InsertSnippet types without trailing newline.
	if err := ctrl.InsertSnippet("ls -la"); err != nil {
		t.Fatalf("InsertSnippet: %v", err)
	}
	if !strings.HasSuffix(p1.WrittenString(), "ls -la") {
		t.Fatalf("expected trailing 'ls -la' without newline, got %q", p1.WrittenString())
	}

	// OSC 7 CWD callback updates 24pt status bar pill and Open in SFTP syncs path to AppState.
	r1.cb.OnDirChange("/var/log/nginx")
	if !waitFrames(tt, func() bool {
		return slices.Contains(tt.Texts(), "/var/log/nginx")
	}) {
		t.Fatalf("OSC 7 CWD pill did not appear in %v", tt.Texts())
	}
	if err := tt.Click("Open in SFTP"); err != nil {
		t.Fatalf("Click(Open in SFTP): %v", err)
	}
	tt.Frame()
	sftpReqs := app.ConsumeSFTPRequests()
	if len(sftpReqs) != 1 || sftpReqs[0].MachineID != m1.ID || sftpReqs[0].InitialPath != "/var/log/nginx" {
		t.Fatalf("unexpected SFTP sync request: %+v", sftpReqs)
	}

	// Live telemetry figures render in 24pt status bar when metrics exist for the machine.
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		m1.ID: {
			MachineID:   m1.ID.String(),
			CollectedAt: time.Now().UTC(),
			Processor:   domain.ProcessorInfo{Summary: domain.CorePercentInfo{SumUsed: 42}},
			Memory:      domain.MemoryInfo{MemTotal: 1000, PhyUsed: 500},
			Network: domain.NetworkInfo{Interfaces: []domain.NetworkInterface{
				{Device: "eth0", RxBytesPerSec: 2048, TxBytesPerSec: 1024},
			}},
		},
	})
	tt.Frame()
	texts = tt.Texts()
	if !slices.Contains(texts, "CPU 42%") || !slices.Contains(texts, "Mem 50%") {
		t.Fatalf("expected live status bar figures in %v", texts)
	}

	// Disconnected banner appears on session exit.
	r1.cb.OnExit(0)
	if !waitFrames(tt, func() bool {
		return tab1.Status.Peek() == StatusDisconnected
	}) {
		t.Fatalf("tab1 did not enter StatusDisconnected, got %s", tab1.Status.Peek())
	}
	foundClosed := false
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "Connection closed") {
			foundClosed = true
			break
		}
	}
	if !foundClosed {
		t.Fatalf("expected 'Connection closed' banner in %v", tt.Texts())
	}

	// Close tab 1 -> tab 2 becomes active.
	tab2 := ctrl.Tabs.Peek()[1]
	if err := tt.RightClick("MOCK-PTY:" + ctrl.ActiveTabID.Peek()); err != nil {
		t.Fatalf("RightClick(active MOCK-PTY for close): %v", err)
	}
	if err := tt.ChooseMenuItem(trPeek(app, i18n.KeyTerminalQuickConnect)); err != nil {
		t.Fatalf("ChooseMenuItem(Quick Connect for close): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Close JP prod-tokyo"); err != nil {
		t.Fatalf("Click(Close JP prod-tokyo): %v", err)
	}
	tt.Frame()
	if len(ctrl.Tabs.Peek()) != 1 || ctrl.ActiveTabID.Peek() != tab2.ID {
		t.Fatalf("after closing tab1: tabs=%d active=%q want %q", len(ctrl.Tabs.Peek()), ctrl.ActiveTabID.Peek(), tab2.ID)
	}
	_ = m2

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("static effects: %v", static)
	}
}

func newTestHostKey(t *testing.T) domain.HostKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519: %v", err)
	}
	sp, err := xssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("ssh.NewPublicKey: %v", err)
	}
	return domain.HostKey{Type: sp.Type(), Key: sp.Marshal()}
}

func TestTOFUUnknownAndMismatchPrompts(t *testing.T) {
	app, m1, m2 := newTestAppState(t)
	savedKey := newTestHostKey(t)
	offeredKey := newTestHostKey(t)

	unknownAttempts := 0
	var mu sync.Mutex
	ctrl := NewController(app,
		WithDialPTY(func(_ context.Context, mid uuid.UUID) (PTYConn, io.Closer, error) {
			mu.Lock()
			defer mu.Unlock()
			if mid == m1.ID {
				unknownAttempts++
				if unknownAttempts == 1 {
					return nil, nil, &tssh.HostKeyError{
						Host:    m1.RemoteAddress,
						Port:    22,
						Offered: offeredKey,
						Err:     tssh.ErrHostKeyUnknown,
					}
				}
				return &mockPTY{}, nil, nil
			}
			return nil, nil, &tssh.HostKeyError{
				Host:    m2.RemoteAddress,
				Port:    2222,
				Saved:   &savedKey,
				Offered: offeredKey,
				Err:     tssh.ErrHostKeyMismatch,
			}
		}),
		WithRendererFactory(func(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
			return &mockRenderer{conn: conn, cb: cb, label: cb.SessionID}, nil
		}),
	)

	tt := ui.NewTester(func() {
		if uiCtx := ui.Current(); uiCtx != nil {
			app.SetPostFn(uiCtx.Post)
		}
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			PageWithController(app, ctrl)
		})
	}, 1100, 760)
	defer tt.Close()
	tt.Frame()

	// 1. Unknown host key prompt -> Trust & Connect saves key and connects!
	tab1 := ctrl.OpenTab(m1.ID, "")
	if !waitFrames(tt, func() bool {
		return tab1.Status.Peek() == StatusHostKeyPrompt
	}) {
		t.Fatal("expected StatusHostKeyPrompt for unknown key")
	}
	texts := tt.Texts()
	if !slices.Contains(texts, "UNKNOWN HOST KEY") || !slices.Contains(texts, offeredKey.Fingerprint()) {
		t.Fatalf("missing unknown host key UI elements in %v", texts)
	}
	if err := tt.Click("Trust & Connect"); err != nil {
		t.Fatalf("Click(Trust & Connect): %v", err)
	}
	if !waitFrames(tt, func() bool {
		return tab1.Status.Peek() == StatusConnected
	}) {
		t.Fatalf("expected tab1 to connect after trusting key, status=%s", tab1.Status.Peek())
	}
	if len(app.KnownHosts.Peek()) != 1 {
		t.Fatalf("expected 1 saved known host after trust, got %d", len(app.KnownHosts.Peek()))
	}

	// 2. Host key mismatch -> loud MITM refusal, NO Trust & Connect, TrustUnknownAndReconnect MUST fail!
	tab2 := ctrl.OpenTab(m2.ID, "")
	if !waitFrames(tt, func() bool {
		return tab2.Status.Peek() == StatusHostKeyPrompt
	}) {
		t.Fatal("expected StatusHostKeyPrompt for mismatch")
	}
	texts = tt.Texts()
	if !slices.Contains(texts, "HOST KEY CHANGED — CONNECTION REFUSED") {
		t.Fatalf("missing MITM refusal banner in %v", texts)
	}
	if slices.Contains(texts, "Trust & Connect") {
		t.Fatal("mismatch prompt MUST NOT offer Trust & Connect button")
	}
	if err := ctrl.TrustUnknownAndReconnect(tab2.ID); err == nil {
		t.Fatal("TrustUnknownAndReconnect MUST fail on host key mismatch")
	}
	if err := tt.Click("Open Settings"); err != nil {
		t.Fatalf("Click(Open Settings): %v", err)
	}
	tt.Frame()
	if app.ActiveRoute.Peek() != state.RouteSettings {
		t.Fatalf("ActiveRoute = %s, want RouteSettings", app.ActiveRoute.Peek())
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("static effects: %v", static)
	}
}

func TestMobileExtraKeyBytesAndToolbar(t *testing.T) {
	cases := []struct {
		name string
		got  []byte
		want []byte
	}{
		{"ESC", ExtraKeyBytes(KeyEsc, false, false), []byte{0x1b}},
		{"TAB", ExtraKeyBytes(KeyTab, false, false), []byte{'\t'}},
		{"UP", ExtraKeyBytes(KeyUp, false, false), []byte("\x1b[A")},
		{"DOWN", ExtraKeyBytes(KeyDown, false, false), []byte("\x1b[B")},
		{"RIGHT", ExtraKeyBytes(KeyRight, false, false), []byte("\x1b[C")},
		{"LEFT", ExtraKeyBytes(KeyLeft, false, false), []byte("\x1b[D")},
		{"CTRL+UP", ExtraKeyBytes(KeyUp, true, false), []byte("\x1b[1;5A")},
		{"ALT+RIGHT", ExtraKeyBytes(KeyRight, false, true), []byte("\x1b[1;3C")},
		{"PIPE", ExtraKeyBytes(KeyPipe, false, false), []byte("|")},
		{"SLASH", ExtraKeyBytes(KeySlash, false, false), []byte("/")},
		{"TILDE", ExtraKeyBytes(KeyTilde, false, false), []byte("~")},
		{"CTRL+C", ApplyModifiers('c', true, false), []byte{0x03}},
		{"CTRL+D", ApplyModifiers('d', true, false), []byte{0x04}},
		{"ALT+b", ApplyModifiers('b', false, true), []byte{0x1b, 'b'}},
	}
	for _, tc := range cases {
		if !bytes.Equal(tc.got, tc.want) {
			t.Errorf("%s: got %x, want %x", tc.name, tc.got, tc.want)
		}
	}

	ctrlSig := ui.NewSignal(false)
	altSig := ui.NewSignal(false)
	var sent [][]byte
	pasted := false
	tt := ui.NewTester(func() {
		ui.Themed(theme.Dark()).Children(func() {
			ExtraKeyBar(ctrlSig, altSig, func(b []byte) {
				sent = append(sent, append([]byte(nil), b...))
			}, func() {
				pasted = true
			})
		})
	}, 390, 120)
	defer tt.Close()
	tt.Frame()

	for _, click := range []string{"ESC", "CTRL", "↑", "Paste"} {
		if err := tt.Click(click); err != nil {
			t.Fatalf("Click(%q): %v", click, err)
		}
		tt.Frame()
	}
	if len(sent) != 2 || !bytes.Equal(sent[0], []byte{0x1b}) || !bytes.Equal(sent[1], []byte("\x1b[1;5A")) {
		t.Fatalf("unexpected sent sequences: %q", sent)
	}
	if ctrlSig.Peek() {
		t.Fatal("sticky CTRL should clear after sending key")
	}
	if !pasted {
		t.Fatal("Paste callback was not invoked")
	}
	if errors.Is(tssh.ErrHostKeyMismatch, tssh.ErrHostKeyUnknown) {
		t.Fatal("sentinel errors must be distinct")
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("static effects: %v", static)
	}
}

func TestSharedAndCloseShared(t *testing.T) {
	app, _, _ := newTestAppState(t)
	c1 := Shared(app)
	c2 := Shared(app)
	if c1 != c2 {
		t.Fatal("Shared(app) must return the same memoized Controller")
	}
	CloseShared(app)
	c3 := Shared(app)
	if c3 == c1 {
		t.Fatal("Shared(app) after CloseShared must allocate a fresh Controller")
	}
	CloseShared(app)
}

func TestMobileTermHTMLBridgeContract(t *testing.T) {
	raw, err := os.ReadFile("mobile_term.html")
	if err != nil {
		t.Fatalf("ReadFile(mobile_term.html): %v", err)
	}
	html := string(raw)
	if !strings.Contains(html, `window.mygo.call.apply(window.mygo`) || !strings.Contains(html, `"TamioMobileTerm." + method`) {
		t.Fatal("mobile_term.html must invoke MyGo bridge via window.mygo.call(\"TamioMobileTerm.\" + method, ...)")
	}
	if strings.Contains(html, "window.mygo.TamioMobileTerm") {
		t.Fatal("mobile_term.html must not use invalid window.mygo.TamioMobileTerm property access")
	}
	for _, want := range []string{`bridgeCall("Ready"`, `1049`, `/*__TAMIO_INIT__*/`} {
		if !strings.Contains(html, want) {
			t.Fatalf("mobile_term.html missing expected contract token %q", want)
		}
	}
}

func TestMobileTermHTMLStreamingUTF8AndReadyRetryWithNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	raw, err := os.ReadFile("mobile_term.html")
	if err != nil {
		t.Fatalf("ReadFile(mobile_term.html): %v", err)
	}
	html := string(raw)
	start := strings.Index(html, "<script>")
	end := strings.LastIndex(html, "</script>")
	if start < 0 || end <= start {
		t.Fatal("failed to extract <script> from mobile_term.html")
	}
	scriptSrc := strings.Replace(
		html[start+len("<script>"):end],
		`/*__TAMIO_INIT__*/{ sessionId: "", fontSize: 13 }`,
		`{"sessionId":"sess-utf8","fontSize":13}`,
		1,
	)

	// Run extracted script in Node.js with minimal DOM + mock window.mygo.call:
	// 1) Split UTF-8 bytes of "中文测试" across two chunks (cutting right inside '文')
	//    and verify rendered text has exact "中文测试" with ZERO U+FFFD replacement chars.
	// 2) First Ready() rejects -> must retry and succeed on second Ready() call, then stop.
	driver := `
const vm = require("vm");
const screenEl = { innerHTML: "" };
const wrapEl = {
  clientWidth: 400,
  clientHeight: 300,
  scrollTop: 0,
  scrollHeight: 0,
  classList: { add() {}, remove() {} },
  addEventListener() {},
};
const imeEl = { value: "", focus() {}, addEventListener() {} };

let readyAttempts = 0;
const mygoCalls = [];
const sandbox = {
  console,
  TextEncoder,
  TextDecoder,
  atob: (b64) => Buffer.from(b64, "base64").toString("binary"),
  btoa: (bin) => Buffer.from(bin, "binary").toString("base64"),
  setTimeout,
  clearTimeout,
  requestAnimationFrame: (fn) => fn(),
  document: {
    documentElement: { style: { setProperty() {} } },
    getElementById: (id) => id === "wrap" ? wrapEl : id === "screen" ? screenEl : imeEl,
  },
  window: {
    addEventListener() {},
    mygo: {
      call(method, ...args) {
        mygoCalls.push({ method, args });
        if (method === "TamioMobileTerm.Ready") {
          readyAttempts++;
          if (readyAttempts === 1) {
            return Promise.reject(new Error("transient bridge failure"));
          }
          return Promise.resolve(null);
        }
        return Promise.resolve(null);
      }
    }
  }
};
sandbox.globalThis = sandbox;
vm.runInNewContext(process.env.MOBILE_TERM_SCRIPT, sandbox);

// Feed "中文测试" split across two chunks mid-character (5 bytes + 7 bytes).
const fullBytes = Buffer.from("中文测试", "utf8");
const chunk1 = fullBytes.subarray(0, 5).toString("base64");
const chunk2 = fullBytes.subarray(5).toString("base64");
sandbox.window.__tamioTermWrite(chunk1);
sandbox.window.__tamioTermWrite(chunk2);

setTimeout(() => {
  const plain = screenEl.innerHTML.replace(/<[^>]+>/g, "");
  if (!plain.includes("中文测试") || plain.includes("\uFFFD")) {
    console.error("UTF8_FAIL:" + JSON.stringify(plain));
    process.exit(2);
  }
  if (readyAttempts !== 2) {
    console.error("READY_RETRY_FAIL: attempts=" + readyAttempts);
    process.exit(3);
  }
  console.log("OK:" + plain.trim() + ":ready=" + readyAttempts);
}, 180);
`
	cmd := exec.Command(nodeBin, "-e", driver)
	cmd.Env = append(os.Environ(), "MOBILE_TERM_SCRIPT="+scriptSrc)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node mobile_term.html verification failed: %v\noutput: %s", err, string(out))
	}
}

func TestMobileOutputQueueSerializesFlushWithoutOvertaking(t *testing.T) {
	var (
		mu       sync.Mutex
		order    []string
		fontSeen float32
	)
	firstChunkStarted := make(chan struct{})
	releaseFirstChunk := make(chan struct{})

	q := newMobileOutputQueue(
		64,
		func(chunk string) {
			if chunk == "c1" {
				close(firstChunkStarted)
				<-releaseFirstChunk
			}
			mu.Lock()
			order = append(order, chunk)
			mu.Unlock()
		},
		func(size float32) {
			mu.Lock()
			fontSeen = size
			mu.Unlock()
		},
	)

	// Buffer chunks and a font update BEFORE Ready arrives.
	q.EnqueueChunk("c1")
	q.EnqueueChunk("c2")
	q.SetFontSize(16)

	// Start Ready flush in background; it blocks inside c1.
	flushDone := make(chan struct{})
	go func() {
		q.MarkReadyAndFlush()
		close(flushDone)
	}()

	<-firstChunkStarted

	// Enqueue new PTY chunks concurrently WHILE Ready flush is mid-drain.
	// They MUST NOT overtake c1 or c2!
	var enqueueWG sync.WaitGroup
	enqueueWG.Add(1)
	go func() {
		defer enqueueWG.Done()
		q.EnqueueChunk("c3")
		q.EnqueueChunk("c4")
	}()
	enqueueWG.Wait()

	close(releaseFirstChunk)
	<-flushDone

	// Post-Ready chunk arrives after flush finishes.
	q.EnqueueChunk("c5")

	mu.Lock()
	got := append([]string(nil), order...)
	gotFont := fontSeen
	mu.Unlock()

	want := []string{"c1", "c2", "c3", "c4", "c5"}
	if !slices.Equal(got, want) {
		t.Fatalf("mobile output queue order = %v, want strict FIFO %v", got, want)
	}
	if gotFont != 16 {
		t.Fatalf("mobile output queue font = %v, want 16", gotFont)
	}
}

func TestConcurrentReconnectClosesSupersededSessionAndReuseTab(t *testing.T) {
	app, m1, _ := newTestAppState(t)

	var (
		mu      sync.Mutex
		dialNum int
		ptys    []*mockPTY
	)
	firstDialBlock := make(chan struct{})
	firstDialStarted := make(chan struct{})

	ctrl := NewController(app,
		WithDialPTY(func(_ context.Context, _ uuid.UUID) (PTYConn, io.Closer, error) {
			mu.Lock()
			dialNum++
			n := dialNum
			p := &mockPTY{}
			ptys = append(ptys, p)
			mu.Unlock()
			if n == 1 {
				close(firstDialStarted)
				<-firstDialBlock
			}
			return p, nil, nil
		}),
		WithRendererFactory(func(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
			return &mockRenderer{conn: conn, cb: cb, label: cb.SessionID}, nil
		}),
	)

	tt := ui.NewTester(func() {
		if uiCtx := ui.Current(); uiCtx != nil {
			app.SetPostFn(uiCtx.Post)
		}
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			PageWithController(app, ctrl)
		})
	}, 1024, 720)
	defer tt.Close()
	tt.Frame()

	tab1 := ctrl.OpenOrFocusTab(m1.ID, "", false)
	<-firstDialStarted
	// Opening with reuseExisting=true must focus existing tab rather than spawning a second tab.
	tabAgain := ctrl.OpenOrFocusTab(m1.ID, "", true)
	if tabAgain != tab1 || len(ctrl.Tabs.Peek()) != 1 {
		t.Fatalf("OpenOrFocusTab(reuseExisting=true) opened duplicate tab: tabs=%d", len(ctrl.Tabs.Peek()))
	}

	// Trigger a second reconnect while dial #1 is still in flight.
	ctrl.ReconnectTab(tab1.ID)
	if !waitFrames(tt, func() bool {
		mu.Lock()
		n := len(ptys)
		mu.Unlock()
		return n >= 2 && ctrl.ActiveTab() != nil && ctrl.ActiveTab().Status.Peek() == StatusConnected
	}) {
		t.Fatal("expected second reconnect to reach StatusConnected")
	}

	// Now unblock stale dial #1: it must be closed immediately instead of leaking or overwriting dial #2.
	close(firstDialBlock)
	if !waitFrames(tt, func() bool {
		mu.Lock()
		p0 := ptys[0]
		mu.Unlock()
		p0.mu.Lock()
		closed := p0.closed
		p0.mu.Unlock()
		return closed
	}) {
		t.Fatal("superseded dial #1 PTY was leaked instead of closed")
	}

	mu.Lock()
	p0, p1 := ptys[0], ptys[1]
	mu.Unlock()
	p0.mu.Lock()
	p0Closed := p0.closed
	p0.mu.Unlock()
	p1.mu.Lock()
	p1Closed := p1.closed
	p1.mu.Unlock()
	if !p0Closed {
		t.Fatal("superseded dial #1 PTY was leaked instead of closed")
	}
	if p1Closed {
		t.Fatal("active dial #2 PTY should remain open")
	}
	ctrl.CloseAll()
}
