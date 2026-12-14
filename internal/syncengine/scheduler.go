package syncengine

import (
	"context"
	"sync"
	"time"
)

// DefaultDebounceDelay is Tamio's standard debounce interval for local mutations.
const DefaultDebounceDelay = 2 * time.Second

// Scheduler coalesces rapid Trigger() calls using a debounce timer and runs
// the callback sequentially (at most one active run; a trigger during an active
// run schedules one follow-up pass once the current run finishes).
type Scheduler struct {
	debounce time.Duration
	fn       func(context.Context)

	mu        sync.Mutex
	timer     *time.Timer
	running   bool
	pending   bool
	stopped   bool
	cancelRun context.CancelFunc
	wg        sync.WaitGroup
}

// NewScheduler creates a debounced sync scheduler. If debounce <= 0, DefaultDebounceDelay is used.
func NewScheduler(debounce time.Duration, fn func(context.Context)) *Scheduler {
	if debounce <= 0 {
		debounce = DefaultDebounceDelay
	}
	if fn == nil {
		panic("syncengine: NewScheduler requires non-nil callback")
	}
	return &Scheduler{
		debounce: debounce,
		fn:       fn,
	}
}

// Trigger schedules a sync run after the debounce delay, resetting any pending timer.
func (s *Scheduler) Trigger() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	if s.running {
		s.pending = true
		return
	}
	if s.timer != nil {
		s.timer.Reset(s.debounce)
		return
	}
	s.timer = time.AfterFunc(s.debounce, s.fire)
}

// TriggerNow cancels any pending debounce timer and runs immediately in the background.
func (s *Scheduler) TriggerNow() {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if s.running {
		s.pending = true
		s.mu.Unlock()
		return
	}
	s.startRunLocked()
	s.mu.Unlock()
}

func (s *Scheduler) fire() {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.timer = nil
	if s.running {
		s.pending = true
		s.mu.Unlock()
		return
	}
	s.startRunLocked()
	s.mu.Unlock()
}

func (s *Scheduler) startRunLocked() {
	ctx, cancel := context.WithCancel(context.Background())
	s.running = true
	s.pending = false
	s.cancelRun = cancel
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		s.fn(ctx)

		s.mu.Lock()
		s.running = false
		s.cancelRun = nil
		shouldRerun := s.pending && !s.stopped
		s.pending = false
		if shouldRerun {
			s.startRunLocked()
		}
		s.mu.Unlock()
	}()
}

// Stop cancels pending timers and active runs, then waits for any in-flight callback to exit.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	s.stopped = true
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.pending = false
	cancel := s.cancelRun
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}
