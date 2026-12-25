package monitor

import (
	"encoding/xml"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
)

// ProcStatSample holds raw jiffy counters from one /proc/stat cpu* line.
type ProcStatSample struct {
	User    float64
	Nice    float64
	System  float64
	Idle    float64
	IOWait  float64
	IRQ     float64
	SoftIRQ float64
	Steal   float64
	Guest   float64
}

// ParseProcStat parses a /proc/stat payload into the aggregate "cpu" sample and
// per-core samples ("cpu0", "cpu1", ...).
func ParseProcStat(raw string) (summary *ProcStatSample, cores map[string]ProcStatSample) {
	cores = make(map[string]ProcStatSample)
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "cpu") {
			continue
		}
		fields := strings.Fields(trimmed)
		// /proc/stat cpu lines have at least 10 numeric fields (11 total including key);
		// older kernels may omit guest_nice (10 total) — handle >= 10 cleanly.
		if len(fields) < 10 {
			continue
		}
		parse := func(idx int) float64 {
			if idx >= len(fields) {
				return 0
			}
			v, err := strconv.ParseFloat(fields[idx], 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
				return 0
			}
			return v
		}
		sample := ProcStatSample{
			User:    parse(1),
			Nice:    parse(2),
			System:  parse(3),
			Idle:    parse(4),
			IOWait:  parse(5),
			IRQ:     parse(6),
			SoftIRQ: parse(7),
			Steal:   parse(8),
			Guest:   parse(9),
		}
		key := fields[0]
		if key == "cpu" {
			cp := sample
			summary = &cp
		} else {
			cores[key] = sample
		}
	}
	return summary, cores
}

// CalculateCPUPercent computes utilization percentages between two /proc/stat samples.
func CalculateCPUPercent(prev, curr ProcStatSample) domain.CorePercentInfo {
	clampDelta := func(a, b float64) float64 {
		d := b - a
		if d < 0 || math.IsNaN(d) || math.IsInf(d, 0) {
			return 0
		}
		return d
	}
	dUser := clampDelta(prev.User, curr.User)
	dNice := clampDelta(prev.Nice, curr.Nice)
	dSystem := clampDelta(prev.System, curr.System)
	dIdle := clampDelta(prev.Idle, curr.Idle)
	dIOWait := clampDelta(prev.IOWait, curr.IOWait)
	dIRQ := clampDelta(prev.IRQ, curr.IRQ)
	dSoftIRQ := clampDelta(prev.SoftIRQ, curr.SoftIRQ)
	dSteal := clampDelta(prev.Steal, curr.Steal)
	dGuest := clampDelta(prev.Guest, curr.Guest)

	total := dUser + dNice + dSystem + dIdle + dIOWait + dIRQ + dSoftIRQ + dSteal + dGuest
	if total <= 0 {
		return domain.CorePercentInfo{}
	}
	dUsed := dUser + dNice + dSystem + dIOWait
	pct := func(v float64) float32 {
		p := v / total * 100
		if p < 0 {
			return 0
		}
		if p > 100 {
			return 100
		}
		return float32(p)
	}
	return domain.CorePercentInfo{
		SumSystem: pct(dSystem),
		SumUser:   pct(dUser),
		SumIOWait: pct(dIOWait),
		SumNice:   pct(dNice),
		SumUsed:   pct(dUsed),
	}
}

// ParseProcessorLinux builds domain.ProcessorInfo from two /proc/stat samples.
func ParseProcessorLinux(statBefore, statAfter string) (domain.ProcessorInfo, bool) {
	prevSum, prevCores := ParseProcStat(statBefore)
	currSum, currCores := ParseProcStat(statAfter)
	if prevSum == nil || currSum == nil {
		return domain.ProcessorInfo{}, false
	}

	summary := CalculateCPUPercent(*prevSum, *currSum)
	keys := make([]string, 0, len(prevCores))
	for k := range prevCores {
		if _, ok := currCores[k]; ok {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) >= 4 && len(keys[j]) >= 4 {
			ai, errA := strconv.Atoi(keys[i][3:])
			aj, errB := strconv.Atoi(keys[j][3:])
			if errA == nil && errB == nil {
				return ai < aj
			}
		}
		return keys[i] < keys[j]
	})

	cores := make([]domain.CorePercentInfo, 0, len(keys))
	for _, k := range keys {
		c := CalculateCPUPercent(prevCores[k], currCores[k])
		c.Name = k
		cores = append(cores, c)
	}
	return domain.ProcessorInfo{
		Summary: summary,
		Cores:   cores,
	}, true
}

// ParseMeminfo parses /proc/meminfo lines with kB units into an uppercase-keyed map.
func ParseMeminfo(raw string) map[string]float64 {
	info := make(map[string]float64)
	for _, line := range strings.Split(raw, "\n") {
		if line == "" {
			continue
		}
		cleaned := strings.ReplaceAll(line, ":", "")
		fields := strings.Fields(cleaned)
		if len(fields) != 3 || !strings.EqualFold(fields[2], "kB") {
			continue
		}
		val, err := strconv.ParseFloat(fields[1], 64)
		if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
			continue
		}
		info[strings.ToUpper(fields[0])] = val
	}
	return info
}

// ParseMemoryLinux builds domain.MemoryInfo in KiB from /proc/meminfo.
func ParseMemoryLinux(raw string) domain.MemoryInfo {
	info := ParseMeminfo(raw)
	total := info["MEMTOTAL"]
	free := info["MEMFREE"]
	buffers := info["BUFFERS"]
	cached := info["CACHED"]
	swapTotal := info["SWAPTOTAL"]
	swapFree := info["SWAPFREE"]

	phyUsed := total - free - cached - buffers
	if phyUsed < 0 {
		phyUsed = 0
	}
	swapUsed := swapTotal - swapFree
	if swapUsed < 0 {
		swapUsed = 0
	}
	return domain.MemoryInfo{
		MemTotal:   total,
		MemFree:    free,
		MemBuffers: buffers,
		MemCached:  cached,
		SwapTotal:  swapTotal,
		SwapFree:   swapFree,
		PhyUsed:    phyUsed,
		SwapUsed:   swapUsed,
	}
}

// ParseUptimeLinux parses the first numeric field of /proc/uptime in seconds.
func ParseUptimeLinux(raw string) float64 {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}

// ParseLoadavgLinux parses /proc/loadavg ("0.27 0.34 0.39 2/916 23817").
func ParseLoadavgLinux(raw string) (load1, load5, load15 float32, running, total int, ok bool) {
	fields := strings.Fields(raw)
	if len(fields) != 5 {
		return 0, 0, 0, 0, 0, false
	}
	l1, err1 := strconv.ParseFloat(fields[0], 32)
	l5, err5 := strconv.ParseFloat(fields[1], 32)
	l15, err15 := strconv.ParseFloat(fields[2], 32)
	if err1 != nil || err5 != nil || err15 != nil ||
		math.IsInf(l1, 0) || math.IsInf(l5, 0) || math.IsInf(l15, 0) ||
		math.IsNaN(l1) || math.IsNaN(l5) || math.IsNaN(l15) {
		return 0, 0, 0, 0, 0, false
	}
	procParts := strings.Split(fields[3], "/")
	if len(procParts) != 2 {
		return 0, 0, 0, 0, 0, false
	}
	run, errR := strconv.Atoi(procParts[0])
	tot, errT := strconv.Atoi(procParts[1])
	if errR != nil || errT != nil {
		return 0, 0, 0, 0, 0, false
	}
	return float32(l1), float32(l5), float32(l15), run, tot, true
}

// ParseOSReleaseName extracts PRETTY_NAME (or NAME) from /etc/os-release.
func ParseOSReleaseName(raw string) string {
	var pretty, name string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			pretty = line[len("PRETTY_NAME="):]
			break
		}
		if strings.HasPrefix(line, "NAME=") {
			name = line[len("NAME="):]
		}
	}
	if pretty != "" {
		return stripSurroundingQuotes(pretty)
	}
	if name != "" {
		return stripSurroundingQuotes(name)
	}
	return "Generic Linux"
}

func stripSurroundingQuotes(s string) string {
	if len(s) > 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func perSecond(delta int64, intervalSec float64) int64 {
	if intervalSec <= 0 || intervalSec == 1 {
		return delta
	}
	return int64(math.Round(float64(delta) / intervalSec))
}

// ParseNetDevLinux builds domain.NetworkInfo from two /proc/net/dev samples.
func ParseNetDevLinux(before, after string, intervalSec float64) (domain.NetworkInfo, bool) {
	if before == "" || after == "" {
		return domain.NetworkInfo{}, false
	}
	type pair struct{ rx, tx int64 }
	parse := func(raw string) map[string]pair {
		out := make(map[string]pair)
		dups := make(map[string]bool)
		for _, line := range strings.Split(raw, "\n") {
			if !strings.Contains(line, ":") {
				continue
			}
			parts := strings.Split(line, ":")
			if len(parts) != 2 {
				continue
			}
			dev := strings.TrimSpace(parts[0])
			fields := strings.Fields(parts[1])
			if len(fields) < 10 {
				continue
			}
			rx, errRx := strconv.ParseInt(fields[0], 10, 64)
			tx, errTx := strconv.ParseInt(fields[8], 10, 64)
			if errRx != nil || errTx != nil {
				continue
			}
			if dups[dev] {
				continue
			}
			if _, exists := out[dev]; exists {
				delete(out, dev)
				dups[dev] = true
				continue
			}
			out[dev] = pair{rx: rx, tx: tx}
		}
		return out
	}

	prev := parse(before)
	curr := parse(after)
	var ifaces []domain.NetworkInterface
	for dev, p := range prev {
		c, ok := curr[dev]
		if !ok {
			continue
		}
		rxInc := c.rx - p.rx
		txInc := c.tx - p.tx
		if rxInc < 0 || txInc < 0 {
			continue
		}
		ifaces = append(ifaces, domain.NetworkInterface{
			Device:        dev,
			RxBytesPerSec: perSecond(rxInc, intervalSec),
			TxBytesPerSec: perSecond(txInc, intervalSec),
			RxBytesTotal:  c.rx,
			TxBytesTotal:  c.tx,
		})
	}
	sort.Slice(ifaces, func(i, j int) bool { return ifaces[i].Device < ifaces[j].Device })
	return domain.NetworkInfo{Interfaces: ifaces}, true
}

// ParseSNMPTCP parses TCP counters from /proc/net/snmp.
func ParseSNMPTCP(raw string) domain.TCPInfo {
	var tcpLines []string
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "Tcp:") {
			tcpLines = append(tcpLines, line)
		}
	}
	if len(tcpLines) < 2 {
		return domain.TCPInfo{}
	}
	names := strings.Fields(tcpLines[0])[1:]
	valFields := strings.Fields(tcpLines[1])[1:]
	table := make(map[string]int64, len(names))
	for i := 0; i < len(names) && i < len(valFields); i++ {
		if _, exists := table[names[i]]; exists {
			continue
		}
		v, _ := strconv.ParseInt(valFields[i], 10, 64)
		table[names[i]] = v
	}
	return domain.TCPInfo{
		ActiveOpens:           table["ActiveOpens"],
		PassiveOpens:          table["PassiveOpens"],
		AttemptFails:          table["AttemptFails"],
		OutSegments:           table["OutSegs"],
		RetransmittedSegments: table["RetransSegs"],
	}
}

type diskCounters struct {
	reads          int64
	sectorsRead    int64
	msReading      int64
	writes         int64
	sectorsWritten int64
	msWriting      int64
}

func parseDiskstatsRaw(raw string) map[string]diskCounters {
	out := make(map[string]diskCounters)
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 11 {
			continue
		}
		num := func(idx int) int64 {
			v, _ := strconv.ParseInt(fields[idx], 10, 64)
			return v
		}
		out[fields[2]] = diskCounters{
			reads:          num(3),
			sectorsRead:    num(5),
			msReading:      num(6),
			writes:         num(7),
			sectorsWritten: num(9),
			msWriting:      num(10),
		}
	}
	return out
}

func isWholeDisk(name string, all map[string]diskCounters) bool {
	for _, p := range []string{"loop", "ram", "zram", "fd", "sr"} {
		if strings.HasPrefix(name, p) {
			return false
		}
	}
	for other := range all {
		if other == name || !strings.HasPrefix(name, other) {
			continue
		}
		rest := name[len(other):]
		endsWithDigit := len(other) > 0 && other[len(other)-1] >= '0' && other[len(other)-1] <= '9'
		if endsWithDigit {
			// Devices ending in a digit (nvme0n1, mmcblk0, md0) name partitions with 'p<digits>'.
			// Without 'p', dm-10 / nvme0n10 / md10 are distinct whole devices, not partitions of dm-1 / nvme0n1 / md1.
			if strings.HasPrefix(rest, "p") {
				digits := rest[1:]
				if digits != "" && isAllDigits(digits) {
					return false
				}
			}
			continue
		}
		digits := rest
		if strings.HasPrefix(rest, "p") {
			digits = rest[1:]
		}
		if digits != "" && isAllDigits(digits) {
			return false
		}
	}
	return true
}

func isAllDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ParseDiskStatsLinux builds domain.DiskIOInfo from two /proc/diskstats samples.
func ParseDiskStatsLinux(before, after string, intervalSec float64) domain.DiskIOInfo {
	if before == "" || after == "" {
		return domain.DiskIOInfo{}
	}
	prev := parseDiskstatsRaw(before)
	curr := parseDiskstatsRaw(after)
	var devices []domain.DiskIODevice
	for name, now := range curr {
		if !isWholeDisk(name, curr) {
			continue
		}
		then, ok := prev[name]
		if !ok || now.reads+now.writes <= 0 {
			continue
		}
		reads := max(int64(0), now.reads-then.reads)
		writes := max(int64(0), now.writes-then.writes)
		var readWait, writeWait float64
		if reads > 0 {
			readWait = float64(max(int64(0), now.msReading-then.msReading)) / float64(reads)
		}
		if writes > 0 {
			writeWait = float64(max(int64(0), now.msWriting-then.msWriting)) / float64(writes)
		}
		devices = append(devices, domain.DiskIODevice{
			Name:             name,
			ReadBytesPerSec:  perSecond(max(int64(0), now.sectorsRead-then.sectorsRead)*512, intervalSec),
			WriteBytesPerSec: perSecond(max(int64(0), now.sectorsWritten-then.sectorsWritten)*512, intervalSec),
			ReadOpsPerSec:    perSecond(reads, intervalSec),
			WriteOpsPerSec:   perSecond(writes, intervalSec),
			ReadBytesTotal:   now.sectorsRead * 512,
			WriteBytesTotal:  now.sectorsWritten * 512,
			ReadWaitMs:       readWait,
			WriteWaitMs:      writeWait,
		})
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].Name < devices[j].Name })
	return domain.DiskIOInfo{Devices: devices}
}

var pseudoDevices = map[string]struct{}{
	"tmpfs": {}, "devtmpfs": {}, "udev": {}, "shm": {}, "overlay": {}, "none": {},
	"nsfs": {}, "cgroup": {}, "cgroup2": {}, "efivarfs": {}, "squashfs": {},
	"devfs": {}, "map auto_home": {}, "proc": {}, "sysfs": {}, "fusectl": {},
}

var systemMountPrefixes = []string{
	"/var/lib/docker/", "/var/lib/containerd/", "/var/lib/containers/", "/var/lib/kubelet/",
	"/run/", "/var/run/", "/snap/", "/var/snap/", "/sys/", "/proc/", "/dev/",
	"/System/Volumes/", "/private/var/", "/Library/Developer/CoreSimulator/",
}

// IsSystemMount reports whether a df row is pseudo/container/system clutter.
func IsSystemMount(device, mount string) bool {
	if mount == "/System/Volumes/Data" {
		return false
	}
	switch mount {
	case "/run", "/var/run", "/sys", "/proc", "/dev":
		return true
	}
	if _, ok := pseudoDevices[device]; ok || strings.HasPrefix(device, "/dev/loop") {
		return true
	}
	for _, seg := range strings.Split(mount, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	for _, prefix := range systemMountPrefixes {
		if strings.HasPrefix(mount, prefix) {
			return true
		}
	}
	return false
}

// FormatKilobytes formats a 1024-byte block count like `df -h` ("935M", "98G", "1.8T").
func FormatKilobytes(kilobytes int64) string {
	units := []string{"K", "M", "G", "T", "P"}
	val := float64(kilobytes)
	idx := 0
	for val >= 1024 && idx < len(units)-1 {
		val /= 1024
		idx++
	}
	if idx == 0 || val >= 10 {
		return fmt.Sprintf("%d%s", int64(math.Round(val)), units[idx])
	}
	return fmt.Sprintf("%.1f%s", val, units[idx])
}

// ParseDfPk parses POSIX `df -Pk` output into display-ready FileSystemInfo rows.
func ParseDfPk(raw string) domain.FileSystemInfo {
	lines := strings.Split(raw, "\n")
	if len(lines) <= 1 {
		return domain.FileSystemInfo{}
	}
	seenDev := make(map[string]struct{})
	var mounts []domain.FileSystemMount
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		size, errS := strconv.ParseInt(fields[1], 10, 64)
		used, errU := strconv.ParseInt(fields[2], 10, 64)
		free, errF := strconv.ParseInt(fields[3], 10, 64)
		if errS != nil || errU != nil || errF != nil {
			continue
		}
		if !strings.HasSuffix(fields[4], "%") {
			continue
		}
		pct, errP := strconv.ParseFloat(strings.TrimSuffix(fields[4], "%"), 32)
		if errP != nil || math.IsNaN(pct) || math.IsInf(pct, 0) {
			continue
		}
		mount := strings.Join(fields[5:], " ")
		if !strings.HasPrefix(mount, "/") || size <= 0 {
			continue
		}
		dev := fields[0]
		if IsSystemMount(dev, mount) {
			continue
		}
		if strings.HasPrefix(dev, "/dev/") {
			if _, exists := seenDev[dev]; exists {
				continue
			}
			seenDev[dev] = struct{}{}
		}
		mounts = append(mounts, domain.FileSystemMount{
			MountPoint: mount,
			Size:       FormatKilobytes(size),
			Used:       FormatKilobytes(used),
			Free:       FormatKilobytes(free),
			Percent:    float32(pct),
		})
	}
	return domain.FileSystemInfo{Mounts: mounts}
}

// ParseIPv4Addresses parses `ip -o -4 addr show` into device -> first IPv4 address.
func ParseIPv4Addresses(raw string) map[string]string {
	result := make(map[string]string)
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		inetIdx := -1
		for i, f := range fields {
			if f == "inet" {
				inetIdx = i
				break
			}
		}
		if inetIdx < 0 || inetIdx+1 >= len(fields) {
			continue
		}
		dev := strings.Trim(fields[1], ":")
		addr := strings.SplitN(fields[inetIdx+1], "/", 2)[0]
		if _, exists := result[dev]; !exists && addr != "" {
			result[dev] = addr
		}
	}
	return result
}

type nvidiaSMILogXML struct {
	XMLName     xml.Name        `xml:"nvidia_smi_log"`
	CUDAVersion string          `xml:"cuda_version"`
	GPUs        []nvidiaGPUUnit `xml:"gpu"`
}

type nvidiaGPUUnit struct {
	UUID         string `xml:"uuid"`
	ProductName  string `xml:"product_name"`
	VBIOSVersion string `xml:"vbios_version"`
	FanSpeed     string `xml:"fan_speed"`
	Temperature  string `xml:"temperature>gpu_temp"`
	FBMemory     struct {
		Total string `xml:"total"`
		Used  string `xml:"used"`
		Free  string `xml:"free"`
	} `xml:"fb_memory_usage"`
	Utilization struct {
		GPUUtil     string `xml:"gpu_util"`
		MemoryUtil  string `xml:"memory_util"`
		EncoderUtil string `xml:"encoder_util"`
		DecoderUtil string `xml:"decoder_util"`
	} `xml:"utilization"`
}

func gpuValue(s string, maxValue float32) (float32, bool) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(fields[0], "%"), 32)
	if err != nil || math.IsNaN(v) || v < 0 || v > float64(maxValue) {
		return 0, false
	}
	return float32(v), true
}

func (g nvidiaGPUUnit) unit() domain.GPUUnit {
	unit := domain.GPUUnit{
		UUID:         strings.TrimSpace(g.UUID),
		Name:         strings.TrimSpace(g.ProductName),
		VBIOSVersion: strings.TrimSpace(g.VBIOSVersion),
		FanSpeed:     strings.TrimSpace(g.FanSpeed),
	}
	if unit.FanSpeed == "N/A" || unit.FanSpeed == "[N/A]" {
		unit.FanSpeed = ""
	}
	if temp, ok := gpuValue(g.Temperature, 200); ok {
		unit.TemperatureC = &temp
	}
	total, okTotal := gpuValue(g.FBMemory.Total, math.MaxFloat32)
	used, okUsed := gpuValue(g.FBMemory.Used, total)
	unit.MemoryKnown = okTotal && total > 0 && okUsed
	unit.Memory.Total, unit.Memory.Used = total, used
	unit.Memory.Free, _ = gpuValue(g.FBMemory.Free, total)
	unit.Utilization.GPUUtil, unit.UtilizationKnown = gpuValue(g.Utilization.GPUUtil, 100)
	unit.Utilization.MemoryUtil, _ = gpuValue(g.Utilization.MemoryUtil, 100)
	unit.Utilization.EncoderUtil, _ = gpuValue(g.Utilization.EncoderUtil, 100)
	unit.Utilization.DecoderUtil, _ = gpuValue(g.Utilization.DecoderUtil, 100)
	return unit
}

// ParseNvidiaSMIXML parses `nvidia-smi -q -x` XML output into domain.GraphicsInfo.
func ParseNvidiaSMIXML(raw string) (*domain.GraphicsInfo, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.Contains(trimmed, "no nvidia gpu available") {
		return nil, fmt.Errorf("monitor: no nvidia gpu available")
	}
	var doc nvidiaSMILogXML
	if err := xml.Unmarshal([]byte(trimmed), &doc); err != nil {
		return nil, fmt.Errorf("monitor: parse nvidia-smi XML: %w", err)
	}
	units := make([]domain.GPUUnit, 0, len(doc.GPUs))
	for _, g := range doc.GPUs {
		units = append(units, g.unit())
	}
	return &domain.GraphicsInfo{
		CUDAVersion: strings.TrimSpace(doc.CUDAVersion),
		Units:       units,
	}, nil
}
