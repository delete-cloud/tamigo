package state

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/updater"
)

func newUpdateTestAppState(t *testing.T) *AppState {
	t.Helper()
	v, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	st, err := NewAppState(Options{Vault: v, Catalog: i18n.Default()})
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

func TestAppStateUpdateInstallSerializationAndQuitCallback(t *testing.T) {
	st := newUpdateTestAppState(t)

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

	// Calling StartUpdateInstallWith twice concurrently must execute only once.
	st.StartUpdateInstallWith(nil, fakeInstall)
	<-started
	st.StartUpdateInstallWith(nil, fakeInstall)
	if runs.Load() != 1 {
		t.Fatalf("expected single-flight install, got %d concurrent invocations", runs.Load())
	}

	// Changing locale mid-download must not race with progress updates.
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
	st := newUpdateTestAppState(t)

	st.SetAvailableUpdate(&updater.ReleaseInfo{
		CurrentVersion:  "0.1.9",
		LatestVersion:   "0.1.10",
		UpdateAvailable: true,
		AssetName:       "tamigo-0.1.10-macos-arm64.dmg",
		AssetURL:        "https://github.com/delete-cloud/tamigo/releases/download/v0.1.10/tamigo-0.1.10-macos-arm64.dmg",
		ChecksumsURL:    "https://github.com/delete-cloud/tamigo/releases/download/v0.1.10/SHA256SUMS.txt",
	})

	done := make(chan struct{})
	st.StartUpdateInstallWith(nil, func(_ context.Context, _ *http.Client, _ updater.ReleaseInfo, _ func(updater.ProgressStage, int64, int64)) (bool, error) {
		defer close(done)
		return false, errors.New("sha256 mismatch")
	})

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("install goroutine timed out")
	}

	// Wait with bounded timeout for post + ShowToast to complete without deadlocking sigMu.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		us, toast := readHeadlessUpdateSnapshot(st)
		if !us.Installing && us.Error == "sha256 mismatch" && toast != nil {
			if us.ErrorAction != UpdateActionInstall {
				t.Fatalf("ErrorAction = %q, want %q", us.ErrorAction, UpdateActionInstall)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	us, toast := readHeadlessUpdateSnapshot(st)
	t.Fatalf("headless install failure deadlocked or did not publish error/toast: state=%+v toast=%+v", us, toast)
}

func TestAppStateManualCheckPromotesInFlightSilentCheck(t *testing.T) {
	st := newUpdateTestAppState(t)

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

	// Silent check has not marked Checking=true yet.
	if us, _ := readHeadlessUpdateSnapshot(st); us.Checking {
		t.Fatal("silent check should not set Checking=true before manual promotion")
	}

	// User explicitly requests a manual check while silent check is still running.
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
