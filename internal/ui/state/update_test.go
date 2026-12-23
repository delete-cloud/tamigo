package state

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/updater"
)

func newUpdateTestAppState(t *testing.T, postFn func(func())) *AppState {
	t.Helper()
	v, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	st, err := NewAppState(Options{Vault: v, Catalog: i18n.Default(), PostFn: postFn})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func readHeadlessUpdateSnapshot(st *AppState) (UpdateState, *ToastMessage) {
	var us UpdateState
	var toast *ToastMessage
	st.post(func() {
		us = st.UpdateState.Peek()
		toast = st.Toast.Peek()
	})
	return us, toast
}

// queuedDispatcher simulates MyGo's real asynchronous UI event loop (uiCtx.Post):
// calls enqueue onto a single UI goroutine and return immediately.
type queuedDispatcher struct {
	ch   chan func()
	stop chan struct{}
	wg   sync.WaitGroup
}

func newQueuedDispatcher(t *testing.T) *queuedDispatcher {
	t.Helper()
	d := &queuedDispatcher{
		ch:   make(chan func(), 128),
		stop: make(chan struct{}),
	}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		for {
			select {
			case fn := <-d.ch:
				fn()
			case <-d.stop:
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(d.stop)
		d.wg.Wait()
	})
	return d
}

func (d *queuedDispatcher) post(fn func()) {
	select {
	case d.ch <- fn:
	case <-d.stop:
	}
}

func (d *queuedDispatcher) sync(fn func()) {
	done := make(chan struct{})
	d.post(func() {
		defer close(done)
		fn()
	})
	<-done
}

func TestAppStateUpdateInstallSerializationAndQuitCallback(t *testing.T) {
	st := newUpdateTestAppState(t, nil)

	st.SetAvailableUpdate(&updater.ReleaseInfo{
		CurrentVersion:  "0.1.9",
		LatestVersion:   "0.1.10",
		UpdateAvailable: true,
		AssetName:       "tamigo-0.1.10-macos-arm64.dmg",
		AssetURL:        "https://github.com/delete-cloud/tamigo/releases/download/v0.1.10/tamigo-0.1.10-macos-arm64.dmg",
		ChecksumsURL:    "https://github.com/delete-cloud/tamigo/releases/download/v0.1.10/SHA256SUMS.txt",
	})

	started := make(chan struct{})
	release := make(chan struct{})
	var runs atomic.Int32
	var quitCalls atomic.Int32
	st.SetQuitFunc(func() { quitCalls.Add(1) })

	fakeInstall := func(_ context.Context, _ *http.Client, _ updater.ReleaseInfo, onProg func(updater.ProgressStage, int64, int64)) (bool, error) {
		if runs.Add(1) == 1 {
			close(started)
		}
		onProg(updater.StageDownloading, 512, 1024)
		<-release
		return true, nil
	}

	st.StartUpdateInstallWith(nil, fakeInstall)
	<-started
	st.StartUpdateInstallWith(nil, fakeInstall)
	if runs.Load() != 1 {
		t.Fatalf("expected single-flight install, got %d concurrent invocations", runs.Load())
	}

	if err := st.SetLocale(i18n.LocaleZHCN); err != nil {
		t.Fatalf("SetLocale: %v", err)
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && quitCalls.Load() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if quitCalls.Load() != 1 {
		t.Fatalf("expected RequestQuit to be called once after scheduling install, got %d", quitCalls.Load())
	}
	us, _ := readHeadlessUpdateSnapshot(st)
	if !us.RestartPending || us.Error != "" {
		t.Fatalf("unexpected final UpdateState: %+v", us)
	}
}

func TestAppStateUpdateInstallFailureDoesNotDeadlockHeadless(t *testing.T) {
	// Default opts.PostFn == nil uses the non-reentrant headless sigMu dispatcher.
	st := newUpdateTestAppState(t, nil)

	st.SetAvailableUpdate(&updater.ReleaseInfo{
		CurrentVersion:  "0.1.9",
		LatestVersion:   "0.1.10",
		UpdateAvailable: true,
		AssetName:       "tamigo-0.1.10-macos-arm64.dmg",
		AssetURL:        "https://github.com/delete-cloud/tamigo/releases/download/v0.1.10/tamigo-0.1.10-macos-arm64.dmg",
		ChecksumsURL:    "https://github.com/delete-cloud/tamigo/releases/download/v0.1.10/SHA256SUMS.txt",
	})

	st.StartUpdateInstallWith(nil, func(_ context.Context, _ *http.Client, _ updater.ReleaseInfo, _ func(updater.ProgressStage, int64, int64)) (bool, error) {
		return false, errors.New("sha256 mismatch")
	})

	// Poll in a separate goroutine so even if sigMu deadlocks, select guarantees
	// the test fails cleanly within 2 seconds instead of hanging.
	observed := make(chan UpdateState, 1)
	go func() {
		for {
			us, toast := readHeadlessUpdateSnapshot(st)
			if !us.Installing && us.Error == "sha256 mismatch" && toast != nil {
				observed <- us
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	select {
	case us := <-observed:
		if us.ErrorAction != UpdateActionInstall {
			t.Fatalf("ErrorAction = %q, want %q", us.ErrorAction, UpdateActionInstall)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("headless install failure deadlocked or timed out before publishing error and toast")
	}
}

func TestAppStateUpdateInstallFailureAsyncDispatcherZeroRace(t *testing.T) {
	disp := newQueuedDispatcher(t)
	st := newUpdateTestAppState(t, disp.post)

	st.SetAvailableUpdate(&updater.ReleaseInfo{
		CurrentVersion:  "0.1.9",
		LatestVersion:   "0.1.10",
		UpdateAvailable: true,
		AssetName:       "tamigo-0.1.10-macos-arm64.dmg",
		AssetURL:        "https://github.com/delete-cloud/tamigo/releases/download/v0.1.10/tamigo-0.1.10-macos-arm64.dmg",
		ChecksumsURL:    "https://github.com/delete-cloud/tamigo/releases/download/v0.1.10/SHA256SUMS.txt",
	})

	st.StartUpdateInstallWith(nil, func(_ context.Context, _ *http.Client, _ updater.ReleaseInfo, _ func(updater.ProgressStage, int64, int64)) (bool, error) {
		return false, errors.New("signature invalid")
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var us UpdateState
		var toast *ToastMessage
		disp.sync(func() {
			us = st.UpdateState.Peek()
			toast = st.Toast.Peek()
		})
		if !us.Installing && us.Error == "signature invalid" && toast != nil && toast.Text == "Update failed: signature invalid" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("async dispatcher did not publish install failure state and toast")
}

func TestAppStateManualCheckPromotesInFlightSilentCheck(t *testing.T) {
	st := newUpdateTestAppState(t, nil)

	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32

	st.CheckForUpdatesWith(true, nil, func(_ context.Context, _ *http.Client, _, _ string) (updater.ReleaseInfo, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return updater.ReleaseInfo{}, errors.New("network unreachable")
	})
	<-started

	if us, _ := readHeadlessUpdateSnapshot(st); us.Checking {
		t.Fatal("silent check should not set Checking=true before manual promotion")
	}

	st.CheckForUpdatesWith(false, nil, nil)
	if calls.Load() != 1 {
		t.Fatalf("expected in-flight silent check to be promoted rather than duplicated, calls=%d", calls.Load())
	}
	if us, _ := readHeadlessUpdateSnapshot(st); !us.Checking {
		t.Fatal("manual check must promote in-flight silent check to visible Checking=true")
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		us, _ := readHeadlessUpdateSnapshot(st)
		if !us.Checking && us.Error != "" {
			if us.Error != "network unreachable" || us.ErrorAction != UpdateActionCheck {
				t.Fatalf("unexpected promoted error state: %+v", us)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	us, _ := readHeadlessUpdateSnapshot(st)
	t.Fatalf("promoted manual check suppressed error instead of surfacing it: %+v", us)
}

func TestAppStateStalePromotionCannotOverwriteCompletedCheck(t *testing.T) {
	// Capture queued callbacks manually so we can execute completion BEFORE
	// a stale promotion callback runs — testing the exact interleaving window.
	var mu sync.Mutex
	var queued []func()
	st := newUpdateTestAppState(t, func(fn func()) {
		mu.Lock()
		queued = append(queued, fn)
		mu.Unlock()
	})
	// Discard initialization callbacks queued during NewAppState.
	mu.Lock()
	queued = nil
	mu.Unlock()

	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})

	st.CheckForUpdatesWith(true, nil, func(_ context.Context, _ *http.Client, _, _ string) (updater.ReleaseInfo, error) {
		close(started)
		<-release
		defer close(done)
		return updater.ReleaseInfo{}, errors.New("offline")
	})
	<-started

	// Enqueue manual promotion (callback #0), then let worker complete (callback #1).
	st.CheckForUpdatesWith(false, nil, nil)
	close(release)
	<-done

	// Wait briefly for worker's completion callback to be queued.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(queued)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	mu.Lock()
	cbs := append([]func(){}, queued...)
	mu.Unlock()
	if len(cbs) < 2 {
		t.Fatalf("expected 2 queued callbacks (promotion + completion), got %d", len(cbs))
	}

	// Execute completion FIRST, then stale promotion SECOND!
	cbs[1]()
	cbs[0]()

	us := st.UpdateState.Peek()
	if us.Checking {
		t.Fatalf("stale promotion left Checking stuck true: %+v", us)
	}
	if us.Error != "offline" || us.ErrorAction != UpdateActionCheck {
		t.Fatalf("stale promotion clobbered completion error: %+v", us)
	}
}
