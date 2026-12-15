package monitor

import (
	"context"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

func TestParseDfPkKeepsFullFilesystemsAndDropsZeroSize(t *testing.T) {
	dfRaw := `Filesystem     1024-blocks      Used Available Capacity Mounted on
/dev/sda1        104857600 104857600         0     100% /
/dev/sdb1        104857600  99614720         0     100% /data
map auto_home            0         0         0     100% /System/Volumes/Data/home
`
	fs := ParseDfPk(dfRaw)
	if len(fs.Mounts) != 2 {
		t.Fatalf("expected 2 full mounts (/, /data), got %+v", fs.Mounts)
	}
	if fs.Mounts[0].MountPoint != "/" || fs.Mounts[0].Percent != 100 || fs.Mounts[0].Free != "0K" {
		t.Fatalf("unexpected 100%% full root mount: %+v", fs.Mounts[0])
	}
	if fs.Mounts[1].MountPoint != "/data" || fs.Mounts[1].Percent != 100 {
		t.Fatalf("unexpected /data mount: %+v", fs.Mounts[1])
	}
}

func TestIsWholeDiskHandlesTenPlusNumberedDevices(t *testing.T) {
	diskA := ` 253       1 dm-1 100 0 1000 10 50 0 400 10 0 0 0
 253      10 dm-10 100 0 1000 10 50 0 400 10 0 0 0
 259       0 nvme0n1 100 0 1000 10 50 0 400 10 0 0 0
 259       1 nvme0n1p1 100 0 1000 10 50 0 400 10 0 0 0
 259      10 nvme0n10 100 0 1000 10 50 0 400 10 0 0 0
 259      11 nvme0n10p1 100 0 1000 10 50 0 400 10 0 0 0
   8       0 sda 100 0 1000 10 50 0 400 10 0 0 0
   8       1 sda1 100 0 1000 10 50 0 400 10 0 0 0
`
	diskB := ` 253       1 dm-1 110 0 1100 20 60 0 500 20 0 0 0
 253      10 dm-10 110 0 1100 20 60 0 500 20 0 0 0
 259       0 nvme0n1 110 0 1100 20 60 0 500 20 0 0 0
 259       1 nvme0n1p1 110 0 1100 20 60 0 500 20 0 0 0
 259      10 nvme0n10 110 0 1100 20 60 0 500 20 0 0 0
 259      11 nvme0n10p1 110 0 1100 20 60 0 500 20 0 0 0
   8       0 sda 110 0 1100 20 60 0 500 20 0 0 0
   8       1 sda1 110 0 1100 20 60 0 500 20 0 0 0
`
	dio := ParseDiskStatsLinux(diskA, diskB, 1.0)
	got := make([]string, 0, len(dio.Devices))
	for _, d := range dio.Devices {
		got = append(got, d.Name)
	}
	want := []string{"dm-1", "dm-10", "nvme0n1", "nvme0n10", "sda"}
	if len(got) != len(want) {
		t.Fatalf("whole disks = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("whole disks = %v, want %v", got, want)
		}
	}
}

func TestCPURegressionClampingAndNaNRejection(t *testing.T) {
	// Simulate Linux NO_HZ iowait regression: iowait decreases from 500 -> 450 while user increases 100 -> 200.
	prev := ProcStatSample{User: 100, System: 50, Idle: 800, IOWait: 500}
	curr := ProcStatSample{User: 200, System: 60, Idle: 850, IOWait: 450}
	pct := CalculateCPUPercent(prev, curr)
	if pct.SumIOWait < 0 || pct.SumUser < 0 || pct.SumSystem < 0 || pct.SumNice < 0 || pct.SumUsed < 0 || pct.SumUsed > 100 {
		t.Fatalf("unclamped CPU percentages on iowait regression: %+v", pct)
	}

	// NaN / Inf in XML or proc parsers must never leak NaN/Inf floats.
	xmlNaN := `<nvidia_smi_log><cuda_version>12.4</cuda_version><gpu><product_name>TestGPU</product_name><fb_memory_usage><total>NaN MiB</total><used>Inf MiB</used><free>100 MiB</free></fb_memory_usage><utilization><gpu_util>NaN %</gpu_util></utilization></gpu></nvidia_smi_log>`
	gpu, err := ParseNvidiaSMIXML(xmlNaN)
	if err != nil {
		t.Fatalf("ParseNvidiaSMIXML: %v", err)
	}
	u := gpu.Units[0]
	if math.IsNaN(float64(u.Memory.Total)) || math.IsInf(float64(u.Memory.Used), 0) || math.IsNaN(float64(u.Utilization.GPUUtil)) {
		t.Fatalf("NaN/Inf leaked from ParseNvidiaSMIXML: %+v", u)
	}

	if _, ok := ParseDarwinCPU("CPU usage: NaN% user, 10% sys, 90% idle\n"); ok {
		t.Fatal("ParseDarwinCPU accepted NaN")
	}
}

func TestMonitorScriptContainersKillAndConcurrentCollect(t *testing.T) {
	// 1. MonitorScript must not hardcode /usr/bin/uname exclusively (breaks Alpine/NixOS).
	script := MonitorScript(true, domain.MonitorScopeSummary, false)
	if strings.Contains(script, `TAMIO_KERNEL="$(/usr/bin/uname -s)"`) {
		t.Fatalf("MonitorScript still hardcodes /usr/bin/uname -s:\n%s", script)
	}
	if strings.Contains(GraphicsScript, `tr -d "[\t\n]"`) {
		t.Fatalf("GraphicsScript still strips literal brackets via tr -d \"[\\t\\n]\": %s", GraphicsScript)
	}

	// 2. Empty container ID in ps output must not steal stats from real containers.
	psOut := "TAMIO:RUNTIME:docker\n\tempty-id\timg\trunning\tUp 1m\nabc123\treal\timg\trunning\tUp 1m\n"
	statsOut := "abc123\t12.5%\t64MiB / 1GiB\t0B / 0B\t0B / 0B\n"
	ctrs, _, err := ParseContainers(psOut, statsOut)
	if err != nil {
		t.Fatalf("ParseContainers: %v", err)
	}
	for _, c := range ctrs {
		if c.ID == "" && c.CPU != "" {
			t.Fatalf("empty-ID container stole stats: %+v", c)
		}
		if c.ID == "abc123" && c.CPU != "12.5%" {
			t.Fatalf("real container missed stats: %+v", c)
		}
	}

	// 3. BuildKillCommand must reject signed "+9".
	if cmd, err := BuildKillCommand(101, "+9"); err == nil {
		t.Fatalf("BuildKillCommand accepted +9 -> %q", cmd)
	}

	// 4. Concurrent Collect calls must be race-free and serialized cleanly.
	var seq int
	var seqMu sync.Mutex
	runner := &fakeRunner{
		fn: func(cmd string) (string, string, int, error) {
			if strings.Contains(cmd, "nvidia-smi") {
				return "no nvidia gpu available", "", 0, nil
			}
			seqMu.Lock()
			seq++
			n := seq
			seqMu.Unlock()
			time.Sleep(5 * time.Millisecond)
			return strings.Join([]string{
				"<<<TAMIO-SECTION:platform>>>", "Linux",
				"<<<TAMIO-SECTION:cpu-a>>>", "cpu  100 0 50 850 0 0 0 0 0 0",
				"<<<TAMIO-SECTION:net-a>>>", "  eth0: 1000 1 0 0 0 0 0 0 2000 1 0 0 0 0 0 0",
				"<<<TAMIO-SECTION:cpu-b>>>", "cpu  150 0 100 1750 0 0 0 0 0 0",
				"<<<TAMIO-SECTION:net-b>>>", "  eth0: 2500 2 0 0 0 0 0 0 5000 2 0 0 0 0 0 0",
				"<<<TAMIO-SECTION:mem>>>", "MemTotal: 1000 kB\nMemFree: 200 kB\nBuffers: 50 kB\nCached: 150 kB",
				"<<<TAMIO-SECTION:df>>>", "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 1048576 524288 524288 50% /",
				"<<<TAMIO-SECTION:uptime>>>", "3600.0 7200.0",
				"<<<TAMIO-SECTION:loadavg>>>", "0.50 0.40 0.30 1/100 500",
				"<<<TAMIO-SECTION:ncpu>>>", "4",
				"<<<TAMIO-SECTION:hostname>>>", "prod-01",
				"<<<TAMIO-SECTION:os-release>>>", `PRETTY_NAME="Alpine Linux"`,
			}, "\n") + strings.Repeat(" ", n%2), "", 0, nil
		},
	}
	col := NewCollector("race-m")
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			scope := domain.MonitorScopeSummary
			if idx%2 == 0 {
				scope = domain.MonitorScopeFull
			}
			if _, err := col.Collect(context.Background(), runner, scope); err != nil {
				t.Errorf("concurrent Collect %d: %v", idx, err)
			}
		}(i)
	}
	wg.Wait()
}
