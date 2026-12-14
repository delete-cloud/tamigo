package home

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/monitor"
)

// CountryFlag extracts a flag emoji from a Tamio-style server label (e.g. "JP Tokyo",
// "us-sjc-1", "SG-EDGE-1", "KR ICN ORACLE"), returning "" if no country code matches.
func CountryFlag(label string) string {
	trimmed := strings.TrimSpace(label)
	if trimmed == "" {
		return ""
	}
	// Split on non-letter boundaries and check the leading token first (then second token).
	tokens := strings.FieldsFunc(trimmed, func(r rune) bool {
		return !unicode.IsLetter(r)
	})
	if len(tokens) == 0 {
		return ""
	}
	limit := min(2, len(tokens))
	for _, tok := range tokens[:limit] {
		code := strings.ToUpper(tok)
		if code == "UK" {
			code = "GB"
		}
		if flag, ok := knownCountryFlags[code]; ok {
			return flag
		}
	}
	return ""
}

var knownCountryFlags = map[string]string{
	"AU": "🇦🇺",
	"BR": "🇧🇷",
	"CA": "🇨🇦",
	"CH": "🇨🇭",
	"CN": "🇨🇳",
	"DE": "🇩🇪",
	"ES": "🇪🇸",
	"FI": "🇫🇮",
	"FR": "🇫🇷",
	"GB": "🇬🇧",
	"HK": "🇭🇰",
	"ID": "🇮🇩",
	"IE": "🇮🇪",
	"IN": "🇮🇳",
	"IT": "🇮🇹",
	"JP": "🇯🇵",
	"KR": "🇰🇷",
	"MY": "🇲🇾",
	"NL": "🇳🇱",
	"NO": "🇳🇴",
	"NZ": "🇳🇿",
	"PL": "🇵🇱",
	"SE": "🇸🇪",
	"SG": "🇸🇬",
	"TW": "🇹🇼",
	"US": "🇺🇸",
	"VN": "🇻🇳",
}

// MachineDisplayTitle returns the flag-prefixed display label for a Machine.
func MachineDisplayTitle(m domain.Machine) string {
	label := strings.TrimSpace(m.Name)
	if label == "" {
		label = m.RemoteAddress
	}
	if flag := CountryFlag(label); flag != "" {
		return flag + " " + label
	}
	return label
}

// FormatOSBadge extracts a compact OS badge string from SystemInfo.ReleaseName.
func FormatOSBadge(releaseName string) string {
	name := strings.TrimSpace(releaseName)
	if name == "" {
		return ""
	}
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "ubuntu"):
		return compactRelease(name, "Ubuntu")
	case strings.Contains(lower, "debian"):
		return compactRelease(name, "Debian")
	case strings.Contains(lower, "macos") || strings.Contains(lower, "darwin"):
		return compactRelease(name, "macOS")
	case strings.Contains(lower, "arch"):
		return "Arch Linux"
	case strings.Contains(lower, "alpine"):
		return compactRelease(name, "Alpine")
	case strings.Contains(lower, "rocky"):
		return compactRelease(name, "Rocky")
	case strings.Contains(lower, "alma"):
		return compactRelease(name, "AlmaLinux")
	case strings.Contains(lower, "fedora"):
		return compactRelease(name, "Fedora")
	case strings.Contains(lower, "centos"):
		return compactRelease(name, "CentOS")
	case strings.Contains(lower, "nixos"):
		return "NixOS"
	default:
		if len(name) > 22 {
			return name[:22]
		}
		return name
	}
}

func compactRelease(raw, prefix string) string {
	fields := strings.Fields(raw)
	for _, f := range fields {
		if len(f) > 0 && f[0] >= '0' && f[0] <= '9' {
			cleaned := strings.Trim(f, "(),")
			return prefix + " " + cleaned
		}
	}
	return prefix
}

// FormatUptime formats seconds into a concise uptime string such as "up 41d 5h" or "up 3h 12m".
func FormatUptime(sec float64) string {
	if sec <= 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		return "—"
	}
	totalMin := int64(sec) / 60
	days := totalMin / (24 * 60)
	hours := (totalMin % (24 * 60)) / 60
	mins := totalMin % 60
	switch {
	case days > 0:
		return fmt.Sprintf("up %dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("up %dh %dm", hours, mins)
	default:
		return fmt.Sprintf("up %dm", mins)
	}
}

// FormatBytes formats a byte count into human-readable binary units.
func FormatBytes(b float64) string {
	if b <= 0 || math.IsNaN(b) || math.IsInf(b, 0) {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	val := b
	idx := 0
	for val >= 1024 && idx < len(units)-1 {
		val /= 1024
		idx++
	}
	if idx == 0 {
		return fmt.Sprintf("%.0f %s", val, units[idx])
	}
	return fmt.Sprintf("%.1f %s", val, units[idx])
}

// FormatKiB formats a KiB quantity (as reported in MemoryInfo / ProcessInfo) cleanly.
func FormatKiB(kib float64) string {
	return FormatBytes(kib * 1024)
}

// FormatRate formats bytes per second cleanly.
func FormatRate(bytesPerSec int64) string {
	if bytesPerSec <= 0 {
		return "0 B/s"
	}
	return FormatBytes(float64(bytesPerSec)) + "/s"
}

// PrimaryMount picks the root mount ("/") if present, otherwise the fullest non-system mount.
func PrimaryMount(fs domain.FileSystemInfo) (domain.FileSystemMount, bool) {
	if len(fs.Mounts) == 0 {
		return domain.FileSystemMount{}, false
	}
	for _, m := range fs.Mounts {
		if m.MountPoint == "/" {
			return m, true
		}
	}
	bestIdx := -1
	for i, m := range fs.Mounts {
		if monitor.IsSystemMount("", m.MountPoint) {
			continue
		}
		if bestIdx == -1 || m.Percent > fs.Mounts[bestIdx].Percent {
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		return fs.Mounts[bestIdx], true
	}
	return fs.Mounts[0], true
}

// IsVirtualInterface reports whether a network interface name is loopback or virtual.
func IsVirtualInterface(dev string) bool {
	d := strings.ToLower(strings.TrimSpace(dev))
	if d == "lo" || d == "lo0" {
		return true
	}
	for _, pref := range []string{"docker", "veth", "br-", "virbr", "utun", "tun", "wg", "tailscale", "awdl", "llw"} {
		if strings.HasPrefix(d, pref) {
			return true
		}
	}
	return false
}

// AggregateNetwork sums Rx/Tx rates and cumulative totals across physical interfaces
// (falling back to all interfaces when only virtual ones exist).
func AggregateNetwork(net domain.NetworkInfo) (rxRate, txRate, rxTotal, txTotal int64) {
	hasPhysical := false
	for _, iface := range net.Interfaces {
		if !IsVirtualInterface(iface.Device) {
			hasPhysical = true
			break
		}
	}
	for _, iface := range net.Interfaces {
		if hasPhysical && IsVirtualInterface(iface.Device) {
			continue
		}
		rxRate += iface.RxBytesPerSec
		txRate += iface.TxBytesPerSec
		rxTotal += iface.RxBytesTotal
		txTotal += iface.TxBytesTotal
	}
	return rxRate, txRate, rxTotal, txTotal
}

// MachineGroups returns sorted unique non-empty group names across machines.
func MachineGroups(machines []domain.Machine) []string {
	seen := make(map[string]struct{})
	groups := make([]string, 0)
	for _, m := range machines {
		g := strings.TrimSpace(m.Group)
		if g == "" {
			continue
		}
		if _, ok := seen[g]; !ok {
			seen[g] = struct{}{}
			groups = append(groups, g)
		}
	}
	slices.Sort(groups)
	return groups
}

// FilterMachines filters machines by group ("" matches all) and search query.
func FilterMachines(machines []domain.Machine, groupFilter, query string) []domain.Machine {
	g := strings.TrimSpace(groupFilter)
	q := strings.TrimSpace(query)
	out := make([]domain.Machine, 0, len(machines))
	for _, m := range machines {
		if g != "" && !strings.EqualFold(strings.TrimSpace(m.Group), g) {
			continue
		}
		if q != "" && !m.MatchesSearch(q) {
			continue
		}
		out = append(out, m)
	}
	return out
}
