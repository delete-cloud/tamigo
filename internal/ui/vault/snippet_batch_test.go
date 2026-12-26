package vault

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	gossh "golang.org/x/crypto/ssh"
)

func mountBatch(t *testing.T, app *state.AppState, machines ...domain.Machine) (*ui.Tester, *snippetsController) {
	t.Helper()
	for _, m := range machines {
		m.SetSignsInWithoutCredentials(true)
		if err := app.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.SaveSnippet(domain.Snippet{ID: uuid.New(), Name: "First", Code: "first-test-string"}); err != nil {
		t.Fatal(err)
	}
	c := newSnippetsController(app)
	tt := ui.NewTester(mountPage(app, func(*state.AppState) ui.Element { return c.page() }), 1180, 820)
	t.Cleanup(tt.Close)
	tt.Frame()
	batchClick(t, tt, app.TLoc(app.Locale.Peek(), i18n.KeySnippetsBatchRun))
	return tt, c
}

func batchClick(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	if err := tt.Click(text); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}

func awaitBatchText(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		tt.Advance(160 * time.Millisecond)
		if tt.HasText(text) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("missing %q in %v", text, tt.Texts())
}

func TestSnippetBatchExplicitSearchAndSelection(t *testing.T) {
	dials := make(chan string, 4)
	app := newTestApp(t, func(ctx context.Context, opts tssh.DialOptions) (*tssh.Client, error) {
		dials <- opts.Machine.Name
		return nil, errors.New("mock failure")
	})
	tt, c := mountBatch(t, app,
		domain.Machine{ID: uuid.New(), Name: "alpha", RemoteAddress: "alpha.invalid", RemotePort: "22"},
		domain.Machine{ID: uuid.New(), Name: "beta", RemoteAddress: "beta.invalid", RemotePort: "22"})
	tt.Resize(390, 844)
	tt.Frame()
	_ = tt.Click("Execute Batch")
	tt.Frame()
	if c.batchRun.Peek() != nil || !tt.HasText("0 selected") || len(dials) > 0 {
		t.Fatalf("unexpected default run: %v", tt.Texts())
	}
	batchClick(t, tt, "Select All")
	if !tt.HasText("2 selected") {
		t.Fatalf("expected both selected: %v", tt.Texts())
	}
	if err := tt.Focus("Search name or address"); err != nil {
		t.Fatal(err)
	}
	tt.Type("ALP")
	tt.Frame()
	if tt.HasText("beta") {
		t.Fatalf("unexpected match: %v", tt.Texts())
	}
	_ = tt.Click("Execute Batch")
	tt.Frame()
	if !tt.HasText("2 selected (1 hidden)") || c.batchRun.Peek() != nil || len(dials) != 0 {
		t.Fatalf("hidden selection allowed to run: %v", tt.Texts())
	}
	batchClick(t, tt, "Clear All")
	batchClick(t, tt, "Select Matches")
	batchClick(t, tt, "Show All")
	if !tt.HasText("1 selected") || !tt.HasText("beta") {
		t.Fatalf("unexpected selection: %v", tt.Texts())
	}
	batchClick(t, tt, "Execute Batch")
	awaitBatchText(t, tt, "mock failure")
	if len(dials) != 1 || <-dials != "alpha" || !tt.HasText("0 of 1 succeeded") {
		t.Fatalf("unexpected targets or results: %v", tt.Texts())
	}
	batchClick(t, tt, "Close")
	batchClick(t, tt, "Batch Run")
	if !tt.HasText("0 selected") || tt.HasText("mock failure") {
		t.Fatalf("stale batch: %v", tt.Texts())
	}
	assertHealthy(t, tt)
}

func TestSnippetBatchStreamsBeforeExitAndStops(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	slowHost, slowPort, _ := startMockSSHStreamServer(t, func(ch gossh.Channel, _ string) (string, string, uint32) {
		_, _ = io.WriteString(ch, "partial output")
		_, _ = io.WriteString(ch.Stderr(), "partial warning")
		<-release
		return "late output", "", 0
	})
	fastHost, fastPort, _ := startMockSSHStreamServer(t, func(_ gossh.Channel, _ string) (string, string, uint32) {
		return "finished early", "", 3
	})
	app := newTestApp(t, nil)
	tt, _ := mountBatch(t, app,
		domain.Machine{ID: uuid.New(), Name: "slow", RemoteAddress: slowHost, RemotePort: slowPort},
		domain.Machine{ID: uuid.New(), Name: "fast", RemoteAddress: fastHost, RemotePort: fastPort})
	batchClick(t, tt, "Select All")
	batchClick(t, tt, "Execute Batch")
	// Slow is target index 0 and selected by default: its live stream and tag show first.
	for _, want := range []string{"partial output", "partial warning", "Running…"} {
		awaitBatchText(t, tt, want)
	}
	// Switch to fast host on the left list: its result tag, stdout and finished count appear.
	batchClick(t, tt, "fast")
	for _, want := range []string{"finished early", "Exit 3", "1 of 2 finished"} {
		awaitBatchText(t, tt, want)
	}
	batchClick(t, tt, "slow")
	if !tt.HasText("partial output") {
		t.Fatalf("switching back to slow lost live output: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	batchClick(t, tt, "Keep Open")
	tt.ClickAt(ui.Point{X: 3, Y: 3})
	tt.Frame()
	batchClick(t, tt, "Keep Open")
	batchClick(t, tt, "Stop")
	awaitBatchText(t, tt, "Canceled")
	batchClick(t, tt, "fast")
	if !tt.HasText("Exit 3") || !tt.HasText("finished early") {
		t.Fatalf("fast result lost after stop: %v", tt.Texts())
	}
	batchClick(t, tt, "slow")
	if !tt.HasText("partial output") || !tt.HasText("0 of 2 succeeded") || tt.HasText("late output") {
		t.Fatalf("stop lost or misclassified results: %v", tt.Texts())
	}
	assertHealthy(t, tt)
}

func TestSnippetBatchCloseIsolatesDelayedFirstRun(t *testing.T) {
	started, canceled, release, returned := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	app := newTestApp(t, func(ctx context.Context, opts tssh.DialOptions) (*tssh.Client, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		<-release
		close(returned)
		return nil, errors.New("first run only")
	})
	tt, c := mountBatch(t, app, domain.Machine{ID: uuid.New(), Name: "node", RemoteAddress: "node.invalid", RemotePort: "22"})
	batchClick(t, tt, "Select All")
	batchClick(t, tt, "Execute Batch")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("dial never started")
	}
	batchClick(t, tt, "Close")
	if !tt.HasText("Stop and close?") {
		t.Fatalf("missing close confirmation: %v", tt.Texts())
	}
	select {
	case <-canceled:
		t.Fatal("canceled before confirmation")
	default:
	}
	batchClick(t, tt, "Stop and Close")
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("close did not cancel dial")
	}
	second := domain.Snippet{ID: uuid.New(), Name: "Second", Code: "second-test-string"}
	if err := app.SaveSnippet(second); err != nil {
		t.Fatal(err)
	}
	c.openBatch(second)
	tt.Frame()
	close(release)
	<-returned
	tt.Advance(time.Second)
	if !tt.HasText("second-test-string") || !tt.HasText("0 selected") || tt.HasText("Canceled") || tt.HasText("first run only") || c.batchRun.Peek() != nil {
		t.Fatalf("delayed first run crossed into second: %v", tt.Texts())
	}
	assertHealthy(t, tt)
}

func TestSnippetBatchChineseLabelsAndUnmountCancel(t *testing.T) {
	started, canceled := make(chan struct{}), make(chan struct{})
	app := newTestApp(t, func(ctx context.Context, _ tssh.DialOptions) (*tssh.Client, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		return nil, ctx.Err()
	})
	if err := app.SetLocale(i18n.LocaleZHCN); err != nil {
		t.Fatal(err)
	}
	tt, _ := mountBatch(t, app, domain.Machine{ID: uuid.New(), Name: "节点", RemoteAddress: "test.invalid", RemotePort: "22"})
	if !tt.HasText("已选 0 台") {
		t.Fatalf("missing localized count: %v", tt.Texts())
	}
	batchClick(t, tt, "全选")
	batchClick(t, tt, "批量执行")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("dial never started")
	}
	awaitBatchText(t, tt, "执行中")
	tt.Close()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("unmount did not cancel")
	}
}

func TestSnippetWindowIsolationAndRelease(t *testing.T) {
	app := newTestApp(t, nil)
	before := len(snippetWindows)
	mount := func() (*ui.Tester, *snippetsController) {
		c := newSnippetsController(app)
		tt := ui.NewTester(func() {
			BindSnippetWindow(app)
			c.page()
		}, 1280, 820)
		t.Cleanup(tt.Close)
		tt.Frame()
		return tt, c
	}
	first, a := mount()
	second, b := mount()
	a.openBatch(domain.Snippet{ID: uuid.New(), Name: "isolated", Code: "window-one"})
	first.Frame()
	second.Frame()
	if !first.HasText("window-one") || second.HasText("window-one") || b.batchOpen.Peek() {
		t.Fatal("batch shared between windows")
	}
	second.Close()
	if !a.batchOpen.Peek() || len(snippetWindows) != before+1 {
		t.Fatal("wrong batch released on sibling disposal")
	}
	first.Close()
	if len(snippetWindows) != before || a.batchOpen.Peek() {
		t.Fatal("window disposal retained batch state")
	}
}
