package monitor

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestSplitMonitorSections(t *testing.T) {
	raw := "noise before\n" +
		"<<<TAMIO-SECTION:platform>>>\r\nLinux\r\n" +
		"<<<TAMIO-SECTION:mem>>>\nMemTotal: 1000 kB\ninline <<<TAMIO-SECTION:fake>>> not a marker\n" +
		"<<<TAMIO-SECTION:uptime>>>\n1234.50 2400.00\n"
	sec := SplitMonitorSections(raw)
	if strings.TrimSpace(sec["platform"]) != "Linux" {
		t.Fatalf("platform = %q", sec["platform"])
	}
	if _, hasFake := sec["fake"]; hasFake {
		t.Fatal("inline marker should not open a section")
	}
	if !strings.Contains(sec["mem"], "inline <<<TAMIO-SECTION:fake>>>") {
		t.Fatalf("mem missing inline content: %q", sec["mem"])
	}
	if strings.TrimSpace(sec["uptime"]) != "1234.50 2400.00" {
		t.Fatalf("uptime = %q", sec["uptime"])
	}
}

func TestLinuxParsersFixtures(t *testing.T) {
	// 1. /proc/stat CPU delta + numeric core sort (cpu0, cpu2, cpu10).
	statA := `cpu  1000 100 500 8000 400 0 0 0 0 0
cpu0 500 50 250 4000 200 0 0 0 0 0
cpu10 200 0 100 1700 0 0 0 0 0 0
cpu2 300 50 150 2300 200 0 0 0 0 0
`
	statB := `cpu  1200 120 600 8600 480 0 0 0 0 0
cpu0 600 60 300 4300 240 0 0 0 0 0
cpu10 250 0 150 1800 0 0 0 0 0 0
cpu2 350 60 150 2500 240 0 0 0 0 0
`
	// Summary delta: user=200, nice=20, sys=100, idle=600, iowait=80 -> total=1000, used=400 (40%).
	proc, ok := ParseProcessorLinux(statA, statB)
	if !ok {
		t.Fatal("ParseProcessorLinux failed")
	}
	if !almostEqual(float64(proc.Summary.SumUsed), 40.0, 0.01) ||
		!almostEqual(float64(proc.Summary.SumUser), 20.0, 0.01) ||
		!almostEqual(float64(proc.Summary.SumSystem), 10.0, 0.01) ||
		!almostEqual(float64(proc.Summary.SumIOWait), 8.0, 0.01) ||
		!almostEqual(float64(proc.Summary.SumNice), 2.0, 0.01) {
		t.Fatalf("unexpected CPU summary: %+v", proc.Summary)
	}
	if len(proc.Cores) != 3 || proc.Cores[0].Name != "cpu0" || proc.Cores[1].Name != "cpu2" || proc.Cores[2].Name != "cpu10" {
		t.Fatalf("cores not numerically sorted: %+v", proc.Cores)
	}
	// Zero delta must yield zeros, not NaN.
	zeroProc, ok := ParseProcessorLinux(statA, statA)
	if !ok || zeroProc.Summary.SumUsed != 0 || math.IsNaN(float64(zeroProc.Summary.SumUsed)) {
		t.Fatalf("zero delta CPU = %+v", zeroProc.Summary)
	}

	// 2. /proc/meminfo
	memRaw := `MemTotal:       16384000 kB
MemFree:         2000000 kB
Buffers:          500000 kB
Cached:          3884000 kB
SwapTotal:       4096000 kB
SwapFree:        3072000 kB
HugePages_Total:       0
`
	mem := ParseMemoryLinux(memRaw)
	if mem.MemTotal != 16384000 || mem.PhyUsed != 10000000 || mem.SwapUsed != 1024000 {
		t.Fatalf("unexpected MemoryInfo: %+v", mem)
	}
	if !almostEqual(mem.UsedPercent(), (10000000.0/16384000.0)*100, 0.01) {
		t.Fatalf("UsedPercent = %v", mem.UsedPercent())
	}

	// 3. /proc/uptime & /proc/loadavg & /etc/os-release
	if up := ParseUptimeLinux("773229.50 1531748.20\n"); !almostEqual(up, 773229.50, 0.001) {
		t.Fatalf("uptime = %v", up)
	}
	l1, l5, l15, run, tot, ok := ParseLoadavgLinux("0.27 0.34 0.39 2/916 23817\n")
	if !ok || !almostEqual(float64(l1), 0.27, 0.001) || !almostEqual(float64(l5), 0.34, 0.001) || !almostEqual(float64(l15), 0.39, 0.001) || run != 2 || tot != 916 {
		t.Fatalf("loadavg = (%v,%v,%v,%d/%d,%v)", l1, l5, l15, run, tot, ok)
	}
	if rel := ParseOSReleaseName("NAME=\"Ubuntu\"\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\n"); rel != "Ubuntu 24.04.1 LTS" {
		t.Fatalf("os-release = %q", rel)
	}
	if rel := ParseOSReleaseName("NAME='Alpine Linux'\n"); rel != "Alpine Linux" {
		t.Fatalf("os-release NAME = %q", rel)
	}

	// 4. /proc/net/dev (2s interval)
	netA := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
  eth0: 1000000 100 0 0 0 0 0 0 2000000 200 0 0 0 0 0 0
    lo:   50000  10 0 0 0 0 0 0   50000  10 0 0 0 0 0 0
`
	netB := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
  eth0: 1200000 120 0 0 0 0 0 0 2600000 260 0 0 0 0 0 0
    lo:   50000  10 0 0 0 0 0 0   50000  10 0 0 0 0 0 0
`
	netInfo, ok := ParseNetDevLinux(netA, netB, 2.0)
	if !ok || len(netInfo.Interfaces) != 2 {
		t.Fatalf("netInfo = %+v", netInfo)
	}
	if netInfo.Interfaces[0].Device != "eth0" || netInfo.Interfaces[0].RxBytesPerSec != 100000 || netInfo.Interfaces[0].TxBytesPerSec != 300000 || netInfo.Interfaces[0].RxBytesTotal != 1200000 {
		t.Fatalf("eth0 = %+v", netInfo.Interfaces[0])
	}

	// 5. /proc/net/snmp TCP
	snmp := `Ip: Forwarding DefaultTTL
Ip: 1 64
Tcp: RtoAlgorithm RtoMin RtoMax MaxConn ActiveOpens PassiveOpens AttemptFails EstabResets CurrEstab InSegs OutSegs RetransSegs InErrs OutRsts
Tcp: 1 200 120000 -1 420 130 5 2 18 9000 4000 20 0 1
`
	tcp := ParseSNMPTCP(snmp)
	if tcp.ActiveOpens != 420 || tcp.PassiveOpens != 130 || tcp.AttemptFails != 5 || tcp.OutSegments != 4000 || tcp.RetransmittedSegments != 20 {
		t.Fatalf("tcp = %+v", tcp)
	}
	if !almostEqual(tcp.RetransmitPercent(), 0.5, 0.001) {
		t.Fatalf("RetransmitPercent = %v", tcp.RetransmitPercent())
	}

	// 6. /proc/diskstats (whole disks only: sda & nvme0n1 kept; sda1, nvme0n1p1, loop0 excluded)
	diskA := `   8       0 sda 100 0 1000 500 50 0 400 250 0 0 0
   8       1 sda1 100 0 1000 500 50 0 400 250 0 0 0
 259       0 nvme0n1 200 0 2000 100 100 0 800 50 0 0 0
 259       1 nvme0n1p1 200 0 2000 100 100 0 800 50 0 0 0
   7       0 loop0 50 0 500 10 0 0 0 0 0 0 0
`
	diskB := `   8       0 sda 110 0 1200 550 70 0 500 350 0 0 0
   8       1 sda1 110 0 1200 550 70 0 500 350 0 0 0
 259       0 nvme0n1 200 0 2000 100 100 0 800 50 0 0 0
 259       1 nvme0n1p1 200 0 2000 100 100 0 800 50 0 0 0
   7       0 loop0 60 0 600 20 0 0 0 0 0 0 0
`
	dio := ParseDiskStatsLinux(diskA, diskB, 1.0)
	if len(dio.Devices) != 2 || dio.Devices[0].Name != "nvme0n1" || dio.Devices[1].Name != "sda" {
		t.Fatalf("disk devices = %+v", dio.Devices)
	}
	sda := dio.Devices[1]
	// sda: +200 sectors read = 102400 B/s, +100 sectors written = 51200 B/s, 10 rOps, 20 wOps, 50ms/10=5ms rWait, 100ms/20=5ms wWait.
	if sda.ReadBytesPerSec != 102400 || sda.WriteBytesPerSec != 51200 || sda.ReadOpsPerSec != 10 || sda.WriteOpsPerSec != 20 || !almostEqual(sda.ReadWaitMs, 5.0, 0.01) || !almostEqual(sda.WriteWaitMs, 5.0, 0.01) {
		t.Fatalf("sda = %+v", sda)
	}

	// 7. df -Pk
	dfRaw := `Filesystem     1024-blocks      Used Available Capacity Mounted on
/dev/sda1        104857600  20971520  83886080      20% /
/dev/sda1        104857600  20971520  83886080      20% /var/bind-dup
tmpfs              8192000      1024   8190976       1% /run
overlay          104857600  20971520  83886080      20% /var/lib/docker/overlay2/abc
/dev/sdb1        209715200 104857600 104857600      50% /mnt/My Disk
/dev/disk3s5     488245288 200000000 288245288      41% /System/Volumes/Data
`
	fs := ParseDfPk(dfRaw)
	if len(fs.Mounts) != 3 {
		t.Fatalf("expected 3 mounts (/, /mnt/My Disk, /System/Volumes/Data), got %+v", fs.Mounts)
	}
	if fs.Mounts[0].MountPoint != "/" || fs.Mounts[0].Size != "100G" || fs.Mounts[0].Percent != 20 {
		t.Fatalf("root mount = %+v", fs.Mounts[0])
	}
	if fs.Mounts[1].MountPoint != "/mnt/My Disk" {
		t.Fatalf("spaces in mount point lost: %+v", fs.Mounts[1])
	}
	if fs.Mounts[2].MountPoint != "/System/Volumes/Data" {
		t.Fatalf("macOS Data volume missing: %+v", fs.Mounts[2])
	}

	// 8. ip -o -4 addr show
	ipRaw := `1: lo    inet 127.0.0.1/8 scope host lo
2: eth0    inet 10.0.0.16/24 brd 10.0.0.255 scope global eth0
2: eth0    inet 10.0.0.17/24 scope global secondary eth0
`
	addrs := ParseIPv4Addresses(ipRaw)
	if addrs["eth0"] != "10.0.0.16" || addrs["lo"] != "127.0.0.1" {
		t.Fatalf("addrs = %+v", addrs)
	}

	// 9. nvidia-smi -q -x XML
	xmlRaw := `<?xml version="1.0" ?><nvidia_smi_log><cuda_version>12.4</cuda_version><gpu id="00000000:01:00.0"><product_name>NVIDIA RTX 4090</product_name><uuid>GPU-1234-5678</uuid><vbios_version>95.02.3C.00.01</vbios_version><fan_speed>35 %</fan_speed><fb_memory_usage><total>24564 MiB</total><used>8192 MiB</used><free>16372 MiB</free></fb_memory_usage><utilization><gpu_util>72 %</gpu_util><memory_util>44 %</memory_util><encoder_util>5 %</encoder_util><decoder_util>10 %</decoder_util></utilization></gpu></nvidia_smi_log>`
	gpu, err := ParseNvidiaSMIXML(xmlRaw)
	if err != nil {
		t.Fatalf("ParseNvidiaSMIXML: %v", err)
	}
	if gpu.CUDAVersion != "12.4" || len(gpu.Units) != 1 || gpu.Units[0].Name != "NVIDIA RTX 4090" || gpu.Units[0].Memory.Used != 8192 || gpu.Units[0].Utilization.GPUUtil != 72 {
		t.Fatalf("gpu = %+v", gpu)
	}
	if _, err := ParseNvidiaSMIXML("no nvidia gpu available"); err == nil {
		t.Fatal("expected error when no nvidia gpu available")
	}
}

func TestDarwinParsersFixtures(t *testing.T) {
	topRaw := `Processes: 410 total, 3 running, 407 sleeping, 2100 threads
Load Avg: 1.10, 1.20, 1.30
CPU usage: 10.0% user, 5.0% sys, 85.0% idle
Processes: 415 total, 5 running, 410 sleeping, 2150 threads
Load Avg: 2.50, 2.10, 1.95
CPU usage: 22.5% user, 12.5% sys, 65.0% idle
`
	cpu, ok := ParseDarwinCPU(topRaw)
	if !ok || !almostEqual(float64(cpu.SumUser), 22.5, 0.01) || !almostEqual(float64(cpu.SumSystem), 12.5, 0.01) || !almostEqual(float64(cpu.SumUsed), 35.0, 0.01) {
		t.Fatalf("Darwin CPU = (%+v, %v)", cpu, ok)
	}
	l1, l5, l15, run, tot, ok := ParseDarwinTopLoad(topRaw)
	if !ok || !almostEqual(float64(l1), 2.50, 0.01) || !almostEqual(float64(l5), 2.10, 0.01) || !almostEqual(float64(l15), 1.95, 0.01) || run != 5 || tot != 415 {
		t.Fatalf("Darwin load = (%v,%v,%v,%d/%d,%v)", l1, l5, l15, run, tot, ok)
	}

	if up := ParseDarwinUptime("1700010000\n{ sec = 1700000000, usec = 123456 } Thu Nov 14 22:13:20 2023\n"); up != 10000 {
		t.Fatalf("Darwin uptime = %v, want 10000", up)
	}

	swVers := "ProductName:\t\tmacOS\nProductVersion:\t\t15.2\nBuildVersion:\t\t24C101\n"
	if rel := ParseDarwinReleaseName(swVers); rel != "macOS 15.2" {
		t.Fatalf("Darwin release = %q", rel)
	}

	// 16 GiB RAM (16777216 KiB), 16 KiB page size -> 100000 free + 20000 spec = 120000 freePages (1920000 KiB),
	// 220000 file-backed - 20000 spec = 200000 cachedPages (3200000 KiB).
	memRaw := `hw.memsize: 17179869184
hw.pagesize: 16384
vm.swapusage: total = 2048.00M  used = 512.00M  free = 1536.00M  (encrypted)
Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                              100000.
Pages speculative:                        20000.
File-backed pages:                       220000.
`
	dmem := ParseDarwinMemory(memRaw)
	if dmem.MemTotal != 16777216 || dmem.MemFree != 1920000 || dmem.MemCached != 3200000 || dmem.PhyUsed != (16777216-1920000-3200000) || dmem.SwapTotal != 2048*1024 || dmem.SwapUsed != 512*1024 {
		t.Fatalf("Darwin memory = %+v", dmem)
	}

	netBefore := `Name  Mtu   Network       Address            Ipkts Ierrs     Ibytes    Opkts Oerrs     Obytes  Coll
en0   1500  <Link#11>     aa:bb:cc:dd:ee:ff    100     0      10000      200     0      20000     0
en0   1500  192.168.1     192.168.1.5          100     0      10000      200     0      20000     0
en1*  1500  <Link#12>     11:22:33:44:55:66      0     0          0        0     0          0     0
`
	netAfter := `Name  Mtu   Network       Address            Ipkts Ierrs     Ibytes    Opkts Oerrs     Obytes  Coll
en0   1500  <Link#11>     aa:bb:cc:dd:ee:ff    150     0      25000      260     0      50000     0
en1*  1500  <Link#12>     11:22:33:44:55:66      0     0          0        0     0          0     0
`
	dnet, ok := ParseDarwinNetstat(netBefore, netAfter, 1.0)
	if !ok || len(dnet.Interfaces) != 2 || dnet.Interfaces[0].Device != "en0" || dnet.Interfaces[0].RxBytesPerSec != 15000 || dnet.Interfaces[0].TxBytesPerSec != 30000 || dnet.Interfaces[1].Device != "en1" {
		t.Fatalf("Darwin netstat = (%+v, %v)", dnet, ok)
	}
}

func TestProcessesAndContainersAndCommandBuilders(t *testing.T) {
	ps6 := `  101 root      45.2  3.1 204800 /usr/bin/python3 -m http.server 8000
  202 postgres   1.5  8.4 512000 postgres: main process
`
	procs := ParseProcesses(ps6)
	if len(procs) != 2 || procs[0].PID != 101 || procs[0].User != "root" || procs[0].CPU != 45.2 || procs[0].RSSKiB != 204800 || procs[0].Command != "/usr/bin/python3 -m http.server 8000" {
		t.Fatalf("ParseProcesses 6-col = %+v", procs)
	}

	ps4 := "  303 12.0 10240 /bin/sleep 60\n"
	procs4 := ParseProcesses(ps4)
	if len(procs4) != 1 || procs4[0].PID != 303 || procs4[0].RSSKiB != 10240 || procs4[0].Command != "/bin/sleep 60" {
		t.Fatalf("ParseProcesses 4-col = %+v", procs4)
	}

	cmd, err := BuildKillCommand(101, "sigkill")
	if err != nil || cmd != "kill -KILL 101 2>&1" {
		t.Fatalf("BuildKillCommand = (%q, %v)", cmd, err)
	}
	if _, err := BuildKillCommand(0, "TERM"); err == nil {
		t.Fatal("expected error for pid 0")
	}
	if _, err := BuildKillCommand(101, "TERM; rm -rf /"); err == nil {
		t.Fatal("expected error for injected signal")
	}

	// Containers (docker + stats merge + sort running first, then CPU desc).
	cList := "TAMIO:RUNTIME:podman\n" +
		"aaa111\tdb\tpostgres:16\texited\tExited (0) 2 hours ago\n" +
		"bbb222\tapi\tmyapp:v1\trunning\tUp 3 days\n" +
		"ccc333\tworker\tmyapp:v1\trunning\tUp 3 days\n"
	cStats := "bbb222\t4.50%\t128MiB / 4GiB\t10MB / 2MB\t5MB / 1MB\n" +
		"ccc333\t22.10%\t256MiB / 4GiB\t50MB / 10MB\t12MB / 8MB\n"
	containers, rt, err := ParseContainers(cList, cStats)
	if err != nil || rt != "podman" || len(containers) != 3 {
		t.Fatalf("ParseContainers = (%+v, %q, %v)", containers, rt, err)
	}
	if containers[0].Name != "worker" || containers[0].CPU != "22.10%" || containers[1].Name != "api" || containers[2].Name != "db" {
		t.Fatalf("unexpected container sort/stats: %+v", containers)
	}

	if _, _, err := ParseContainers("TAMIO:NOCONTAINER\n", ""); !errors.Is(err, ErrNoContainerRuntime) {
		t.Fatalf("expected ErrNoContainerRuntime, got %v", err)
	}
	if _, _, err := ParseContainers("Got permission denied while trying to connect to the Docker daemon socket", ""); !errors.Is(err, ErrContainerPermissionDenied) {
		t.Fatalf("expected ErrContainerPermissionDenied, got %v", err)
	}

	actCmd, err := BuildContainerActionCommand("podman", "restart", "web_app-1")
	if err != nil || actCmd != "podman restart web_app-1 2>&1" {
		t.Fatalf("BuildContainerActionCommand = (%q, %v)", actCmd, err)
	}
	if _, err := BuildContainerActionCommand("docker", "restart", "web; id"); err == nil {
		t.Fatal("expected injection rejection in container name")
	}
	logsCmd, err := BuildContainerLogsCommand("docker", "api", 100, true)
	if err != nil || logsCmd != "docker logs -f --tail 100 api" {
		t.Fatalf("BuildContainerLogsCommand = (%q, %v)", logsCmd, err)
	}
}

type fakeRunner struct {
	mu      sync.Mutex
	scripts []string
	fn      func(cmd string) (string, string, int, error)
}

func (f *fakeRunner) RunCommand(_ context.Context, cmd string) (string, string, int, error) {
	f.mu.Lock()
	f.scripts = append(f.scripts, cmd)
	f.mu.Unlock()
	return f.fn(cmd)
}

func TestCollectorSummaryFullAndDeltaSampling(t *testing.T) {
	round := 0
	runner := &fakeRunner{
		fn: func(cmd string) (string, string, int, error) {
			if strings.Contains(cmd, "nvidia-smi") {
				return "no nvidia gpu available", "", 0, nil
			}
			round++
			if round == 1 {
				// First round (summary, unsampled -> includes cpu-a, net-a, hostname, os-release).
				if !strings.Contains(cmd, "<<<TAMIO-SECTION:cpu-a>>>") || !strings.Contains(cmd, "<<<TAMIO-SECTION:hostname>>>") {
					t.Errorf("round 1 summary script missing expected sections:\n%s", cmd)
				}
				if strings.Contains(cmd, "<<<TAMIO-SECTION:snmp>>>") {
					t.Errorf("summary scope must not include snmp section")
				}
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
					"<<<TAMIO-SECTION:os-release>>>", `PRETTY_NAME="Debian GNU/Linux 12"`,
				}, "\n"), "", 0, nil
			}
			// Second round (summary, sampled=true -> NO sleep, NO cpu-a, NO hostname!).
			if strings.Contains(cmd, "/bin/sleep 1") || strings.Contains(cmd, "<<<TAMIO-SECTION:hostname>>>") {
				t.Errorf("round 2 sampled script should skip sleep and cached static sections:\n%s", cmd)
			}
			return strings.Join([]string{
				"<<<TAMIO-SECTION:platform>>>", "Linux",
				"<<<TAMIO-SECTION:cpu-b>>>", "cpu  250 0 150 2600 0 0 0 0 0 0",
				"<<<TAMIO-SECTION:net-b>>>", "  eth0: 5500 5 0 0 0 0 0 0 11000 5 0 0 0 0 0 0",
				"<<<TAMIO-SECTION:mem>>>", "MemTotal: 1000 kB\nMemFree: 100 kB\nBuffers: 50 kB\nCached: 150 kB",
				"<<<TAMIO-SECTION:df>>>", "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 1048576 524288 524288 50% /",
				"<<<TAMIO-SECTION:uptime>>>", "3605.0 7210.0",
				"<<<TAMIO-SECTION:loadavg>>>", "0.60 0.45 0.35 2/102 510",
				"<<<TAMIO-SECTION:ncpu>>>", "4",
			}, "\n"), "", 0, nil
		},
	}

	col := NewCollector("m-1")
	s1, err := col.Collect(context.Background(), runner, domain.MonitorScopeSummary)
	if err != nil {
		t.Fatalf("round 1 Collect: %v", err)
	}
	if s1.System.Hostname != "prod-01" || s1.System.ReleaseName != "Debian GNU/Linux 12" || s1.CPUCount != 4 || !almostEqual(s1.Memory.UsedPercent(), 60.0, 0.01) {
		t.Fatalf("unexpected round 1 status: %+v", s1)
	}
	if len(s1.Network.Interfaces) != 1 || s1.Network.Interfaces[0].RxBytesPerSec != 1500 {
		t.Fatalf("unexpected round 1 network: %+v", s1.Network)
	}

	// Second round reuses cached hostname/release and computes delta against round 1 cpu-b/net-b.
	s2, err := col.Collect(context.Background(), runner, domain.MonitorScopeSummary)
	if err != nil {
		t.Fatalf("round 2 Collect: %v", err)
	}
	if s2.System.Hostname != "prod-01" || s2.System.ReleaseName != "Debian GNU/Linux 12" {
		t.Fatalf("round 2 lost cached static fields: %+v", s2.System)
	}
	if !almostEqual(float64(s2.Processor.Summary.SumUsed), 15.0, 0.01) {
		t.Fatalf("round 2 delta CPU = %v, want 15.0", s2.Processor.Summary.SumUsed)
	}
	if s2.Memory.UsedPercent() != 70.0 {
		t.Fatalf("round 2 memory = %v, want 70.0", s2.Memory.UsedPercent())
	}

	// Verify Reset clears cached static fields and triggers full rescan on Darwin too.
	col.Reset()
	darwinRunner := &fakeRunner{
		fn: func(cmd string) (string, string, int, error) {
			if strings.Contains(cmd, "nvidia-smi") {
				return "no nvidia gpu available", "", 0, nil
			}
			return strings.Join([]string{
				"<<<TAMIO-SECTION:platform>>>", "Darwin",
				"<<<TAMIO-SECTION:net-a>>>", "en0 1500 <Link#4> aa:bb 10 0 1000 10 0 2000 0",
				"<<<TAMIO-SECTION:darwin-top>>>", "Processes: 200 total, 2 running, 198 sleeping\nLoad Avg: 1.50, 1.25, 1.00\nCPU usage: 15.0% user, 10.0% sys, 75.0% idle",
				"<<<TAMIO-SECTION:net-b>>>", "en0 1500 <Link#4> aa:bb 20 0 6000 20 0 9000 0",
				"<<<TAMIO-SECTION:mem>>>", "hw.memsize: 8589934592\nhw.pagesize: 16384\nvm.swapusage: total = 1024.00M used = 256.00M free = 768.00M\nPages free: 50000.\nPages speculative: 10000.\nFile-backed pages: 60000.",
				"<<<TAMIO-SECTION:df>>>", "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/disk3s5 488245288 200000000 288245288 41% /System/Volumes/Data",
				"<<<TAMIO-SECTION:uptime>>>", "1700050000\n{ sec = 1700000000, usec = 0 }",
				"<<<TAMIO-SECTION:ncpu>>>", "10",
				"<<<TAMIO-SECTION:hostname>>>", "mac-studio",
				"<<<TAMIO-SECTION:os-release>>>", "ProductName: macOS\nProductVersion: 15.3",
			}, "\n"), "", 0, nil
		},
	}
	ds, err := col.Collect(context.Background(), darwinRunner, domain.MonitorScopeFull)
	if err != nil {
		t.Fatalf("Darwin full Collect: %v", err)
	}
	if ds.System.Hostname != "mac-studio" || ds.System.ReleaseName != "macOS 15.3" || ds.System.UptimeSec != 50000 || ds.CPUCount != 10 {
		t.Fatalf("unexpected Darwin status system: %+v (cpuCount=%d)", ds.System, ds.CPUCount)
	}
	if !almostEqual(float64(ds.Processor.Summary.SumUsed), 25.0, 0.01) || len(ds.Network.Interfaces) != 1 || ds.Network.Interfaces[0].RxBytesPerSec != 5000 {
		t.Fatalf("unexpected Darwin CPU/net: cpu=%+v net=%+v", ds.Processor, ds.Network)
	}

	// Verify FetchProcesses & FetchContainers helpers.
	procRunner := &fakeRunner{
		fn: func(cmd string) (string, string, int, error) {
			if cmd == ProcessesScript {
				return " 42 root 9.5 1.2 4096 /usr/sbin/sshd -D\n", "", 0, nil
			}
			if strings.Contains(cmd, "docker stats") {
				return "abc123\t3.20%\t64MiB / 2GiB\t1MB / 0B\t2MB / 1MB\n", "", 0, nil
			}
			return "TAMIO:RUNTIME:docker\nabc123\tnginx\tnginx:latest\trunning\tUp 1 day\n", "", 0, nil
		},
	}
	procs, err := FetchProcesses(context.Background(), procRunner)
	if err != nil || len(procs) != 1 || procs[0].PID != 42 {
		t.Fatalf("FetchProcesses = (%+v, %v)", procs, err)
	}
	ctrs, rt, err := FetchContainers(context.Background(), procRunner)
	if err != nil || rt != "docker" || len(ctrs) != 1 || ctrs[0].CPU != "3.20%" {
		t.Fatalf("FetchContainers = (%+v, %q, %v)", ctrs, rt, err)
	}
}
