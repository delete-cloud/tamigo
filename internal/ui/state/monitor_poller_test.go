package state

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/google/uuid"
)

func saveMonitorMachine(t *testing.T, st *AppState) uuid.UUID {
	t.Helper()
	m := domain.Machine{ID: uuid.New(), RemoteAddress: "192.0.2.1", RemotePort: "22"}
	m.SetSignsInWithoutCredentials(true)
	if err := st.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	return m.ID
}

func TestLiveMonitorBackgroundAndForeground(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newTestAppState(t, nil)
		id := saveMonitorMachine(t, st)
		last := &domain.ServerStatusInfo{}
		st.metricsCache[id] = last
		st.publishMetricsSnapshotLocked()

		var calls atomic.Int32
		st.dialFn = func(context.Context, tssh.DialOptions) (*tssh.Client, error) {
			calls.Add(1)
			return nil, errors.New("offline")
		}
		configure := func(enabled bool, interval int) {
			t.Helper()
			if err := st.UpdatePreferences(func(p *domain.Preferences) {
				p.LiveMonitorEnabled = enabled
				p.MonitorIntervalSeconds = interval
			}); err != nil {
				t.Fatal(err)
			}
		}
		check := func(want int32) {
			t.Helper()
			synctest.Wait()
			if got := calls.Load(); got != want {
				t.Fatalf("got %d dials, want %d", got, want)
			}
			if st.metricsCache[id] != last || st.MetricsByMachine.Peek()[id] != last {
				t.Fatal("last reading was lost")
			}
		}

		configure(true, 5)
		st.SetLiveMonitorPaused(true)
		st.StartLiveMonitor()
		time.Sleep(time.Minute)
		check(0)

		st.SetLiveMonitorPaused(false)
		check(1)
		st.SetLiveMonitorPaused(false)
		check(1)
		time.Sleep(5 * time.Second)
		check(2)

		st.SetLiveMonitorPaused(true)
		st.SetLiveMonitorPaused(true)
		time.Sleep(time.Minute)
		check(2)
		configure(true, 10)
		time.Sleep(time.Minute)
		check(2)
		st.SetLiveMonitorPaused(false)
		check(3)
		time.Sleep(9 * time.Second)
		check(3)
		time.Sleep(time.Second)
		check(4)

		st.SetLiveMonitorPaused(true)
		configure(false, 10)
		st.SetLiveMonitorPaused(false)
		time.Sleep(time.Minute)
		check(4)
		st.SetLiveMonitorPaused(true)
		configure(true, 10)
		time.Sleep(time.Minute)
		check(4)
		st.StopLiveMonitor()
		st.SetLiveMonitorPaused(false)
		time.Sleep(time.Minute)
		check(4)
	})
}

func TestLiveMonitorPauseDrainsInFlightAndSkipsQueued(t *testing.T) {
	for _, earlyResume := range []bool{false, true} {
		name := "resume-after-completion"
		if earlyResume {
			name = "resume-while-in-flight"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				st := newTestAppState(t, nil)
				for range maxConcurrentMonitorPolls + 1 {
					saveMonitorMachine(t, st)
				}
				if err := st.UpdatePreferences(func(p *domain.Preferences) {
					p.LiveMonitorEnabled = true
				}); err != nil {
					t.Fatal(err)
				}
				var ui sync.Mutex
				st.SetPostFn(func(fn func()) { ui.Lock(); defer ui.Unlock(); fn() })
				var calls atomic.Int32
				release := make(chan struct{})
				st.dialFn = func(ctx context.Context, _ tssh.DialOptions) (*tssh.Client, error) {
					calls.Add(1)
					select {
					case <-release:
					case <-ctx.Done():
						t.Errorf("pause interrupted in-flight dial: %v", ctx.Err())
					}
					return nil, errors.New("offline")
				}
				st.StartLiveMonitor()
				synctest.Wait()
				st.SetLiveMonitorPaused(true)
				synctest.Wait()
				if earlyResume {
					st.SetLiveMonitorPaused(false)
					synctest.Wait()
				}
				if got := calls.Load(); got != maxConcurrentMonitorPolls {
					t.Fatalf("got %d dials before completion, want only %d in flight", got, maxConcurrentMonitorPolls)
				}
				close(release)
				synctest.Wait()
				if !earlyResume {
					if got := calls.Load(); got != maxConcurrentMonitorPolls {
						t.Fatalf("started queued dial during pause, got %d dials", got)
					}
					st.SetLiveMonitorPaused(false)
				}
				synctest.Wait()
				if got := calls.Load(); got != 2*maxConcurrentMonitorPolls+1 {
					t.Fatalf("resume did not refresh all machines, got %d total dials", got)
				}
			})
		})
	}
}
