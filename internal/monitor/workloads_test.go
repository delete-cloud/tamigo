package monitor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
)

func jobWire(id, meta, status, progress, metrics string) string {
	for _, field := range []string{meta, status, progress, metrics} {
		id += ":" + base64.StdEncoding.EncodeToString([]byte(field))
	}
	return id + "\n"
}

func TestWorkloadsTraining(t *testing.T) {
	now := time.Unix(2000, 0)
	metrics := strings.Repeat("x", 65536) + "\n" + `{"samples_total":19200000,"loop_sps":396.7,"wall_ts":1900.3,"vram_smi_mib":5600.5,"unknown":"sensitive"}
{"samples_total":19240000,"loop_sps":400,"wall_ts":1999.5,"vram_smi_mib":5590}
{"samples_total":192500`
	wire := jobWire("r6", `{"name":"R6\n S0","phase":"S0","total":23200000,"owner":"a","lease":"held","lease_at":1995}`, "", "", metrics[len(metrics)-65537:])
	jobs := parseWorkloads(wire, now)
	if len(jobs) != 1 {
		t.Fatal(jobs)
	}
	w := jobs[0]
	if w.Kind != "training" || w.Unit != "samples" || w.Name != "R6 S0" || w.Phase != "S0" || w.Rate != 400 || w.ETASeconds != 9900 ||
		w.Done != 19240000 || w.Total != 23200000 || w.State != "running" || w.Owner != "a" || w.Lease != "held" ||
		w.PeakVRAMMiB != 5600.5 || len(w.Trend) != 2 || w.Trend[0] != 396.7 || !w.UpdatedAt.Equal(time.Unix(1999, 500000000)) {
		t.Fatalf("%+v", w)
	}
	data, err := json.Marshal(w)
	if err != nil || strings.Contains(string(data), "sensitive") || strings.Contains(string(data), "r6") {
		t.Fatalf("unexpected output %s, %v", data, err)
	}
	if old := w.AsOf(now.Add(6 * time.Minute)); old.State != "stale" || old.Owner != "" || old.Lease != "unknown" || old.Rate != 0 || old.ETASeconds != 0 {
		t.Fatal(old)
	}
	if jobs[0].State != "running" {
		t.Fatal("cache mutated")
	}
}

func TestWorkloadsEvalPhases(t *testing.T) {
	now := time.Unix(2000, 0)
	wire := jobWire("test", "", `{"state":"running","at":2000,"model_start":1800,"tag":"v22","peak_mib":2002}`, `{"model":"v22","valid":20,"total":2500,"total_valid":2520,"at":1900}`, "")
	prev := parseWorkloads(wire, now)
	if len(prev) != 1 || prev[0].Kind != "evaluation" || prev[0].Unit != "games" || prev[0].Done != 20 || prev[0].Total != 2500 ||
		prev[0].Rate != 0.2 || prev[0].ETASeconds != 12400 || prev[0].Phase != "v22" || prev[0].PeakVRAMMiB != 2002 ||
		!prev[0].UpdatedAt.Equal(now) || !prev[0].LastProgressAt.Equal(time.Unix(1900, 0)) {
		t.Fatal(prev)
	}
	next := parseWorkloads(wire, now)
	next[0].LastProgressAt = now
	next[0].Done = 45
	updateWorkloadRates(next, prev, now)
	if next[0].Rate != 0.25 || next[0].ETASeconds != 9820 || len(next[0].Trend) != 1 || len(prev[0].Trend) != 0 {
		t.Fatal(next, prev)
	}
	different := parseWorkloads(jobWire("test", "", `{"state":"running","at":2000,"model_start":1999,"tag":"next"}`, `{"model":"v22","valid":20,"total":2500,"at":1900}`, ""), now)
	updateWorkloadRates(different, prev, now)
	if len(different) != 1 || different[0].Phase != "next" || different[0].Done != 0 || different[0].ETASeconds != 0 || !different[0].LastProgressAt.IsZero() {
		t.Fatal(different)
	}
}

func TestWorkloadsEvalProgressSnapshots(t *testing.T) {
	sample := func(done, at int) []domain.Workload {
		status := `{"state":"running","mode":"a10","at":1800,"model":"v22"}`
		p := fmt.Sprintf(`{"model":"v22","mode":"a10","valid":%d,"at":%d,"total":500}`, done, at)
		return parseWorkloads(jobWire("j", "", status, p, ""), time.Unix(int64(at), 0))
	}
	first, second := sample(100, 1900), sample(120, 2000)
	updateWorkloadRates(second, first, time.Unix(2000, 0))
	if second[0].Phase != "a10 v22" || second[0].Rate != 0.2 || second[0].ETASeconds != 1900 || first[0].Rate != 0 {
		t.Fatal(first, second)
	}
	held := sample(120, 2650)
	updateWorkloadRates(held, second, time.Unix(2650, 0))
	if held[0].State != "stalled" || held[0].Rate != 0 || held[0].ETASeconds != 0 || !held[0].LastProgressAt.Equal(time.Unix(2000, 0)) {
		t.Fatal(held)
	}
	reset := sample(1, 2660)
	updateWorkloadRates(reset, held, time.Unix(2660, 0))
	if reset[0].State != "running" || reset[0].Rate != 0 || len(reset[0].Trend) != 0 {
		t.Fatal(reset)
	}
}

func TestWorkloadsHeartbeatAndTerminal(t *testing.T) {
	now := time.Unix(2000, 0)
	for _, tt := range []struct{ status, state, lease string }{
		{`{"state":"active","valid":100,"total":100,"at":1999}`, "running", "unknown"},
		{`{"state":"running","valid":15,"total":500,"at":1999,"last_progress_at":1100,"lease":"held"}`, "stalled", "held"},
		{`{"state":"active","at":1100,"lease":"released"}`, "stale", "unknown"},
		{`{"state":"waiting-for-20m","at":1999}`, "waiting", "unknown"},
		{`{"state":"paused","at":1999}`, "paused", "unknown"},
		{`{"state":"failed","at":1100}`, "failed", "unknown"},
		{`{"state":"interrupted","at":1100}`, "interrupted", "unknown"},
		{`{"state":"done","at":1100,"lease":"held"}`, "completed", "unknown"},
		{`{"state":"complete","at":1998,"lease":"released"}`, "completed", "released"},
		{`{"state":"running","at":2500,"lease":"held"}`, "stale", "unknown"},
		{`{"state":"starting","at":1999,"lease":"free"}`, "starting", "unknown"},
	} {
		jobs := parseWorkloads(jobWire("j", `{"lease":"released","owner":"bad"}`, tt.status, "", ""), now)
		if len(jobs) != 1 || jobs[0].State != tt.state || jobs[0].Lease != tt.lease || jobs[0].Owner != "" || jobs[0].ETASeconds != 0 {
			t.Errorf("%s gave %+v", tt.status, jobs)
		}
	}
}

func TestWorkloadsMalformed(t *testing.T) {
	bad := jobWire("x", "", `{"at":1`, "", `{"wall_ts":1000,"samples_total":-1}`) +
		jobWire("unsafe id", "", `{"state":"done"}`, "", "") +
		jobWire("oversize", "", strings.Repeat(" ", 8192)+`{"state":"done"}`, "", "") +
		"bad::::XXXXX\n"
	if jobs := parseWorkloads(bad, time.Now()); len(jobs) != 0 {
		t.Fatal(jobs)
	}
}

type workloadLocalRunner struct{ home string }

func (r workloadLocalRunner) RunCommand(ctx context.Context, cmd string) (string, string, int, error) {
	c := exec.CommandContext(ctx, "sh", "-c", cmd)
	c.Env = []string{"HOME=" + r.home, "PATH=/usr/bin:/bin"}
	c.Dir = r.home
	out, err := c.CombinedOutput()
	return string(out), "", 0, err
}

func TestWorkloadsLocalShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX sh")
	}
	r := workloadLocalRunner{filepath.Join(t.TempDir(), "home with $spaces")}
	root := filepath.Join(r.home, ".config", "tamigo", "workloads")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(r.home, 0700))
	jobs, err := collectWorkloads(t.Context(), r)
	must(err)
	if len(jobs) != 0 {
		t.Fatal(jobs)
	}
	source := filepath.Join(r.home, "train $(touch touched).jsonl")
	sample := fmt.Sprintf(`{"samples_total":200,"wall_ts":%d,"loop_sps":100}`, time.Now().Unix())
	payload := strings.Repeat("x", 70000) + "\n" + sample + "\n" + `{"new":`
	must(os.WriteFile(source, []byte(payload), 0600))
	for _, id := range []string{"$(touch touched)", "a", "b", "c", "d", "e", "f", "g", "h", "i"} {
		d := filepath.Join(root, id)
		must(os.MkdirAll(d, 0700))
		must(os.Symlink(source, filepath.Join(d, "metrics.jsonl")))
		must(os.WriteFile(filepath.Join(d, "metadata.json"), []byte(`{"total":500}`), 0600))
		must(os.Symlink("/dev/zero", filepath.Join(d, "progress.json")))
	}
	must(os.WriteFile(filepath.Join(root, "b", "status.json"), nil, 0600))
	must(os.WriteFile(filepath.Join(root, "c", "status.json"), []byte(`{"state":"failed"}`), 0600))
	jobs, err = collectWorkloads(t.Context(), r)
	must(err)
	if len(jobs) != 8 || jobs[0].Name != "a" || jobs[7].Name != "h" || jobs[0].Done != 200 || jobs[0].ETASeconds != 3 {
		t.Fatal(jobs)
	}
	if jobs[1].State != "unknown" || jobs[2].State != "failed" {
		t.Fatal(jobs)
	}
	if _, err := os.Stat(filepath.Join(r.home, "touched")); !os.IsNotExist(err) {
		t.Fatal("shell interpolation")
	}
	if b, err := os.ReadFile(source); err != nil || string(b) != payload {
		t.Fatal("source changed")
	}
}

func TestWorkloadsRollingTrainingTail(t *testing.T) {
	snapshots := func(done, at, rate, peak int) []domain.Workload {
		sample := fmt.Sprintf(`{"samples_total":%d,"wall_ts":%d,"loop_sps":%d,"vram_smi_mib":%d}`, done, at, rate, peak)
		return parseWorkloads(jobWire("training", `{"total":400,"lease":"released","lease_at":1500}`, "", "", sample), time.Unix(int64(at), 0))
	}
	prev := snapshots(200, 1900, 4, 80)
	jobs := snapshots(300, 2000, 5, 60)
	updateWorkloadRates(jobs, prev, time.Unix(2000, 0))
	w := jobs[0]
	if w.PeakVRAMMiB != 80 || w.Lease != "unknown" || len(w.Trend) != 2 || len(prev[0].Trend) != 1 || w.Trend[0] != 4 || w.Trend[1] != 5 || w.Rate != 5 || w.ETASeconds != 20 {
		t.Fatal(w)
	}
	reset := snapshots(1, 2100, 1, 12)
	updateWorkloadRates(reset, jobs, time.Unix(2100, 0))
	if reset[0].PeakVRAMMiB != 12 || len(reset[0].Trend) != 1 {
		t.Fatal(reset)
	}
	overshot := snapshots(500, 2200, 1, 10)
	if overshot[0].State != "running" || overshot[0].ETASeconds != 0 {
		t.Fatal(overshot)
	}
}

func TestWorkloadsGenericStatusOnly(t *testing.T) {
	for _, tt := range []struct {
		at    int
		state string
		eta   int64
	}{
		{2000, "running", 50}, {2700, "stale", 0}, {900, "stale", 0},
	} {
		data := fmt.Sprintf(`{"state":"running","done":50,"total":150,"rate":2,"at":%d}`, tt.at)
		jobs := parseWorkloads(jobWire("batch", "", data, "", ""), time.Unix(2000, 0))
		if len(jobs) != 1 || jobs[0].State != tt.state || jobs[0].Kind != "task" || jobs[0].Unit != "items" || jobs[0].ETASeconds != tt.eta {
			t.Fatal(jobs)
		}
	}
}

func TestWorkloadsStatusProgressClockWithoutCount(t *testing.T) {
	now := time.Unix(2000, 0)
	parse := func(status string) []domain.Workload {
		t.Helper()
		jobs := parseWorkloads(jobWire("same", `{"total":500}`, status, "", ""), now)
		if len(jobs) != 1 {
			t.Fatal(jobs)
		}
		return jobs
	}
	stall := parse(`{"state":"running","at":1999,"last_progress_at":1100,"rate":3}`)[0]
	if stall.State != "stalled" || stall.HasCount() || !stall.LastProgressAt.Equal(time.Unix(1100, 0)) || stall.Rate != 0 || stall.ETASeconds != 0 {
		t.Fatal(stall)
	}
	switched := parse(`{"state":"running","at":1999,"last_progress_at":1100,"model_start":1980,"tag":"new"}`)[0]
	if switched.State != "running" || !switched.LastProgressAt.IsZero() || switched.HasCount() {
		t.Fatal(switched)
	}
	none := parse(`{"state":"running","at":1999,"last_progress_at":1950}`)
	zero := parse(`{"state":"running","at":1999,"last_progress_at":1900,"done":0}`)
	if none[0].HasCount() || !zero[0].HasCount() {
		t.Fatal(none, zero)
	}
	updateWorkloadRates(none, zero, now)
	if !none[0].LastProgressAt.Equal(time.Unix(1950, 0)) {
		t.Fatal(none)
	}
	next := parse(`{"state":"running","at":1999,"last_progress_at":1990,"done":90}`)
	updateWorkloadRates(next, none, now)
	if next[0].Rate != 0 || next[0].ETASeconds != 0 || len(next[0].Trend) != 0 {
		t.Fatal(next)
	}
	updateWorkloadRates(next, zero, now)
	if next[0].Rate != 1 || next[0].ETASeconds != 410 {
		t.Fatal(next)
	}
}

func TestWorkloadsFixedPhaseDoesNotMixModels(t *testing.T) {
	now := time.Unix(2000, 0)
	sample := func(model string, at, done int) []domain.Workload {
		s := fmt.Sprintf(`{"model":%q,"at":%d,"valid":%d,"total":500}`, model, at, done)
		return parseWorkloads(jobWire("same", `{"phase":"evaluation"}`, s, "", ""), now)
	}
	prev, jobs := sample("v1", 1900, 10), sample("v2", 1999, 50)
	updateWorkloadRates(jobs, prev, now)
	if len(jobs) != 1 || jobs[0].Rate != 0 || jobs[0].ETASeconds != 0 || len(jobs[0].Trend) != 0 {
		t.Fatal(jobs)
	}
}

func TestWorkloadsRejectedStatus(t *testing.T) {
	now := time.Unix(2000, 0)
	meta := `{"lease":"released","lease_at":1999,"owner":"a","total":100}`
	metrics := `{"samples_total":12,"wall_ts":1999,"loop_sps":2}` + "\n" + `{"samples_total":`
	progress := `{"at":1999,"valid":12,"rate":2}`
	for _, s := range []string{`{"state":`, "null", strings.Repeat(" ", 8192) + `{"state":"failed"}`} {
		for _, wire := range []string{jobWire("train", meta, s, "", metrics), jobWire("eval", meta, s, progress, "")} {
			jobs := parseWorkloads(wire, now)
			if len(jobs) != 1 || jobs[0].Done != 12 || jobs[0].State != "unknown" || jobs[0].Lease != "unknown" || jobs[0].Owner != "" || jobs[0].ETASeconds != 0 {
				t.Fatal(jobs)
			}
		}
	}
	if jobs := parseWorkloads(jobWire("job", meta, "", "", metrics), now); len(jobs) != 1 || jobs[0].State != "running" || jobs[0].Done != 12 || jobs[0].ETASeconds != 44 {
		t.Fatal(jobs)
	}
}
