package domain

import "time"

// Workload contains displayable telemetry only. Never expose raw logs, paths,
// commands or arbitrary producer metadata to the UI or the agent.
type Workload struct {
	Name           string    `json:"name"`
	Kind           string    `json:"kind"`
	Phase          string    `json:"phase,omitempty"`
	State          string    `json:"state"`
	Unit           string    `json:"unit"`
	Done           int64     `json:"done"`
	Total          int64     `json:"total,omitempty"`
	Rate           float64   `json:"rate,omitempty"` // units per second
	ETASeconds     int64     `json:"etaSeconds,omitempty"`
	UpdatedAt      time.Time `json:"updatedAt"`
	LastProgressAt time.Time `json:"lastProgressAt"`
	PeakVRAMMiB    float64   `json:"peakVRAMMiB,omitempty"`
	Trend          []float64 `json:"trend,omitempty"` // oldest rate first
	Owner          string    `json:"owner,omitempty"`
	Lease          string    `json:"lease"`

	// Local cache bookkeeping. Display names can collide and a model can restart.
	SourceID   string    `json:"-"`
	PhaseKey   [3]string `json:"-"`
	CountKnown bool      `json:"-"`
	StartedAt  time.Time `json:"-"`
	LeaseAt    time.Time `json:"-"`
}

// HasCount distinguishes an explicitly reported zero from a heartbeat alone.
func (w Workload) HasCount() bool { return w.CountKnown || w.Done > 0 }

// AsOf ages a snapshot without mutating its cache or extrapolating progress.
// Heartbeats, actual progress and explicit leases have separate clocks.
func (w Workload) AsOf(now time.Time) Workload {
	fresh := func(t time.Time) bool {
		return !t.IsZero() && now.Sub(t) <= 5*time.Minute && t.Sub(now) <= time.Minute
	}
	switch w.State {
	case "running", "starting", "stalled":
		if !fresh(w.UpdatedAt) {
			w.State = "stale"
		} else if w.State == "running" && !w.LastProgressAt.IsZero() && now.Sub(w.LastProgressAt) > 10*time.Minute {
			w.State = "stalled"
		}
	}
	leaseAt := w.LeaseAt
	if leaseAt.IsZero() {
		leaseAt = w.UpdatedAt
	}
	if w.State == "stale" || !fresh(leaseAt) || (w.Lease != "held" && w.Lease != "released") {
		w.Lease = "unknown"
		w.Owner = ""
	}
	if w.State != "running" || !w.HasCount() || !fresh(w.LastProgressAt) {
		w.Rate = 0
		w.ETASeconds = 0
	}
	return w
}
