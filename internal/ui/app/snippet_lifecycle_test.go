package app_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/files"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/delete-cloud/tamigo/internal/ui/vault"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestShellSnippetBatchLifecycle(t *testing.T) {
	vs, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vs.Close() })
	var dials atomic.Int32
	started := make(chan context.Context, 2)
	release := make(chan struct{}, 1)
	st, err := state.NewAppState(state.Options{
		Vault: vs,
		Dial: func(ctx context.Context, _ tssh.DialOptions) (*tssh.Client, error) {
			dials.Add(1)
			started <- ctx
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return nil, errors.New("completed while away")
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { terminal.CloseShared(st); files.CloseShared(st); _ = st.Close() })
	m := domain.Machine{ID: uuid.New(), Name: "fixture-node", RemoteAddress: "test.invalid", RemotePort: "22"}
	m.SetSignsInWithoutCredentials(true)
	if err := st.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSnippet(domain.Snippet{ID: uuid.New(), Name: "remount", Code: "test-string"}); err != nil {
		t.Fatal(err)
	}
	st.Navigate(state.RouteSnippets)
	pages := stubPages()
	pages.Snippets = vault.SnippetsPage
	tt := ui.NewTester(func() { st.SetPostFn(ui.Current().Post); app.Shell(st, pages) }, 1280, 820)
	t.Cleanup(tt.Close)
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	start := func() context.Context {
		t.Helper()
		click("Batch Run")
		click("Select All")
		click("Execute Batch")
		select {
		case ctx := <-started:
			tt.Advance(200 * time.Millisecond)
			return ctx
		case <-time.After(2 * time.Second):
			t.Fatal("missing batch dial")
		}
		return nil
	}
	ctx := start()
	checkRunning := func() {
		t.Helper()
		tt.Advance(200 * time.Millisecond)
		if ctx.Err() != nil || dials.Load() != 1 || !tt.HasText("Running…") || !tt.HasText("Stop") || !tt.HasText("fixture-node") {
			t.Fatalf("lost or restarted batch: %v, %d dials, %v", ctx.Err(), dials.Load(), tt.Texts())
		}
	}
	checkRunning()
	tt.Resize(390, 844)
	checkRunning()
	click("Close")
	tt.Resize(844, 390)
	if !tt.HasText("Stop and Close") || ctx.Err() != nil {
		t.Fatalf("lost confirmation on rotation: %v %v", ctx.Err(), tt.Texts())
	}
	click("Keep Open")
	st.SetLocked(true)
	tt.Frame()
	tt.Resize(390, 844)
	if tt.HasText("Running…") || ctx.Err() != nil {
		t.Fatalf("unexpected batch state behind lock: %v %v", ctx.Err(), tt.Texts())
	}
	st.SetLocked(false)
	checkRunning()
	st.Navigate(state.RouteHome)
	tt.Frame()
	if !tt.HasText("PAGE_HOME_MARKER") || tt.HasText("Running…") || ctx.Err() != nil {
		t.Fatalf("navigation: %v %v", ctx.Err(), tt.Texts())
	}
	click("Snippets")
	checkRunning()
	tt.Resize(1280, 820)
	checkRunning()
	st.Navigate(state.RouteServers)
	tt.Frame()
	if ctx.Err() != nil || !tt.HasText("PAGE_SERVERS_MARKER") {
		t.Fatal("navigation stopped the batch or did not leave snippets")
	}
	release <- struct{}{}
	deadline := time.Now().Add(2 * time.Second)
	for ctx.Err() == nil && time.Now().Before(deadline) {
		tt.Advance(200 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if ctx.Err() == nil {
		t.Fatal("batch did not settle while away")
	}
	click("Snippets")
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("completed while away") || !tt.HasText("0 of 1 succeeded") || dials.Load() != 1 {
		t.Fatalf("lost results after return: %v", tt.Texts())
	}
	tt.Resize(390, 844)
	tt.Frame()
	if !tt.HasText("completed while away") {
		t.Fatalf("lost results on resize: %v", tt.Texts())
	}
	click("Close")
	ctx = start()
	st.Navigate(state.RouteHome)
	tt.Frame()
	if ctx.Err() != nil {
		t.Fatal("premature cancel before shell disposal")
	}
	tt.Close()
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("background batch outlived shell")
	}
}
