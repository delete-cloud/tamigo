package state

import (
	"errors"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/google/uuid"
)

// Route names a top-level navigation destination shared across Desktop sidebar
// and Mobile bottom tabs.
type Route string

const (
	RouteHome        Route = "home"
	RouteServers     Route = "servers"
	RouteIdentities  Route = "identities"
	RouteSnippets    Route = "snippets"
	RoutePortForward Route = "port_forward"
	RouteTerminal    Route = "terminal"
	RouteFiles       Route = "files"
	RouteMonitor     Route = "monitor"
	RouteSettings    Route = "settings"
	RouteVault       Route = "vault" // legacy alias retained for compatibility
)

// IsSession reports whether r is a per-server session tool route (Terminal, Files, Monitor).
func (r Route) IsSession() bool {
	return r == RouteTerminal || r == RouteFiles || r == RouteMonitor
}

// ServerTool selects one of the three per-server tools switched from the toolbar.
type ServerTool string

const (
	ToolTerminal ServerTool = "terminal"
	ToolFiles    ServerTool = "files"
	ToolMonitor  ServerTool = "monitor"
)

// EditorRequest controls the global server editor modal overlay.
// A nil *EditorRequest closes the dialog; a non-nil request with MachineID == nil opens "New Server".
type EditorRequest struct {
	MachineID *uuid.UUID
}

var (
	// ErrNoActiveBackupProfile indicates no backup profile is selected for sync.
	ErrNoActiveBackupProfile = errors.New("state: no active backup profile configured")
	// ErrSyncPassphraseRequired indicates sync was triggered before a passphrase was set.
	ErrSyncPassphraseRequired = errors.New("state: sync passphrase not configured")
	// ErrApprovalNotPending indicates ResolveMCPApproval was called for an unknown/expired request.
	ErrApprovalNotPending = errors.New("state: no matching pending MCP approval request")
	// ErrBackgroundProxyCommandRefused indicates automatic background polling refused
	// to execute a machine's local ProxyCommand without explicit user interaction.
	ErrBackgroundProxyCommandRefused = errors.New("state: background polling refuses machines with ProxyCommand")
)

// ToastMessage describes a transient status notification rendered by the app shell.
type ToastMessage struct {
	ID   uint64
	Text string
	Tone theme.Tone
	At   time.Time
}

// TerminalRequest instructs the Terminal view to open or focus an SSH tab for MachineID.
type TerminalRequest struct {
	target        *domain.Machine
	ID            uint64
	MachineID     uuid.UUID
	Local         bool
	SnippetCode   string
	ReuseExisting bool
	RequestedAt   time.Time
}

// SFTPRequest instructs the Files view to open or focus a remote SFTP pane for MachineID.
type SFTPRequest struct {
	target        *domain.Machine
	ID            uint64
	MachineID     uuid.UUID
	InitialPath   string
	ReuseExisting bool
	RequestedAt   time.Time
}

// MCPStatusInfo describes the current runtime state of the local MCP server.
type MCPStatusInfo struct {
	Supported bool
	Running   bool
	Endpoint  string
	Error     string
}

// SyncStatusInfo summarizes the OpenDAL E2EE backup/sync state for Settings and shell badges.
type SyncStatusInfo struct {
	Status          domain.BackupSyncStatus
	LastSyncedAt    *time.Time
	ActiveProfileID *uuid.UUID
	Message         string
	SnapshotID      string
}

// SnippetRunResult reports the outcome of running a snippet on one host.
type SnippetRunResult struct {
	MachineID   uuid.UUID
	MachineName string
	Stdout      string
	Stderr      string
	ExitCode    int
	Duration    time.Duration
	Err         string
}
