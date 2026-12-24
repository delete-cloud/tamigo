package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	xssh "golang.org/x/crypto/ssh"
)

type waitablePTY struct {
	mockPTY
	exit chan error
}

func (w *waitablePTY) Wait() error { return <-w.exit }

func retryHarness(t *testing.T, app *state.AppState, dial DialPTYFunc) (*Controller, *ui.Tester) {
	t.Helper()
	ctrl := NewController(app, WithDialPTY(dial), WithRendererFactory(func(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
		return &mockRenderer{conn: conn, cb: cb}, nil
	}))
	if ctrl.retryDelay != 10*time.Second {
		t.Fatalf("default retry delay %v", ctrl.retryDelay)
	}
	ctrl.retryDelay = time.Millisecond
	tt := ui.NewTester(func() {
		ctrl.BindUIContext(ui.Current())
		ui.Text("retry")
	}, 480, 640)
	t.Cleanup(tt.Close)
	t.Cleanup(ctrl.CloseAll)
	tt.Frame()
	return ctrl, tt
}

func TestReconnectAfterDropUsesSSHExitAndDoesNotReplayCommands(t *testing.T) {
	app, machine, _ := newTestAppState(t)
	machine.SetShellIntegration(true)
	machine.SetStartupSnippet(&app.Snippets.Peek()[0].ID)
	if err := app.SaveMachine(machine); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	first := &waitablePTY{exit: make(chan error, 1)}
	second := &waitablePTY{exit: make(chan error, 1)}
	ctrl, tt := retryHarness(t, app, func(context.Context, uuid.UUID) (PTYConn, io.Closer, error) {
		switch calls.Add(1) {
		case 4:
			return first, nil, nil
		case 7:
			return second, nil, nil
		default:
			return nil, nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("refused")}
		}
	})
	tab := ctrl.OpenTab(machine.ID, "pwd\r\nwhoami\r\n")
	if !waitFrames(tt, func() bool { return tab.Status.Peek() == StatusConnected }) {
		t.Fatalf("first connection: %s", tab.StatusMessage.Peek())
	}
	if got := first.WrittenString(); got != shellDirectoryHook+"\ndf -h\npwd\nwhoami\n" {
		t.Fatalf("hook/startup/initial order: %q", got)
	}
	r := tab.Renderer.Peek().(*mockRenderer)
	r.cb.OnExit(0)
	tt.Frame()
	if tab.Status.Peek() != StatusConnected {
		t.Fatal("renderer EOF masked the SSH wait result")
	}
	first.exit <- &xssh.ExitMissingError{}
	if !waitFrames(tt, func() bool { return calls.Load() == 7 && tab.Status.Peek() == StatusConnected }) {
		t.Fatalf("retry budget not reset after success, calls=%d, status=%s", calls.Load(), tab.StatusMessage.Peek())
	}
	if got := second.WrittenString(); got != shellDirectoryHook+"\n" {
		t.Fatalf("reconnect must only reinstall the hook, got %q", got)
	}
	if r.cb.SessionID == tab.Renderer.Peek().(*mockRenderer).cb.SessionID {
		t.Fatal("reused mobile bridge session ID")
	}
	r.cb.OnDirChange("/stale")
	tt.Frame()
	if tab.CurrentDir.Peek() == "/stale" {
		t.Fatal("old renderer changed the new connection's directory")
	}
	second.exit <- nil
	if !waitFrames(tt, func() bool { return tab.Status.Peek() == StatusDisconnected }) ||
		strings.Contains(tab.StatusMessage.Peek(), "reconnect") {
		t.Fatalf("clean exit: %s", tab.StatusMessage.Peek())
	}
}

func TestReconnectBoundedAndManualReset(t *testing.T) {
	var calls atomic.Int32
	ctrl, tt := retryHarness(t, nil, func(context.Context, uuid.UUID) (PTYConn, io.Closer, error) {
		if calls.Add(1) == 5 {
			return &mockPTY{}, nil, nil
		}
		return nil, nil, fmt.Errorf("handshake: %w", io.EOF)
	})
	tab := ctrl.OpenTab(uuid.New(), "date")
	if !waitFrames(tt, func() bool { return strings.Contains(tab.StatusMessage.Peek(), "after 3 attempts") }) || calls.Load() != 4 {
		t.Fatalf("calls=%d, message=%s", calls.Load(), tab.StatusMessage.Peek())
	}
	ctrl.ReconnectTab(tab.ID)
	if !waitFrames(tt, func() bool { return tab.Status.Peek() == StatusConnected }) || calls.Load() != 5 {
		t.Fatalf("manual recovery: calls=%d, message=%s", calls.Load(), tab.StatusMessage.Peek())
	}
	if got := tab.Renderer.Peek().(*mockRenderer).conn.(*mockPTY).WrittenString(); got != "date\n" {
		t.Fatalf("initial command lost or unsolicited hook: %q", got)
	}
}

func TestRetryCancellationAndGenerationFence(t *testing.T) {
	for _, manual := range []bool{false, true} {
		t.Run(fmt.Sprint("manual=", manual), func(t *testing.T) {
			var calls atomic.Int32
			var initial context.Context
			ctrl, tt := retryHarness(t, nil, func(ctx context.Context, mid uuid.UUID) (PTYConn, io.Closer, error) {
				if calls.Add(1) == 1 {
					initial = ctx
					return nil, nil, context.DeadlineExceeded
				}
				return &mockPTY{}, nil, nil
			})
			ctrl.retryDelay = time.Hour
			tab := ctrl.OpenTab(uuid.New(), "")
			if !waitFrames(tt, func() bool { return strings.Contains(tab.StatusMessage.Peek(), "reconnecting") }) {
				t.Fatal("didn't schedule retry")
			}
			want := int32(1)
			if manual {
				ctrl.ReconnectTab(tab.ID)
				if !waitFrames(tt, func() bool { return tab.Status.Peek() == StatusConnected }) {
					t.Fatal("manual reconnect failed")
				}
				want++
			} else {
				ctrl.CloseTab(tab.ID)
			}
			if initial.Err() == nil {
				t.Fatal("timer context not canceled")
			}
			ctrl.connect(tab, 1, 1) // timer already selected before cancellation
			if calls.Load() != want {
				t.Fatal("superseded timer redialed")
			}
		})
	}
}

func TestReconnectExclusions(t *testing.T) {
	for _, err := range []error{
		context.Canceled, errors.New("unable to authenticate"), &xssh.ExitError{},
		&tssh.HostKeyError{}, &net.OpError{Net: "unix", Err: io.EOF},
	} {
		if transientSSHError(err) {
			t.Errorf("unexpected retry for %T", err)
		}
	}
	app, machine, _ := newTestAppState(t)
	machine.SetProxyCommand("disabled")
	if err := app.SaveMachine(machine); err != nil {
		t.Fatal(err)
	}
	ctrl := NewController(app)
	defer ctrl.CloseAll()
	for _, tab := range []*Tab{{IsLocal: true}, {MachineID: machine.ID}, {MachineID: uuid.New()}} {
		if got := ctrl.retryMessage(t.Context(), tab, 1, 0, io.EOF); got != io.EOF.Error() {
			t.Fatalf("unexpected retry: %s", got)
		}
	}
}

func TestDirectoryReportValidationAndDedup(t *testing.T) {
	c := NewController(nil)
	defer c.CloseAll()
	mid := uuid.New()
	tab := &Tab{MachineID: mid, CurrentDir: ui.NewSignal("")}
	for _, dir := range []string{"", "relative", "/\x1b]7;file:///x", "/a\n", "/a\x00b", "/\xff", "/" + strings.Repeat("x", 4096)} {
		c.reportDirectory(tab, dir)
	}
	c.reportDirectory(&Tab{IsLocal: true, CurrentDir: ui.NewSignal("")}, "/tmp")
	if tab.CurrentDir.Peek() != "" || len(c.DirectoryReports.Peek()) != 0 {
		t.Fatal("invalid or local directory published")
	}
	c.reportDirectory(tab, "/目录 #")
	a := c.DirectoryReports.Peek()[mid]
	c.reportDirectory(tab, "/目录 #")
	if a.Path != "/目录 #" || a.Serial == 0 || c.DirectoryReports.Peek()[mid] != a {
		t.Fatal("duplicate prompt changed the report")
	}
	c.reportDirectory(tab, "/other")
	c.reportDirectory(tab, "/目录 #")
	if c.DirectoryReports.Peek()[mid].Serial <= a.Serial {
		t.Fatal("move away and back ignored")
	}
	c.CloseTabsForMachine(mid)
	if len(c.DirectoryReports.Peek()) != 0 {
		t.Fatal("directory retained for deleted machine")
	}
}

func TestShellDirectoryHook(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell environment")
	}
	for _, shell := range []string{"bash", "zsh", "fish", "dash"} {
		t.Run(shell, func(t *testing.T) {
			path, err := exec.LookPath(shell)
			if err != nil {
				t.Skip("shell not installed")
			}
			args := []string{"--noprofile", "--norc"}
			script := "PROMPT_COMMAND='printf ok'\n" + shellDirectoryHook + "\n" + `PWD="/dir %20#"; eval "$PROMPT_COMMAND"`
			want := "\x1b]7;file:///dir %2520#\aok"
			switch shell {
			case "zsh":
				args = []string{"-f"}
				script = "prior() { printf ok; }; precmd_functions=(prior)\n" + shellDirectoryHook + "\n" + `PWD="/dir %20#"; for f in $precmd_functions; do "$f"; done`
				want = "ok\x1b]7;file:///dir %2520#\a"
			case "dash":
				args = nil
				script = shellDirectoryHook + "\nprintf ok"
				want = "ok"
			case "fish":
				args = []string{"--no-config"}
				script = shellDirectoryHook + "\nemit fish_prompt"
				want = "\x1b]7;file:///\a"
			}
			cmd := exec.CommandContext(t.Context(), path, append(args, "-c", script)...)
			cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin"}
			cmd.Dir = "/"
			if got, err := cmd.CombinedOutput(); err != nil || string(got) != want {
				t.Fatalf("hook: %q, want %q, err=%v", got, want, err)
			}
		})
	}
}

func TestReconnectRefusesRetargetedServer(t *testing.T) {
	for _, mode := range []string{"automatic", "manual", "during-dial", "during-renderer"} {
		t.Run(mode, func(t *testing.T) {
			app, machine, _ := newTestAppState(t)
			machine.SetShellIntegration(true)
			machine.SetStartupSnippet(&app.Snippets.Peek()[0].ID)
			if err := app.SaveMachine(machine); err != nil {
				t.Fatal(err)
			}
			var dials atomic.Int32
			conn := &mockPTY{}
			entered, release := make(chan struct{}), make(chan struct{})
			ctrl, tt := retryHarness(t, app, func(context.Context, uuid.UUID) (PTYConn, io.Closer, error) {
				if dials.Add(1) == 1 {
					switch mode {
					case "automatic", "manual":
						return nil, nil, io.EOF
					case "during-dial":
						close(entered)
						<-release
					}
				}
				return conn, nil, nil
			})
			if mode == "during-renderer" {
				ctrl.rendererFactory = func(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
					close(entered)
					<-release
					return &mockRenderer{conn: conn, cb: cb}, nil
				}
			}
			ctrl.retryDelay = time.Hour
			tab := ctrl.OpenTab(machine.ID, "initial-command")
			if mode == "automatic" || mode == "manual" {
				if !waitFrames(tt, func() bool { return strings.Contains(tab.StatusMessage.Peek(), "reconnecting") }) {
					t.Fatal("initial dial did not enter retry backoff")
				}
			} else {
				select {
				case <-entered:
				case <-time.After(2 * time.Second):
					t.Fatal("did not reach paused connection stage")
				}
			}
			machine.RemoteAddress = "replacement.invalid"
			if err := app.SaveMachine(machine); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "automatic":
				ctrl.connect(tab, 1, 1) // fire the pending retry deterministically
			case "manual":
				ctrl.ReconnectTab(tab.ID)
			default:
				close(release)
			}
			if !waitFrames(tt, func() bool {
				return tab.Status.Peek() == StatusConnected || tab.Status.Peek() == StatusError && !strings.Contains(tab.StatusMessage.Peek(), "reconnecting")
			}) || tab.Status.Peek() != StatusError || !strings.Contains(tab.StatusMessage.Peek(), "server changed") ||
				dials.Load() != 1 || conn.WrittenString() != "" || tab.Renderer.Peek() != nil {
				t.Fatalf("retargeted tab: dials=%d, input=%q, status=%s", dials.Load(), conn.WrittenString(), tab.StatusMessage.Peek())
			}
		})
	}
}

func TestCloseLastTerminalForgetsDirectoryReport(t *testing.T) {
	ctrl, tt := retryHarness(t, nil, func(context.Context, uuid.UUID) (PTYConn, io.Closer, error) {
		return &mockPTY{}, nil, nil
	})
	mid, other := uuid.New(), uuid.New()
	first, second, third := ctrl.OpenTab(mid, ""), ctrl.OpenTab(mid, ""), ctrl.OpenTab(other, "")
	if !waitFrames(tt, func() bool {
		return first.Status.Peek() == StatusConnected && second.Status.Peek() == StatusConnected && third.Status.Peek() == StatusConnected
	}) {
		t.Fatal("did not connect")
	}
	notify := second.Renderer.Peek().(*mockRenderer).cb.OnDirChange
	notify("/current")
	third.Renderer.Peek().(*mockRenderer).cb.OnDirChange("/other")
	tt.Frame()
	ctrl.CloseTab(first.ID)
	if ctrl.DirectoryReports.Peek()[mid].Path != "/current" {
		t.Fatal("closing one of two tabs dropped the active report")
	}
	ctrl.CloseTab(second.ID)
	notify("/stale")
	tt.Frame()
	if reports := ctrl.DirectoryReports.Peek(); len(reports) != 1 || reports[other].Path != "/other" {
		t.Fatalf("reports after last close: %v", reports)
	}
	ctrl.CloseAll()
	if len(ctrl.DirectoryReports.Peek()) > 0 {
		t.Fatal("reports remained after all tabs closed")
	}
}

func TestDirectoryReportTracksSourceAcrossTabs(t *testing.T) {
	ctrl, tt := retryHarness(t, nil, func(context.Context, uuid.UUID) (PTYConn, io.Closer, error) {
		return &mockPTY{}, nil, nil
	})
	mid := uuid.New()
	a, b := ctrl.OpenTab(mid, ""), ctrl.OpenTab(mid, "")
	if !waitFrames(tt, func() bool { return a.Status.Peek() == StatusConnected && b.Status.Peek() == StatusConnected }) {
		t.Fatal("did not connect both tabs")
	}
	report := func(tab *Tab, dir string) DirectoryReport {
		tab.Renderer.Peek().(*mockRenderer).cb.OnDirChange(dir)
		tt.Frame()
		return ctrl.DirectoryReports.Peek()[mid]
	}
	first := report(a, "/same")
	second := report(b, "/same")
	if ctrl.IsCurrentDirectory(mid, first) || !ctrl.IsCurrentDirectory(mid, second) {
		t.Fatal("same-path report from a different tab retained old ownership")
	}
	ctrl.CloseTab(b.ID)
	if ctrl.IsCurrentDirectory(mid, second) || len(ctrl.DirectoryReports.Peek()) != 0 {
		t.Fatal("closed reporter survived while another tab was open")
	}
	before := report(a, "/old-connection")
	ctrl.ReconnectTab(a.ID)
	if !waitFrames(tt, func() bool {
		return a.Status.Peek() == StatusConnected && !ctrl.IsCurrentDirectory(mid, before) && a.CurrentDir.Peek() == ""
	}) {
		t.Fatal("previous connection's directory leaked across reconnect")
	}
}

func TestTerminalSFTPLaunchRejectsChangedTarget(t *testing.T) {
	app, machine, _ := newTestAppState(t)
	ctrl, tt := retryHarness(t, app, func(context.Context, uuid.UUID) (PTYConn, io.Closer, error) {
		return &mockPTY{}, nil, nil
	})
	old := ctrl.OpenTab(machine.ID, "")
	if !waitFrames(tt, func() bool { return old.Status.Peek() == StatusConnected }) {
		t.Fatal("did not connect")
	}
	old.Renderer.Peek().(*mockRenderer).cb.OnDirChange("/old-target")
	tt.Frame()
	oldReport := ctrl.DirectoryReports.Peek()[machine.ID]
	ctrl.OpenSFTPForActiveTab()
	if len(app.SFTPRequests.Peek()) != 1 {
		t.Fatal("missing valid launch")
	}
	machine.RemoteAddress = "replacement.invalid"
	if err := app.SaveMachine(machine); err != nil {
		t.Fatal(err)
	}
	if ctrl.IsCurrentDirectory(machine.ID, oldReport) {
		t.Fatal("report from previous endpoint stayed valid")
	}
	if len(app.ConsumeSFTPRequests()) != 0 {
		t.Fatal("queued path redirected after server edit")
	}
	ctrl.OpenSFTPForActiveTab()
	if len(app.SFTPRequests.Peek()) != 0 || len(app.ConsumeSFTPRequests()) != 0 {
		t.Fatal("stale tab opened Files on another server")
	}
	fresh := ctrl.OpenOrFocusTab(machine.ID, "", true)
	if fresh == old || !waitFrames(tt, func() bool { return fresh.Status.Peek() == StatusConnected }) {
		t.Fatal("reused stale connection")
	}
	fresh.Renderer.Peek().(*mockRenderer).cb.OnDirChange("/fresh")
	old.Renderer.Peek().(*mockRenderer).cb.OnDirChange("/late")
	tt.Frame()
	ctrl.CloseTab(old.ID)
	if current := ctrl.DirectoryReports.Peek()[machine.ID]; current.Path != "/fresh" || !ctrl.IsCurrentDirectory(machine.ID, current) {
		t.Fatal("old tab clobbered fresh report")
	}
	ctrl.OpenSFTPForActiveTab()
	machine.LastBanner = "new banner"
	machine.LastConnection = time.Now()
	if err := app.SaveMachine(machine); err != nil {
		t.Fatal(err)
	}
	if got := app.ConsumeSFTPRequests(); len(got) != 1 || got[0].Target().RemoteAddress != machine.RemoteAddress || got[0].InitialPath != "/fresh" {
		t.Fatal("telemetry update incorrectly invalidated the fresh launch")
	}
}

func TestRejectRetargetedTerminalLaunch(t *testing.T) {
	app, m, _ := newTestAppState(t)
	ctrl, _ := retryHarness(t, app, func(context.Context, uuid.UUID) (PTYConn, io.Closer, error) {
		t.Error("unexpected dial")
		return nil, nil, io.EOF
	})
	app.OpenTerminalWithSnippet(m.ID, "fixture")
	first := app.ConsumeTerminalRequests()
	if len(first) != 1 {
		t.Fatal("missing queued request")
	}
	app.OpenTerminalWithSnippet(m.ID, "fixture")
	app.OpenLocalTerminal()
	m.RemoteAddress = "changed.invalid"
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	if pending := app.ConsumeTerminalRequests(); len(pending) != 1 || !pending[0].Local {
		t.Fatal("accepted stale target or dropped local terminal")
	}
	if ctrl.OpenRequest(first[0]) != nil {
		t.Fatal("delivered stale command")
	}
}
