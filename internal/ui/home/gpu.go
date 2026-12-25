package home

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// GPU and workload copy. The keys live here rather than in i18n.go so the
// home package owns them; the catalogs (en.json, zh-CN.json) hold the text.
const (
	keyGPUCount        i18n.Key = "gpu.count"
	keyGPUStale        i18n.Key = "gpu.stale"
	keyGPUStaleAgo     i18n.Key = "gpu.stale_ago"
	keyGPUUpdatedAgo   i18n.Key = "gpu.updated_ago"
	keyGPUUtil         i18n.Key = "gpu.util"
	keyGPUTemp         i18n.Key = "gpu.temp"
	keyGPUVRAM         i18n.Key = "gpu.vram"
	keyGPUMaxTemp      i18n.Key = "gpu.max_temp"
	keyGPUAvgUtil      i18n.Key = "gpu.avg_util"
	keyGPUGPUs         i18n.Key = "gpu.gpus"
	keyGPUFan          i18n.Key = "gpu.fan"
	keyGPUTitle        i18n.Key = "gpu.title"
	keyGPUTileLabel    i18n.Key = "gpu.tile_label"
	keyWorkloadTitle   i18n.Key = "workload.title"
	keyWorkloadMore    i18n.Key = "workload.more"
	keyWorkloadEmpty   i18n.Key = "workload.empty_title"
	keyWorkloadEmptyD  i18n.Key = "workload.empty_desc"
	keyWorkloadETA     i18n.Key = "workload.eta"
	keyWorkloadETAL    i18n.Key = "workload.eta_label"
	keyWorkloadRate    i18n.Key = "workload.rate"
	keyWorkloadPerSec  i18n.Key = "workload.per_second"
	keyWorkloadPeak    i18n.Key = "workload.peak_vram"
	keyWorkloadLease   i18n.Key = "workload.lease"
	keyWorkloadHeldBy  i18n.Key = "workload.lease_held_by"
	keyWorkloadProgAgo i18n.Key = "workload.progress_ago"
	keyWorkloadBeatAgo i18n.Key = "workload.heartbeat_ago"
	keyTimeJustNow     i18n.Key = "time.just_now"
	keyTimeAgoS        i18n.Key = "time.ago_s"
	keyTimeAgoM        i18n.Key = "time.ago_m"
	keyTimeAgoH        i18n.Key = "time.ago_h"
	keyTimeAgoD        i18n.Key = "time.ago_d"
	keyDurDH           i18n.Key = "time.dur_dh"
	keyDurHM           i18n.Key = "time.dur_hm"
	keyDurM            i18n.Key = "time.dur_m"
	keyDurS            i18n.Key = "time.dur_s"
)

// Workload vocabularies with catalog entries. Anything else is shown as
// reported (units) or as unknown (states, leases).
var (
	workloadStates = []string{"running", "starting", "waiting", "paused", "completed", "failed", "interrupted", "stale", "stalled", "unknown"}
	workloadKinds  = []string{"training", "evaluation", "task"}
	workloadUnits  = []string{"samples", "games", "items"}
	workloadLeases = []string{"held", "released", "unknown"}
)

// workloadStateRank orders workloads by how much they need a look: what is
// moving, then what has stopped moving, then what is done.
var workloadStateRank = map[string]int{
	"running": 0, "stalled": 1, "starting": 2, "waiting": 3, "paused": 4,
	"stale": 5, "failed": 6, "interrupted": 7, "unknown": 8, "completed": 9,
}

// telemetryTick is how often freshness (stale GPUs, aging workloads, "3m ago")
// is re-evaluated between samples.
const telemetryTick = 15 * time.Second

// denseGPUThreshold is the GPU count above which home cards switch to the
// narrow tiles, so an 8-GPU host stays two short rows on a 240pt card.
const denseGPUThreshold = 4

// telemetryClock gives GPU and workload views a "now" that follows the
// window's clock (a Tester's in tests) and moves on every telemetryTick
// while any host reports GPUs or workloads, so ages and stale states update
// without a new sample.
type telemetryClock struct {
	ctx   *ui.Context
	ticks *ui.Signal[uint64]
}

func newTelemetryClock(app *state.AppState) *telemetryClock {
	c := &telemetryClock{ctx: ui.Current(), ticks: ui.NewSignal(uint64(0))}
	ui.Watch(func() bool {
		return hasTimedTelemetry(app.MetricsByMachine.Get())
	}, func(on, _ bool) {
		if !on || c.ctx == nil {
			return
		}
		var cancel func()
		var tick func()
		tick = func() {
			c.ticks.Set(c.ticks.Peek() + 1)
			cancel = c.ctx.After(telemetryTick, tick)
		}
		cancel = c.ctx.After(telemetryTick, tick)
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
			}
		})
	})
	return c
}

// Now returns the current time and, read in a binding, re-runs it each tick.
func (c *telemetryClock) Now() time.Time {
	if c == nil {
		return time.Now()
	}
	c.ticks.Get()
	if c.ctx == nil {
		return time.Now()
	}
	return c.ctx.Now()
}

func hasTimedTelemetry(metrics map[uuid.UUID]*domain.ServerStatusInfo) bool {
	for _, info := range metrics {
		if info != nil && (len(info.Workloads) > 0 || (info.Graphics != nil && len(info.Graphics.Units) > 0)) {
			return true
		}
	}
	return false
}

// gpuCount reports how many GPUs info lists (0 when none was detected).
func gpuCount(info *domain.ServerStatusInfo) int {
	if info == nil || info.Graphics == nil {
		return 0
	}
	return len(info.Graphics.Units)
}

// gpuTile is one GPU as views show it. Every measurement carries whether it
// is known: an unknown value is never shown or summed as zero.
type gpuTile struct {
	Key       string
	Index     int
	Name      string
	Short     string
	UtilKnown bool
	Util      float64
	MemKnown  bool
	MemUsed   float64 // MiB
	MemTotal  float64 // MiB
	TempKnown bool
	Temp      float64
	Fan       string
	Stale     bool
}

// UtilFraction is the GPU engine use in [0, 1], 0 when unknown.
func (g gpuTile) UtilFraction() float64 {
	if !g.UtilKnown {
		return 0
	}
	return clampFrac(g.Util / 100)
}

// MemFraction is the VRAM use in [0, 1], 0 when unknown.
func (g gpuTile) MemFraction() float64 {
	if !g.MemKnown || g.MemTotal <= 0 {
		return 0
	}
	return clampFrac(g.MemUsed / g.MemTotal)
}

func gpuKey(u domain.GPUUnit, idx int) string {
	if id := strings.TrimSpace(u.UUID); id != "" {
		return id
	}
	return fmt.Sprintf("idx:%d:%s", idx, u.Name)
}

// gpuTiles derives the per-GPU view of info at now.
func gpuTiles(info *domain.ServerStatusInfo, now time.Time) []gpuTile {
	if gpuCount(info) == 0 {
		return nil
	}
	g := info.Graphics
	stale := g.IsStale(now)
	out := make([]gpuTile, 0, len(g.Units))
	seen := make(map[string]int, len(g.Units))
	for i, u := range g.Units {
		key := gpuKey(u, i)
		if n := seen[key]; n > 0 {
			key = fmt.Sprintf("%s#%d", key, n)
		}
		seen[gpuKey(u, i)]++
		t := gpuTile{
			Key:   key,
			Index: i,
			Name:  strings.TrimSpace(u.Name),
			Short: shortGPUName(u.Name),
			Fan:   strings.TrimSpace(u.FanSpeed),
			Stale: stale,
		}
		if u.UtilizationKnown && finite(float64(u.Utilization.GPUUtil)) {
			t.UtilKnown = true
			t.Util = math.Max(0, math.Min(100, float64(u.Utilization.GPUUtil)))
		}
		if u.MemoryKnown && u.Memory.Total > 0 && finite(float64(u.Memory.Used)) {
			t.MemKnown = true
			t.MemUsed = math.Max(0, float64(u.Memory.Used))
			t.MemTotal = float64(u.Memory.Total)
		}
		if u.TemperatureC != nil && finite(float64(*u.TemperatureC)) {
			t.TempKnown = true
			t.Temp = float64(*u.TemperatureC)
		}
		if t.Fan == "N/A" || t.Fan == "[N/A]" {
			t.Fan = ""
		}
		out = append(out, t)
	}
	return out
}

// gpuSummary aggregates the known measurements of a host's GPUs.
type gpuSummary struct {
	Count       int
	UtilKnown   bool
	AvgUtil     float64
	MemKnown    bool
	MemUsed     float64
	MemTotal    float64
	TempKnown   bool
	MaxTemp     float64
	Stale       bool
	CollectedAt time.Time
	CUDA        string
}

func summarizeGPUs(info *domain.ServerStatusInfo, now time.Time) gpuSummary {
	tiles := gpuTiles(info, now)
	if len(tiles) == 0 {
		return gpuSummary{}
	}
	sum := gpuSummary{
		Count:       len(tiles),
		Stale:       info.Graphics.IsStale(now),
		CollectedAt: info.Graphics.CollectedAt,
		CUDA:        strings.TrimSpace(info.Graphics.CUDAVersion),
	}
	var utilN int
	var utilSum float64
	for _, t := range tiles {
		if t.UtilKnown {
			utilN++
			utilSum += t.Util
		}
		if t.MemKnown {
			sum.MemKnown = true
			sum.MemUsed += t.MemUsed
			sum.MemTotal += t.MemTotal
		}
		if t.TempKnown && (!sum.TempKnown || t.Temp > sum.MaxTemp) {
			sum.TempKnown = true
			sum.MaxTemp = t.Temp
		}
	}
	if utilN > 0 {
		sum.UtilKnown = true
		sum.AvgUtil = utilSum / float64(utilN)
	}
	return sum
}

// shortGPUName drops the vendor and family words a narrow tile can't afford:
// "NVIDIA GeForce RTX 4090" ⇒ "RTX 4090", "NVIDIA GeForce RTX 3050 Ti Laptop GPU" ⇒
// "RTX 3050 Ti Laptop" (the Ti and Laptop that tell models apart stay).
func shortGPUName(name string) string {
	n := strings.TrimSpace(name)
	for _, prefix := range []string{"NVIDIA ", "GeForce ", "Tesla ", "Quadro "} {
		if len(n) > len(prefix) && strings.EqualFold(n[:len(prefix)], prefix) {
			n = strings.TrimSpace(n[len(prefix):])
		}
	}
	if len(n) > 4 && strings.EqualFold(n[len(n)-4:], " GPU") {
		n = strings.TrimSpace(n[:len(n)-4])
	}
	return n
}

// formatMiB formats a VRAM amount: "512 MiB", "38.2 GiB".
func formatMiB(mib float64) string {
	if !finite(mib) || mib < 0 {
		return "—"
	}
	if mib >= 1024 {
		return fmt.Sprintf("%.1f GiB", mib/1024)
	}
	return fmt.Sprintf("%.0f MiB", mib)
}

// formatVRAMPair formats used/total in the total's unit: "40.0/80.0 GiB".
func formatVRAMPair(used, total float64) string {
	if total >= 1024 {
		return fmt.Sprintf("%.1f/%.1f GiB", used/1024, total/1024)
	}
	return fmt.Sprintf("%.0f/%.0f MiB", used, total)
}

// formatVRAMShort is formatVRAMPair for a tile: "40/80G".
func formatVRAMShort(used, total float64) string {
	if total >= 1024 {
		return trimFloat(used/1024) + "/" + trimFloat(total/1024) + "G"
	}
	return fmt.Sprintf("%.0f/%.0fM", used, total)
}

func trimFloat(v float64) string {
	if v >= 10 || v == math.Trunc(v) {
		return strconv.FormatFloat(math.Round(v), 'f', 0, 64)
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}

func formatTempC(t float64) string { return fmt.Sprintf("%.0f°C", t) }

// gpuSummaryLine is the one-line digest beside "GPU ×N": "72% · 160/320 GiB · 71°C".
func gpuSummaryLine(sum gpuSummary) string {
	parts := make([]string, 0, 3)
	if sum.UtilKnown {
		parts = append(parts, fmt.Sprintf("%.0f%%", sum.AvgUtil))
	} else {
		parts = append(parts, "—")
	}
	if sum.MemKnown {
		parts = append(parts, formatVRAMPair(sum.MemUsed, sum.MemTotal))
	}
	if sum.TempKnown {
		parts = append(parts, formatTempC(sum.MaxTemp))
	}
	return strings.Join(parts, " · ")
}

// workloadItem is a workload aged to now and keyed so rows follow it.
type workloadItem struct {
	Key string
	W   domain.Workload
}

func workloadBaseKey(w domain.Workload) string {
	if id := strings.TrimSpace(w.SourceID); id != "" {
		return id
	}
	return strings.TrimSpace(w.Kind) + "\x00" + strings.TrimSpace(w.Name)
}

// workloadItems ages info's workloads to now (Workload.AsOf), keys them
// (display names can collide: the second of a name gets "#1"), and orders
// them by state, then the latest heartbeat.
func workloadItems(info *domain.ServerStatusInfo, now time.Time) []workloadItem {
	if info == nil || len(info.Workloads) == 0 {
		return nil
	}
	out := make([]workloadItem, 0, len(info.Workloads))
	seen := make(map[string]int, len(info.Workloads))
	for _, w := range info.Workloads {
		base := workloadBaseKey(w)
		key := base
		if n := seen[base]; n > 0 {
			key = fmt.Sprintf("%s#%d", base, n)
		}
		seen[base]++
		aged := w.AsOf(now)
		aged.State = normalizeWorkloadState(aged.State)
		out = append(out, workloadItem{Key: key, W: aged})
	}
	slices.SortStableFunc(out, func(a, b workloadItem) int {
		ra, rb := workloadStateRank[a.W.State], workloadStateRank[b.W.State]
		if ra != rb {
			return ra - rb
		}
		return b.W.UpdatedAt.Compare(a.W.UpdatedAt)
	})
	return out
}

func normalizeWorkloadState(st string) string {
	st = strings.ToLower(strings.TrimSpace(st))
	if slices.Contains(workloadStates, st) {
		return st
	}
	return "unknown"
}

// workloadFraction is done/total in [0, 1]; ok is false when the total or
// the count is unknown. A heartbeat without a reported count (HasCount) is
// not 0%: Done is zero there only because nothing was said.
func workloadFraction(w domain.Workload) (float64, bool) {
	if !w.HasCount() || w.Total <= 0 || w.Done < 0 {
		return 0, false
	}
	return clampFrac(float64(w.Done) / float64(w.Total)), true
}

// formatPercentFrac formats a fraction as "62%", "4.5%" under 10%.
func formatPercentFrac(f float64) string {
	p := clampFrac(f) * 100
	if p > 0 && p < 10 {
		return fmt.Sprintf("%.1f%%", p)
	}
	return fmt.Sprintf("%.0f%%", math.Floor(p))
}

// formatWorkCount formats done/total counters: 950, 12.4K, 20.0M.
func formatWorkCount(n int64) string {
	if n < 10_000 {
		return strconv.FormatInt(n, 10)
	}
	return FormatCompactCount(n)
}

func formatRateValue(r float64) string {
	switch {
	case r >= 10_000:
		return FormatCompactCount(int64(r))
	case r >= 100:
		return fmt.Sprintf("%.0f", r)
	case r >= 10:
		return fmt.Sprintf("%.1f", r)
	default:
		return fmt.Sprintf("%.2f", r)
	}
}

// workloadTone colors a workload's state.
func workloadTone(st string) theme.Tone {
	switch st {
	case "running", "starting", "waiting":
		return theme.ToneAccent
	case "completed":
		return theme.ToneOK
	case "stalled", "stale":
		return theme.ToneWarn
	case "failed", "interrupted":
		return theme.ToneDanger
	default:
		return theme.ToneNeutral
	}
}

func workloadStateLabel(app *state.AppState, loc i18n.Locale, st string) string {
	return app.TLoc(loc, i18n.Key("workload.state."+normalizeWorkloadState(st)))
}

func workloadKindLabel(app *state.AppState, loc i18n.Locale, kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	if slices.Contains(workloadKinds, k) {
		return app.TLoc(loc, i18n.Key("workload.kind."+k))
	}
	return strings.TrimSpace(kind)
}

func workloadUnitLabel(app *state.AppState, loc i18n.Locale, unit string) string {
	u := strings.ToLower(strings.TrimSpace(unit))
	if slices.Contains(workloadUnits, u) {
		return app.TLoc(loc, i18n.Key("workload.unit."+u))
	}
	return strings.TrimSpace(unit)
}

// workloadLeaseLabel shows the lease exactly as the job declared it (held,
// released) and "unknown" otherwise; it is never inferred from GPU use.
func workloadLeaseLabel(app *state.AppState, loc i18n.Locale, w domain.Workload) string {
	lease := strings.ToLower(strings.TrimSpace(w.Lease))
	if !slices.Contains(workloadLeases, lease) {
		lease = "unknown"
	}
	if lease == "held" && strings.TrimSpace(w.Owner) != "" {
		return app.TfLoc(loc, keyWorkloadHeldBy, strings.TrimSpace(w.Owner))
	}
	return app.TLoc(loc, i18n.Key("workload.lease."+lease))
}

func workloadLeaseTone(w domain.Workload) theme.Tone {
	switch strings.ToLower(strings.TrimSpace(w.Lease)) {
	case "held":
		return theme.ToneAccent
	case "released":
		return theme.ToneOK
	default:
		return theme.ToneNeutral
	}
}

// formatWorkloadRate formats units per second ("1.2K games/s"), "—" when unknown.
func formatWorkloadRate(app *state.AppState, loc i18n.Locale, w domain.Workload) string {
	if w.Rate <= 0 || !finite(w.Rate) {
		return "—"
	}
	unit := workloadUnitLabel(app, loc, w.Unit)
	if unit == "" {
		return app.TfLoc(loc, keyWorkloadPerSec, formatRateValue(w.Rate), "")
	}
	return app.TfLoc(loc, keyWorkloadPerSec, formatRateValue(w.Rate), unit)
}

// formatWorkloadCounts is "12.4M / 20.0M games", "950 games" without a
// total, "— / 400 games" when no count was reported, and "" when neither is.
func formatWorkloadCounts(app *state.AppState, loc i18n.Locale, w domain.Workload) string {
	if !w.HasCount() && w.Total <= 0 {
		return ""
	}
	unit := workloadUnitLabel(app, loc, w.Unit)
	var b strings.Builder
	if w.HasCount() {
		b.WriteString(formatWorkCount(max(0, w.Done)))
	} else {
		b.WriteString("—")
	}
	if w.Total > 0 {
		b.WriteString(" / ")
		b.WriteString(formatWorkCount(w.Total))
	}
	if unit != "" {
		b.WriteString(" ")
		b.WriteString(unit)
	}
	return b.String()
}

// formatDurationLoc formats seconds compactly: "1h 12m" / "1小时12分", "—" for 0.
func formatDurationLoc(app *state.AppState, loc i18n.Locale, sec int64) string {
	if sec <= 0 {
		return "—"
	}
	days := sec / 86400
	hours := (sec % 86400) / 3600
	mins := (sec % 3600) / 60
	switch {
	case days > 0:
		return app.TfLoc(loc, keyDurDH, days, hours)
	case hours > 0:
		return app.TfLoc(loc, keyDurHM, hours, mins)
	case mins > 0:
		return app.TfLoc(loc, keyDurM, mins)
	default:
		return app.TfLoc(loc, keyDurS, sec)
	}
}

// formatAgo formats how long before now t was: "12s ago" / "12 秒前"; "—"
// for an unknown (zero) time; "just now" for under 5 s or a clock ahead.
func formatAgo(app *state.AppState, loc i18n.Locale, t, now time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := now.Sub(t)
	switch {
	case d < 5*time.Second:
		return app.TLoc(loc, keyTimeJustNow)
	case d < time.Minute:
		return app.TfLoc(loc, keyTimeAgoS, int(d/time.Second))
	case d < time.Hour:
		return app.TfLoc(loc, keyTimeAgoM, int(d/time.Minute))
	case d < 48*time.Hour:
		return app.TfLoc(loc, keyTimeAgoH, int(d/time.Hour))
	default:
		return app.TfLoc(loc, keyTimeAgoD, int(d/(24*time.Hour)))
	}
}

func clampFrac(f float64) float64 {
	if !finite(f) || f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// recordGPU appends each GPU's utilization once per graphics sample. A
// stale or undated sample, or a GPU whose utilization is unknown, adds
// nothing: a trend never shows a gap as a zero.
func (mh *metricHistory) recordGPU(g *domain.GraphicsInfo) {
	if g == nil || g.Stale || g.CollectedAt.IsZero() || g.CollectedAt.Equal(mh.gpuAt) {
		return
	}
	mh.gpuAt = g.CollectedAt
	if mh.gpu == nil {
		mh.gpu = make(map[string][]float64, len(g.Units))
	}
	seen := make(map[string]int, len(g.Units))
	for i, u := range g.Units {
		key := gpuKey(u, i)
		if n := seen[key]; n > 0 {
			seen[key]++
			key = fmt.Sprintf("%s#%d", key, n)
		} else {
			seen[key] = 1
		}
		if !u.UtilizationKnown || !finite(float64(u.Utilization.GPUUtil)) {
			continue
		}
		mh.gpu[key] = appendBounded(mh.gpu[key], math.Max(0, math.Min(100, float64(u.Utilization.GPUUtil))), maxHistorySamples)
	}
}

// gpuSeries returns the recorded utilization trend of one GPU.
func (h *historyStore) gpuSeries(id uuid.UUID, key string) []float64 {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if mh := h.samples[id]; mh != nil {
		return append([]float64(nil), mh.gpu[key]...)
	}
	return nil
}
