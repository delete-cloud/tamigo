package mcp

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

// HostStore manages persisted SSH host entries.
type HostStore interface {
	ListMachines(ctx context.Context) ([]domain.Machine, error)
	GetMachine(ctx context.Context, id uuid.UUID) (domain.Machine, bool, error)
	SaveMachine(ctx context.Context, machine domain.Machine) error
	DeleteMachine(ctx context.Context, id uuid.UUID) error
}

// IdentityStore manages persisted SSH identities.
// Implementations store secrets encrypted at rest; the MCP layer NEVER returns
// passwords, private keys, or passphrases to clients.
type IdentityStore interface {
	ListIdentities(ctx context.Context) ([]domain.Identity, error)
	GetIdentity(ctx context.Context, id uuid.UUID) (domain.Identity, bool, error)
	SaveIdentity(ctx context.Context, identity domain.Identity) error
	DeleteIdentity(ctx context.Context, id uuid.UUID) error
}

// KeyGenerator produces new SSH keypairs for add_identity(generate: true).
type KeyGenerator interface {
	GenerateEd25519(comment string) (privateKeyPEM string, publicKeyAuthorized string, err error)
}

// SnippetStore manages saved command snippets.
type SnippetStore interface {
	ListSnippets(ctx context.Context) ([]domain.Snippet, error)
	GetSnippet(ctx context.Context, id uuid.UUID) (domain.Snippet, bool, error)
	SaveSnippet(ctx context.Context, snippet domain.Snippet) error
	DeleteSnippet(ctx context.Context, id uuid.UUID) error
}

// PortForwardStore manages persisted port forwarding rules.
type PortForwardStore interface {
	ListPortForwards(ctx context.Context) ([]domain.PortForward, error)
	GetPortForward(ctx context.Context, id uuid.UUID) (domain.PortForward, bool, error)
	SavePortForward(ctx context.Context, forward domain.PortForward) error
	DeletePortForward(ctx context.Context, id uuid.UUID) error
}

// PortForwardController controls live SSH tunnel sessions.
type PortForwardController interface {
	IsForwarding(id uuid.UUID) bool
	StartForward(ctx context.Context, id uuid.UUID) error
	StopForward(ctx context.Context, id uuid.UUID) error
}

// RunCommandRequest describes a command execution dispatched across one or more machines.
type RunCommandRequest struct {
	Machines    []domain.Machine
	Command     string
	Shell       string // "", ShellPowerShell or ShellPwsh
	Sudo        bool
	Timeout     time.Duration
	Concurrency int
}

// RunResult is the per-server execution outcome returned by run_command and run_snippet.
// It matches Tamigo's AgentRunResult JSON schema.
type RunResult struct {
	Host      string  `json:"host"`
	HostID    string  `json:"hostID"`
	ExitCode  *int    `json:"exitCode,omitempty"`
	Output    string  `json:"output"`
	Truncated bool    `json:"truncated"`
	Error     *string `json:"error,omitempty"`
	Seconds   float64 `json:"seconds"`
}

// CommandRunner executes shell commands over Tamigo's saved SSH credentials.
type CommandRunner interface {
	RunCommand(ctx context.Context, req RunCommandRequest) ([]RunResult, error)
}

// MetricsProvider supplies live telemetry for servers.
type MetricsProvider interface {
	PrepareMetrics(ctx context.Context, machineIDs []uuid.UUID) error
	GetMetrics(ctx context.Context, machineID uuid.UUID) (*domain.ServerStatusInfo, error)
}

// ActivityStore persists AgentActivity entries locally (and feeds cross-device sync).
type ActivityStore interface {
	LoadActivities(ctx context.Context) ([]domain.AgentActivity, *time.Time, error)
	SaveActivities(ctx context.Context, entries []domain.AgentActivity, clearedAt *time.Time) error
}

// Approver presents a user confirmation prompt for guarded MCP actions.
type Approver interface {
	Approve(ctx context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error)
}

// ApprovalStore persists device-local MCP approvals (e.g., "always" allowlist).
type ApprovalStore interface {
	LoadApprovals(ctx context.Context) ([]domain.MCPApproval, error)
	SaveApprovals(ctx context.Context, approvals []domain.MCPApproval) error
}

const (
	// MaxConnections is the default cap on concurrent accepted MCP transport connections.
	MaxConnections = 64
	// DefaultMaxConnConcurrentRequests caps concurrent in-flight requests per MCP connection.
	DefaultMaxConnConcurrentRequests = 16
	// DefaultMaxGlobalConcurrentTools caps concurrent MCP tool invocations across all connections.
	DefaultMaxGlobalConcurrentTools = 64
	// DefaultMaxRunOutputBytes caps per-host command output returned via MCP (64 KiB).
	DefaultMaxRunOutputBytes = 64 * 1024
	// DefaultMaxTotalRunOutputBytes caps total command output across all hosts in one MCP response (512 KiB).
	DefaultMaxTotalRunOutputBytes = 512 * 1024
	// MinRunTimeoutSeconds is the minimum allowed per-server timeout for run_command / run_snippet.
	MinRunTimeoutSeconds = 1
	// DefaultRunTimeoutSeconds is the default per-server timeout for run_command / run_snippet.
	DefaultRunTimeoutSeconds = 300
	// MaxRunTimeoutSeconds is the maximum allowed per-server timeout (prevents duration overflow and runaway sessions).
	MaxRunTimeoutSeconds = 3600
)

// Backend groups all sub-interfaces wired by the host application in Wave 2.
// Sub-interfaces are cleanly decoupled from internal/ssh and internal/store.
type Backend struct {
	Hosts                       HostStore
	Identities                  IdentityStore
	KeyGen                      KeyGenerator
	Snippets                    SnippetStore
	PortForwards                PortForwardStore
	PortForwardControl          PortForwardController
	Runner                      CommandRunner
	Metrics                     MetricsProvider
	Activities                  ActivityStore
	Approver                    Approver
	Approvals                   ApprovalStore
	ServerVersion               string
	DeviceName                  string
	ApprovalTimeout             time.Duration
	MaxConnections              int
	MaxConnConcurrentRequests   int
	MaxConcurrentTools          int
	MaxRunOutputBytes           int
	RequireClientTokenForAlways bool
	OnActivityRecorded          func(domain.AgentActivity)
	OnActivityError             func(error)
	Now                         func() time.Time
}

// DefaultKeyGenerator creates real OpenSSH Ed25519 keypairs using crypto/ed25519 + x/crypto/ssh.
type DefaultKeyGenerator struct{}

// GenerateEd25519 generates an OpenSSH-format Ed25519 private key and authorized_keys public key.
func (DefaultKeyGenerator) GenerateEd25519(comment string) (string, string, error) {
	if strings.ContainsAny(comment, "\r\n") {
		return "", "", fmt.Errorf("%w: key comment must not contain newlines", ErrInvalidArguments)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("generate ed25519 key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return "", "", fmt.Errorf("marshal openssh private key: %w", err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", "", fmt.Errorf("convert ssh public key: %w", err)
	}
	pubLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
	if c := strings.TrimSpace(comment); c != "" {
		pubLine += " " + c
	}
	return string(pem.EncodeToMemory(block)), pubLine, nil
}

// ExitMarker is printed after wrapped remote commands to extract exit codes reliably.
const ExitMarker = "__TAMIGO_EXIT__"

// WrapCommand wraps command in single-quoted `sh -c` (with `sudo -n` when requested)
// and appends Tamigo's exit-code marker, matching AgentRunner.wrap.
func WrapCommand(command string, sudo bool) string {
	quoted := "'" + strings.ReplaceAll(command, "'", `'\''`) + "'"
	run := "sh -c " + quoted
	if sudo {
		run = "sudo -n " + run
	}
	return fmt.Sprintf(`%s 2>&1; printf '\n%s%%d\n' $?`, run, ExitMarker)
}

// ParseExitMarker splits Tamigo's exit-code marker from raw command output,
// matching AgentRunner.parse.
func ParseExitMarker(raw string) (string, *int) {
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	idx := strings.LastIndex(text, ExitMarker)
	if idx < 0 {
		return text, nil
	}
	tail := strings.TrimSpace(text[idx+len(ExitMarker):])
	var code int
	if _, err := fmt.Sscanf(tail, "%d", &code); err != nil {
		return text, nil
	}
	// Verify tail contains only the integer (no trailing garbage).
	if fmt.Sprintf("%d", code) != tail {
		return text, nil
	}
	output := text[:idx]
	output = strings.TrimSuffix(output, "\n")
	return output, &code
}

// FormatAgentMetrics converts domain.ServerStatusInfo to Tamigo's MCP metrics JSON shape
// (compatible with AgentBridge.metrics in legacy macOS Tamio).
func FormatAgentMetrics(status *domain.ServerStatusInfo) map[string]any {
	return formatAgentMetrics(status, time.Now(), nil)
}

func formatAgentMetrics(status *domain.ServerStatusInfo, now time.Time, secrets []string) map[string]any {
	if status == nil {
		return nil
	}
	round1 := func(v float64) float64 {
		return math.Round(v*10) / 10
	}

	disks := make([]map[string]any, 0, len(status.FileSystem.Mounts))
	var rootDisk any = nil
	for _, m := range status.FileSystem.Mounts {
		pct := round1(float64(m.Percent))
		disks = append(disks, map[string]any{
			"mount":       m.MountPoint,
			"usedPercent": pct,
			"used":        m.Used,
			"size":        m.Size,
		})
		if m.MountPoint == "/" && rootDisk == nil {
			rootDisk = pct
		}
	}

	var txRate, rxRate, txTotal, rxTotal int64
	for _, iface := range status.Network.Interfaces {
		if isVirtualInterface(iface.Device) {
			continue
		}
		txRate += iface.TxBytesPerSec
		rxRate += iface.RxBytesPerSec
		txTotal += iface.TxBytesTotal
		rxTotal += iface.RxBytesTotal
	}

	swapUsed := status.Memory.SwapTotal - status.Memory.SwapFree
	if swapUsed < 0 {
		swapUsed = 0
	}

	updated := ""
	if !status.CollectedAt.IsZero() {
		updated = status.CollectedAt.UTC().Format(time.RFC3339)
	}

	metrics := map[string]any{
		"os":                        status.System.ReleaseName,
		"hostname":                  status.System.Hostname,
		"uptimeSeconds":             round1(status.System.UptimeSec),
		"cores":                     status.CPUCount,
		"cpuPercent":                round1(float64(status.Processor.Summary.SumUsed)),
		"load":                      []float64{round1(float64(status.System.Load1)), round1(float64(status.System.Load5)), round1(float64(status.System.Load15))},
		"memoryPercent":             round1(status.Memory.UsedPercent()),
		"memoryUsedBytes":           round1(status.Memory.PhyUsed * 1000),
		"memoryTotalBytes":          round1(status.Memory.MemTotal * 1000),
		"swapUsedBytes":             round1(swapUsed * 1000),
		"disks":                     disks,
		"rootDiskPercent":           rootDisk,
		"networkUpBytesPerSecond":   round1(float64(txRate)),
		"networkDownBytesPerSecond": round1(float64(rxRate)),
		"trafficSinceBootUpBytes":   round1(float64(txTotal)),
		"trafficSinceBootDownBytes": round1(float64(rxTotal)),
		"updated":                   updated,
	}
	addComputeMetrics(metrics, status, now, secrets)
	return metrics
}

func isVirtualInterface(dev string) bool {
	d := strings.ToLower(strings.TrimSpace(dev))
	if d == "" || d == "lo" || strings.HasPrefix(d, "lo") {
		return true
	}
	virtualPrefixes := []string{
		"docker", "br-", "veth", "virbr", "cni", "flannel", "cali",
		"utun", "awdl", "llw", "bridge", "gif", "stf", "anpi", "ap",
	}
	for _, p := range virtualPrefixes {
		if strings.HasPrefix(d, p) {
			return true
		}
	}
	return false
}
