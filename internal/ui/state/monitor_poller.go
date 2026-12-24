package state

import (
	"context"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/google/uuid"
)

const maxConcurrentMonitorPolls = 4

// StartLiveMonitor starts the background live monitor polling loop when
// LiveMonitorEnabled is true. Safe to call repeatedly; stopped by AppState.Close().
func (s *AppState) StartLiveMonitor() {
	s.monitorMu.Lock()
	s.monitorStarted = true
	s.restartLiveMonitorLocked()
	s.monitorMu.Unlock()
}

// SetLiveMonitorPaused gates new polls without canceling in-flight requests or
// discarding readings. A transition wakes the existing loop, if any. Remember
// the state even while disabled so a preferences change can't bypass it.
func (s *AppState) SetLiveMonitorPaused(paused bool) {
	s.monitorMu.Lock()
	defer s.monitorMu.Unlock()
	if s.monitorPaused == paused {
		return
	}
	s.monitorPaused = paused
	if s.monitorChanged != nil {
		close(s.monitorChanged)
		s.monitorChanged = make(chan struct{})
	}
}

func (s *AppState) liveMonitorPauseState() (bool, <-chan struct{}) {
	s.monitorMu.Lock()
	defer s.monitorMu.Unlock()
	return s.monitorPaused, s.monitorChanged
}

// StopLiveMonitor stops any active background live monitor loop and waits for exit.
func (s *AppState) StopLiveMonitor() {
	s.monitorMu.Lock()
	s.monitorStarted = false
	cancel := s.monitorCancel
	s.monitorCancel = nil
	s.monitorChanged = nil
	s.monitorMu.Unlock()

	if cancel != nil {
		cancel()
	}
	s.monitorWG.Wait()
}

// ReconfigureLiveMonitor restarts or stops the background monitor loop after
// LiveMonitorEnabled or MonitorIntervalSeconds changes in Preferences.
func (s *AppState) ReconfigureLiveMonitor() {
	s.monitorMu.Lock()
	if !s.monitorStarted {
		s.monitorMu.Unlock()
		return
	}
	s.restartLiveMonitorLocked()
	s.monitorMu.Unlock()
}

func (s *AppState) restartLiveMonitorLocked() {
	if s.monitorCancel != nil {
		s.monitorCancel()
		s.monitorCancel = nil
		s.monitorChanged = nil
	}
	prefs := s.vault.Preferences()
	if !prefs.LiveMonitorEnabled {
		return
	}
	intervalSec := prefs.MonitorIntervalSeconds
	if intervalSec < 1 {
		intervalSec = 5
	}
	interval := time.Duration(intervalSec) * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	s.monitorCancel = cancel
	s.monitorChanged = make(chan struct{})
	s.monitorWG.Add(1)
	go s.runLiveMonitorLoop(ctx, interval)
}

func (s *AppState) runLiveMonitorLoop(ctx context.Context, interval time.Duration) {
	defer s.monitorWG.Done()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	initial := true
	for ctx.Err() == nil {
		paused, changed := s.liveMonitorPauseState()
		if paused {
			ticker.Stop()
		} else {
			// Sweep immediately on startup and on return to foreground.
			s.pollAllMachinesOnce(ctx)
			if initial {
				// Keep a full interval after the initial sweep, even when
				// it took longer than one tick.
				ticker.Reset(interval)
				initial = false
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
			initial = true
		case <-ticker.C:
		}
	}
}

func (s *AppState) pollAllMachinesOnce(ctx context.Context) {
	paused, changed := s.liveMonitorPauseState()
	if paused || ctx.Err() != nil {
		return
	}
	machines := s.vault.Machines()
	if len(machines) == 0 {
		return
	}
	timeout := time.Duration(s.vault.Preferences().SSHTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	sem := make(chan struct{}, maxConcurrentMonitorPolls)
	var wg sync.WaitGroup
	for _, m := range machines {
		if ctx.Err() != nil {
			break
		}
		if !machineHasDialableAuth(m) || strings.TrimSpace(m.ProxyCommand()) != "" {
			continue
		}
		wg.Add(1)
		go func(machineID uuid.UUID) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()

			// Drop queued work from the old sweep even if the app has
			// already resumed. Its next sweep will refresh all machines.
			select {
			case <-changed:
				return
			case <-ctx.Done():
				return
			default:
			}
			pollCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			_, _ = s.RefreshMetricsBackground(pollCtx, machineID, domain.MonitorScopeSummary)
		}(m.ID)
	}
	wg.Wait()
}

func machineHasDialableAuth(m domain.Machine) bool {
	if m.SignsInWithoutCredentials() {
		return true
	}
	return m.AssociatedIdentity != nil && *m.AssociatedIdentity != ""
}

func (s *AppState) setMachinePolling(machineID uuid.UUID, active bool) {
	s.collectorsMu.Lock()
	if active {
		s.pollingActive[machineID] = true
	} else {
		delete(s.pollingActive, machineID)
	}
	snap := maps.Clone(s.pollingActive)
	s.collectorsMu.Unlock()

	s.post(func() { s.MonitorPolling.Set(snap) })
}
