//go:build ios || android

package terminal

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type remountBufferPTY struct {
	*bytes.Buffer
}

func (remountBufferPTY) Close() error          { return nil }
func (remountBufferPTY) Resize(_, _ int) error { return nil }

func TestMobileRendererSurvivesTabRemountUntilClose(t *testing.T) {
	out := new(bytes.Buffer)
	r := &mobileWebViewRenderer{
		conn:      remountBufferPTY{out},
		sticky:    MTermParityNewStickyMachine(),
		stickySig: ui.NewSignal(MTermParityStickyState{}),
		stopCh:    make(chan struct{}),
	}
	r.paste = newPasteController(r.Write, r.post, nil)
	active := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Show(active.Get, func() { r.Render() })
	}, 390, 844)
	defer tt.Close()
	tt.Frame()

	if err := r.handleWebInput([]byte("a")); err != nil {
		t.Fatal(err)
	}
	active.Set(false)
	tt.Frame()
	active.Set(true)
	tt.Frame()

	if err := r.handleWebInput([]byte("b")); err != nil {
		t.Fatal(err)
	}
	if err := r.PasteText("c"); err != nil {
		t.Fatal(err)
	}
	if out.String() != "abc" {
		t.Fatalf("live PTY received %q after remount, dead=%v", out.String(), r.dead.Load())
	}

	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.handleWebInput([]byte("d")); err != nil {
		t.Fatal(err)
	}
	_ = r.PasteText("e")
	if out.String() != "abc" {
		t.Fatalf("closed renderer still accepted input/paste: %q", out.String())
	}
}

func TestMobileRendererUnmountCancelsQueuedPaste(t *testing.T) {
	var tasks []func()
	out := new(bytes.Buffer)
	r := &mobileWebViewRenderer{
		conn:      remountBufferPTY{out},
		sticky:    MTermParityNewStickyMachine(),
		stickySig: ui.NewSignal(MTermParityStickyState{}),
		stopCh:    make(chan struct{}),
		cb:        RendererCallbacks{PostFn: func(fn func()) { tasks = append(tasks, fn) }},
	}
	r.paste = newPasteController(r.Write, r.post, nil)
	active := ui.NewSignal(true)
	tt := ui.NewTesterWith(func() {
		ui.Show(active.Get, func() { r.Render() })
	}, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	defer func() { _ = r.Close() }()
	tt.Frame()

	if err := r.PasteText("first\nsecond"); err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || r.paste.Pending.Peek() != "" {
		t.Fatalf("expected risky paste queued asynchronously, tasks=%d pending=%q", len(tasks), r.paste.Pending.Peek())
	}
	active.Set(false)
	tt.Frame()
	tasks[0]()
	tasks = nil
	active.Set(true)
	tt.Frame()

	if r.paste.Pending.Peek() != "" {
		t.Fatal("paste queued by unmounted view reopened confirmation after remount")
	}
	if out.Len() != 0 {
		t.Fatal("unconfirmed paste wrote to PTY")
	}

	// Subsequent paste in the live renderer still confirms normally.
	if err := r.PasteText("third\nfourth"); err != nil {
		t.Fatal(err)
	}
	for _, fn := range tasks {
		fn()
	}
	tasks = nil
	tt.Frame()
	if r.paste.Pending.Peek() != "third\nfourth" {
		t.Fatalf("post-remount paste did not queue confirmation: %q", r.paste.Pending.Peek())
	}
}

func TestMobileRendererQueuedBridgeInputPublishesCurrentSticky(t *testing.T) {
	t.Run("queued task after unmount cleanup stays inactive", func(t *testing.T) {
		var tasks []func()
		out := new(bytes.Buffer)
		r := &mobileWebViewRenderer{
			conn:      remountBufferPTY{out},
			sticky:    MTermParityNewStickyMachine(),
			stickySig: ui.NewSignal(MTermParityStickyState{}),
			stopCh:    make(chan struct{}),
			cb:        RendererCallbacks{PostFn: func(fn func()) { tasks = append(tasks, fn) }},
		}
		r.paste = newPasteController(r.Write, r.post, nil)
		active := ui.NewSignal(true)
		tt := ui.NewTesterWith(func() {
			ui.Show(active.Get, func() { r.Render() })
		}, 390, 844, ui.TesterOptions{ReduceMotion: true})
		defer tt.Close()
		defer func() { _ = r.Close() }()
		tt.Frame()

		now := time.Now()
		r.sticky.Toggle(MTermParityModCtrl, now)
		r.stickySig.Set(r.sticky.Toggle(MTermParityModCtrl, now.Add(20*time.Millisecond)))
		if err := r.handleWebInput([]byte("a")); err != nil {
			t.Fatal(err)
		}
		if len(tasks) != 1 {
			t.Fatalf("expected one queued bridge UI task, got %d", len(tasks))
		}
		active.Set(false)
		tt.Frame()
		if r.stickySig.Peek().Ctrl != MTermParityInactive {
			t.Fatal("cleanup did not clear sticky signal")
		}
		active.Set(true)
		tt.Frame()
		tasks[0]()
		tasks = nil
		tt.Frame()
		if r.sticky.Snapshot().Ctrl != MTermParityInactive || r.stickySig.Peek().Ctrl != MTermParityInactive {
			t.Fatalf("stale queued bridge update desynced chip from machine: sig=%+v machine=%+v", r.stickySig.Peek(), r.sticky.Snapshot())
		}
		if u, st := tt.Untracked(), tt.StaticEffects(); len(u)+len(st) > 0 {
			t.Fatalf("reactivity diagnostics: untracked=%v static=%v", u, st)
		}
	})

	t.Run("queued task publishes machine state changed after input", func(t *testing.T) {
		var tasks []func()
		out := new(bytes.Buffer)
		r := &mobileWebViewRenderer{
			conn:      remountBufferPTY{out},
			sticky:    MTermParityNewStickyMachine(),
			stickySig: ui.NewSignal(MTermParityStickyState{}),
			stopCh:    make(chan struct{}),
			cb:        RendererCallbacks{PostFn: func(fn func()) { tasks = append(tasks, fn) }},
		}
		r.paste = newPasteController(r.Write, r.post, nil)
		active := ui.NewSignal(true)
		tt := ui.NewTesterWith(func() {
			ui.Show(active.Get, func() { r.Render() })
		}, 390, 844, ui.TesterOptions{ReduceMotion: true})
		defer tt.Close()
		defer func() { _ = r.Close() }()
		tt.Frame()

		if err := r.handleWebInput([]byte("ls")); err != nil {
			t.Fatal(err)
		}
		r.sticky.Toggle(MTermParityModCtrl, time.Now())
		for _, fn := range tasks {
			fn()
		}
		tasks = nil
		tt.Frame()
		if r.stickySig.Peek().Ctrl != r.sticky.Snapshot().Ctrl || r.stickySig.Peek().Ctrl != MTermParityArmed {
			t.Fatalf("chip signal %+v != machine %+v (want Armed)", r.stickySig.Peek(), r.sticky.Snapshot())
		}
	})
}
