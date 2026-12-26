package home

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/monitor"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
)

// CountryFlag extracts a flag emoji from a Tamio-style server label (e.g. "JP Tokyo",
// "us-sjc-1", "SG-EDGE-1", "KR ICN ORACLE"), returning "" if no country code matches.
func CountryFlag(label string) string {
	return theme.Flag(label)
}

// MachineBaseName returns the display name for a Machine without a flag prefix.
func MachineBaseName(m domain.Machine) string {
	if label := strings.TrimSpace(m.Name); label != "" {
		return label
	}
	return strings.TrimSpace(m.RemoteAddress)
}

// MachineDisplayTitle returns the flag-prefixed display label for a Machine.
func MachineDisplayTitle(m domain.Machine) string {
	label := MachineBaseName(m)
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
	case strings.Contains(lower, "freebsd"):
		return compactRelease(name, "FreeBSD")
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

// FormatDuration formats seconds into a compact duration like "41d 5h" or "3h 12m".
func FormatDuration(sec float64) string {
	if sec <= 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		return "—"
	}
	totalMin := int64(sec) / 60
	days := totalMin / (24 * 60)
	hours := (totalMin % (24 * 60)) / 60
	mins := totalMin % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, mins)
	default:
		return fmt.Sprintf("%dm", mins)
	}
}

// FormatUptime formats seconds into a concise uptime string such as "up 41d 5h" or "up 3h 12m".
func FormatUptime(sec float64) string {
	d := FormatDuration(sec)
	if d == "—" {
		return d
	}
	return "up " + d
}

// FormatBytesParts splits a byte count into numeric string and binary unit ("1.5", "MB").
func FormatBytesParts(b float64) (string, string) {
	if b <= 0 || math.IsNaN(b) || math.IsInf(b, 0) {
		return "0", "B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	val := b
	idx := 0
	for val >= 1024 && idx < len(units)-1 {
		val /= 1024
		idx++
	}
	if idx == 0 {
		return fmt.Sprintf("%.0f", val), units[idx]
	}
	return fmt.Sprintf("%.1f", val), units[idx]
}

// FormatBytes formats a byte count into human-readable binary units.
func FormatBytes(b float64) string {
	v, u := FormatBytesParts(b)
	return v + " " + u
}

// FormatKiB formats a KiB quantity (as reported in MemoryInfo / ProcessInfo) cleanly.
func FormatKiB(kib float64) string {
	return FormatBytes(kib * 1024)
}

// FormatKiBParts splits a KiB quantity into numeric value and unit.
func FormatKiBParts(kib float64) (string, string) {
	return FormatBytesParts(kib * 1024)
}

// FormatRateParts splits bytes/sec into numeric value and rate unit ("1.2", "MB/s").
func FormatRateParts(bytesPerSec int64) (string, string) {
	if bytesPerSec <= 0 {
		return "0", "B/s"
	}
	v, u := FormatBytesParts(float64(bytesPerSec))
	return v, u + "/s"
}

// FormatRate formats bytes per second cleanly.
func FormatRate(bytesPerSec int64) string {
	v, u := FormatRateParts(bytesPerSec)
	return v + " " + u
}

// FormatCompactCount formats integer counters like Tamio's TCP facts ("1.2K", "3.4M").
func FormatCompactCount(v int64) string {
	f := float64(v)
	switch {
	case f >= 1_000_000:
		return fmt.Sprintf("%.1fM", f/1_000_000)
	case f >= 1_000:
		return fmt.Sprintf("%.1fK", f/1_000)
	default:
		return fmt.Sprintf("%d", v)
	}
}

// MemoryCacheKiB returns the cache + buffer memory in KiB.
func MemoryCacheKiB(m domain.MemoryInfo) float64 {
	c := m.MemBuffers + m.MemCached
	if c < 0 {
		return 0
	}
	return c
}

// MemoryCacheFraction returns the cache + buffer fraction of total RAM in [0, 1].
func MemoryCacheFraction(m domain.MemoryInfo) float64 {
	if m.MemTotal <= 0 {
		return 0
	}
	return MemoryCacheKiB(m) / m.MemTotal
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

// SplitInterfaces separates network interfaces into physical and virtual slices.
func SplitInterfaces(net domain.NetworkInfo) (physical, virtual []domain.NetworkInterface) {
	for _, iface := range net.Interfaces {
		if IsVirtualInterface(iface.Device) {
			virtual = append(virtual, iface)
		} else {
			physical = append(physical, iface)
		}
	}
	return physical, virtual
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
		if m.Group == "" {
			continue
		}
		if _, ok := seen[m.Group]; !ok {
			seen[m.Group] = struct{}{}
			groups = append(groups, m.Group)
		}
	}
	slices.Sort(groups)
	return groups
}

// FilterMachines filters machines by group ("" matches all) and search query.
func FilterMachines(machines []domain.Machine, groupFilter, query string) []domain.Machine {
	g := strings.TrimSpace(groupFilter)
	raw := "all"
	if g != "" {
		raw = "group:" + g
	}
	return filterMachinesByGroup(machines, resolveGroupFilter(raw, machines), query)
}

func groupFilterIncludes(resolved string, m domain.Machine) bool {
	switch {
	case resolved == "" || resolved == "all":
		return true
	case resolved == "ungrouped":
		return m.Group == ""
	case strings.HasPrefix(resolved, "group:"):
		return m.Group == strings.TrimPrefix(resolved, "group:")
	default:
		return true
	}
}

func resolveGroupFilter(raw string, machines []domain.Machine) string {
	if raw == "" || raw == "all" {
		return "all"
	}
	if raw == "ungrouped" {
		for _, m := range machines {
			if m.Group == "" {
				return "ungrouped"
			}
		}
		return "all"
	}
	if strings.HasPrefix(raw, "group:") {
		g := strings.TrimPrefix(raw, "group:")
		for _, m := range machines {
			if m.Group == g {
				return raw
			}
		}
	}
	return "all"
}

func filterMachinesByGroup(machines []domain.Machine, resolvedFilter, query string) []domain.Machine {
	q := strings.TrimSpace(query)
	out := make([]domain.Machine, 0, len(machines))
	for _, m := range machines {
		if !groupFilterIncludes(resolvedFilter, m) {
			continue
		}
		if q != "" && !m.MatchesSearch(q) {
			continue
		}
		out = append(out, m)
	}
	return out
}

// homeGridColumns computes Tamio's flow columns (min item width 240, gap 12) and item width.
func homeGridColumns(width float32) (int, float32) {
	w := width
	if w <= 0 {
		w = 960
	}
	cols := max(1, int(math.Floor(float64((w+12)/(240+12)))))
	itemW := (w - float32(cols-1)*12) / float32(cols)
	return cols, itemW
}

// MachineHasCredentials reports whether m can attempt SSH telemetry (either via
// an associated identity or credential-less auth such as Tailscale SSH).
func MachineHasCredentials(m domain.Machine) bool {
	if m.SignsInWithoutCredentials() {
		return true
	}
	_, ok, err := m.AssociatedIdentityID()
	return err == nil && ok
}

// FormatEndpointAddress formats user@host[:port] cleanly for muted subtitles.
func FormatEndpointAddress(m domain.Machine) string {
	user := m.LoginUsername(nil)
	port := strings.TrimSpace(m.RemotePort)
	if port == "" || port == "22" {
		return fmt.Sprintf("%s@%s", user, m.RemoteAddress)
	}
	return fmt.Sprintf("%s@%s:%s", user, m.RemoteAddress, port)
}

// parsePercentString parses strings like "12.4%" into a [0, 100] float64.
func parsePercentString(raw string) float64 {
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), "%"))
	if s == "" {
		return 0
	}
	var v float64
	if _, err := fmt.Sscanf(s, "%f", &v); err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
