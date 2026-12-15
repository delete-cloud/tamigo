package monitor

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

func lastLineWithPrefix(raw, prefix string) (string, bool) {
	var found string
	ok := false
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, prefix) {
			found = trimmed
			ok = true
		}
	}
	return found, ok
}

// ParseDarwinCPU parses the final `CPU usage:` line from `top -l 2 -n 0 -s 1`.
func ParseDarwinCPU(raw string) (domain.CorePercentInfo, bool) {
	line, ok := lastLineWithPrefix(raw, "CPU usage:")
	if !ok {
		return domain.CorePercentInfo{}, false
	}
	body := line[len("CPU usage:"):]
	pct := make(map[string]float32)
	for _, part := range strings.Split(body, ",") {
		fields := strings.Fields(part)
		if len(fields) != 2 || !strings.HasSuffix(fields[0], "%") {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSuffix(fields[0], "%"), 32)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			continue
		}
		pct[fields[1]] = float32(v)
	}
	user, okU := pct["user"]
	sys, okS := pct["sys"]
	idle, okI := pct["idle"]
	if !okU || !okS || !okI {
		return domain.CorePercentInfo{}, false
	}
	used := float32(100) - idle
	if used < 0 {
		used = 0
	}
	return domain.CorePercentInfo{
		SumSystem: sys,
		SumUser:   user,
		SumUsed:   used,
	}, true
}

// ParseDarwinTopLoad parses the final `Load Avg:` and `Processes:` lines from macOS `top`.
func ParseDarwinTopLoad(raw string) (load1, load5, load15 float32, running, total int, ok bool) {
	loadLine, okL := lastLineWithPrefix(raw, "Load Avg:")
	procLine, okP := lastLineWithPrefix(raw, "Processes:")
	if !okL || !okP {
		return 0, 0, 0, 0, 0, false
	}
	loads := strings.Fields(loadLine[len("Load Avg:"):])
	procs := strings.Fields(procLine)
	if len(loads) != 3 || len(procs) < 5 {
		return 0, 0, 0, 0, 0, false
	}
	l1, e1 := strconv.ParseFloat(strings.Trim(loads[0], ","), 32)
	l5, e5 := strconv.ParseFloat(strings.Trim(loads[1], ","), 32)
	l15, e15 := strconv.ParseFloat(strings.Trim(loads[2], ","), 32)
	tot, eT := strconv.Atoi(procs[1])
	run, eR := strconv.Atoi(procs[3])
	if e1 != nil || e5 != nil || e15 != nil || eT != nil || eR != nil ||
		math.IsNaN(l1) || math.IsInf(l1, 0) ||
		math.IsNaN(l5) || math.IsInf(l5, 0) ||
		math.IsNaN(l15) || math.IsInf(l15, 0) {
		return 0, 0, 0, 0, 0, false
	}
	return float32(l1), float32(l5), float32(l15), run, tot, true
}

// ParseDarwinUptime parses `date +%s` followed by `sysctl -n kern.boottime`.
func ParseDarwinUptime(raw string) float64 {
	fields := strings.Fields(raw)
	if len(fields) < 4 {
		return 0
	}
	now, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	secIdx := -1
	for i, f := range fields {
		if f == "sec" {
			secIdx = i
			break
		}
	}
	if secIdx < 0 || secIdx+2 >= len(fields) || fields[secIdx+1] != "=" {
		return 0
	}
	boot, err := strconv.ParseFloat(strings.Trim(fields[secIdx+2], ","), 64)
	if err != nil {
		return 0
	}
	if now <= boot {
		return 0
	}
	return now - boot
}

// ParseDarwinReleaseName parses `sw_vers` output into "macOS <version>".
func ParseDarwinReleaseName(raw string) string {
	var productName, productVersion string
	for _, line := range strings.Split(raw, "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		val := strings.TrimSpace(parts[1])
		switch key {
		case "ProductName":
			productName = val
		case "ProductVersion":
			productVersion = val
		}
	}
	if productName != "" && productVersion != "" {
		return productName + " " + productVersion
	}
	if productName != "" {
		return productName
	}
	return "macOS"
}

func parseDarwinKilobytes(token string) float64 {
	text := strings.TrimSpace(token)
	if text == "" {
		return 0
	}
	scales := map[byte]float64{
		'K': 1,
		'k': 1,
		'M': 1024,
		'm': 1024,
		'G': 1048576,
		'g': 1048576,
		'T': 1073741824,
		't': 1073741824,
	}
	last := text[len(text)-1]
	if scale, ok := scales[last]; ok {
		v, err := strconv.ParseFloat(text[:len(text)-1], 64)
		if err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 {
			return v * scale
		}
	}
	v, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}

// ParseDarwinMemory parses `sysctl hw.memsize hw.pagesize vm.swapusage` + `vm_stat`
// into domain.MemoryInfo (all values in KiB).
func ParseDarwinMemory(raw string) domain.MemoryInfo {
	var total, pageSize, swapTotal, swapFree float64
	pages := make(map[string]float64)

	lines := strings.Split(raw, "\n")
	for _, line := range lines {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		val := strings.TrimSpace(parts[1])
		switch key {
		case "hw.memsize":
			if v, err := strconv.ParseFloat(val, 64); err == nil {
				total = v / 1024
			}
		case "hw.pagesize":
			if v, err := strconv.ParseFloat(val, 64); err == nil {
				pageSize = v
			}
		case "vm.swapusage":
			sf := strings.Fields(val)
			for i, tok := range sf {
				if tok == "total" && i+2 < len(sf) {
					swapTotal = parseDarwinKilobytes(sf[i+2])
				}
				if tok == "free" && i+2 < len(sf) {
					swapFree = parseDarwinKilobytes(sf[i+2])
				}
			}
		case "Pages free", "Pages speculative", "File-backed pages":
			if v, err := strconv.ParseFloat(strings.Trim(val, "."), 64); err == nil {
				pages[key] = v
			}
		}
	}

	if pageSize == 0 {
		for _, line := range lines {
			if strings.Contains(line, "page size of") {
				fields := strings.Fields(line)
				for i, f := range fields {
					if f == "of" && i+1 < len(fields) {
						if v, err := strconv.ParseFloat(fields[i+1], 64); err == nil {
							pageSize = v
						}
						break
					}
				}
				break
			}
		}
	}

	freePages := pages["Pages free"] + pages["Pages speculative"]
	cachedPages := math.Max(0, pages["File-backed pages"]-pages["Pages speculative"])
	kbPerPage := pageSize / 1024

	free := freePages * kbPerPage
	cached := cachedPages * kbPerPage
	phyUsed := math.Max(0, total-free-cached)
	swapUsed := math.Max(0, swapTotal-swapFree)

	return domain.MemoryInfo{
		MemTotal:   total,
		MemFree:    free,
		MemBuffers: 0,
		MemCached:  cached,
		SwapTotal:  swapTotal,
		SwapFree:   swapFree,
		PhyUsed:    phyUsed,
		SwapUsed:   swapUsed,
	}
}

func parseDarwinNetstatRaw(raw string) map[string][2]int64 {
	out := make(map[string][2]int64)
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 10 || !strings.HasPrefix(fields[2], "<Link#") {
			continue
		}
		rx, errRx := strconv.ParseInt(fields[len(fields)-5], 10, 64)
		tx, errTx := strconv.ParseInt(fields[len(fields)-2], 10, 64)
		if errRx != nil || errTx != nil {
			continue
		}
		dev := strings.TrimSuffix(fields[0], "*")
		out[dev] = [2]int64{rx, tx}
	}
	return out
}

// ParseDarwinNetstat builds domain.NetworkInfo from two `netstat -ibn` samples.
func ParseDarwinNetstat(before, after string, intervalSec float64) (domain.NetworkInfo, bool) {
	if before == "" || after == "" {
		return domain.NetworkInfo{}, false
	}
	prev := parseDarwinNetstatRaw(before)
	curr := parseDarwinNetstatRaw(after)
	var ifaces []domain.NetworkInterface
	for dev, p := range prev {
		c, ok := curr[dev]
		if !ok {
			continue
		}
		rxInc := c[0] - p[0]
		txInc := c[1] - p[1]
		if rxInc < 0 || txInc < 0 {
			continue
		}
		ifaces = append(ifaces, domain.NetworkInterface{
			Device:        dev,
			RxBytesPerSec: perSecond(rxInc, intervalSec),
			TxBytesPerSec: perSecond(txInc, intervalSec),
			RxBytesTotal:  c[0],
			TxBytesTotal:  c[1],
		})
	}
	sort.Slice(ifaces, func(i, j int) bool { return ifaces[i].Device < ifaces[j].Device })
	return domain.NetworkInfo{Interfaces: ifaces}, true
}
