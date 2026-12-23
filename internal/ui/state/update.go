package state

import (
	"context"
	"net/http"
	"time"

	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/delete-cloud/tamigo/internal/updater"
)

// UpdateState holds application-scoped update check & install status so
// navigating away from Settings -> About preserves progress, enforces single-
// flight installation, and keeps all locale translation on the UI thread.
type UpdateState struct {
	Checking       bool
	Installing     bool
	Checked        bool
	RestartPending bool
	Stage          updater.ProgressStage
	Downloaded     int64
	Total          int64
	Error          string
	Info           *updater.ReleaseInfo
}

// CheckForUpdates queries GitHub Releases asynchronously (no-op if a check or
// installation is already running). When silent is true (e.g. startup check),
// network errors are suppressed rather than shown in Settings -> About.
func (s *AppState) CheckForUpdates(silent bool) {
	s.updateMu.Lock()
	if s.updateChecking || s.updateInstalling {
		s.updateMu.Unlock()
		return
	}
	s.updateChecking = true
	s.updateMu.Unlock()

	if !silent {
		s.post(func() {
			cur := s.UpdateState.Peek()
			cur.Checking = true
			cur.Error = ""
			s.UpdateState.Set(cur)
		})
	}

	ver := s.AppVersion()
	go func() {
		defer func() {
			s.updateMu.Lock()
			s.updateChecking = false
			s.updateMu.Unlock()
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := updater.CheckLatestRelease(ctx, nil, updater.LatestReleaseAPIURL, ver)

		s.post(func() {
			cur := s.UpdateState.Peek()
			cur.Checking = false
			if err != nil {
				if !silent {
					cur.Error = err.Error()
					s.UpdateState.Set(cur)
				}
				return
			}
			resCopy := res
			cur.Checked = true
			cur.Error = ""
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
	info := s.AvailableUpdate.Peek()
	if info == nil || !info.UpdateAvailable {
		cur := s.UpdateState.Peek()
		if cur.Info != nil && cur.Info.UpdateAvailable {
			info = cur.Info
		}
	}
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
				s.UpdateState.Set(cur)
				s.ShowToast("Update failed: "+err.Error(), theme.ToneDanger)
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
	}()
}
