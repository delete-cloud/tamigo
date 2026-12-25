package state

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/delete-cloud/tamigo/internal/updater"
)

// UpdateAction distinguishes whether an update error came from checking or installing.
type UpdateAction string

const (
	UpdateActionNone    UpdateAction = ""
	UpdateActionCheck   UpdateAction = "check"
	UpdateActionInstall UpdateAction = "install"
)

// UpdateState holds application-scoped update check & install status so
// navigating away from Settings -> About preserves progress, enforces single-
// flight installation, and keeps all locale translation on the UI thread.
type UpdateState struct {
	Checking          bool
	Installing        bool
	CheckedAt         time.Time
	RestartPending    bool
	Stage             updater.ProgressStage
	Downloaded        int64
	Total             int64
	Error             string
	ErrorAction       UpdateAction
	CheckNetworkError bool
	Info              *updater.ReleaseInfo
}

// CheckForUpdates queries GitHub Releases asynchronously (no-op if an
// installation is already running). When silent is true (e.g. startup check),
// network errors are suppressed; if a manual check arrives while a silent check
// is in flight, the in-flight check is promoted to visible so the user sees
// progress and any resulting error or release info.
func (s *AppState) CheckForUpdates(silent bool) {
	s.CheckForUpdatesWith(silent, nil, updater.CheckLatestRelease)
}

// CheckForUpdatesWith is the injectable core of CheckForUpdates for testing.
func (s *AppState) CheckForUpdatesWith(
	silent bool,
	client *http.Client,
	checkFn func(context.Context, *http.Client, string, string) (updater.ReleaseInfo, error),
) {
	if checkFn == nil {
		checkFn = updater.CheckLatestRelease
	}
	s.updateMu.Lock()
	if s.updateInstalling {
		s.updateMu.Unlock()
		return
	}
	if s.updateChecking {
		promote := !silent && !s.updateCheckVisible
		gen := s.updateCheckGen
		if promote {
			s.updateCheckVisible = true
		}
		s.updateMu.Unlock()
		if promote {
			s.post(func() {
				// Guard against the worker completing between unlock and UI callback
				// execution so a stale promotion cannot leave Checking stuck true.
				s.updateMu.Lock()
				stillActive := s.updateChecking && s.updateCheckGen == gen
				s.updateMu.Unlock()
				if !stillActive {
					return
				}
				cur := s.UpdateState.Peek()
				cur.Checking = true
				cur.Error = ""
				cur.ErrorAction = UpdateActionNone
				cur.CheckNetworkError = false
				s.UpdateState.Set(cur)
			})
		}
		return
	}
	s.updateChecking = true
	s.updateCheckVisible = !silent
	s.updateCheckGen++
	gen := s.updateCheckGen
	s.updateMu.Unlock()

	if !silent {
		s.post(func() {
			s.updateMu.Lock()
			stillActive := s.updateChecking && s.updateCheckGen == gen
			s.updateMu.Unlock()
			if !stillActive {
				return
			}
			cur := s.UpdateState.Peek()
			cur.Checking = true
			cur.Error = ""
			cur.ErrorAction = UpdateActionNone
			cur.CheckNetworkError = false
			s.UpdateState.Set(cur)
		})
	}

	ver := s.AppVersion()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := checkFn(ctx, client, updater.LatestReleaseAPIURL, ver)

		s.updateMu.Lock()
		visible := s.updateCheckVisible
		s.updateChecking = false
		s.updateCheckVisible = false
		if err == nil {
			resCopy := res
			s.latestUpdateInfo = &resCopy
		}
		s.updateMu.Unlock()

		s.post(func() {
			cur := s.UpdateState.Peek()
			cur.Checking = false
			if err != nil {
				if visible {
					cur.Error = err.Error()
					cur.ErrorAction = UpdateActionCheck
					var networkErr net.Error
					cur.CheckNetworkError = errors.As(err, &networkErr)
					s.UpdateState.Set(cur)
				}
				return
			}
			resCopy := res
			cur.CheckedAt = time.Now()
			cur.Error = ""
			cur.ErrorAction = UpdateActionNone
			cur.CheckNetworkError = false
			cur.Info = &resCopy
			s.UpdateState.Set(cur)
			if res.UpdateAvailable {
				s.AvailableUpdate.Set(&resCopy)
			} else {
				s.AvailableUpdate.Set(nil)
			}
		})
	}()
}

// StartUpdateInstall downloads, verifies, stages, and schedules an in-place
// macOS update for the currently discovered release, serialized at AppState scope.
func (s *AppState) StartUpdateInstall() {
	s.StartUpdateInstallWith(nil, updater.StageAndScheduleInstall)
}

// StartUpdateInstallWith is the injectable core of StartUpdateInstall for testing.
func (s *AppState) StartUpdateInstallWith(
	client *http.Client,
	installFn func(context.Context, *http.Client, updater.ReleaseInfo, func(updater.ProgressStage, int64, int64)) (bool, error),
) {
	if installFn == nil {
		installFn = updater.StageAndScheduleInstall
	}
	s.updateMu.Lock()
	if s.updateInstalling || s.updateChecking {
		s.updateMu.Unlock()
		return
	}
	info := s.latestUpdateInfo
	if info == nil || !info.UpdateAvailable {
		s.updateMu.Unlock()
		return
	}
	infoCopy := *info
	s.updateInstalling = true
	s.updateMu.Unlock()

	s.post(func() {
		cur := s.UpdateState.Peek()
		cur.Installing = true
		cur.RestartPending = false
		cur.Error = ""
		cur.ErrorAction = UpdateActionNone
		cur.CheckNetworkError = false
		cur.Stage = updater.StageChecksums
		cur.Downloaded = 0
		cur.Total = infoCopy.AssetSize
		s.UpdateState.Set(cur)
	})

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()

		scheduled, err := installFn(ctx, client, infoCopy, func(stage updater.ProgressStage, dl, total int64) {
			s.post(func() {
				cur := s.UpdateState.Peek()
				cur.Stage = stage
				cur.Downloaded = dl
				cur.Total = total
				s.UpdateState.Set(cur)
			})
		})

		s.post(func() {
			cur := s.UpdateState.Peek()
			if err != nil {
				s.updateMu.Lock()
				s.updateInstalling = false
				s.updateMu.Unlock()
				cur.Installing = false
				cur.Stage = updater.StageIdle
				cur.Error = err.Error()
				cur.ErrorAction = UpdateActionInstall
				s.UpdateState.Set(cur)
				return
			}
			if scheduled {
				cur.Stage = updater.StageInstalling
				cur.RestartPending = true
				s.UpdateState.Set(cur)
				if !s.RequestQuit() {
					s.updateMu.Lock()
					s.updateInstalling = false
					s.updateMu.Unlock()
					cur.Installing = false
					s.UpdateState.Set(cur)
				}
				return
			}
			s.updateMu.Lock()
			s.updateInstalling = false
			s.updateMu.Unlock()
			cur.Installing = false
			cur.Stage = updater.StageIdle
			s.UpdateState.Set(cur)
		})
		// Derive the toast message from the immutable err outside s.post so there
		// is no data race with an asynchronous UI dispatcher and no sigMu re-entry
		// deadlock in headless mode.
		if err != nil {
			s.ShowToast("Update failed: "+err.Error(), theme.ToneDanger)
		}
	}()
}
