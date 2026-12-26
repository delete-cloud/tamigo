package home

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// gpuTestNow is where every GPU test's clock starts (TesterOptions.Now), so
// ages and freshness are deterministic.
var gpuTestNow = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func newGPUTestApp(t *testing.T) *state.AppState {
	t.Helper()
	vs, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	t.Cleanup(func() { _ = vs.Close() })
	app, err := state.NewAppState(state.Options{Vault: vs})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	return app
}

func f32(v float32) *float32 { return &v }

func knownGPU(id, name string, util, used, total, temp float32) domain.GPUUnit {
	return domain.GPUUnit{
		UUID: id, Name: name, FanSpeed: "35%",
		UtilizationKnown: true, MemoryKnown: true, TemperatureC: f32(temp),
		Utilization: domain.GPUUtilization{GPUUtil: util},
		Memory:      domain.GPUMemory{Used: used, Total: total, Free: total - used},
	}
}

func trainingWorkload(now time.Time) domain.Workload {
	return domain.Workload{
		SourceID: "job-r6", Name: "train-dread-r6", Kind: "training", Phase: "selfplay",
		State: "running", Unit: "games", Done: 12_400_000, Total: 20_000_000,
		Rate: 1234.5, ETASeconds: 4320, UpdatedAt: now.Add(-3 * time.Second),
		LastProgressAt: now.Add(-12 * time.Second), PeakVRAMMiB: 39117,
		Trend: []float64{900, 1000, 1100, 1234.5}, Owner: "kina", Lease: "held",
	}
}

func gpuStatus(id uuid.UUID, now time.Time, units []domain.GPUUnit, workloads ...domain.Workload) *domain.ServerStatusInfo {
	info := &domain.ServerStatusInfo{
		MachineID: id.String(),
		Scope:     domain.MonitorScopeFull,
		CPUCount:  32,
		Processor: domain.ProcessorInfo{Summary: domain.CorePercentInfo{SumUsed: 37}},
		Memory:    domain.MemoryInfo{MemTotal: 64 * 1024 * 1024, PhyUsed: 16 * 1024 * 1024},
		FileSystem: domain.FileSystemInfo{
			Mounts: []domain.FileSystemMount{{MountPoint: "/", Size: "1T", Used: "450G", Free: "550G", Percent: 45}},
		},
		System:    domain.SystemInfo{ReleaseName: "Ubuntu 24.04 LTS", Hostname: "gpu-01", UptimeSec: 86400},
		Workloads: workloads,
	}
	if len(units) > 0 {
		info.Graphics = &domain.GraphicsInfo{CollectedAt: now, CUDAVersion: "12.6", Units: units}
	}
	return info
}

func saveMachines(t *testing.T, app *state.AppState, names ...string) []domain.Machine {
	t.Helper()
	out := make([]domain.Machine, 0, len(names))
	for i, n := range names {
		m := domain.Machine{ID: uuid.New(), Name: n, RemoteAddress: "10.0.9." + string(rune('1'+i)), RemotePort: "22"}
		if err := app.SaveMachine(m); err != nil {
			t.Fatalf("SaveMachine(%s): %v", n, err)
		}
		out = append(out, m)
	}
	return out
}

func renderHome(app *state.AppState, w, h float32, dark bool) *ui.Tester {
	th := theme.Light()
	if dark {
		th = theme.Dark()
	}
	return ui.NewTesterWith(func() {
		ui.Themed(th).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { Page(app) })
	}, w, h, ui.TesterOptions{Now: gpuTestNow, Dark: dark})
}

func mustHaveTexts(t *testing.T, tt *ui.Tester, where string, want ...string) {
	t.Helper()
	texts := tt.Texts()
	for _, w := range want {
		if !slices.Contains(texts, w) {
			t.Fatalf("%s: missing %q in %q", where, w, texts)
		}
	}
}

func mustNotHaveTexts(t *testing.T, tt *ui.Tester, where string, unwanted ...string) {
	t.Helper()
	texts := tt.Texts()
	for _, w := range unwanted {
		if slices.Contains(texts, w) {
			t.Fatalf("%s: unexpected %q in %q", where, w, texts)
		}
	}
}

func countPrefix(texts []string, prefix string) int {
	n := 0
	for _, t := range texts {
		if strings.HasPrefix(t, prefix) {
			n++
		}
	}
	return n
}

func assertCleanReactivity(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if st := tt.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
}

// ── Pure view models ────────────────────────────────────────────────────

func TestGPUSummaryNeverTreatsUnknownAsZero(t *testing.T) {
	id := uuid.New()
	unknown := domain.GPUUnit{UUID: "GPU-u", Name: "NVIDIA H100", Utilization: domain.GPUUtilization{GPUUtil: 0}, Memory: domain.GPUMemory{Total: 81920}}
	info := gpuStatus(id, gpuTestNow, []domain.GPUUnit{
		knownGPU("GPU-a", "NVIDIA H100", 80, 40960, 81920, 60),
		unknown,
	})
	sum := summarizeGPUs(info, gpuTestNow)
	if sum.Count != 2 || !sum.UtilKnown || sum.AvgUtil != 80 {
		t.Fatalf("avg must include only known GPUs: %+v", sum)
	}
	if !sum.MemKnown || sum.MemUsed != 40960 || sum.MemTotal != 81920 {
		t.Fatalf("VRAM must sum only known GPUs: %+v", sum)
	}
	if !sum.TempKnown || sum.MaxTemp != 60 {
		t.Fatalf("max temp = %+v", sum)
	}
	tiles := gpuTiles(info, gpuTestNow)
	if tiles[1].UtilKnown || tiles[1].MemKnown || tiles[1].TempKnown || utilText(tiles[1]) != "—" {
		t.Fatalf("unknown GPU rendered as measured: %+v", tiles[1])
	}
	if tiles[1].UtilFraction() != 0 || tiles[1].MemFraction() != 0 {
		t.Fatalf("unknown GPU bars must stay empty: %+v", tiles[1])
	}

	allUnknown := gpuStatus(id, gpuTestNow, []domain.GPUUnit{unknown})
	if got := gpuSummaryLine(summarizeGPUs(allUnknown, gpuTestNow)); got != "—" {
		t.Fatalf("summary of unknowns = %q, want —", got)
	}
	if got := gpuSummaryLine(sum); got != "80% · 40.0/80.0 GiB · 60°C" {
		t.Fatalf("summary line = %q", got)
	}
}

func TestGPUTilesKeysAndFreshness(t *testing.T) {
	id := uuid.New()
	info := gpuStatus(id, gpuTestNow, []domain.GPUUnit{
		knownGPU("GPU-a", "NVIDIA GeForce RTX 4090", 10, 1000, 24564, 50),
		knownGPU("GPU-a", "NVIDIA GeForce RTX 4090", 20, 1000, 24564, 51),
		knownGPU("", "Tesla T4", 30, 100, 15360, 40),
	})
	tiles := gpuTiles(info, gpuTestNow)
	keys := []string{tiles[0].Key, tiles[1].Key, tiles[2].Key}
	if want := []string{"GPU-a", "GPU-a#1", "idx:2:Tesla T4"}; !slices.Equal(keys, want) {
		t.Fatalf("keys = %v, want %v", keys, want)
	}
	if tiles[0].Short != "RTX 4090" || tiles[2].Short != "T4" {
		t.Fatalf("short names = %q, %q", tiles[0].Short, tiles[2].Short)
	}
	if tiles[0].Stale {
		t.Fatal("fresh graphics marked stale")
	}
	if !gpuTiles(info, gpuTestNow.Add(46*time.Second))[0].Stale {
		t.Fatal("graphics older than 45s must be stale")
	}
	info.Graphics.Stale = true
	if !summarizeGPUs(info, gpuTestNow).Stale {
		t.Fatal("collector's Stale flag must be honored")
	}
	if gpuTiles(gpuStatus(id, gpuTestNow, nil), gpuTestNow) != nil || gpuCount(nil) != 0 {
		t.Fatal("no graphics must mean no tiles")
	}
}

func TestWorkloadItemsAgeKeyAndOrder(t *testing.T) {
	now := gpuTestNow
	running := trainingWorkload(now)
	completed := domain.Workload{Name: "eval-a10", Kind: "evaluation", State: "completed", Unit: "games", Done: 400, Total: 400, UpdatedAt: now.Add(-time.Minute), Lease: "released"}
	silent := trainingWorkload(now)
	silent.SourceID = ""
	silent.Name = "train-old"
	silent.UpdatedAt = now.Add(-6 * time.Minute)
	stuck := trainingWorkload(now)
	stuck.SourceID = ""
	stuck.Name = "train-stuck"
	stuck.LastProgressAt = now.Add(-11 * time.Minute)
	dupA := domain.Workload{Name: "same", Kind: "task", State: "waiting", UpdatedAt: now}
	dupB := domain.Workload{Name: "same", Kind: "task", State: "weird-state", UpdatedAt: now}

	info := &domain.ServerStatusInfo{Workloads: []domain.Workload{completed, silent, stuck, running, dupA, dupB}}
	items := workloadItems(info, now)
	var order, keys []string
	for _, it := range items {
		order = append(order, it.W.Name+":"+it.W.State)
		keys = append(keys, it.Key)
	}
	want := []string{"train-dread-r6:running", "train-stuck:stalled", "same:waiting", "train-old:stale", "same:unknown", "eval-a10:completed"}
	if !slices.Equal(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	if !slices.Contains(keys, "task\x00same") || !slices.Contains(keys, "task\x00same#1") || !slices.Contains(keys, "job-r6") {
		t.Fatalf("keys must be stable and unique: %q", keys)
	}
	for _, it := range items {
		switch it.W.Name {
		case "train-old":
			if it.W.Lease != "unknown" || it.W.Owner != "" || it.W.Rate != 0 || it.W.ETASeconds != 0 {
				t.Fatalf("stale workload must lose lease, rate and ETA: %+v", it.W)
			}
		case "train-dread-r6":
			if it.W.Lease != "held" || it.W.Owner != "kina" || it.W.Rate == 0 || it.W.ETASeconds != 4320 {
				t.Fatalf("live workload altered: %+v", it.W)
			}
		}
	}
	if frac, ok := workloadFraction(running); !ok || formatPercentFrac(frac) != "62%" {
		t.Fatalf("fraction = %v %v", frac, ok)
	}
	if _, ok := workloadFraction(dupA); ok {
		t.Fatal("unknown total must not yield a progress fraction")
	}
}

func TestGPUAndWorkloadFormattingIsLocalized(t *testing.T) {
	app := newGPUTestApp(t)
	w := trainingWorkload(gpuTestNow)
	stale := w.AsOf(gpuTestNow.Add(10 * time.Minute))
	cases := []struct {
		loc                                          i18n.Locale
		dur, ago, rate, counts, held, unknown, state string
	}{
		{i18n.LocaleEN, "1h 12m", "1m ago", "1234 games/s", "12.4M / 20.0M games", "Held by kina", "Unknown", "Stalled"},
		{i18n.LocaleZHCN, "1小时12分", "1 分钟前", "1234 局/秒", "12.4M / 20.0M 局", "kina 占用中", "未知", "停滞"},
	}
	for _, c := range cases {
		if got := formatDurationLoc(app, c.loc, 4320); got != c.dur {
			t.Errorf("%s duration = %q, want %q", c.loc, got, c.dur)
		}
		if got := formatAgo(app, c.loc, gpuTestNow.Add(-90*time.Second), gpuTestNow); got != c.ago {
			t.Errorf("%s ago = %q, want %q", c.loc, got, c.ago)
		}
		if got := formatWorkloadRate(app, c.loc, w); got != c.rate {
			t.Errorf("%s rate = %q, want %q", c.loc, got, c.rate)
		}
		if got := formatWorkloadCounts(app, c.loc, w); got != c.counts {
			t.Errorf("%s counts = %q, want %q", c.loc, got, c.counts)
		}
		if got := workloadLeaseLabel(app, c.loc, w); got != c.held {
			t.Errorf("%s lease = %q, want %q", c.loc, got, c.held)
		}
		if got := workloadLeaseLabel(app, c.loc, stale); got != c.unknown {
			t.Errorf("%s stale lease = %q, want %q", c.loc, got, c.unknown)
		}
		if got := workloadStateLabel(app, c.loc, "stalled"); got != c.state {
			t.Errorf("%s state = %q, want %q", c.loc, got, c.state)
		}
	}
	if got := formatWorkloadRate(app, i18n.LocaleEN, stale); got != "—" {
		t.Fatalf("rate of a stale workload = %q, want —", got)
	}
	if got := formatAgo(app, i18n.LocaleEN, time.Time{}, gpuTestNow); got != "—" {
		t.Fatalf("unknown time = %q", got)
	}
	if got := formatAgo(app, i18n.LocaleEN, gpuTestNow.Add(time.Minute), gpuTestNow); got != "just now" {
		t.Fatalf("future time = %q", got)
	}
	if got := workloadUnitLabel(app, i18n.LocaleZHCN, "episodes"); got != "episodes" {
		t.Fatalf("unknown unit must show as reported, got %q", got)
	}
	if got := formatVRAMShort(40960, 81920); got != "40/80G" {
		t.Fatalf("short VRAM = %q", got)
	}
	if got := formatVRAMShort(2560, 8192); got != "2.5/8G" {
		t.Fatalf("short VRAM = %q", got)
	}
	if got := formatMiB(39117); got != "38.2 GiB" {
		t.Fatalf("peak = %q", got)
	}
	if got := formatPercentFrac(0.045); got != "4.5%" {
		t.Fatalf("small percent = %q", got)
	}
}

func TestGPUHistoryRecordsOnlyKnownFreshSamples(t *testing.T) {
	h := newHistoryStore()
	id := uuid.New()
	unknown := domain.GPUUnit{UUID: "GPU-u", Name: "x"}
	record := func(at time.Time, stale bool, util float32) {
		info := gpuStatus(id, at, []domain.GPUUnit{knownGPU("GPU-a", "x", util, 1, 2, 3), unknown})
		info.CollectedAt = at
		info.Graphics.Stale = stale
		h.recordAll(map[uuid.UUID]*domain.ServerStatusInfo{id: info})
	}
	record(gpuTestNow, false, 10)
	record(gpuTestNow, false, 99) // same sample again
	record(gpuTestNow.Add(5*time.Second), true, 50)
	record(gpuTestNow.Add(10*time.Second), false, 30)
	if got := h.gpuSeries(id, "GPU-a"); !slices.Equal(got, []float64{10, 30}) {
		t.Fatalf("series = %v, want [10 30]", got)
	}
	if got := h.gpuSeries(id, "GPU-u"); len(got) != 0 {
		t.Fatalf("unknown GPU recorded %v", got)
	}
}

// ── Rendered views ──────────────────────────────────────────────────────

func TestHomeCardsShowGPUsSideBySideAndHideUndetected(t *testing.T) {
	app := newGPUTestApp(t)
	ms := saveMachines(t, app, "JP Train 01", "US Eval 8x", "SG Web 01")
	four := []domain.GPUUnit{
		knownGPU("GPU-0", "NVIDIA H100 80GB HBM3", 88, 40960, 81920, 64),
		knownGPU("GPU-1", "NVIDIA H100 80GB HBM3", 76, 61440, 81920, 71),
		knownGPU("GPU-2", "NVIDIA H100 80GB HBM3", 12, 2048, 81920, 41),
		{UUID: "GPU-3", Name: "NVIDIA H100 80GB HBM3"}, // nvidia-smi gave no reading
	}
	var eight []domain.GPUUnit
	for i := range 8 {
		eight = append(eight, knownGPU("E-"+string(rune('0'+i)), "NVIDIA A10", float32(10*i+5), 4096, 23028, 50))
	}
	second := domain.Workload{Name: "eval-a10-20m", Kind: "evaluation", State: "waiting", Unit: "games", Done: 0, CountKnown: true, Total: 400, UpdatedAt: gpuTestNow, Lease: "unknown"}
	third := domain.Workload{Name: "export", Kind: "task", State: "completed", UpdatedAt: gpuTestNow, Lease: "released"}
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		ms[0].ID: gpuStatus(ms[0].ID, gpuTestNow, four, trainingWorkload(gpuTestNow), second, third),
		ms[1].ID: gpuStatus(ms[1].ID, gpuTestNow, eight),
		ms[2].ID: gpuStatus(ms[2].ID, gpuTestNow, nil),
	})

	tt := renderHome(app, 1280, 800, false)
	tt.SetScale(2)
	tt.Frame()

	// Desktop cards keep a clean Tamio face; GPU and workload details live in the Inspector.
	if n := countPrefix(tt.Texts(), "GPU ×"); n != 0 {
		t.Fatalf("desktop card face must not render GPU strips, got %d in %q", n, tt.Texts())
	}
	mustNotHaveTexts(t, tt, "clean desktop face", "train-dread-r6", "#0")

	id0 := ms[0].ID
	app.SelectMachine(&id0)
	tt.Frame()
	mustHaveTexts(t, tt, "inspector GPU host 0",
		"NVIDIA GPU · CUDA 12.6",
		"H100 80GB HBM3",
		"88%", "76%", "12%", "—",
		"40.0/80.0 GiB", "64°C · Fan 35%",
		"train-dread-r6", "62%", "12.4M / 20.0M games",
		"eval-a10-20m", "Waiting", "Evaluation",
		"export", "Completed",
	)

	id1 := ms[1].ID
	app.SelectMachine(&id1)
	tt.Frame()
	if n := countPrefix(tt.Texts(), "#"); n != 8 {
		t.Fatalf("want all 8 GPU rows in inspector, got %d", n)
	}
	mustHaveTexts(t, tt, "inspector GPU host 1", "A10")

	id2 := ms[2].ID
	app.SelectMachine(&id2)
	tt.Frame()
	mustNotHaveTexts(t, tt, "inspector non-GPU host", "#0", "train-dread-r6")
	if n := countPrefix(tt.Texts(), "#"); n != 0 {
		t.Fatalf("non-GPU host must not show GPU rows, got %d", n)
	}
	assertCleanReactivity(t, tt)
	tt.Close()

	// Compact cards keep Tamio's clean face; GPU/workload details live in the compact inspector.
	app.SelectMachine(nil)
	ct := renderHome(app, 390, 2400, false)
	defer ct.Close()
	ct.SetScale(2)
	ct.Frame()
	ct.Frame()

	texts := ct.Texts()
	if n := countPrefix(texts, "GPU ×"); n != 0 {
		t.Fatalf("compact card face must not render GPU strips, got %d in %q", n, texts)
	}
	mustHaveTexts(t, ct, "compact live gauges", "CPU", "MEM", "DISK")
	mustNotHaveTexts(t, ct, "clean compact face", "#0", "train-dread-r6", "eval-a10-20m")

	app.SelectMachine(&id0)
	ct.Frame()
	ct.Advance(500 * time.Millisecond)
	ct.Frame()
	mustHaveTexts(t, ct, "compact inspector GPU host 0",
		"NVIDIA GPU · CUDA 12.6",
		"train-dread-r6", "eval-a10-20m",
	)

	app.SelectMachine(&id1)
	ct.Frame()
	ct.Advance(100 * time.Millisecond)
	ct.Frame()
	if n := countPrefix(ct.Texts(), "#"); n != 8 {
		t.Fatalf("want all 8 GPU rows in compact inspector, got %d", n)
	}

	app.SelectMachine(&id2)
	ct.Frame()
	ct.Advance(100 * time.Millisecond)
	ct.Frame()
	mustNotHaveTexts(t, ct, "compact inspector non-GPU host", "train-dread-r6")

	app.SelectMachine(nil)
	ct.Frame()
	assertRetinaPNGInternal(t, ct, 780, 4800)
	assertCleanReactivity(t, ct)
}

func TestGPUAndWorkloadRowsUpdateInPlaceOnSameKey(t *testing.T) {
	app := newGPUTestApp(t)
	ms := saveMachines(t, app, "JP Train 01")
	mid := ms[0].ID
	units := []domain.GPUUnit{
		knownGPU("GPU-0", "NVIDIA H100", 88, 40960, 81920, 64),
		knownGPU("GPU-1", "NVIDIA H100", 20, 8192, 81920, 45),
	}
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		mid: gpuStatus(mid, gpuTestNow, units, trainingWorkload(gpuTestNow)),
	})
	idCopy := mid
	app.SelectMachine(&idCopy) // card + inspector both on screen

	tt := renderHome(app, 1280, 800, false)
	tt.Frame()
	mustHaveTexts(t, tt, "before", "88%", "62%", "12.4M / 20.0M games")

	gpuBefore, wlBefore := rowBuilds.gpu.Load(), rowBuilds.workload.Load()

	// Next sample: same GPU UUIDs and same workload SourceID, new values.
	next := []domain.GPUUnit{
		knownGPU("GPU-0", "NVIDIA H100", 42, 30720, 81920, 58),
		knownGPU("GPU-1", "NVIDIA H100", 97, 79872, 81920, 83),
	}
	w := trainingWorkload(gpuTestNow)
	w.Done, w.ETASeconds, w.Phase = 14_000_000, 3000, "train"
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		mid: gpuStatus(mid, gpuTestNow.Add(2*time.Second), next, w),
	})
	tt.Frame()

	mustHaveTexts(t, tt, "after same-key update", "42%", "97%", "70%", "14.0M / 20.0M games", "Training · train", "83°C · Fan 35%")
	mustNotHaveTexts(t, tt, "after same-key update", "88%", "62%", "Training · selfplay")
	if got := rowBuilds.gpu.Load() - gpuBefore; got != 0 {
		t.Fatalf("same-key GPU update rebuilt %d rows; ForStore rows must be kept", got)
	}
	if got := rowBuilds.workload.Load() - wlBefore; got != 0 {
		t.Fatalf("same-key workload update rebuilt %d rows; ForStore rows must be kept", got)
	}

	// A third GPU is a new key: only its inspector row is built on desktop.
	next = append(next, knownGPU("GPU-2", "NVIDIA H100", 5, 1024, 81920, 40))
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		mid: gpuStatus(mid, gpuTestNow.Add(4*time.Second), next, w),
	})
	tt.Frame()
	if got := rowBuilds.gpu.Load() - gpuBefore; got != 1 {
		t.Fatalf("adding one GPU on desktop built %d rows, want 1 (inspector row only)", got)
	}
	mustHaveTexts(t, tt, "after new GPU", "#2")
	assertCleanReactivity(t, tt)
	tt.Close()

	// Clean compact cards build no GPU/workload rows; compact inspector updates them in place.
	app.SelectMachine(nil)
	ct := renderHome(app, 390, 2400, false)
	defer ct.Close()
	ct.Frame()
	ct.Frame()
	cGPU, cWL := rowBuilds.gpu.Load(), rowBuilds.workload.Load()
	next[2].Utilization.GPUUtil = 55
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		mid: gpuStatus(mid, gpuTestNow.Add(6*time.Second), next, w),
	})
	ct.Frame()
	if got := rowBuilds.gpu.Load() - cGPU; got != 0 {
		t.Fatalf("same-key update on clean compact card rebuilt %d GPU rows, want 0", got)
	}
	if got := rowBuilds.workload.Load() - cWL; got != 0 {
		t.Fatalf("same-key update on clean compact card rebuilt %d workload rows, want 0", got)
	}

	app.SelectMachine(&idCopy)
	ct.Frame()
	ct.Advance(500 * time.Millisecond)
	ct.Frame()
	cGPU, cWL = rowBuilds.gpu.Load(), rowBuilds.workload.Load()
	next[2].Utilization.GPUUtil = 61
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		mid: gpuStatus(mid, gpuTestNow.Add(7*time.Second), next, w),
	})
	ct.Frame()
	if got := rowBuilds.gpu.Load() - cGPU; got != 0 {
		t.Fatalf("same-key compact inspector GPU update rebuilt %d rows", got)
	}
	if got := rowBuilds.workload.Load() - cWL; got != 0 {
		t.Fatalf("same-key compact inspector workload update rebuilt %d rows", got)
	}
	next = append(next, knownGPU("GPU-3", "NVIDIA H100", 10, 2048, 81920, 42))
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		mid: gpuStatus(mid, gpuTestNow.Add(8*time.Second), next, w),
	})
	ct.Frame()
	if got := rowBuilds.gpu.Load() - cGPU; got != 1 {
		t.Fatalf("adding one GPU in compact inspector built %d rows, want 1", got)
	}
	assertCleanReactivity(t, ct)
}

func TestWorkloadsAndGPUsAgeWithoutNewSamples(t *testing.T) {
	app := newGPUTestApp(t)
	ms := saveMachines(t, app, "JP Train 01")
	mid := ms[0].ID
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		mid: gpuStatus(mid, gpuTestNow, []domain.GPUUnit{knownGPU("GPU-0", "NVIDIA H100", 88, 40960, 81920, 64)}, trainingWorkload(gpuTestNow)),
	})
	idCopy := mid
	app.SelectMachine(&idCopy)
	tt := renderHome(app, 1280, 800, false)
	defer tt.Close()
	tt.Frame()
	mustHaveTexts(t, tt, "fresh", "H100", "88%", "40.0/80.0 GiB", "64°C · Fan 35%", "62%", "Training · selfplay")
	if tt.HasText("Stale") {
		t.Fatalf("fresh GPU/workload must not show stale badge: %q", tt.Texts())
	}
	wlBefore := rowBuilds.workload.Load()

	tt.Advance(time.Minute) // graphics older than 45 s
	if !tt.HasText("Stale ·") {
		t.Fatalf("aged GPU must show stale tag, got %q", tt.Texts())
	}
	mustHaveTexts(t, tt, "graphics aged", "62%")
	mustNotHaveTexts(t, tt, "graphics aged (workload not stale yet)", "Stale")

	tt.Advance(5 * time.Minute) // heartbeat older than 5 min
	mustHaveTexts(t, tt, "heartbeat aged", "Stale", "62%")
	mustNotHaveTexts(t, tt, "heartbeat aged", "Running")
	if !tt.HasText("Stale ·") {
		t.Fatalf("aged GPU stale tag must remain, got %q", tt.Texts())
	}
	if got := rowBuilds.workload.Load() - wlBefore; got != 0 {
		t.Fatalf("aging rebuilt %d workload rows", got)
	}
	assertCleanReactivity(t, tt)

	// Without GPUs or workloads anywhere, GPU and workload sections disappear.
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{mid: gpuStatus(mid, gpuTestNow, nil)})
	tt.Frame()
	mustNotHaveTexts(t, tt, "cleared", "#0", "train-dread-r6")
	if n := countPrefix(tt.Texts(), "GPU ×"); n != 0 {
		t.Fatalf("GPU section must hide once GPUs are gone, got %d", n)
	}
}

func TestMonitorGPUAndWorkloadCardsDark(t *testing.T) {
	app := newGPUTestApp(t)
	ms := saveMachines(t, app, "JP Train 01", "US Idle GPU")
	units := []domain.GPUUnit{
		knownGPU("GPU-0", "NVIDIA H100 80GB HBM3", 88, 40960, 81920, 64),
		{UUID: "GPU-1", Name: "NVIDIA H100 80GB HBM3", MemoryKnown: true, Memory: domain.GPUMemory{Used: 1024, Total: 81920}},
	}
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		ms[0].ID: gpuStatus(ms[0].ID, gpuTestNow, units, trainingWorkload(gpuTestNow)),
		ms[1].ID: gpuStatus(ms[1].ID, gpuTestNow, units[:1]),
	})
	monitor := func(id uuid.UUID) *ui.Tester {
		return ui.NewTesterWith(func() {
			ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { MonitorPage(app, id) })
		}, 1280, 900, ui.TesterOptions{Now: gpuTestNow, Dark: true})
	}

	tt := monitor(ms[0].ID)
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()
	mustHaveTexts(t, tt, "monitor",
		"GPU", "CUDA 12.6", "Updated just now",
		"GPUS", "AVG UTIL", "MAX TEMP", "88", "41.0/160.0", "GiB", "64°C",
		"#0", "#1", "H100 80GB HBM3", "TEMP", "64°C · Fan 35%", "40.0/80.0 GiB", "1.0/80.0 GiB", "—",
		"WORKLOADS", "train-dread-r6", "Running", "Training · selfplay",
		"62%", "12.4M / 20.0M games", "RATE", "1234", "games/s", "1h 12m", "PEAK VRAM", "38.2",
		"LEASE", "Held by kina", "Progress 12s ago · Heartbeat just now",
	)
	assertRetinaPNGInternal(t, tt, 2560, 1800)
	assertCleanReactivity(t, tt)

	// A second sample gives the trend two points; values update in place.
	gpuBefore := rowBuilds.gpu.Load()
	next := []domain.GPUUnit{knownGPU("GPU-0", "NVIDIA H100 80GB HBM3", 91, 40960, 81920, 66), units[1]}
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		ms[0].ID: gpuStatus(ms[0].ID, gpuTestNow.Add(3*time.Second), next, trainingWorkload(gpuTestNow.Add(3*time.Second))),
		ms[1].ID: gpuStatus(ms[1].ID, gpuTestNow, units[:1]),
	})
	tt.Frame()
	mustHaveTexts(t, tt, "monitor update", "91%", "66°C · Fan 35%")
	if got := rowBuilds.gpu.Load() - gpuBefore; got != 0 {
		t.Fatalf("monitor rebuilt %d GPU rows on a same-key sample", got)
	}

	idle := monitor(ms[1].ID)
	defer idle.Close()
	idle.Frame()
	mustHaveTexts(t, idle, "GPU host without workloads", "WORKLOADS", "No workloads reported")
}

func TestInspectorGPUWorkloadsZhCNOnNarrowPhone(t *testing.T) {
	app := newGPUTestApp(t)
	ms := saveMachines(t, app, "JP Training Cluster Node With A Very Long Display Name 01")
	mid := ms[0].ID
	long := trainingWorkload(gpuTestNow)
	long.Name = "dread-selfplay-round6-macro-kl-floor-anchor-20m-b2-retest-very-long-job-name"
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		mid: gpuStatus(mid, gpuTestNow, []domain.GPUUnit{knownGPU("GPU-0", "NVIDIA GeForce RTX 3050 Ti Laptop GPU", 88, 3000, 4096, 64)}, long),
	})

	tt := renderHome(app, 360, 780, false)
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()

	// Clean phone card keeps live gauges and leaves workload names/ETAs to the inspector.
	mustHaveTexts(t, tt, "phone card en gauges", "CPU", "MEM", "DISK")
	mustNotHaveTexts(t, tt, "clean phone card en", long.Name, "62% · ETA 1h 12m")

	// Live switch to Chinese, then open the server's details.
	app.Locale.Set(i18n.LocaleZHCN)
	tt.Frame()
	mustNotHaveTexts(t, tt, "clean phone card zh", long.Name, "62% · 剩余 1小时12分")

	idCopy := mid
	app.SelectMachine(&idCopy)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	mustHaveTexts(t, tt, "phone inspector zh",
		"NVIDIA GPU · CUDA 12.6", "更新于 刚刚", "RTX 3050 Ti Laptop", "温度", "64°C · 风扇 35%",
		"任务", "运行中", "训练 · selfplay", "使用权", "kina 占用中",
		"显存", "2.9/4.0", "GiB", "预计剩余", "1小时12分", "峰值显存", "38.2", "1234", "局/秒", "12.4M / 20.0M 局",
		"进展 12 秒前 · 心跳 刚刚",
	)
	if r, ok := tt.Find(long.Name); !ok || r.X+r.W > 360+0.5 {
		t.Fatalf("long workload name overflows the phone inspector: %+v %v", r, ok)
	}
	assertRetinaPNGInternal(t, tt, 720, 1560)
	assertCleanReactivity(t, tt)

	// Landscape phone keeps the same content.
	tt.Resize(780, 360)
	tt.Frame()
	mustHaveTexts(t, tt, "landscape", "运行中", "kina 占用中")
}

func assertRetinaPNGInternal(t *testing.T, tt *ui.Tester, wantW, wantH int) {
	t.Helper()
	img := tt.Image()
	dumpPNG(t, img, "")
	if img == nil {
		t.Fatal("tt.Image() returned nil")
	}
	if img.Bounds().Dx() != wantW || img.Bounds().Dy() != wantH {
		t.Fatalf("rendered bounds = %dx%d, want %dx%d", img.Bounds().Dx(), img.Bounds().Dy(), wantW, wantH)
	}
	b := img.Bounds()
	first := img.At(b.Min.X, b.Min.Y)
	for y := b.Min.Y; y < b.Max.Y; y += max(1, b.Dy()/64) {
		for x := b.Min.X; x < b.Max.X; x += max(1, b.Dx()/64) {
			if img.At(x, y) != first {
				return
			}
		}
	}
	t.Fatal("rendered image is a single uniform color")
}

// dumpPNG writes a render to $TAMIGO_GPU_UI_PNG_DIR (when set) for visual QA.
func dumpPNG(t *testing.T, img image.Image, suffix string) {
	t.Helper()
	dir := os.Getenv("TAMIGO_GPU_UI_PNG_DIR")
	if dir == "" || img == nil {
		return
	}
	f, err := os.Create(filepath.Join(dir, strings.ReplaceAll(t.Name(), "/", "_")+suffix+".png"))
	if err != nil {
		t.Fatalf("dump PNG: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode PNG: %v", err)
	}
}

// A heartbeat that reports no count (HasCount false) must not read as 0%:
// no progress bar, percentage or zero count, but the last progress and
// heartbeat times still show. Once a count is reported, the same row fills in.
func TestWorkloadWithoutCountNeverShowsZeroProgress(t *testing.T) {
	app := newGPUTestApp(t)
	beat := domain.Workload{
		SourceID: "job-eval", Name: "eval-a10-20m", Kind: "evaluation", State: "running", Unit: "games",
		Total: 400, Rate: 5, ETASeconds: 600,
		UpdatedAt: gpuTestNow.Add(-2 * time.Second), LastProgressAt: gpuTestNow.Add(-20 * time.Second), Lease: "held",
	}
	if beat.HasCount() {
		t.Fatal("fixture must be a heartbeat without a count")
	}
	if _, ok := workloadFraction(beat); ok {
		t.Fatal("no count must mean no progress fraction")
	}
	if got := formatWorkloadCounts(app, i18n.LocaleEN, beat); got != "— / 400 games" {
		t.Fatalf("counts without a count = %q", got)
	}
	noTotal := beat
	noTotal.Total = 0
	if got := formatWorkloadCounts(app, i18n.LocaleEN, noTotal); got != "" {
		t.Fatalf("counts with neither count nor total = %q, want empty", got)
	}
	implied := beat
	implied.Done = 950
	implied.Total = 0
	if got := formatWorkloadCounts(app, i18n.LocaleEN, implied); got != "950 games" {
		t.Fatalf("Done > 0 implies a count: %q", got)
	}
	aged := beat.AsOf(gpuTestNow)
	if got := formatWorkloadRate(app, i18n.LocaleEN, aged); got != "—" {
		t.Fatalf("rate without a count = %q, want —", got)
	}
	if got := cardWorkloadDetail(app, i18n.LocaleEN, aged); got != "Running" {
		t.Fatalf("card detail without a count = %q, want Running", got)
	}

	ms := saveMachines(t, app, "US Eval 01")
	mid := ms[0].ID
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{mid: gpuStatus(mid, gpuTestNow, nil, beat)})
	tt := ui.NewTesterWith(func() {
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { MonitorPage(app, mid) })
	}, 1280, 900, ui.TesterOptions{Now: gpuTestNow})
	defer tt.Close()
	tt.Frame()
	mustHaveTexts(t, tt, "monitor, no count", "WORKLOADS", "eval-a10-20m", "Running", "— / 400 games", "Progress 20s ago · Heartbeat just now")
	mustNotHaveTexts(t, tt, "monitor, no count", "0%", "0 / 400 games", "5.00 games/s")

	app.SelectMachine(&mid)
	home := renderHome(app, 1280, 800, false)
	defer home.Close()
	home.Frame()
	mustHaveTexts(t, home, "inspector, no count", "eval-a10-20m", "Running", "— / 400 games")
	mustNotHaveTexts(t, home, "inspector, no count", "0%", "0 / 400 games")

	// The job now reports an explicit zero: the same rows show 0%.
	wlBefore := rowBuilds.workload.Load()
	counted := beat
	counted.CountKnown = true
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{mid: gpuStatus(mid, gpuTestNow, nil, counted)})
	tt.Frame()
	home.Frame()
	mustHaveTexts(t, tt, "monitor, explicit zero", "0%", "0 / 400 games")
	mustHaveTexts(t, home, "inspector, explicit zero", "0%", "0 / 400 games")
	if got := rowBuilds.workload.Load() - wlBefore; got != 0 {
		t.Fatalf("count becoming known rebuilt %d workload rows", got)
	}
	assertCleanReactivity(t, tt)
	assertCleanReactivity(t, home)
}

// cutRecorder collects what mustFit reports while a view is built.
type cutRecorder struct{ seen map[string][]ui.Reader[bool] }

func watchCuts(t *testing.T) *cutRecorder {
	t.Helper()
	r := &cutRecorder{seen: map[string][]ui.Reader[bool]{}}
	cutWatch = func(name string, cut ui.Reader[bool]) { r.seen[name] = append(r.seen[name], cut) }
	t.Cleanup(func() { cutWatch = nil })
	return r
}

func (r *cutRecorder) reset() { clear(r.seen) }

// assertWhole fails when any watched text in names was cut with an ellipsis
// in the last frame, or was never laid out at all.
func (r *cutRecorder) assertWhole(t *testing.T, where string, names ...string) {
	t.Helper()
	for _, n := range names {
		readers := r.seen[n]
		if len(readers) == 0 {
			t.Fatalf("%s: %q was never rendered", where, n)
		}
		for i, cut := range readers {
			if cut.Peek() {
				t.Fatalf("%s: %q (#%d) is cut off", where, n, i)
			}
		}
	}
}

// The 320pt phone is the narrowest supported width: VRAM totals, rates,
// ETAs and models must read whole there in both languages, in the phone
// Inspector and on Monitor, while the default card face stays clean.
func TestNarrowPhoneKeepsTotalsRatesAndETAWhole(t *testing.T) {
	cuts := watchCuts(t)
	for _, loc := range []i18n.Locale{i18n.LocaleEN, i18n.LocaleZHCN} {
		t.Run(string(loc), func(t *testing.T) {
			app := newGPUTestApp(t)
			app.Locale.Set(loc)
			ms := saveMachines(t, app, "JP Training Cluster Node 01", "US Eval Laptop 02")
			multi := []domain.GPUUnit{
				knownGPU("A-0", "NVIDIA H100 80GB HBM3", 93, 61440, 81920, 71),
				knownGPU("A-1", "NVIDIA H100 80GB HBM3", 40, 40960, 81920, 66),
				knownGPU("A-2", "NVIDIA H100 80GB HBM3", 0, 23552, 81920, 39),
			}
			train := trainingWorkload(gpuTestNow)
			train.Unit, train.Rate, train.ETASeconds = "samples", 12_500, 3*86400+4*3600
			train.Done, train.Total = 3_200_000_000, 10_000_000_000
			laptop := []domain.GPUUnit{knownGPU("L-0", "NVIDIA GeForce RTX 3050 Ti Laptop GPU", 72, 3000, 4096, 64)}
			eval := domain.Workload{
				SourceID: "arena", Name: "arena-eval", Kind: "evaluation", State: "running", Unit: "games",
				Done: 288, CountKnown: true, Total: 400, Rate: 2.5, ETASeconds: 45,
				UpdatedAt: gpuTestNow.Add(-time.Second), LastProgressAt: gpuTestNow.Add(-time.Second),
				PeakVRAMMiB: 3900, Lease: "held", Owner: "kina",
			}
			app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
				ms[0].ID: gpuStatus(ms[0].ID, gpuTestNow, multi, train),
				ms[1].ID: gpuStatus(ms[1].ID, gpuTestNow, laptop, eval),
			})

			// Home default compact card stays clean of GPU strips and workload digests.
			cuts.reset()
			home := renderHome(app, 320, 640, loc == i18n.LocaleZHCN)
			defer home.Close()
			home.Frame()
			home.Frame()
			mustHaveTexts(t, home, "320 clean home gauges", "CPU", "MEM", "DISK")
			mustNotHaveTexts(t, home, "320 clean home", "RTX 3050 Ti Laptop", "GPU ×1", "GPU ×3")
			dumpPNG(t, home.Image(), "-home")

			for _, m := range ms {
				id := m.ID
				// Inspector on the phone.
				cuts.reset()
				app.SelectMachine(&id)
				home.Frame()
				home.Advance(500 * time.Millisecond)
				home.Frame()
				cuts.assertWhole(t, "320 inspector "+m.Name,
					"gpu-count", "gpu-avg-util", "gpu-vram", "gpu-max-temp", "gpu-model", "gpu-temp",
					"workload-rate", "workload-eta", "workload-peak", "workload-counts")
				if m.ID == ms[1].ID {
					mustHaveTexts(t, home, "inspector laptop model", "RTX 3050 Ti Laptop", "2.9/4.0")
				}
				dumpPNG(t, home.Image(), "-inspector-"+m.Name)
				app.SelectMachine(nil)
				home.Frame()

				// Monitor on the phone.
				cuts.reset()
				mon := ui.NewTesterWith(func() {
					ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { MonitorPage(app, id) })
				}, 320, 640, ui.TesterOptions{Now: gpuTestNow})
				mon.Frame()
				mon.Frame()
				cuts.assertWhole(t, "320 monitor "+m.Name,
					"gpu-count", "gpu-avg-util", "gpu-vram", "gpu-max-temp", "gpu-model", "gpu-temp",
					"workload-rate", "workload-eta", "workload-peak", "workload-counts")
				assertCleanReactivity(t, mon)
				dumpPNG(t, mon.Image(), "-monitor-"+m.Name)
				mon.Close()
			}
			assertCleanReactivity(t, home)
		})
	}
}
