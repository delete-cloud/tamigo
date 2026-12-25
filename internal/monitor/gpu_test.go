package monitor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"golang.org/x/crypto/ssh"
)

const gpuCSV = "GPU-a, NVIDIA RTX, 0, 1000, 4096, 57"
const gpuXML = `<nvidia_smi_log><cuda_version>12.6</cuda_version><gpu><product_name>NVIDIA RTX</product_name><uuid>GPU-a</uuid><fan_speed>41 %</fan_speed><temperature><gpu_temp>59 C</gpu_temp></temperature><fb_memory_usage><total>4096 MiB</total><used>1100 MiB</used></fb_memory_usage><utilization><gpu_util>7 %</gpu_util></utilization></gpu></nvidia_smi_log>`
const hostSample = "<<<TAMIO-SECTION:uptime>>>\n1300.5 3400.6\n"

func TestGPUCSVAbsentFieldsAndZero(t *testing.T) {
	now := time.Now()
	g, err := parseGraphicsCSV(gpuCSV+"\nGPU-b, NVIDIA RTX, [N/A], N/A, 4096, N/A\nGPU-c, Other, 101, 4000, 1024, NaN", now)
	if err != nil || len(g.Units) != 3 {
		t.Fatalf("multi: %#v, %v", g, err)
	}
	a := g.Units[0]
	if !a.UtilizationKnown || a.Utilization.GPUUtil != 0 || !a.MemoryKnown || a.Memory.Free != 3096 || a.TemperatureC == nil || *a.TemperatureC != 57 || g.IsStale(now) {
		t.Fatalf("zero sample: %+v", a)
	}
	for _, u := range g.Units[1:] {
		if u.UtilizationKnown || u.MemoryKnown || u.TemperatureC != nil {
			t.Fatalf("unknown sample: %+v", u)
		}
	}
	for _, raw := range []string{"", "a, b, c", strings.Repeat(gpuCSV+"\n", 65), strings.Repeat("a", 16385)} {
		if _, err := parseGraphicsCSV(raw, now); err == nil {
			t.Errorf("accepted invalid CSV, %d bytes", len(raw))
		}
	}
}

func TestGPUThrottleFullUpgradeAndCacheIsolation(t *testing.T) {
	summary, full, jobs := 0, 0, 0
	r := &fakeRunner{fn: func(cmd string) (string, string, int, error) {
		switch cmd {
		case graphicsSummaryScript:
			summary++
			return gpuCSV, "", 0, nil
		case GraphicsScript:
			full++
			return gpuXML, "", 0, nil
		case workloadScript:
			jobs++
			return "", "", 0, nil
		}
		return hostSample, "", 0, nil
	}}
	c := NewCollector("gpu")
	collect := func(scope domain.MonitorScope) *domain.GraphicsInfo {
		t.Helper()
		info, err := c.Collect(t.Context(), r, scope)
		if err != nil || info.Graphics == nil {
			t.Fatalf("collect: %+v, %v", info, err)
		}
		return info.Graphics
	}
	first := collect(domain.MonitorScopeSummary)
	first.Units[0].Name = "mutation"
	*first.Units[0].TemperatureC = 100
	again := collect(domain.MonitorScopeSummary)
	if again.Units[0].Name != "NVIDIA RTX" || *again.Units[0].TemperatureC != 57 || summary != 1 || jobs != 1 {
		t.Fatal("summary cache modified or re-probed")
	}
	detail := collect(domain.MonitorScopeFull)
	if detail.CUDAVersion != "12.6" || detail.Units[0].FanSpeed != "41 %" || *detail.Units[0].TemperatureC != 59 || !detail.Units[0].UtilizationKnown || !detail.Units[0].MemoryKnown {
		t.Fatalf("full did not upgrade summary: %+v", detail)
	}
	collect(domain.MonitorScopeFull)
	c.gpu.next = time.Time{}
	again = collect(domain.MonitorScopeSummary)
	if again.CUDAVersion != "12.6" || again.Units[0].FanSpeed != "" || *again.Units[0].TemperatureC != 57 {
		t.Fatal("summary must retain only static details")
	}
	collect(domain.MonitorScopeFull)
	if full != 1 || summary != 2 || jobs != 1 {
		t.Fatalf("full %d, summary %d, jobs %d", full, summary, jobs)
	}
	c.Reset()
	collect(domain.MonitorScopeSummary)
	if summary != 3 || jobs != 2 {
		t.Fatal("reset did not clear probes")
	}
}

func TestGPUSlowProbePreservesCoreAndExpiresLease(t *testing.T) {
	blocked := make(chan struct{})
	defer close(blocked)
	r := &fakeRunner{fn: func(cmd string) (string, string, int, error) {
		if cmd == graphicsSummaryScript || cmd == workloadScript {
			<-blocked // intentionally ignore cancellation
			return gpuCSV, "", 0, nil
		}
		return hostSample, "", 0, nil
	}}
	c := NewCollector("gpu")
	now := time.Now()
	c.gpu.value, _ = parseGraphicsCSV(gpuCSV, now)
	c.jobs.value = []domain.Workload{{State: "running", Lease: "released", UpdatedAt: now, LastProgressAt: now, ETASeconds: 123, Trend: []float64{1, 2}}}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	info, err := c.Collect(ctx, r, domain.MonitorScopeSummary)
	if err != nil || info.System.UptimeSec != 1300.5 || info.Graphics == nil || !info.Graphics.Stale || c.gpu.value.Stale {
		t.Fatalf("timeout: %+v, %v", info, err)
	}
	j := info.Workloads[0]
	if j.State != "stale" || j.Lease != "unknown" || j.ETASeconds != 0 {
		t.Fatalf("failed workloads: %+v", j)
	}
	j.Trend[0] = 999
	if c.jobs.value[0].Trend[0] != 1 || c.jobs.value[0].State != "running" {
		t.Fatal("workload snapshot aliases cache")
	}
}

func TestGPUAbsentBackoffAndLimitedSSHChannels(t *testing.T) {
	cores, gpu := 0, 0
	r := &fakeRunner{fn: func(cmd string) (string, string, int, error) {
		switch cmd {
		case graphicsSummaryScript, GraphicsScript:
			gpu++
			return "", "", 0, nil
		case workloadScript:
			return "", "", 0, nil
		}
		cores++
		if cores == 1 {
			return "", "", -1, fmt.Errorf("ssh: open exec session: %w", &ssh.OpenChannelError{Reason: ssh.ResourceShortage})
		}
		return hostSample, "", 0, nil
	}}
	c := NewCollector("cpu")
	for _, scope := range []domain.MonitorScope{domain.MonitorScopeSummary, domain.MonitorScopeFull} {
		info, err := c.Collect(t.Context(), r, scope)
		if err != nil || info.Graphics != nil || info.System.UptimeSec == 0 {
			t.Fatalf("unexpected core result: %+v, %v", info, err)
		}
	}
	if cores != 3 || gpu != 1 {
		t.Fatalf("core %d, gpu %d", cores, gpu)
	}
}

func TestGPUCachedTimestamp(t *testing.T) {
	for _, offset := range []int64{-120, 0, 600} {
		raw := fmt.Sprintf("cached %d\n%s", time.Now().Unix()+offset, gpuCSV)
		r := &fakeRunner{fn: func(string) (string, string, int, error) { return raw, "", 0, nil }}
		g, err := collectGraphics(t.Context(), r, domain.MonitorScopeFull)
		if offset > 0 {
			if err == nil {
				t.Fatal("future cache accepted")
			}
		} else if err != nil || g == nil || g.IsStale(time.Now()) != (offset < 0) {
			t.Fatalf("offset %d: %+v, %v", offset, g, err)
		}
	}
}

func TestGraphicsScriptWSLAndCachePriority(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX shell")
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "tamigo")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// A private PATH ensures there is no actual driver access on any machine.
	for _, bin := range []string{"sh", "stat", "head", "tail"} {
		path, err := exec.LookPath(bin)
		if errors.Is(err, exec.ErrNotFound) {
			t.Skipf("%s unavailable", bin)
		}
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Symlink(path, filepath.Join(home, bin)); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, "nvidia-smi"), "#!/bin/sh\necho driver")
	write(filepath.Join(home, "timeout"), "#!/bin/sh\nshift 3; exec \"$@\"")
	run := func(script string) string {
		t.Helper()
		cmd := exec.CommandContext(context.Background(), "/bin/sh", "-c", script)
		cmd.Env = []string{"HOME=" + home, "PATH=" + home, "WSL_DISTRO_NAME=Fixture"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("fixture: %v %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if run(graphicsSummaryScript) != "" || run(GraphicsScript) != "" {
		t.Fatal("implicit live WSL query")
	}
	write(filepath.Join(dir, "gpu-live"), "")
	if run(GraphicsScript) != "driver" {
		t.Fatal("explicit WSL live mode missing")
	}
	write(filepath.Join(dir, "gpu.csv"), gpuCSV)
	if out := run(graphicsSummaryScript); !strings.HasPrefix(out, "cached ") || !strings.HasSuffix(out, gpuCSV) {
		t.Fatalf("cache priority: %q", out)
	}
	snapshot := `{"at":100,"gpu":{"used":20,"total":100,"util":0}}`
	write(filepath.Join(dir, "gpu.json"), snapshot)
	row := "v22,100,20,80,2,18\r\n"
	write(filepath.Join(dir, "gpu.csv"), gpuHistoryHeader+"\r\n"+strings.Repeat(row, 2000))
	for _, script := range []string{GraphicsScript, graphicsSummaryScript} {
		out := run(script)
		if !strings.HasPrefix(out, "history\n") || len(out) > len("history\n")+16385 || !strings.HasSuffix(out, strings.TrimSpace(row)) {
			t.Fatal("unbounded history or incorrect priority", len(out))
		}
	}
	write(filepath.Join(dir, "gpu.csv"), "bad")
	if !strings.HasPrefix(run(GraphicsScript), "cached ") {
		t.Fatal("malformed CSV fell through")
	}
	if err := os.Remove(filepath.Join(dir, "gpu.csv")); err != nil {
		t.Fatal(err)
	}
	if run(GraphicsScript) != "snapshot\n"+snapshot {
		t.Fatal("missing JSON cache")
	}
	write(filepath.Join(dir, "gpu.json"), strings.Repeat("x", 9000))
	if out := run(graphicsSummaryScript); len(out) != len("snapshot\n")+8193 || !strings.HasPrefix(out, "snapshot\n") {
		t.Fatal("oversized cache fell through")
	}
	write(filepath.Join(dir, "gpu-disabled"), "")
	if run(GraphicsScript) != "" {
		t.Fatal("explicit disable ignored")
	}
}
