package monitor

import (
	"fmt"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
)

const (
	// SectionMarkerPrefix and SectionMarkerSuffix delimit each section in the
	// compound monitor script output, matching Tamio's ServerStatusInfo.swift.
	SectionMarkerPrefix = "<<<TAMIO-SECTION:"
	SectionMarkerSuffix = ">>>"

	// Prefer the host's existing cache. Never fall through to a live query if
	// that cache is malformed, stale or unreadable (especially on WSL).
	graphicsPrelude = `sh -c '
export LC_ALL=C
case "$HOME" in /*) ;; *) exit 0;; esac
base="$HOME/.config/tamigo"
if [ -e "$base/gpu-disabled" ]; then exit 0; fi
cache="$base/gpu.csv"
if [ -f "$cache" ]; then
    header=$(head -c 64 "$cache" | head -n 1) || exit 1
    if [ "$header" = "` + gpuHistoryHeader + `" ] || [ "$header" = "` + gpuHistoryHeader + `$(printf "\r")" ]; then
        printf "history\n"
        tail -c 16385 "$cache"
        exit $?
    fi
    modified=$(stat -L -c %Y "$cache" 2>/dev/null || stat -L -f %m "$cache" 2>/dev/null) || exit 1
    printf "cached %s\n" "$modified"
    head -c 16385 "$cache"
    exit $?
fi
if [ -e "$cache" ] || [ -L "$cache" ]; then exit 1; fi
cache="$base/gpu.json"
if [ -f "$cache" ]; then
    printf "snapshot\n"
    head -c 8193 "$cache"
    exit $?
fi
if [ -e "$cache" ] || [ -L "$cache" ]; then exit 1; fi
if [ ! -f "$base/gpu-live" ]; then
    if [ -n "$WSL_INTEROP$WSL_DISTRO_NAME" ] || [ -e /dev/dxg ] || [ -d /usr/lib/wsl ]; then exit 0; fi
    kernel=
    if [ -r /proc/sys/kernel/osrelease ]; then read -r kernel < /proc/sys/kernel/osrelease; fi
    case "$kernel" in *[Mm]icrosoft*|*[Ww][Ss][Ll]*) exit 0;; esac
fi
command -v nvidia-smi >/dev/null 2>&1 || exit 0
command -v timeout >/dev/null 2>&1 || exit 0
exec timeout -k 1 1 nvidia-smi `
	GraphicsScript        = graphicsPrelude + "-q -x'"
	graphicsSummaryScript = graphicsPrelude + "--query-gpu=uuid,name,utilization.gpu,memory.used,memory.total,temperature.gpu --format=csv,noheader,nounits'"
)

type scriptSection struct {
	name string
	cmd  string
}

// MonitorScript builds Tamio's single compound shell command that reads all
// metrics behind <<<TAMIO-SECTION:...>>> markers on both Linux and Darwin.
//
// When sampled is false (first round or scope widening from summary -> full),
// the script captures two samples separated by 1 second for CPU/net/disk rates.
// When sampled is true, it reads counters once and rates are computed against
// the previous round's sample.
func MonitorScript(includeStatic bool, scope domain.MonitorScope, sampled bool) string {
	const linux = `if [ "$TAMIO_KERNEL" != Darwin ]; then`
	const darwin = `if [ "$TAMIO_KERNEL" = Darwin ]; then`

	var cpu string
	if scope == domain.MonitorScopeSummary {
		cpu = linux + ` read -r TAMIO_LINE < /proc/stat; echo "$TAMIO_LINE"; fi`
	} else {
		cpu = linux + ` while read -r TAMIO_LINE; do case "$TAMIO_LINE" in cpu*) echo "$TAMIO_LINE";; esac; done < /proc/stat; fi`
	}
	net := darwin + ` /usr/sbin/netstat -ibn; else /bin/cat /proc/net/dev; fi`
	disk := linux + ` /bin/cat /proc/diskstats 2>/dev/null; fi`

	sections := []scriptSection{
		{name: "platform", cmd: `echo "$TAMIO_KERNEL"`},
	}
	if !sampled {
		sections = append(sections,
			scriptSection{name: "cpu-a", cmd: cpu},
			scriptSection{name: "net-a", cmd: net},
		)
		if scope == domain.MonitorScopeFull {
			sections = append(sections, scriptSection{name: "disk-a", cmd: disk})
		}
	}
	sections = append(sections,
		scriptSection{name: "darwin-top", cmd: darwin + ` /usr/bin/top -l 2 -n 0 -s 1; fi`},
	)
	if !sampled {
		sections = append(sections,
			scriptSection{name: "wait", cmd: linux + ` /bin/sleep 1; fi`},
		)
	}
	sections = append(sections, scriptSection{name: "cpu-b", cmd: cpu})
	if scope == domain.MonitorScopeFull {
		sections = append(sections, scriptSection{name: "disk-b", cmd: disk})
	}
	sections = append(sections,
		scriptSection{name: "net-b", cmd: net},
		scriptSection{name: "mem", cmd: darwin + ` /usr/sbin/sysctl hw.memsize hw.pagesize vm.swapusage; /usr/bin/vm_stat; else /bin/cat /proc/meminfo; fi`},
		scriptSection{name: "df", cmd: `/bin/df -Pk`},
		scriptSection{name: "uptime", cmd: darwin + ` /bin/date +%s; /usr/sbin/sysctl -n kern.boottime; else /bin/cat /proc/uptime; fi`},
		scriptSection{name: "loadavg", cmd: linux + ` /bin/cat /proc/loadavg; fi`},
		scriptSection{name: "ncpu", cmd: `getconf _NPROCESSORS_ONLN 2>/dev/null || /usr/sbin/sysctl -n hw.ncpu 2>/dev/null`},
	)
	if scope == domain.MonitorScopeFull {
		sections = append(sections,
			scriptSection{name: "snmp", cmd: linux + ` /bin/cat /proc/net/snmp 2>/dev/null; fi`},
			scriptSection{name: "addr", cmd: linux + ` ip -o -4 addr show 2>/dev/null; fi`},
		)
	}
	if includeStatic {
		sections = append(sections,
			scriptSection{name: "hostname", cmd: `/bin/hostname 2>/dev/null || hostname 2>/dev/null || echo "localhost"`},
			scriptSection{name: "os-release", cmd: `if [ "$TAMIO_KERNEL" = Darwin ]; then /usr/bin/sw_vers; else /bin/cat /etc/os-release; fi`},
		)
	}

	var b strings.Builder
	b.WriteString(`TAMIO_KERNEL="$(uname -s 2>/dev/null || /usr/bin/uname -s 2>/dev/null || /bin/uname -s 2>/dev/null)"`)
	for _, s := range sections {
		b.WriteByte('\n')
		fmt.Fprintf(&b, "echo '%s%s%s'\n%s", SectionMarkerPrefix, s.name, SectionMarkerSuffix, s.cmd)
	}
	return b.String()
}

// SplitMonitorSections splits the compound monitor script stdout into named
// sections. Only a full-line match on <<<TAMIO-SECTION:<name>>>> opens a section.
func SplitMonitorSections(raw string) map[string]string {
	sections := make(map[string]string)
	var current string
	hasCurrent := false

	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, SectionMarkerPrefix) && strings.HasSuffix(trimmed, SectionMarkerSuffix) {
			name := trimmed[len(SectionMarkerPrefix) : len(trimmed)-len(SectionMarkerSuffix)]
			current = name
			hasCurrent = true
			sections[current] = ""
			continue
		}
		if hasCurrent {
			sections[current] += line + "\n"
		}
	}
	return sections
}
