package monitor

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

var (
	// ErrNoContainerRuntime indicates neither docker nor podman is installed remotely.
	ErrNoContainerRuntime = errors.New("monitor: neither docker nor podman is installed")
	// ErrContainerPermissionDenied indicates the SSH user cannot access the container socket.
	ErrContainerPermissionDenied = errors.New("monitor: permission denied accessing container runtime socket")
)

const (
	// RuntimeDocker and RuntimePodman identify supported container CLIs.
	RuntimeDocker = "docker"
	RuntimePodman = "podman"

	// ContainersListScript detects docker (or falls back to podman) and prints
	// a runtime marker followed by tab-separated container rows.
	ContainersListScript = `if command -v docker >/dev/null 2>&1; then echo 'TAMIO:RUNTIME:docker'; docker ps -a --format '{{.ID}}	{{.Names}}	{{.Image}}	{{.State}}	{{.Status}}' 2>&1; elif command -v podman >/dev/null 2>&1; then echo 'TAMIO:RUNTIME:podman'; podman ps -a --format '{{.ID}}	{{.Names}}	{{.Image}}	{{.State}}	{{.Status}}' 2>&1; else echo 'TAMIO:NOCONTAINER'; fi`
)

// ContainersStatsScript builds the single-shot stats query for docker or podman.
func ContainersStatsScript(runtime string) (string, error) {
	rt, err := validateRuntime(runtime)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`%s stats --no-stream --format '{{.ID}}	{{.CPUPerc}}	{{.MemUsage}}	{{.BlockIO}}	{{.NetIO}}' 2>/dev/null`, rt), nil
}

// ParseContainers parses output from ContainersListScript (or raw `docker/podman ps`
// 4- or 5-column tab output) and optionally merges resource stats from ContainersStatsScript.
// It also returns the detected runtime name ("docker" or "podman", if present in markers).
func ParseContainers(psOutput, statsOutput string) (containers []domain.ContainerInfo, runtime string, err error) {
	if strings.Contains(psOutput, "TAMIO:NOCONTAINER") || strings.Contains(psOutput, "TAMIO:NODOCKER") {
		return nil, "", ErrNoContainerRuntime
	}
	if strings.Contains(psOutput, "permission denied") || strings.Contains(psOutput, "Got permission denied") {
		return nil, "", ErrContainerPermissionDenied
	}

	var list []domain.ContainerInfo
	for _, rawLine := range strings.Split(psOutput, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, "TAMIO:RUNTIME:") {
			runtime = strings.TrimSpace(strings.TrimPrefix(line, "TAMIO:RUNTIME:"))
			continue
		}
		fields := strings.Split(line, "\t")
		switch {
		case len(fields) >= 5:
			list = append(list, domain.ContainerInfo{
				ID:     strings.TrimSpace(fields[0]),
				Name:   strings.TrimSpace(fields[1]),
				Image:  strings.TrimSpace(fields[2]),
				State:  strings.ToLower(strings.TrimSpace(fields[3])),
				Status: strings.TrimSpace(fields[4]),
			})
		case len(fields) == 4:
			list = append(list, domain.ContainerInfo{
				ID:     strings.TrimSpace(fields[0]),
				Name:   strings.TrimSpace(fields[1]),
				State:  strings.ToLower(strings.TrimSpace(fields[2])),
				Status: strings.TrimSpace(fields[3]),
			})
		}
	}

	if strings.TrimSpace(statsOutput) != "" {
		for _, rawLine := range strings.Split(statsOutput, "\n") {
			line := strings.TrimRight(rawLine, "\r")
			fields := strings.Split(line, "\t")
			if len(fields) < 5 {
				continue
			}
			sid := strings.TrimSpace(fields[0])
			if sid == "" {
				continue
			}
			for i := range list {
				if list[i].ID == "" {
					continue
				}
				if strings.HasPrefix(sid, list[i].ID) || strings.HasPrefix(list[i].ID, sid) {
					list[i].CPU = strings.TrimSpace(fields[1])
					list[i].Memory = strings.TrimSpace(fields[2])
					list[i].BlockIO = strings.TrimSpace(fields[3])
					list[i].NetIO = strings.TrimSpace(fields[4])
					break
				}
			}
		}
	}

	sort.Slice(list, func(i, j int) bool {
		if list[i].Running() != list[j].Running() {
			return list[i].Running()
		}
		li := parsePercentString(list[i].CPU)
		lj := parsePercentString(list[j].CPU)
		if li != lj {
			return li > lj
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	return list, runtime, nil
}

func parsePercentString(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, "%")), 64)
	return v
}

func validateRuntime(runtime string) (string, error) {
	rt := strings.ToLower(strings.TrimSpace(runtime))
	if rt == "" {
		rt = RuntimeDocker
	}
	if rt != RuntimeDocker && rt != RuntimePodman {
		return "", fmt.Errorf("monitor: unsupported container runtime %q", runtime)
	}
	return rt, nil
}

func validateContainerRef(nameOrID string) (string, error) {
	ref := strings.TrimSpace(nameOrID)
	if ref == "" || strings.HasPrefix(ref, "-") {
		return "", fmt.Errorf("monitor: invalid container identifier %q", nameOrID)
	}
	for _, r := range ref {
		ok := (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '_' || r == '.' || r == '-' || r == '/'
		if !ok {
			return "", fmt.Errorf("monitor: unsafe character %q in container identifier %q", r, nameOrID)
		}
	}
	return ref, nil
}

// BuildContainerActionCommand constructs a validated start/stop/restart command
// for docker or podman.
func BuildContainerActionCommand(runtime, action, nameOrID string) (string, error) {
	rt, err := validateRuntime(runtime)
	if err != nil {
		return "", err
	}
	act := strings.ToLower(strings.TrimSpace(action))
	switch act {
	case "start", "stop", "restart":
	default:
		return "", fmt.Errorf("monitor: unsupported container action %q", action)
	}
	ref, err := validateContainerRef(nameOrID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s %s %s 2>&1", rt, act, ref), nil
}

// BuildContainerLogsCommand constructs a validated logs command for docker or podman.
func BuildContainerLogsCommand(runtime, nameOrID string, tail int, follow bool) (string, error) {
	rt, err := validateRuntime(runtime)
	if err != nil {
		return "", err
	}
	ref, err := validateContainerRef(nameOrID)
	if err != nil {
		return "", err
	}
	if tail <= 0 {
		tail = 200
	}
	if follow {
		return fmt.Sprintf("%s logs -f --tail %d %s", rt, tail, ref), nil
	}
	return fmt.Sprintf("%s logs --tail %d %s 2>&1", rt, tail, ref), nil
}

// BuildContainerShellCommand constructs an interactive shell exec command for docker or podman.
func BuildContainerShellCommand(runtime, nameOrID string) (string, error) {
	rt, err := validateRuntime(runtime)
	if err != nil {
		return "", err
	}
	ref, err := validateContainerRef(nameOrID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s exec -it %s sh -c 'command -v bash >/dev/null && exec bash || exec sh'", rt, ref), nil
}
