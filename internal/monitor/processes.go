package monitor

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

// ProcessesScript collects the top 100 processes sorted by CPU usage across
// both Linux and Darwin.
const ProcessesScript = `if [ "$(uname -s)" = Darwin ]; then ps -Ao pid=,user=,%cpu=,%mem=,rss=,command= -r | head -100; else ps -eo pid=,user=,pcpu=,pmem=,rss=,args= --sort=-pcpu | head -100; fi`

// ParseProcesses parses stdout from ProcessesScript (6-column format:
// pid user cpu mem rss command) or Tamio's compact 4-column format
// (pid cpu rss command).
func ParseProcesses(raw string) []domain.ProcessInfo {
	var out []domain.ProcessInfo
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if p, ok := parseProcessLine6(trimmed); ok {
			out = append(out, p)
			continue
		}
		if p, ok := parseProcessLine4(trimmed); ok {
			out = append(out, p)
		}
	}
	return out
}

func parseProcessLine6(line string) (domain.ProcessInfo, bool) {
	cols := splitNWhitespace(line, 6)
	if len(cols) != 6 {
		return domain.ProcessInfo{}, false
	}
	pid, errP := strconv.Atoi(cols[0])
	cpu, errC := strconv.ParseFloat(cols[2], 64)
	mem, errM := strconv.ParseFloat(cols[3], 64)
	rss, errR := strconv.ParseInt(cols[4], 10, 64)
	if errP != nil || errC != nil || errM != nil || errR != nil {
		return domain.ProcessInfo{}, false
	}
	return domain.ProcessInfo{
		PID:     pid,
		User:    cols[1],
		CPU:     cpu,
		Memory:  mem,
		RSSKiB:  rss,
		Command: cols[5],
	}, true
}

func parseProcessLine4(line string) (domain.ProcessInfo, bool) {
	cols := splitNWhitespace(line, 4)
	if len(cols) != 4 {
		return domain.ProcessInfo{}, false
	}
	pid, errP := strconv.Atoi(cols[0])
	cpu, errC := strconv.ParseFloat(cols[1], 64)
	rss, errR := strconv.ParseInt(cols[2], 10, 64)
	if errP != nil || errC != nil || errR != nil {
		return domain.ProcessInfo{}, false
	}
	return domain.ProcessInfo{
		PID:     pid,
		CPU:     cpu,
		RSSKiB:  rss,
		Command: cols[3],
	}, true
}

// splitNWhitespace splits line on runs of ASCII spaces/tabs into at most n parts,
// preserving all whitespace inside the final part.
func splitNWhitespace(s string, n int) []string {
	if n <= 0 {
		return nil
	}
	out := make([]string, 0, n)
	i := 0
	for len(out) < n-1 {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			return out
		}
		start := i
		for i < len(s) && s[i] != ' ' && s[i] != '\t' {
			i++
		}
		out = append(out, s[start:i])
	}
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i < len(s) {
		out = append(out, s[i:])
	}
	return out
}

var allowedKillSignals = map[string]struct{}{
	"HUP":  {},
	"INT":  {},
	"QUIT": {},
	"KILL": {},
	"TERM": {},
	"USR1": {},
	"USR2": {},
	"STOP": {},
	"CONT": {},
}

// BuildKillCommand constructs a safe remote kill command for pid and signal
// (defaults to TERM when signal is empty). Rejects invalid PIDs or signals
// fail-fast to prevent command injection.
func BuildKillCommand(pid int, signal string) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("monitor: invalid pid %d", pid)
	}
	sig := strings.ToUpper(strings.TrimSpace(signal))
	if sig == "" {
		sig = "TERM"
	}
	sig = strings.TrimPrefix(sig, "SIG")
	if _, ok := allowedKillSignals[sig]; !ok {
		if sig == "" || !isAllDigits(sig) {
			return "", fmt.Errorf("monitor: unsupported kill signal %q", signal)
		}
		n, err := strconv.Atoi(sig)
		if err != nil || n < 1 || n > 64 {
			return "", fmt.Errorf("monitor: unsupported kill signal %q", signal)
		}
		sig = strconv.Itoa(n)
	}
	return fmt.Sprintf("kill -%s %d 2>&1", sig, pid), nil
}
