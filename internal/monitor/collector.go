package monitor

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

// CommandRunner executes a command over SSH (satisfied directly by *ssh.Client).
type CommandRunner interface {
	RunCommand(ctx context.Context, cmd string) (stdout, stderr string, exitCode int, err error)
}

type priorSample struct {
	scope domain.MonitorScope
	cpu   string
	net   string
	disk  string
	at    time.Time
}

// Collector gathers live host telemetry over SSH using Tamio's compound
// <<<TAMIO-SECTION:...>>> protocol, caching per-connection static fields and
// previous counter samples for zero-sleep delta rates on subsequent polls.
type Collector struct {
	machineID string

	collectMu   sync.Mutex
	mu          sync.Mutex
	hostname    string
	releaseName string
	prev        *priorSample
}

// NewCollector creates a stateful monitor collector for a host.
func NewCollector(machineID string) *Collector {
	return &Collector{machineID: machineID}
}

// Reset clears cached static host info and previous delta samples (call on reconnect).
func (c *Collector) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hostname = ""
	c.releaseName = ""
	c.prev = nil
}

// Collect runs one monitoring round at scope (summary or full) and returns a
// populated domain.ServerStatusInfo.
func (c *Collector) Collect(ctx context.Context, runner CommandRunner, scope domain.MonitorScope) (domain.ServerStatusInfo, error) {
	if runner == nil {
		return domain.ServerStatusInfo{}, fmt.Errorf("monitor: command runner must not be nil")
	}
	if scope == "" {
		scope = domain.MonitorScopeFull
	}
	if scope != domain.MonitorScopeSummary && scope != domain.MonitorScopeFull {
		return domain.ServerStatusInfo{}, fmt.Errorf("monitor: invalid scope %q", scope)
	}

	c.collectMu.Lock()
	defer c.collectMu.Unlock()

	c.mu.Lock()
	includeStatic := c.hostname == "" || c.releaseName == ""
	prev := c.prev
	c.mu.Unlock()

	sampled := prev != nil && (prev.scope == domain.MonitorScopeFull || scope == domain.MonitorScopeSummary)
	script := MonitorScript(includeStatic, scope, sampled)

	var (
		mainOut    string
		mainErr    error
		readAt     time.Time
		graphics   *domain.GraphicsInfo
		wg         sync.WaitGroup
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		var stdout string
		stdout, _, _, mainErr = runner.RunCommand(ctx, script)
		mainOut = stdout
		readAt = time.Now().UTC()
	}()

	if scope == domain.MonitorScopeFull {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Optional GPU probe: absence of nvidia-smi leaves Graphics nil without
			// aborting core telemetry.
			out, _, _, err := runner.RunCommand(ctx, GraphicsScript)
			if err != nil {
				return
			}
			if g, parseErr := ParseNvidiaSMIXML(out); parseErr == nil {
				graphics = g
			}
		}()
	}

	wg.Wait()

	if mainErr != nil {
		return domain.ServerStatusInfo{}, fmt.Errorf("monitor: execute compound script: %w", mainErr)
	}

	sections := SplitMonitorSections(mainOut)
	if _, hasMem := sections["mem"]; !hasMem {
		if _, hasUp := sections["uptime"]; !hasUp {
			return domain.ServerStatusInfo{}, fmt.Errorf("monitor: incomplete response (missing mem and uptime sections)")
		}
	}

	isDarwin := strings.TrimSpace(sections["platform"]) == "Darwin"

	interval := 1.0
	if sampled && prev != nil {
		sections["cpu-a"] = prev.cpu
		sections["net-a"] = prev.net
		sections["disk-a"] = prev.disk
		interval = math.Max(0.5, readAt.Sub(prev.at).Seconds())
	}

	c.mu.Lock()
	c.prev = &priorSample{
		scope: scope,
		cpu:   sections["cpu-b"],
		net:   sections["net-b"],
		disk:  sections["disk-b"],
		at:    readAt,
	}
	if includeStatic {
		if h := strings.TrimSpace(strings.ReplaceAll(sections["hostname"], "\n", "")); h != "" {
			c.hostname = h
		}
		if rel := strings.TrimSpace(sections["os-release"]); rel != "" {
			if isDarwin {
				c.releaseName = ParseDarwinReleaseName(rel)
			} else {
				c.releaseName = ParseOSReleaseName(rel)
			}
		}
	}
	hostname := c.hostname
	releaseName := c.releaseName
	c.mu.Unlock()

	var (
		processor domain.ProcessorInfo
		network   domain.NetworkInfo
		memory    domain.MemoryInfo
		diskIO    domain.DiskIOInfo
		tcp       domain.TCPInfo
		addresses map[string]string
		uptime    float64
		load1     float32
		load5     float32
		load15    float32
		runProcs  int
		totProcs  int
	)

	if isDarwin {
		if summary, ok := ParseDarwinCPU(sections["darwin-top"]); ok {
			processor = domain.ProcessorInfo{Summary: summary}
		}
		if netInfo, ok := ParseDarwinNetstat(sections["net-a"], sections["net-b"], interval); ok {
			network = netInfo
		}
		memory = ParseDarwinMemory(sections["mem"])
		load1, load5, load15, runProcs, totProcs, _ = ParseDarwinTopLoad(sections["darwin-top"])
		uptime = ParseDarwinUptime(sections["uptime"])
	} else {
		if procInfo, ok := ParseProcessorLinux(sections["cpu-a"], sections["cpu-b"]); ok {
			processor = procInfo
		}
		if netInfo, ok := ParseNetDevLinux(sections["net-a"], sections["net-b"], interval); ok {
			network = netInfo
		}
		memory = ParseMemoryLinux(sections["mem"])
		load1, load5, load15, runProcs, totProcs, _ = ParseLoadavgLinux(sections["loadavg"])
		uptime = ParseUptimeLinux(sections["uptime"])
		if scope == domain.MonitorScopeFull {
			diskIO = ParseDiskStatsLinux(sections["disk-a"], sections["disk-b"], interval)
			tcp = ParseSNMPTCP(sections["snmp"])
			addresses = ParseIPv4Addresses(sections["addr"])
		}
	}

	cpuCount, _ := strconv.Atoi(strings.TrimSpace(sections["ncpu"]))
	fsInfo := ParseDfPk(sections["df"])

	return domain.ServerStatusInfo{
		MachineID:   c.machineID,
		Scope:       scope,
		CollectedAt: readAt,
		Processor:   processor,
		Memory:      memory,
		FileSystem:  fsInfo,
		Network:     network,
		DiskIO:      diskIO,
		TCP:         tcp,
		System: domain.SystemInfo{
			ReleaseName:  releaseName,
			UptimeSec:    uptime,
			Hostname:     hostname,
			RunningProcs: runProcs,
			TotalProcs:   totProcs,
			Load1:        load1,
			Load5:        load5,
			Load15:       load15,
		},
		CPUCount:  cpuCount,
		Addresses: addresses,
		Graphics:  graphics,
	}, nil
}

// FetchProcesses runs ProcessesScript over SSH and parses the resulting process list.
func FetchProcesses(ctx context.Context, runner CommandRunner) ([]domain.ProcessInfo, error) {
	if runner == nil {
		return nil, fmt.Errorf("monitor: command runner must not be nil")
	}
	out, _, _, err := runner.RunCommand(ctx, ProcessesScript)
	if err != nil {
		return nil, fmt.Errorf("monitor: fetch processes: %w", err)
	}
	return ParseProcesses(out), nil
}

// FetchContainers queries Docker or Podman containers and (when any are running)
// fetches live CPU/Mem/BlockIO/NetIO stats.
func FetchContainers(ctx context.Context, runner CommandRunner) ([]domain.ContainerInfo, string, error) {
	if runner == nil {
		return nil, "", fmt.Errorf("monitor: command runner must not be nil")
	}
	psOut, _, _, err := runner.RunCommand(ctx, ContainersListScript)
	if err != nil {
		return nil, "", fmt.Errorf("monitor: list containers: %w", err)
	}
	list, rt, err := ParseContainers(psOut, "")
	if err != nil {
		return nil, rt, err
	}
	hasRunning := false
	for _, c := range list {
		if c.Running() {
			hasRunning = true
			break
		}
	}
	if !hasRunning {
		return list, rt, nil
	}
	statsCmd, err := ContainersStatsScript(rt)
	if err != nil {
		return list, rt, nil
	}
	statsOut, _, _, statsErr := runner.RunCommand(ctx, statsCmd)
	if statsErr != nil {
		// Return container list even if stats timed out or failed transiently.
		return list, rt, nil
	}
	return ParseContainers(psOut, statsOut)
}
