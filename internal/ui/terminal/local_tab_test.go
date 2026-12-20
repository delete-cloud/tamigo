package terminal

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestOpenLocalTabSkipsSSHDialAndSurvivesMachineDelete(t *testing.T) {
	app, m1, _ := newTestAppState(t)

	var dialCount atomic.Int32
	var localRendererCalled atomic.Int32
	ctrl := NewController(
		app,
		WithDialPTY(func(_ context.Context, _ uuid.UUID) (PTYConn, io.Closer, error) {
			dialCount.Add(1)
			return &mockPTY{}, nil, nil
		}),
		WithRendererFactory(func(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
			if cb.Local {
				localRendererCalled.Add(1)
				if conn != nil {
					t.Errorf("local terminal renderer expected nil SSH conn, got %T", conn)
				}
				return &mockRenderer{conn: &mockPTY{}, cb: cb, label: "local"}, nil
			}
			return &mockRenderer{conn: conn, cb: cb, label: "remote"}, nil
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

	// Trigger via AppState.OpenLocalTerminal() just like tray/menu/shortcuts do.
	app.OpenLocalTerminal()
	if !waitFrames(tt, func() bool {
		tabs := ctrl.Tabs.Peek()
		return len(tabs) == 1 && tabs[0].Status.Peek() == StatusConnected
	}) {
		t.Fatalf("local tab did not connect; tabs=%d", len(ctrl.Tabs.Peek()))
	}

	localTab := ctrl.Tabs.Peek()[0]
	if !localTab.IsLocal {
		t.Fatal("expected IsLocal = true")
	}
	if localTab.MachineID != uuid.Nil {
		t.Fatalf("local tab MachineID = %s, want uuid.Nil", localTab.MachineID)
	}
	if dialCount.Load() != 0 {
		t.Fatalf("OpenLocalTab must not call dialPTY, got %d calls", dialCount.Load())
	}
	if localRendererCalled.Load() != 1 {
		t.Fatalf("localRendererCalled = %d, want 1", localRendererCalled.Load())
	}

	// OpenSFTPForActiveTab should be a safe no-op for local tabs.
	ctrl.OpenSFTPForActiveTab()
	tt.Frame()
	if len(app.SFTPRequests.Peek()) != 0 {
		t.Fatalf("OpenSFTPForActiveTab on local tab enqueued %d SFTP requests, want 0", len(app.SFTPRequests.Peek()))
	}

	// Open a remote tab, then delete m1 -> remote tab closes, local tab stays open.
	app.OpenTerminalForMachine(m1.ID)
	if !waitFrames(tt, func() bool {
		tabs := ctrl.Tabs.Peek()
		return len(tabs) == 2 && tabs[1].Status.Peek() == StatusConnected
	}) {
		t.Fatalf("remote tab did not connect; tabs=%d", len(ctrl.Tabs.Peek()))
	}

	if err := app.DeleteMachine(m1.ID); err != nil {
		t.Fatalf("DeleteMachine: %v", err)
	}
	if !waitFrames(tt, func() bool {
		return len(ctrl.Tabs.Peek()) == 1
	}) {
		t.Fatalf("expected only local tab to survive machine deletion, got %d tabs", len(ctrl.Tabs.Peek()))
	}
	remaining := ctrl.Tabs.Peek()
	if remaining[0].ID != localTab.ID || !remaining[0].IsLocal {
		t.Fatalf("wrong surviving tab: id=%s isLocal=%v", remaining[0].ID, remaining[0].IsLocal)
	}

	// Selecting the local tab must clear ActiveSessionMachineID so Files/Monitor never target a stale server.
	ctrl.SelectTab(localTab.ID)
	tt.Frame()
	if active := app.ActiveSessionMachineID.Peek(); active != nil {
		t.Fatalf("ActiveSessionMachineID after selecting local tab = %v, want nil", *active)
	}

	// Attempting to open a tab for the deleted machine ID must return nil and not create an orphan tab.
	if orphan := ctrl.OpenOrFocusTab(m1.ID, "", false); orphan != nil {
		t.Fatalf("OpenOrFocusTab on deleted machine returned %+v, want nil", orphan)
	}
	if len(ctrl.Tabs.Peek()) != 1 {
		t.Fatalf("expected 1 tab after rejected deleted-machine open, got %d", len(ctrl.Tabs.Peek()))
	}
}

func TestOpenLocalTabClosedMidInitDoesNotPanic(t *testing.T) {
	app, _, _ := newTestAppState(t)

	entered := make(chan struct{})
	release := make(chan struct{})
	var closedRenderer atomic.Bool

	ctrl := NewController(
		app,
		WithRendererFactory(func(_ PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
			close(entered)
			<-release
			mr := &mockRenderer{conn: &mockPTY{}, cb: cb, label: "local-racy"}
			return &closeTrackingRenderer{mockRenderer: mr, onClose: func() { closedRenderer.Store(true) }}, nil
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

	tab := ctrl.OpenLocalTab()
	tt.Frame()
	<-entered
	ctrl.CloseTab(tab.ID)
	tt.Frame()
	close(release)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !closedRenderer.Load() {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !closedRenderer.Load() {
		t.Fatal("expected late-constructed local renderer to be closed cleanly")
	}
}

type closeTrackingRenderer struct {
	*mockRenderer
	onClose func()
}

func (c *closeTrackingRenderer) Close() error {
	if c.onClose != nil {
		c.onClose()
	}
	return c.mockRenderer.Close()
}
