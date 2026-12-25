package monitor

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/delete-cloud/tamigo/internal/domain"
)

// One static command. No discovery outside the opt-in directory, no commands
// sourced from metadata. Encode each file separately: embedded newlines cannot
// inject another record. Read one extra byte to detect truncation.
const workloadScript = `sh -c '
export LC_ALL=C
case "$HOME" in /*) ;; *) exit 0;; esac
root="$HOME/.config/tamigo/workloads"
[ -d "$root" ] || exit 0
command -v base64 >/dev/null || exit 1
n=0
for d in "$root"/*; do
    [ "$n" -lt 8 ] || break
    [ -d "$d" ] || continue
    id=${d##*/}
    case "$id" in *[!a-zA-Z0-9._-]*) continue;; esac
    [ "${#id}" -le 64 ] || continue
    n=$((n+1))
    printf "%s" "$id"
    for file in metadata.json status.json progress.json metrics.jsonl release.json; do
        printf ":"
        # Mark even empty or temporarily unreadable status files as configured.
        if [ "$file" = status.json ] && { [ -e "$d/$file" ] || [ -L "$d/$file" ]; }; then printf "."; fi
        [ -f "$d/$file" ] && [ -r "$d/$file" ] || continue
        limit=8193
        [ "$file" = metrics.jsonl ] && limit=65537
        [ "$file" = release.json ] && limit=4097
        tail -c "$limit" "$d/$file" 2>/dev/null | base64 | tr -d "\r\n"
    done
    printf "\n"
done
'`

func collectWorkloads(ctx context.Context, runner CommandRunner) ([]domain.Workload, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, _, code, err := runner.RunCommand(ctx, workloadScript)
	if err != nil {
		return nil, err
	}
	if code != 0 || len(out) > 1<<20 {
		return nil, errors.New("monitor: workload probe failed")
	}
	return parseWorkloads(out, time.Now()), nil
}

var workloadID = regexp.MustCompile("^[A-Za-z0-9_-][A-Za-z0-9._-]{0,63}$")

func parseWorkloads(out string, now time.Time) []domain.Workload {
	var jobs []domain.Workload
	for line := range strings.SplitSeq(out, "\n") {
		if len(jobs) == 8 {
			break
		}
		parts := strings.SplitN(line, ":", 7)
		if (len(parts) != 5 && len(parts) != 6) || !workloadID.MatchString(parts[0]) {
			continue
		}
		var files [5][]byte
		for i, field := range parts[1:] {
			if field == "" {
				continue
			}
			if i == 1 {
				// nil is absent; an empty slice is present but rejected.
				files[i] = []byte{}
				field = strings.TrimPrefix(field, ".")
			}
			data, err := base64.StdEncoding.DecodeString(field)
			if err != nil {
				continue
			}
			if i == 3 && len(data) == 65537 {
				_, data, _ = bytes.Cut(data, []byte("\n"))
			}
			if len(data) <= [...]int{8192, 8192, 8192, 65536, 4096}[i] {
				files[i] = data
			}
		}
		if w, ok := readJob(parts[0], files, now); ok {
			jobs = append(jobs, w.AsOf(now))
		}
	}
	return jobs
}

// These are projections, not generic maps. Producers may include model hashes,
// commands, seeds, or other sensitive details in the same file.
type metadata struct {
	Name, Kind, Phase, Lease, Owner string
	Total                           int64
	LeaseAt                         float64 `json:"lease_at"`
}

type status struct {
	State, Tag, Phase, Owner, Lease string
	Released                        json.RawMessage
	Power                           json.RawMessage
	ModelStart                      float64 `json:"model_start"`
	LastProgress                    float64 `json:"last_progress_at"`
	Peak                            float64 `json:"peak_mib"`
	progress
}

type progress struct {
	Model, Mode string
	Valid, Done *int64
	Total       int64
	Rate        float64
	At          float64
}

type trainingSample struct {
	At   float64 `json:"wall_ts"`
	Done *int64  `json:"samples_total"`
	Rate float64 `json:"loop_sps"`
	VRAM float64 `json:"vram_smi_mib"`
}

func timestamp(s float64) time.Time {
	if s <= 0 || s > 253402300799 {
		return time.Time{}
	}
	sec, frac := math.Modf(s)
	return time.Unix(int64(sec), int64(frac*1e9)).UTC()
}

func display(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s)
	r := []rune(strings.TrimSpace(s))
	return string(r[:min(64, len(r))])
}

func readJob(id string, files [5][]byte, now time.Time) (domain.Workload, bool) {
	var m metadata
	if json.Unmarshal(files[0], &m) != nil {
		m = metadata{}
	}
	var s status
	rejected := files[1] != nil && (json.Unmarshal(files[1], &s) != nil || bytes.Equal(bytes.TrimSpace(files[1]), []byte("null")))
	if rejected {
		s = status{}
	}
	// Older setups may point status.json at a receipt. Its timestamp must
	// never masquerade as a running job's heartbeat.
	receipt := files[4]
	if (s.Released != nil || string(s.Power) == `"released"`) && s.State == "" && s.Lease == "" {
		if receipt == nil {
			receipt = files[1]
		}
		s = status{}
	}
	w := domain.Workload{
		Name: display(m.Name), SourceID: id, Kind: m.Kind, Phase: display(m.Phase),
		Total: max(0, m.Total), PeakVRAMMiB: max(0, s.Peak),
		StartedAt: timestamp(s.ModelStart), UpdatedAt: timestamp(s.At),
		Owner: display(m.Owner), Lease: m.Lease, LeaseAt: timestamp(m.LeaseAt),
	}
	if w.Name == "" {
		w.Name = id
	}
	if w.LeaseAt.IsZero() {
		w.Lease = "unknown"
	}
	// Status normally wins, but not over a hold that metadata renewed after the
	// status heartbeat: that is newer occupation evidence, possibly by a new owner.
	renewed := m.Lease == "held" && w.LeaseAt.After(timestamp(s.At))
	if s.Lease != "" && !renewed {
		w.Owner, w.Lease, w.LeaseAt = display(s.Owner), s.Lease, timestamp(s.At)
		if w.LeaseAt.IsZero() {
			w.Lease = "unknown"
		}
	}
	if w.Phase == "" {
		w.Phase = display(s.Phase)
	}
	// A fixed display label can span several underlying models or phases.
	w.PhaseKey = [3]string{display(s.Phase), display(s.Mode), display(s.Model)}
	if s.Tag != "" {
		w.PhaseKey[2] = display(s.Tag)
	}
	if readSamples(&w, files[3]) {
		w.Kind, w.Unit = "training", "samples"
	} else {
		readProgress(&w, s, files[2])
	}
	if w.LastProgressAt.After(w.UpdatedAt) {
		w.UpdatedAt = w.LastProgressAt
	}
	switch s.State {
	case "done", "complete", "completed":
		w.State = "completed"
	case "active", "running":
		w.State = "running"
	case "starting", "paused", "interrupted", "failed":
		w.State = s.State
	case "waiting", "waiting-for-20m":
		w.State = "waiting"
	case "":
		w.State = "unknown"
		if !w.UpdatedAt.IsZero() {
			w.State = "running"
		}
	default:
		w.State = "unknown"
	}
	visible := !w.UpdatedAt.IsZero() || s.State != ""
	if rejected {
		// A rejected status may override both progress and a metadata lease.
		w.State, w.Lease, w.Owner = "unknown", "unknown", ""
	} else if receipt != nil && applyRelease(&w, receipt, now) {
		visible = true
	}
	estimate(&w)
	return w, visible
}

// A receipt only describes this run's lease. Never infer success from a
// release, or GPU ownership from power, process or utilization diagnostics.
func applyRelease(w *domain.Workload, raw []byte, now time.Time) bool {
	var r struct {
		At       float64
		Released *bool
		LockOK   json.RawMessage `json:"lock_ok"`
	}
	if len(raw) > 4096 || json.Unmarshal(raw, &r) != nil || r.Released == nil || !*r.Released {
		return false
	}
	if r.LockOK != nil && string(r.LockOK) != "true" {
		return false
	}
	at := timestamp(r.At)
	if at.IsZero() || at.After(now) || at.Before(w.StartedAt) || at.Before(w.UpdatedAt) || at.Before(w.LeaseAt) {
		return false
	}
	active := w.State == "running" || w.State == "starting"
	if (w.Lease == "held" && at.Equal(w.LeaseAt)) || (active && (w.UpdatedAt.IsZero() || at.Equal(w.UpdatedAt))) {
		return false
	}
	// UpdatedAt drives the heartbeat label. A receipt has its own clock.
	w.Lease, w.LeaseAt, w.Owner = "released", at, ""
	if active {
		w.State = "unknown"
	}
	return true
}

func readProgress(w *domain.Workload, s status, raw []byte) {
	var p progress
	hasProgress := json.Unmarshal(raw, &p) == nil && (p.Valid != nil || p.Done != nil)

	if !hasProgress {
		p = s.progress
	}
	if w.Kind == "" && (hasProgress || p.Valid != nil || s.Tag != "" || s.Model != "") {
		w.Kind = "evaluation"
	}
	switch w.Kind {
	case "evaluation":
		w.Unit = "games"
	case "training":
		w.Unit = "samples"
	default:
		w.Kind, w.Unit = "task", "items"
	}
	model := s.Tag
	if model == "" {
		model = s.Model
	}
	if model == "" {
		model = p.Model
	}
	if s.Mode == "" {
		s.Mode = p.Mode
	}
	w.PhaseKey[1], w.PhaseKey[2] = display(s.Mode), display(model)
	if w.Phase == "" {
		w.Phase = display(strings.TrimSpace(s.Mode + " " + model))
	}
	// A heartbeat can report the last advance without publishing a count.
	// Discard clocks from before the current model started.
	if last := timestamp(s.LastProgress); !last.Before(w.StartedAt) {
		w.LastProgressAt = last
	}
	// A controller can switch models before the first progress update.
	if (p.Model != "" && p.Model != model) || (p.Mode != "" && s.Mode != "" && p.Mode != s.Mode) || timestamp(p.At).Before(w.StartedAt) {
		return
	}
	done := p.Valid
	if done == nil {
		done = p.Done
	}
	if p.Total > 0 {
		w.Total = p.Total
	}
	if done != nil && *done >= 0 {
		if !hasProgress && s.LastProgress > 0 && w.LastProgressAt.IsZero() {
			return
		}
		w.Done = *done
		w.CountKnown = true
		if hasProgress || w.LastProgressAt.IsZero() {
			w.LastProgressAt = timestamp(p.At)
		}
		w.Rate = max(0, p.Rate)
		if w.Rate == 0 && !w.StartedAt.IsZero() && w.LastProgressAt.After(w.StartedAt) {
			w.Rate = float64(w.Done) / w.LastProgressAt.Sub(w.StartedAt).Seconds()
		}
	}
}

func readSamples(w *domain.Workload, raw []byte) bool {
	for line := range bytes.SplitSeq(raw, []byte("\n")) {
		var sample trainingSample
		if json.Unmarshal(line, &sample) != nil || sample.Done == nil || *sample.Done < 0 {
			continue
		}
		at := timestamp(sample.At)
		if at.IsZero() || at.Before(w.StartedAt) {
			continue
		}
		if w.LastProgressAt.IsZero() || w.Done != *sample.Done {
			w.LastProgressAt = at
		}
		if at.After(w.UpdatedAt) {
			w.UpdatedAt = at
		}
		w.Done, w.Rate = *sample.Done, max(0, sample.Rate)
		w.CountKnown = true
		w.PeakVRAMMiB = max(w.PeakVRAMMiB, sample.VRAM)
		w.Trend = appendRate(w.Trend, w.Rate)
	}
	return !w.LastProgressAt.IsZero()
}

func appendRate(trend []float64, rate float64) []float64 {
	trend = append(trend, rate)
	return trend[max(len(trend)-12, 0):]
}

func estimate(w *domain.Workload) {
	w.ETASeconds = 0
	if w.HasCount() && w.Rate > 0 && w.Total > w.Done {
		seconds := math.Ceil(float64(w.Total-w.Done) / w.Rate)
		if seconds <= float64(math.MaxInt64/int64(time.Second)) {
			w.ETASeconds = int64(seconds)
		}
	}
}

// The eval producer rewrites a single snapshot. Derive interval rates only
// within the same phase and retain the last advance across heartbeat-only writes.
func updateWorkloadRates(jobs, previous []domain.Workload, now time.Time) {
	for i := range jobs {
		w := &jobs[i]
		for _, prev := range previous {
			if !w.HasCount() || !prev.HasCount() || prev.SourceID != w.SourceID || prev.Kind != w.Kind ||
				prev.Phase != w.Phase || prev.PhaseKey != w.PhaseKey ||
				prev.StartedAt != w.StartedAt || prev.Total != w.Total || prev.LastProgressAt.IsZero() ||
				w.Done < prev.Done || w.LastProgressAt.Before(prev.LastProgressAt) {
				continue
			}
			w.PeakVRAMMiB = max(w.PeakVRAMMiB, prev.PeakVRAMMiB)
			if w.Done == prev.Done {
				w.LastProgressAt = prev.LastProgressAt
				w.Rate = prev.Rate
				w.Trend = prev.Trend
			} else if elapsed := w.LastProgressAt.Sub(prev.LastProgressAt).Seconds(); elapsed > 0 {
				if w.Kind != "training" || w.Rate == 0 {
					w.Rate = float64(w.Done-prev.Done) / elapsed
				}
				if len(prev.Trend) > 0 || len(w.Trend) == 0 {
					w.Trend = appendRate(append([]float64(nil), prev.Trend...), w.Rate)
				}
			}
			break
		}
		estimate(w)
		*w = w.AsOf(now)
	}
}
