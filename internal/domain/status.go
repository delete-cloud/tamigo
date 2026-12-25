package domain

import "time"

// MonitorScope controls how much telemetry a monitoring probe collects.
type MonitorScope string

const (
	MonitorScopeSummary MonitorScope = "summary"
	MonitorScopeFull    MonitorScope = "full"
)

// ServerStatusInfo aggregates live host telemetry for fleet cards and the Server Inspector.
type ServerStatusInfo struct {
	MachineID   string            `json:"machineId,omitempty"`
	Scope       MonitorScope      `json:"scope"`
	CollectedAt time.Time         `json:"collectedAt"`
	Processor   ProcessorInfo     `json:"processor"`
	Memory      MemoryInfo        `json:"memory"`
	FileSystem  FileSystemInfo    `json:"fileSystem"`
	Network     NetworkInfo       `json:"network"`
	DiskIO      DiskIOInfo        `json:"diskIO"`
	TCP         TCPInfo           `json:"tcp"`
	System      SystemInfo        `json:"system"`
	CPUCount    int               `json:"cpuCount"`
	Addresses   map[string]string `json:"addresses,omitempty"`
	Graphics    *GraphicsInfo     `json:"graphics,omitempty"`
	Workloads   []Workload        `json:"workloads,omitempty"`
	Processes   []ProcessInfo     `json:"processes,omitempty"`
	Containers  []ContainerInfo   `json:"containers,omitempty"`
}

// ProcessorInfo holds aggregate and per-core CPU percentages.
type ProcessorInfo struct {
	Summary CorePercentInfo   `json:"summary"`
	Cores   []CorePercentInfo `json:"cores,omitempty"`
}

// CorePercentInfo holds CPU utilization percentages for one core or total.
type CorePercentInfo struct {
	Name      string  `json:"name"`
	SumSystem float32 `json:"sumSystem"`
	SumUser   float32 `json:"sumUser"`
	SumIOWait float32 `json:"sumIOWait"`
	SumNice   float32 `json:"sumNice"`
	SumUsed   float32 `json:"sumUsed"`
}

// MemoryInfo holds RAM and swap metrics in KiB (matching Linux /proc/meminfo & Tamio MemoryInfo).
type MemoryInfo struct {
	MemTotal   float64 `json:"memTotal"`
	MemFree    float64 `json:"memFree"`
	MemBuffers float64 `json:"memBuffers"`
	MemCached  float64 `json:"memCached"`
	SwapTotal  float64 `json:"swapTotal"`
	SwapFree   float64 `json:"swapFree"`
	PhyUsed    float64 `json:"phyUsed"`
	SwapUsed   float64 `json:"swapUsed"`
}

// UsedPercent returns physical memory usage in [0, 100], or 0 if MemTotal <= 0.
func (m MemoryInfo) UsedPercent() float64 {
	if m.MemTotal <= 0 {
		return 0
	}
	return (m.PhyUsed / m.MemTotal) * 100
}

// FileSystemInfo holds mounted filesystem utilization rows.
type FileSystemInfo struct {
	Mounts []FileSystemMount `json:"mounts,omitempty"`
}

// FileSystemMount represents one mounted volume from `df -Pk`.
type FileSystemMount struct {
	MountPoint string  `json:"mountPoint"`
	Size       string  `json:"size"`
	Used       string  `json:"used"`
	Free       string  `json:"free"`
	Percent    float32 `json:"percent"`
}

// NetworkInfo holds per-interface bandwidth rates and cumulative byte totals.
type NetworkInfo struct {
	Interfaces []NetworkInterface `json:"interfaces,omitempty"`
}

// NetworkInterface represents one network device's traffic metrics.
type NetworkInterface struct {
	Device        string `json:"device"`
	RxBytesPerSec int64  `json:"rxBytesPerSec"`
	TxBytesPerSec int64  `json:"txBytesPerSec"`
	RxBytesTotal  int64  `json:"rxBytesTotal"`
	TxBytesTotal  int64  `json:"txBytesTotal"`
}

// DiskIOInfo holds per-block-device I/O throughput and latency (Linux).
type DiskIOInfo struct {
	Devices []DiskIODevice `json:"devices,omitempty"`
}

// TotalReadBytesPerSec sums read throughput across all devices.
func (d DiskIOInfo) TotalReadBytesPerSec() int64 {
	var total int64
	for _, dev := range d.Devices {
		total += dev.ReadBytesPerSec
	}
	return total
}

// TotalWriteBytesPerSec sums write throughput across all devices.
func (d DiskIOInfo) TotalWriteBytesPerSec() int64 {
	var total int64
	for _, dev := range d.Devices {
		total += dev.WriteBytesPerSec
	}
	return total
}

// DiskIODevice represents one block device's I/O metrics.
type DiskIODevice struct {
	Name             string  `json:"name"`
	ReadBytesPerSec  int64   `json:"readBytesPerSec"`
	WriteBytesPerSec int64   `json:"writeBytesPerSec"`
	ReadOpsPerSec    int64   `json:"readOpsPerSec"`
	WriteOpsPerSec   int64   `json:"writeOpsPerSec"`
	ReadBytesTotal   int64   `json:"readBytesTotal"`
	WriteBytesTotal  int64   `json:"writeBytesTotal"`
	ReadWaitMs       float64 `json:"readWaitMs"`
	WriteWaitMs      float64 `json:"writeWaitMs"`
}

// TCPInfo holds kernel TCP counters from /proc/net/snmp (Linux).
type TCPInfo struct {
	ActiveOpens           int64 `json:"activeOpens"`
	PassiveOpens          int64 `json:"passiveOpens"`
	AttemptFails          int64 `json:"attemptFails"`
	OutSegments           int64 `json:"outSegments"`
	RetransmittedSegments int64 `json:"retransmittedSegments"`
}

// RetransmitPercent computes the TCP retransmission ratio in [0, 100].
func (t TCPInfo) RetransmitPercent() float64 {
	if t.OutSegments <= 0 {
		return 0
	}
	return (float64(t.RetransmittedSegments) / float64(t.OutSegments)) * 100
}

// SystemInfo holds OS release, hostname, uptime, and load averages.
type SystemInfo struct {
	ReleaseName  string  `json:"releaseName"`
	UptimeSec    float64 `json:"uptimeSec"`
	Hostname     string  `json:"hostname"`
	RunningProcs int     `json:"runningProcs"`
	TotalProcs   int     `json:"totalProcs"`
	Load1        float32 `json:"load1"`
	Load5        float32 `json:"load5"`
	Load15       float32 `json:"load15"`
}

// GraphicsInfo holds NVIDIA telemetry with a timestamp independent of the host sample.
type GraphicsInfo struct {
	CollectedAt time.Time `json:"collectedAt"`
	Stale       bool      `json:"stale,omitempty"`
	CUDAVersion string    `json:"cudaVersion"`
	Units       []GPUUnit `json:"units,omitempty"`
}

// IsStale includes age so old, retained snapshots never imply a live measurement.
func (g *GraphicsInfo) IsStale(now time.Time) bool {
	return g == nil || g.Stale || g.CollectedAt.IsZero() || now.Sub(g.CollectedAt) > 45*time.Second
}

// GPUUnit holds metrics for a single GPU device.
type GPUUnit struct {
	TemperatureC     *float32       `json:"temperatureC,omitempty"`
	UtilizationKnown bool           `json:"utilizationKnown"`
	MemoryKnown      bool           `json:"memoryKnown"`
	UUID             string         `json:"uuid"`
	Name             string         `json:"name"`
	Memory           GPUMemory      `json:"memory"`
	VBIOSVersion     string         `json:"vbiosVersion"`
	FanSpeed         string         `json:"fanSpeed"`
	Utilization      GPUUtilization `json:"utilization"`
}

// GPUMemory holds GPU VRAM usage in MiB.
type GPUMemory struct {
	Total float32 `json:"total"`
	Used  float32 `json:"used"`
	Free  float32 `json:"free"`
}

// GPUUtilization holds GPU engine utilization percentages.
type GPUUtilization struct {
	GPUUtil     float32 `json:"gpuUtil"`
	MemoryUtil  float32 `json:"memoryUtil"`
	EncoderUtil float32 `json:"encoderUtil"`
	DecoderUtil float32 `json:"decoderUtil"`
}

// ProcessInfo represents one remote OS process row in the Server Inspector.
type ProcessInfo struct {
	PID     int     `json:"pid"`
	User    string  `json:"user"`
	CPU     float64 `json:"cpu"`
	Memory  float64 `json:"memory"`
	RSSKiB  int64   `json:"rssKiB"`
	Command string  `json:"command"`
}

// ContainerInfo represents one Docker/Podman container row in the Server Inspector.
type ContainerInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Image   string `json:"image,omitempty"`
	State   string `json:"state"`
	Status  string `json:"status"`
	CPU     string `json:"cpu,omitempty"`
	Memory  string `json:"memory,omitempty"`
	BlockIO string `json:"blockIO,omitempty"`
	NetIO   string `json:"netIO,omitempty"`
}

// Running reports whether the container is currently running.
func (c ContainerInfo) Running() bool {
	return c.State == "running"
}
