package state_test

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/updater"
)

func TestAppStateUpdateInstallSerializationAndQuitCallback(t *testing.T) {
	v, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	st, err := state.NewAppState(state.Options{Vault: v, Catalog: i18n.Default()})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = st.Close() }()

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
	us := st.UpdateState.Peek()
	if !us.RestartPending || us.Error != "" {
		t.Fatalf("unexpected final UpdateState: %+v", us)
	}
}
