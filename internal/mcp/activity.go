package mcp

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

// ActivityLog records MCP actions and external agent reports, grouping multi-step tasks
// and enforcing domain.ActivityTailLimit (600-rune tail cap), ActivityStepLimit, and ActivityLocalLimit.
type ActivityLog struct {
	mu        sync.RWMutex
	entries   []domain.AgentActivity
	clearedAt *time.Time
	store     ActivityStore
	onRecord  func(domain.AgentActivity)
	now       func() time.Time
}

// NewActivityLog initializes an ActivityLog, loading existing entries from store if provided.
func NewActivityLog(store ActivityStore, onRecord func(domain.AgentActivity), now func() time.Time) (*ActivityLog, error) {
	if now == nil {
		now = time.Now
	}
	l := &ActivityLog{
		store:    store,
		onRecord: onRecord,
		now:      now,
	}
	if store != nil {
		loaded, clearedAt, err := store.LoadActivities(context.Background())
		if err != nil {
			return nil, fmt.Errorf("load agent activities: %w", err)
		}
		l.clearedAt = clearedAt
		for _, e := range loaded {
			trimmed := e.Trimmed()
			if err := trimmed.Validate(); err != nil {
				return nil, fmt.Errorf("invalid persisted activity: %w", err)
			}
			l.entries = append(l.entries, trimmed)
		}
		sort.SliceStable(l.entries, func(i, j int) bool {
			return l.entries[i].Date.Before(l.entries[j].Date)
		})
		if len(l.entries) > domain.ActivityLocalLimit {
			l.entries = l.entries[len(l.entries)-domain.ActivityLocalLimit:]
		}
	}
	return l, nil
}

// Add records an activity entry, grouping it into an existing task entry when task is non-empty
// and matches client + device within domain.ActivityTaskGap (3h).
// All output tails are strictly trimmed via entry.Trimmed() (600-rune cap).
func (l *ActivityLog) Add(ctx context.Context, entry domain.AgentActivity, task string) (domain.AgentActivity, error) {
	if entry.ID == uuid.Nil {
		entry.ID = uuid.New()
	}
	if entry.Date.IsZero() {
		entry.Date = l.now().UTC()
	} else {
		entry.Date = entry.Date.UTC()
	}
	if entry.Hosts == nil {
		entry.Hosts = []string{}
	}
	if entry.HostNames == nil {
		entry.HostNames = []string{}
	}
	if entry.Results == nil {
		entry.Results = []domain.AgentActivityResult{}
	}
	entry = entry.Trimmed()
	if entry.Results == nil {
		entry.Results = []domain.AgentActivityResult{}
	}
	if err := entry.Validate(); err != nil {
		return domain.AgentActivity{}, err
	}

	trimmedTask := strings.TrimSpace(task)

	l.mu.Lock()
	var recorded domain.AgentActivity
	if trimmedTask == "" {
		recorded = entry
		l.insertLocked(recorded)
	} else {
		idx := l.findMatchingTaskLocked(trimmedTask, entry)
		if idx >= 0 {
			grouped := cloneActivity(l.entries[idx])
			grouped.Steps = append(grouped.Steps, entry.AsStep())
			if len(grouped.Steps) > domain.ActivityStepLimit {
				grouped.Steps = grouped.Steps[len(grouped.Steps)-domain.ActivityStepLimit:]
			}
			fillGroupedTask(&grouped, entry)
			grouped = grouped.Trimmed()
			if grouped.Results == nil {
				grouped.Results = []domain.AgentActivityResult{}
			}
			l.entries[idx] = grouped
			recorded = grouped
		} else {
			grouped := cloneActivity(entry)
			t := trimmedTask
			grouped.Task = &t
			grouped.Steps = []domain.AgentActivityStep{entry.AsStep()}
			grouped.Hosts = []string{}
			grouped.HostNames = []string{}
			fillGroupedTask(&grouped, entry)
			grouped = grouped.Trimmed()
			if grouped.Results == nil {
				grouped.Results = []domain.AgentActivityResult{}
			}
			l.insertLocked(grouped)
			recorded = grouped
		}
	}

	var saveErr error
	if l.store != nil {
		snapshot := l.snapshotLocked()
		var clearedCopy *time.Time
		if l.clearedAt != nil {
			t := *l.clearedAt
			clearedCopy = &t
		}
		saveErr = l.store.SaveActivities(ctx, snapshot, clearedCopy)
	}
	onRecord := l.onRecord
	l.mu.Unlock()

	if saveErr != nil {
		return domain.AgentActivity{}, fmt.Errorf("persist agent activity: %w", saveErr)
	}
	if onRecord != nil {
		onRecord(cloneActivity(recorded))
	}
	return cloneActivity(recorded), nil
}

// Merge merges an activity entry from another device (keeping whichever LastChange is newer).
func (l *ActivityLog) Merge(ctx context.Context, entry domain.AgentActivity) error {
	entry = entry.Trimmed()
	if entry.Results == nil {
		entry.Results = []domain.AgentActivityResult{}
	}
	if err := entry.Validate(); err != nil {
		return err
	}

	l.mu.Lock()
	changed := false
	found := false
	for i := range l.entries {
		if l.entries[i].ID == entry.ID {
			found = true
			if entry.LastChange().After(l.entries[i].LastChange()) {
				l.entries[i] = cloneActivity(entry)
				changed = true
			}
			break
		}
	}
	if !found {
		l.insertLocked(cloneActivity(entry))
		changed = true
	}

	var saveErr error
	if changed && l.store != nil {
		snapshot := l.snapshotLocked()
		var clearedCopy *time.Time
		if l.clearedAt != nil {
			t := *l.clearedAt
			clearedCopy = &t
		}
		saveErr = l.store.SaveActivities(ctx, snapshot, clearedCopy)
	}
	l.mu.Unlock()

	if saveErr != nil {
		return fmt.Errorf("persist merged agent activity: %w", saveErr)
	}
	return nil
}

// Entries returns activity entries newest-first, optionally filtered to hostID and capped to limit.
func (l *ActivityLog) Entries(hostID *uuid.UUID, limit int) []domain.AgentActivity {
	if limit <= 0 {
		limit = 50
	}
	var hostStr string
	if hostID != nil && *hostID != uuid.Nil {
		hostStr = hostID.String()
	}

	l.mu.RLock()
	defer l.mu.RUnlock()

	out := make([]domain.AgentActivity, 0, min(limit, len(l.entries)))
	for i := len(l.entries) - 1; i >= 0 && len(out) < limit; i-- {
		e := l.entries[i]
		if hostStr != "" && !slices.Contains(e.Hosts, hostStr) {
			continue
		}
		out = append(out, cloneActivity(e))
	}
	return out
}

// Clear clears all local activity entries and records clearedAt for sync reconciliation.
func (l *ActivityLog) Clear(ctx context.Context) error {
	now := l.now().UTC()
	l.mu.Lock()
	l.entries = nil
	l.clearedAt = &now
	var saveErr error
	if l.store != nil {
		t := now
		saveErr = l.store.SaveActivities(ctx, []domain.AgentActivity{}, &t)
	}
	l.mu.Unlock()
	if saveErr != nil {
		return fmt.Errorf("clear agent activities: %w", saveErr)
	}
	return nil
}

// ClearedAt returns the last time Clear was called, if any.
func (l *ActivityLog) ClearedAt() *time.Time {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.clearedAt == nil {
		return nil
	}
	t := *l.clearedAt
	return &t
}

func (l *ActivityLog) findMatchingTaskLocked(task string, incoming domain.AgentActivity) int {
	for i := len(l.entries) - 1; i >= 0; i-- {
		e := l.entries[i]
		if e.Task == nil {
			continue
		}
		if strings.EqualFold(*e.Task, task) &&
			e.Client == incoming.Client &&
			e.Device == incoming.Device &&
			incoming.Date.Sub(e.LastChange()) < domain.ActivityTaskGap {
			return i
		}
	}
	return -1
}

func (l *ActivityLog) insertLocked(entry domain.AgentActivity) {
	l.entries = append(l.entries, cloneActivity(entry))
	sort.SliceStable(l.entries, func(i, j int) bool {
		return l.entries[i].Date.Before(l.entries[j].Date)
	})
	if len(l.entries) > domain.ActivityLocalLimit {
		l.entries = l.entries[len(l.entries)-domain.ActivityLocalLimit:]
	}
}

func (l *ActivityLog) snapshotLocked() []domain.AgentActivity {
	out := make([]domain.AgentActivity, len(l.entries))
	for i, e := range l.entries {
		out[i] = cloneActivity(e)
	}
	return out
}

func fillGroupedTask(grouped *domain.AgentActivity, step domain.AgentActivity) {
	for i := range step.Hosts {
		id := step.Hosts[i]
		name := step.HostNames[i]
		if !slices.Contains(grouped.Hosts, id) {
			grouped.Hosts = append(grouped.Hosts, id)
			grouped.HostNames = append(grouped.HostNames, name)
		}
	}
	lines := make([]string, len(grouped.Steps))
	for i, st := range grouped.Steps {
		lines[i] = domain.StepLine(st)
	}
	if grouped.Task != nil {
		grouped.Summary = *grouped.Task
	} else {
		grouped.Summary = step.Summary
	}
	grouped.Detail = strings.Join(lines, "\n")
	if len(grouped.Steps) == 1 {
		grouped.Outcome = step.Outcome
	} else {
		grouped.Outcome = fmt.Sprintf("%d steps · last: %s", len(grouped.Steps), step.Outcome)
	}
	grouped.Results = append([]domain.AgentActivityResult(nil), step.Results...)
	updated := step.Date
	grouped.Updated = &updated
}

func cloneActivity(a domain.AgentActivity) domain.AgentActivity {
	cp := a
	if a.Hosts != nil {
		cp.Hosts = append([]string(nil), a.Hosts...)
	} else {
		cp.Hosts = []string{}
	}
	if a.HostNames != nil {
		cp.HostNames = append([]string(nil), a.HostNames...)
	} else {
		cp.HostNames = []string{}
	}
	if a.Results != nil {
		cp.Results = make([]domain.AgentActivityResult, len(a.Results))
		for i, r := range a.Results {
			if r.ExitCode != nil {
				c := *r.ExitCode
				r.ExitCode = &c
			}
			cp.Results[i] = r
		}
	} else {
		cp.Results = []domain.AgentActivityResult{}
	}
	if a.Task != nil {
		t := *a.Task
		cp.Task = &t
	}
	if a.Updated != nil {
		u := *a.Updated
		cp.Updated = &u
	}
	if len(a.Steps) > 0 {
		cp.Steps = make([]domain.AgentActivityStep, len(a.Steps))
		for i, st := range a.Steps {
			if st.Results != nil {
				res := make([]domain.AgentActivityResult, len(st.Results))
				for j, r := range st.Results {
					if r.ExitCode != nil {
						c := *r.ExitCode
						r.ExitCode = &c
					}
					res[j] = r
				}
				st.Results = res
			}
			cp.Steps[i] = st
		}
	}
	return cp
}
