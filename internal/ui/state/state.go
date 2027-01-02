package state

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/delete-cloud/tamigo/internal/backup"
	"github.com/delete-cloud/tamigo/internal/crypto"
	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/mcp"
	"github.com/delete-cloud/tamigo/internal/monitor"
	"github.com/delete-cloud/tamigo/internal/sftp"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/syncengine"
	"github.com/delete-cloud/tamigo/internal/tunnel"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/delete-cloud/tamigo/internal/updater"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// OpenStoreFunc constructs an ObjectStore for a validated BackupProfile and BackupSecret.
type OpenStoreFunc func(profile domain.BackupProfile, secret domain.BackupSecret) (backup.ObjectStore, error)

// DialFunc establishes an SSH connection (defaults to internal/ssh.Dial; injectable in tests).
type DialFunc func(ctx context.Context, opts tssh.DialOptions) (*tssh.Client, error)

// Options configures a new AppState controller.
type Options struct {
	Vault           *store.VaultStore
	Catalog         *i18n.Catalog
	OpenStore       OpenStoreFunc
	Dial            DialFunc
	PostFn          func(func()) // Marshals signal writes onto the MyGo UI main thread.
	Debounce        time.Duration
	ServerVersion   string
	DeviceName      string
	ApprovalTimeout time.Duration
}

// AppState is the central signal-backed controller shared across all Tamio views.
// Every mutating method updates the encrypted VaultStore first and refreshes
// signals via post() so background goroutines never mutate UI signals off-thread.
type AppState struct {
	diagnosticMu sync.Mutex
	diagnostics  []string
	// Reactive UI signals (read inside MyGo bindings/effects only).
	Machines               *ui.Signal[[]domain.Machine]
	Identities             *ui.Signal[[]domain.RedactedIdentity]
	Snippets               *ui.Signal[[]domain.Snippet]
	PortForwards           *ui.Signal[[]domain.PortForward]
	ForwardStatuses        *ui.Signal[map[uuid.UUID]tunnel.TunnelStatus]
	KnownHosts             *ui.Signal[[]domain.KnownHost]
	Preferences            *ui.Signal[domain.Preferences]
	Activities             *ui.Signal[[]domain.AgentActivity]
	BackupProfiles         *ui.Signal[[]domain.BackupProfile]
	SyncStatus             *ui.Signal[SyncStatusInfo]
	Locale                 *ui.Signal[i18n.Locale]
	ActiveRoute            *ui.Signal[Route]
	ServerRedaction        *ui.Signal[domain.RedactedLevel]
	SnippetSearch          *ui.Signal[string]
	SidebarCollapsed       *ui.Signal[bool]
	SelectedMachineID      *ui.Signal[*uuid.UUID]
	ActiveSessionMachineID *ui.Signal[*uuid.UUID]
	OpenMonitorIDs         *ui.Signal[[]uuid.UUID]
	monitorSessions        map[uuid.UUID]uuid.UUID // UI thread, one token per open monitor
	EditorTarget           *ui.Signal[*EditorRequest]
	MetricsByMachine       *ui.Signal[map[uuid.UUID]*domain.ServerStatusInfo]
	MonitorPolling         *ui.Signal[map[uuid.UUID]bool]
	PendingApproval        *ui.Signal[*domain.MCPApprovalRequest]
	MCPState               *ui.Signal[MCPStatusInfo]
	MCPApprovalsSig        *ui.Signal[[]domain.MCPApproval]
	BiometricLock          *ui.Signal[bool]
	Toast                  *ui.Signal[*ToastMessage]
	Locked                 *ui.Signal[bool]
	TerminalRequests       *ui.Signal[[]TerminalRequest]
	SFTPRequests           *ui.Signal[[]SFTPRequest]
	AvailableUpdate        *ui.Signal[*updater.ReleaseInfo]
	UpdateState            *ui.Signal[UpdateState]
	SettingsTabRequest     *ui.Signal[string]

	vault       *store.VaultStore
	catalog     *i18n.Catalog
	codec       *crypto.SyncCodec
	openStore   OpenStoreFunc
	dialFn      DialFunc
	tofu        *tssh.TOFUChecker
	bgTOFU      *tssh.TOFUChecker
	tunnels     *tunnel.Manager
	transfers   *sftp.TransferQueue
	scheduler   *syncengine.Scheduler
	mcpServer   *mcp.Server
	mcpEndpoint string
	serverVer   string
	deviceName  string
	approvalTO  time.Duration

	postMu sync.RWMutex
	postFn func(func())
	quitFn func()
	sigMu  sync.Mutex // serializes signal access when running headless without a UI main loop

	updateMu           sync.Mutex
	updateChecking     bool
	updateCheckVisible bool
	updateCheckGen     uint64
	updateInstalling   bool
	latestUpdateInfo   *updater.ReleaseInfo

	syncMu          sync.Mutex
	syncRunMu       sync.Mutex
	activeProfileID *uuid.UUID
	syncEngines     map[uuid.UUID]*syncengine.Engine

	reqMu           sync.Mutex
	pendingTermReqs []TerminalRequest
	pendingSFTPReqs []SFTPRequest

	collectorsMu  sync.Mutex
	collectors    map[uuid.UUID]*metricsCollector
	metricsCache  map[uuid.UUID]*domain.ServerStatusInfo
	pollingActive map[uuid.UUID]bool

	menuBarPins *MenuBarPins // optional, UI thread only

	monitorMu      sync.Mutex
	monitorStarted bool
	monitorPaused  bool
	monitorChanged chan struct{}
	monitorCancel  context.CancelFunc
	monitorWG      sync.WaitGroup

	mcpMu        sync.Mutex
	mcpTransport *mcp.Transport
	mcpLastErr   string
	pendingMu    sync.Mutex
	pendingWait  map[uuid.UUID]chan domain.MCPApprovalDecision
	pendingQueue []pendingApprovalItem

	machineDeletedMu     sync.Mutex
	machineDeletedNextID uint64
	machineDeletedHooks  map[uint64]func(uuid.UUID)

	seq atomic.Uint64
}

// NewAppState initializes AppState and wires VaultStore, TOFUChecker, Tunnel Manager,
// SFTP TransferQueue, Sync Scheduler, and MCP Server.
func NewAppState(opts Options) (*AppState, error) {
	if opts.Vault == nil {
		return nil, errors.New("state: Vault store must not be nil")
	}
	cat := opts.Catalog
	if cat == nil {
		cat = i18n.Default()
	}
	openStore := opts.OpenStore
	if openStore == nil {
		openStore = DefaultOpenStore
	}
	dialFn := opts.Dial
	if dialFn == nil {
		dialFn = tssh.Dial
	}
	postFn := opts.PostFn
	if postFn == nil {
		postFn = func(fn func()) { fn() }
	}
	serverVer := strings.TrimSpace(opts.ServerVersion)
	if serverVer == "" {
		serverVer = "0.1.23"
	}
	deviceName := strings.TrimSpace(opts.DeviceName)
	if deviceName == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			deviceName = strings.TrimSuffix(h, ".local")
		} else {
			deviceName = opts.Vault.DeviceID()
		}
	}
	approvalTO := opts.ApprovalTimeout
	if approvalTO <= 0 {
		approvalTO = mcp.DefaultApprovalTimeout
	}

	prefs := opts.Vault.Preferences()
	if loc, err := i18n.ParseLocale(prefs.Locale); err == nil {
		_ = cat.SetLocale(loc)
	}

	st := &AppState{
		Machines:               ui.NewSignalFunc([]domain.Machine{}, nil),
		Identities:             ui.NewSignalFunc([]domain.RedactedIdentity{}, nil),
		Snippets:               ui.NewSignalFunc([]domain.Snippet{}, nil),
		PortForwards:           ui.NewSignalFunc([]domain.PortForward{}, nil),
		ForwardStatuses:        ui.NewSignalFunc(map[uuid.UUID]tunnel.TunnelStatus{}, nil),
		KnownHosts:             ui.NewSignalFunc([]domain.KnownHost{}, nil),
		Preferences:            ui.NewSignalFunc(prefs, nil),
		Activities:             ui.NewSignalFunc([]domain.AgentActivity{}, nil),
		BackupProfiles:         ui.NewSignalFunc([]domain.BackupProfile{}, nil),
		SyncStatus:             ui.NewSignalFunc(SyncStatusInfo{Status: domain.BackupStatusOff}, nil),
		Locale:                 ui.NewSignal(cat.Locale()),
		ActiveRoute:            ui.NewSignal(RouteHome),
		ServerRedaction:        ui.NewSignal(domain.RedactedNone),
		SnippetSearch:          ui.NewSignal(""),
		SidebarCollapsed:       ui.NewSignal(false),
		SelectedMachineID:      ui.NewSignal[*uuid.UUID](nil),
		ActiveSessionMachineID: ui.NewSignal[*uuid.UUID](nil),
		OpenMonitorIDs:         ui.NewSignalFunc([]uuid.UUID{}, nil),
		monitorSessions:        make(map[uuid.UUID]uuid.UUID),
		EditorTarget:           ui.NewSignalFunc[*EditorRequest](nil, nil),
		MetricsByMachine:       ui.NewSignalFunc(map[uuid.UUID]*domain.ServerStatusInfo{}, nil),
		MonitorPolling:         ui.NewSignalFunc(map[uuid.UUID]bool{}, nil),
		PendingApproval:        ui.NewSignal[*domain.MCPApprovalRequest](nil),
		MCPApprovalsSig:        ui.NewSignalFunc([]domain.MCPApproval{}, nil),
		BiometricLock:          ui.NewSignal(opts.Vault.Preferences().BiometricLock),
		Toast:                  ui.NewSignal[*ToastMessage](nil),
		Locked:                 ui.NewSignal(false),
		TerminalRequests:       ui.NewSignalFunc([]TerminalRequest{}, nil),
		SFTPRequests:           ui.NewSignalFunc([]SFTPRequest{}, nil),
		AvailableUpdate:        ui.NewSignalFunc[*updater.ReleaseInfo](nil, nil),
		UpdateState:            ui.NewSignalFunc(UpdateState{}, nil),
		SettingsTabRequest:     ui.NewSignal(""),

		vault:         opts.Vault,
		catalog:       cat,
		codec:         crypto.NewSyncCodec(),
		openStore:     openStore,
		dialFn:        dialFn,
		postFn:        postFn,
		serverVer:     serverVer,
		deviceName:    deviceName,
		approvalTO:    approvalTO,
		syncEngines:   make(map[uuid.UUID]*syncengine.Engine),
		collectors:    make(map[uuid.UUID]*metricsCollector),
		metricsCache:  make(map[uuid.UUID]*domain.ServerStatusInfo),
		pollingActive: make(map[uuid.UUID]bool),
		pendingWait:   make(map[uuid.UUID]chan domain.MCPApprovalDecision),
	}
	if opts.PostFn == nil {
		st.postFn = func(fn func()) {
			st.sigMu.Lock()
			defer st.sigMu.Unlock()
			fn()
		}
	}

	khStore := &vaultKnownHostStore{
		vault: opts.Vault,
		onMutate: func() {
			st.refreshKnownHosts()
			st.scheduleAutoSyncIfEnabled()
		},
	}
	tofu, err := tssh.NewTOFUChecker(khStore, true)
	if err != nil {
		return nil, fmt.Errorf("state: init TOFU checker: %w", err)
	}
	bgTOFU, err := tssh.NewTOFUChecker(khStore, false)
	if err != nil {
		return nil, fmt.Errorf("state: init background TOFU checker: %w", err)
	}
	st.tofu = tofu
	st.bgTOFU = bgTOFU

	tunMgr, err := tunnel.NewManager(st.DialMachine)
	if err != nil {
		return nil, fmt.Errorf("state: init tunnel manager: %w", err)
	}
	tunMgr.SetOnStatusChange(func(ts tunnel.TunnelStatus) {
		st.post(func() {
			cur := maps.Clone(st.ForwardStatuses.Peek())
			if cur == nil {
				cur = make(map[uuid.UUID]tunnel.TunnelStatus)
			}
			if prev, ok := cur[ts.ID]; !ok || prev.State != ts.State {
				st.recordDiagnostic("Tunnel", string(ts.State))
			}
			cur[ts.ID] = ts
			st.ForwardStatuses.Set(cur)
		})
	})
	st.tunnels = tunMgr

	tq, err := sftp.NewTransferQueue(func(ctx context.Context, m domain.Machine) (*sftp.Client, error) {
		return st.DialSFTPSnapshot(ctx, m)
	}, sftp.DefaultConcurrentTransfers)
	if err != nil {
		return nil, fmt.Errorf("state: init SFTP transfer queue: %w", err)
	}
	st.transfers = tq

	debounce := opts.Debounce
	if debounce <= 0 {
		debounce = syncengine.DefaultDebounceDelay
	}
	st.scheduler = syncengine.NewScheduler(debounce, func(ctx context.Context) {
		if st.ActiveBackupProfile() == nil || !st.HasSyncPassphrase() {
			return
		}
		_, _ = st.TriggerSync(ctx)
	})

	mcpSrv, err := mcp.NewServer(st.MCPBackend())
	if err != nil {
		st.scheduler.Stop()
		st.transfers.Close()
		return nil, fmt.Errorf("state: init MCP server: %w", err)
	}
	st.mcpServer = mcpSrv

	st.MCPState = ui.NewSignal(st.MCPStatus())
	st.recordDiagnostic("App", "initialized")
	// Initial hydrate from vault.
	st.reloadAllSignals()
	st.refreshMCPApprovals()
	profiles := opts.Vault.BackupProfiles()
	if len(profiles) > 0 {
		selectedID := profiles[0].ID
		if savedID := parseOptionalUUID(opts.Vault.Preferences().ActiveBackupProfileID); savedID != nil {
			for _, p := range profiles {
				if p.ID == *savedID {
					selectedID = p.ID
					break
				}
			}
		}
		st.activeProfileID = &selectedID
		st.SyncStatus.Set(SyncStatusInfo{
			Status:          domain.BackupStatusIdle,
			ActiveProfileID: &selectedID,
		})
	}
	return st, nil
}

// SetPostFn sets the callback that marshals UI signal updates onto the main thread
// (e.g. win.Update in cmd/tamio). Safe to call once the main window is created.
func (s *AppState) SetPostFn(fn func(func())) {
	s.postMu.Lock()
	defer s.postMu.Unlock()
	if fn == nil {
		s.postFn = func(f func()) {
			s.sigMu.Lock()
			defer s.sigMu.Unlock()
			f()
		}
		return
	}
	s.postFn = fn
}

func (s *AppState) post(fn func()) {
	s.postMu.RLock()
	p := s.postFn
	s.postMu.RUnlock()
	p(fn)
}

// Close shuts down live monitor, MCP transport, sync scheduler, tunnels, transfer queue, and flushes the vault.
func (s *AppState) Close() error {
	var errs []error
	s.StopLiveMonitor()
	if err := s.StopMCPServer(); err != nil {
		errs = append(errs, err)
	}
	if s.scheduler != nil {
		s.scheduler.Stop()
	}
	if s.tunnels != nil {
		s.tunnels.StopAll()
	}
	if s.transfers != nil {
		s.transfers.Close()
	}
	if s.vault != nil {
		if err := s.vault.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Accessors for Wave 2B views and cmd/tamio.
func (s *AppState) Vault() *store.VaultStore       { return s.vault }
func (s *AppState) Transfers() *sftp.TransferQueue { return s.transfers }
func (s *AppState) Tunnels() *tunnel.Manager       { return s.tunnels }
func (s *AppState) Catalog() *i18n.Catalog         { return s.catalog }
func (s *AppState) TOFUChecker() *tssh.TOFUChecker { return s.tofu }
func (s *AppState) MCPServer() *mcp.Server         { return s.mcpServer }

// Navigate switches the active top-level route.
func (s *AppState) Navigate(route Route) {
	s.post(func() { s.ActiveRoute.Set(route) })
}

// SelectMachine updates SelectedMachineID (nil clears selection).
func (s *AppState) SelectMachine(id *uuid.UUID) {
	var cp *uuid.UUID
	if id != nil && *id != uuid.Nil {
		v := *id
		cp = &v
	}
	s.post(func() { s.SelectedMachineID.Set(cp) })
}

// SetLocked controls the biometrics/passcode lock overlay state.
func (s *AppState) SetLocked(locked bool) {
	s.post(func() { s.Locked.Set(locked) })
}

// BiometricLockEnabled reports whether biometric app lock is persisted as enabled.
func (s *AppState) BiometricLockEnabled() bool {
	return s.vault.Preferences().BiometricLock
}

// SetBiometricLockEnabled persists the device-local biometric app lock setting.
func (s *AppState) SetBiometricLockEnabled(enabled bool) error {
	prefs := s.vault.Preferences()
	prefs.BiometricLock = enabled
	if err := s.vault.SetPreferences(prefs); err != nil {
		return err
	}
	s.post(func() {
		s.BiometricLock.Set(enabled)
		s.Preferences.Set(prefs)
	})
	return nil
}

// MCPEnabled reports whether desktop auto-start for the local MCP server is enabled.
// Defaults to false (explicit opt-in) on fresh installs and persists across restarts.
func (s *AppState) MCPEnabled() bool {
	return s.vault.Preferences().MCPEnabled
}

// SetMobileGlass changes only this device, without writing synced preferences.
func (s *AppState) SetMobileGlass(enabled bool) error {
	prefs := s.vault.Preferences()
	prefs.MobileGlassDisabled = !enabled
	if err := s.vault.SetPreferences(prefs); err != nil {
		return err
	}
	s.post(func() { s.Preferences.Set(prefs) })
	return nil
}

// SetMCPEnabled persists whether the local MCP server should auto-start on desktop launch.
func (s *AppState) SetMCPEnabled(enabled bool) error {
	prefs := s.vault.Preferences()
	prefs.MCPEnabled = enabled
	if err := s.vault.SetPreferences(prefs); err != nil {
		return err
	}
	s.post(func() { s.Preferences.Set(prefs) })
	return nil
}

// TrustHostKey records an explicitly approved TOFU host key line, updates the
// KnownHosts signal, and schedules auto-sync when enabled.
func (s *AppState) TrustHostKey(host string, port int, hostKeyLine string) error {
	name := domain.KnownHostName(host, port)
	entry := domain.NewKnownHost(name, hostKeyLine)
	if err := s.vault.UpsertKnownHost(entry); err != nil {
		return err
	}
	s.refreshKnownHosts()
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// ShowToast emits a transient toast notification.
func (s *AppState) ShowToast(text string, tone theme.Tone) {
	msg := &ToastMessage{
		ID:   s.seq.Add(1),
		Text: text,
		Tone: tone,
		At:   time.Now().UTC(),
	}
	s.post(func() { s.Toast.Set(msg) })
}

// DismissToast clears the current toast notification.
func (s *AppState) DismissToast() {
	s.post(func() { s.Toast.Set(nil) })
}

func (s *AppState) reloadAllSignals() {
	s.pruneMetrics()
	machines := s.vault.Machines()
	identities := s.RedactedIdentities()
	snippets := s.vault.Snippets()
	forwards := s.vault.PortForwards()
	knownHosts := s.vault.KnownHosts()
	prefs := s.vault.Preferences()
	activities := s.vault.Activity()
	profiles := s.vault.BackupProfiles()

	s.post(func() {
		s.Machines.Set(machines)
		s.Identities.Set(identities)
		s.Snippets.Set(snippets)
		s.PortForwards.Set(forwards)
		s.KnownHosts.Set(knownHosts)
		s.Preferences.Set(prefs)
		s.Activities.Set(activities)
		s.BackupProfiles.Set(profiles)
	})
}

func (s *AppState) refreshKnownHosts() {
	kh := s.vault.KnownHosts()
	s.post(func() { s.KnownHosts.Set(kh) })
}

func (s *AppState) scheduleAutoSyncIfEnabled() {
	prof := s.ActiveBackupProfile()
	if prof != nil && prof.AutoSync && s.HasSyncPassphrase() && s.scheduler != nil {
		s.scheduler.Trigger()
	}
}

// --- Machines CRUD & Operations ---

// AppVersion returns the running Tamigo application version string.
func (s *AppState) AppVersion() string {
	return s.serverVer
}

// SetAvailableUpdate updates the cached latest-release info shown in Settings -> About,
// the sidebar badge, and the desktop tray menu.
func (s *AppState) SetAvailableUpdate(info *updater.ReleaseInfo) {
	var cp *updater.ReleaseInfo
	if info != nil {
		v := *info
		cp = &v
	}
	s.updateMu.Lock()
	s.latestUpdateInfo = cp
	s.updateMu.Unlock()
	s.post(func() {
		s.AvailableUpdate.Set(cp)
		cur := s.UpdateState.Peek()
		cur.Info = cp
		cur.CheckedAt = time.Time{}
		s.UpdateState.Set(cur)
	})
}

// OpenSettingsTab navigates to Settings and switches to tab (e.g. "about", "mcp").
func (s *AppState) OpenSettingsTab(tab string) {
	s.post(func() {
		if strings.TrimSpace(tab) != "" {
			s.SettingsTabRequest.Set(strings.TrimSpace(tab))
		}
		s.ActiveRoute.Set(RouteSettings)
	})
}

// SetQuitFunc registers the desktop application's graceful quit callback
// (used by the in-app updater after staging a verified update for relaunch).
func (s *AppState) SetQuitFunc(fn func()) {
	s.postMu.Lock()
	s.quitFn = fn
	s.postMu.Unlock()
}

// RequestQuit invokes the registered application quit callback, returning false
// when running headless or on platforms without a programmatic quit handler.
func (s *AppState) RequestQuit() bool {
	s.postMu.RLock()
	fn := s.quitFn
	s.postMu.RUnlock()
	if fn == nil {
		return false
	}
	fn()
	return true
}

// SaveMachine validates and persists a Machine, refreshing Machines signal.
func (s *AppState) SaveMachine(m domain.Machine) error {
	if m.ID == uuid.Nil {
		m.ID = uuid.New()
	}
	if err := s.vault.UpsertMachine(m); err != nil {
		return err
	}
	s.pruneMetrics()
	machines := s.vault.Machines()
	s.post(func() { s.Machines.Set(machines) })
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// DuplicateMachine clones srcID into a new server entry. When the source server
// uses a server-private identity, the private identity is also cloned under a
// fresh UUID so editing or deleting either server never corrupts the other.
func (s *AppState) DuplicateMachine(srcID uuid.UUID) (domain.Machine, error) {
	src, err := s.vault.Machine(srcID)
	if err != nil {
		return domain.Machine{}, err
	}
	dup := src
	dup.ID = uuid.New()
	if strings.TrimSpace(dup.Name) != "" {
		dup.Name = strings.TrimSpace(dup.Name) + " Copy"
	} else {
		dup.Name = strings.TrimSpace(dup.RemoteAddress) + " Copy"
	}
	dup.LastBanner = ""
	dup.LastConnection = time.Time{}
	if src.Attachment != nil {
		dup.Attachment = maps.Clone(src.Attachment)
	}
	var clonedIdentID uuid.UUID
	if src.AssociatedIdentity != nil {
		cp := strings.TrimSpace(*src.AssociatedIdentity)
		if cp != "" {
			if identID, parseErr := uuid.Parse(cp); parseErr == nil {
				if ident, idErr := s.vault.Identity(identID); idErr == nil && ident.IsPrivate() {
					clonedIdent := ident
					clonedIdent.ID = uuid.New()
					if ident.Attachment != nil {
						clonedIdent.Attachment = maps.Clone(ident.Attachment)
					}
					if err := s.vault.UpsertIdentity(clonedIdent); err != nil {
						return domain.Machine{}, fmt.Errorf("state: clone private identity: %w", err)
					}
					clonedIdentID = clonedIdent.ID
					cp = clonedIdent.ID.String()
				}
			}
			dup.AssociatedIdentity = &cp
		} else {
			dup.AssociatedIdentity = nil
		}
	}
	if err := s.vault.UpsertMachine(dup); err != nil {
		if clonedIdentID != uuid.Nil {
			if rbErr := s.vault.DeleteIdentity(clonedIdentID); rbErr != nil && !errors.Is(rbErr, store.ErrNotFound) {
				return domain.Machine{}, errors.Join(err, fmt.Errorf("state: rollback cloned private identity %s: %w", clonedIdentID, rbErr))
			}
		}
		return domain.Machine{}, err
	}
	machines := s.vault.Machines()
	identities := s.RedactedIdentities()
	s.post(func() {
		s.Machines.Set(machines)
		s.Identities.Set(identities)
	})
	s.scheduleAutoSyncIfEnabled()
	return dup, nil
}

// OnMachineDeleted registers a callback invoked after a Machine is deleted so
// controllers (Terminal, Files, etc.) can tear down live sessions for that server.
func (s *AppState) OnMachineDeleted(fn func(uuid.UUID)) (off func()) {
	if fn == nil {
		return func() {}
	}
	s.machineDeletedMu.Lock()
	if s.machineDeletedHooks == nil {
		s.machineDeletedHooks = make(map[uint64]func(uuid.UUID))
	}
	s.machineDeletedNextID++
	id := s.machineDeletedNextID
	s.machineDeletedHooks[id] = fn
	s.machineDeletedMu.Unlock()
	return func() {
		s.machineDeletedMu.Lock()
		delete(s.machineDeletedHooks, id)
		s.machineDeletedMu.Unlock()
	}
}

// DeleteMachine removes a Machine by ID and tears down all associated state:
// stops active port forwards targeting it, cleans up orphaned private password
// identities, purges queued launch requests, clears cached metrics/selection/
// monitor routes, and notifies registered session controllers (Terminal, Files).
func (s *AppState) DeleteMachine(id uuid.UUID) error {
	existingMachine, hadMachine := s.MachineByID(id)

	// Stop any running port forwards targeting this machine before deletion.
	var cleanupErrs []error
	for _, pf := range s.vault.PortForwards() {
		if pf.UsingMachine != nil && *pf.UsingMachine == id {
			if err := s.StopPortForward(pf.ID); err != nil && !errors.Is(err, tunnel.ErrNotRunning) {
				cleanupErrs = append(cleanupErrs, fmt.Errorf("stop port forward %s: %w", pf.ID, err))
			}
		}
	}

	if err := s.vault.DeleteMachine(id); err != nil {
		return err
	}

	// Clean up orphaned server-private identity (matches Tamio ServerActions & MCP remove_host).
	if hadMachine && existingMachine.AssociatedIdentity != nil {
		if identID, err := uuid.Parse(strings.TrimSpace(*existingMachine.AssociatedIdentity)); err == nil {
			if ident, ok := s.IdentityByID(identID); ok && ident.IsPrivate {
				stillUsed := false
				for _, other := range s.vault.Machines() {
					if other.AssociatedIdentity != nil {
						if otherID, parseErr := uuid.Parse(strings.TrimSpace(*other.AssociatedIdentity)); parseErr == nil && otherID == identID {
							stillUsed = true
							break
						}
					}
				}
				if !stillUsed {
					if err := s.vault.DeleteIdentity(identID); err != nil && !errors.Is(err, store.ErrNotFound) {
						cleanupErrs = append(cleanupErrs, fmt.Errorf("delete private identity %s: %w", identID, err))
					}
				}
			}
		}
	}

	// Purge any queued terminal or SFTP launch requests referencing the deleted server.
	s.reqMu.Lock()
	filteredTerm := s.pendingTermReqs[:0]
	for _, req := range s.pendingTermReqs {
		if req.Local || req.MachineID != id {
			filteredTerm = append(filteredTerm, req)
		}
	}
	termSnap := append([]TerminalRequest(nil), filteredTerm...)
	s.pendingTermReqs = termSnap

	filteredSFTP := s.pendingSFTPReqs[:0]
	for _, req := range s.pendingSFTPReqs {
		if req.MachineID != id {
			filteredSFTP = append(filteredSFTP, req)
		}
	}
	sftpSnap := append([]SFTPRequest(nil), filteredSFTP...)
	s.pendingSFTPReqs = sftpSnap
	s.reqMu.Unlock()

	s.collectorsMu.Lock()
	delete(s.collectors, id)
	delete(s.metricsCache, id)
	s.collectorsMu.Unlock()

	machines := s.vault.Machines()
	identities := s.RedactedIdentities()
	s.post(func() {
		s.TerminalRequests.Set(termSnap)
		s.SFTPRequests.Set(sftpSnap)
		s.Machines.Set(machines)
		s.Identities.Set(identities)
		s.publishMetricsSnapshotLocked()
		if sel := s.SelectedMachineID.Peek(); sel != nil && *sel == id {
			s.SelectedMachineID.Set(nil)
		}
		curMonitors := s.OpenMonitorIDs.Peek()
		if len(curMonitors) > 0 {
			nextMonitors := make([]uuid.UUID, 0, len(curMonitors))
			for _, mid := range curMonitors {
				if mid != id {
					nextMonitors = append(nextMonitors, mid)
				}
			}
			if len(nextMonitors) != len(curMonitors) {
				delete(s.monitorSessions, id)
				s.OpenMonitorIDs.Set(nextMonitors)
			}
		}
		if active := s.ActiveSessionMachineID.Peek(); active != nil && *active == id {
			s.ActiveSessionMachineID.Set(nil)
			if s.ActiveRoute.Peek() == RouteMonitor {
				s.ActiveRoute.Set(RouteHome)
			}
		}
	})

	s.machineDeletedMu.Lock()
	hooks := make([]func(uuid.UUID), 0, len(s.machineDeletedHooks))
	for _, fn := range s.machineDeletedHooks {
		hooks = append(hooks, fn)
	}
	s.machineDeletedMu.Unlock()
	for _, fn := range hooks {
		fn(id)
	}

	s.scheduleAutoSyncIfEnabled()
	return errors.Join(cleanupErrs...)
}

// ImportMachines saves a batch of parsed SSH config machines, returning the count imported.
func (s *AppState) ImportMachines(machines []domain.Machine) (int, error) {
	imported := 0
	for _, m := range machines {
		if m.ID == uuid.Nil {
			m.ID = uuid.New()
		}
		if err := s.vault.UpsertMachine(m); err != nil {
			s.pruneMetrics()
			return imported, err
		}
		imported++
	}
	s.pruneMetrics()
	all := s.vault.Machines()
	s.post(func() { s.Machines.Set(all) })
	if imported > 0 {
		s.scheduleAutoSyncIfEnabled()
	}
	return imported, nil
}

// MachineByID retrieves a Machine from the vault.
func (s *AppState) MachineByID(id uuid.UUID) (domain.Machine, bool) {
	m, err := s.vault.Machine(id)
	if err != nil {
		return domain.Machine{}, false
	}
	return m, true
}

// DialMachine establishes a live SSH connection for machineID using its saved
// Identity (if any) and Tamio's strict TOFU host-key checker.
func (s *AppState) DialMachine(ctx context.Context, machineID uuid.UUID) (*tssh.Client, error) {
	client, err := s.dialMachine(ctx, machineID, s.tofu, true)
	s.recordConnection("SSH", err)
	return client, err
}

// DialMachineBackground establishes an SSH connection exclusively for automatic
// background monitoring. Unlike DialMachine:
//  1. It uses trustOnFirstUse=false so unknown host keys are NEVER silently saved.
//  2. It refuses machines with a non-empty ProxyCommand so imported/synced proxy
//     commands NEVER execute local shells without explicit user action.
func (s *AppState) DialMachineBackground(ctx context.Context, machineID uuid.UUID) (*tssh.Client, error) {
	return s.dialMachine(ctx, machineID, s.bgTOFU, false)
}

func (s *AppState) dialMachine(ctx context.Context, machineID uuid.UUID, checker tssh.HostKeyChecker, allowProxyCommand bool) (*tssh.Client, error) {
	m, err := s.vault.Machine(machineID)
	if err != nil {
		return nil, err
	}
	return s.dialSnapshot(ctx, m, checker, allowProxyCommand)
}

func (s *AppState) dialSnapshot(ctx context.Context, m domain.Machine, checker tssh.HostKeyChecker, allowProxyCommand bool) (*tssh.Client, error) {
	if !allowProxyCommand && strings.TrimSpace(m.ProxyCommand()) != "" {
		return nil, ErrBackgroundProxyCommandRefused
	}
	var ident *domain.Identity
	if !m.SignsInWithoutCredentials() {
		if id, ok, parseErr := m.AssociatedIdentityID(); parseErr != nil {
			return nil, parseErr
		} else if ok {
			found, idErr := s.vault.Identity(id)
			if idErr != nil {
				return nil, fmt.Errorf("state: resolve identity %s for machine %s: %w", id, m.ID, idErr)
			}
			ident = &found
		}
	}
	timeout := time.Duration(s.vault.Preferences().SSHTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = tssh.DefaultTimeout
	}
	client, err := s.dialFn(ctx, tssh.DialOptions{
		Machine:        m,
		Identity:       ident,
		HostKeyChecker: checker,
		Timeout:        timeout,
	})
	if err != nil {
		return nil, err
	}
	s.recordSuccessfulConnection(m.ID, client)
	return client, nil
}

func (s *AppState) recordSuccessfulConnection(machineID uuid.UUID, client *tssh.Client) {
	when := time.Now().UTC()
	banner := ""
	if client != nil && client.RawClient() != nil {
		banner = strings.TrimSpace(client.ServerVersion())
	}
	if err := s.recordMachineConnectionInVault(machineID, when, banner); err == nil {
		machines := s.vault.Machines()
		s.post(func() { s.Machines.Set(machines) })
	}
}

// recordMachineConnectionInVault atomically persists connection telemetry for
// machineID without bumping SyncGeneration or resurrecting deleted machines.
func (s *AppState) recordMachineConnectionInVault(machineID uuid.UUID, when time.Time, banner string) error {
	return s.vault.RecordMachineConnection(machineID, when, banner)
}

// MatchesMachine ignores connection telemetry while checking a saved destination.
func (s *AppState) MatchesMachine(m domain.Machine) bool {
	current, ok := s.MachineByID(m.ID)
	return ok && reflect.DeepEqual(current.SyncContent(), m.SyncContent())
}

// DialTerminalSnapshot keeps a tab on the target selected when it was opened.
func (s *AppState) DialTerminalSnapshot(ctx context.Context, m domain.Machine, background bool) (*tssh.Client, error) {
	if !s.MatchesMachine(m) {
		return nil, errors.New("server changed, reopen the terminal")
	}
	if background {
		return s.dialSnapshot(ctx, m, s.bgTOFU, false)
	}
	client, err := s.dialSnapshot(ctx, m, s.tofu, true)
	s.recordConnection("SSH", err)
	return client, err
}

// A picker, conflict prompt or retry may outlive a server edit. Never
// re-resolve a queued transfer to a different destination by UUID.
func (s *AppState) DialSFTPSnapshot(ctx context.Context, m domain.Machine) (*sftp.Client, error) {
	if !s.MatchesMachine(m) {
		return nil, errors.New("server changed, reopen the file transfer")
	}
	client, err := s.dialSnapshot(ctx, m, s.tofu, true)
	s.recordConnection("SSH", err)
	if err != nil {
		return nil, err
	}
	rc, err := sftp.NewClientOwnedContext(ctx, client)
	s.recordConnection("SFTP", err)
	return rc, err
}

// OpenSFTPClient opens an owned SFTP session for machineID whose Close() also
// tears down the underlying SSH client so no SSH connections leak.
func (s *AppState) OpenSFTPClient(ctx context.Context, machineID uuid.UUID) (*sftp.Client, error) {
	sshClient, err := s.DialMachine(ctx, machineID)
	if err != nil {
		return nil, err
	}
	client, err := sftp.NewClientOwnedContext(ctx, sshClient)
	s.recordConnection("SFTP", err)
	return client, err
}

// A saved server can be retargeted without changing its UUID. Keep both
// the SSH destination and effective user bound to the per-host sample cache.
// An identity can supply the username even when Machine itself is unchanged.
type metricsCollector struct {
	*monitor.Collector
	machine        domain.Machine
	login          string
	nextMCPAttempt time.Time // collectorsMu
}

func (s *AppState) metricsLogin(m domain.Machine) string {
	if id, ok, _ := m.AssociatedIdentityID(); ok && !m.SignsInWithoutCredentials() {
		identity, err := s.vault.Identity(id)
		if err != nil {
			return ""
		}
		return m.LoginUsername(&identity)
	}
	return m.LoginUsername(nil)
}

func (s *AppState) matchesCollector(col *metricsCollector) bool {
	return col.login != "" && s.MatchesMachine(col.machine) && s.metricsLogin(col.machine) == col.login
}

// Invalidate both the displayed sample and the collector's throttled probes
// on edits, identity changes, imports and sync. No SSH work is scheduled.
func (s *AppState) pruneMetrics() {
	s.collectorsMu.Lock()
	changed := false
	for id, col := range s.collectors {
		if !s.matchesCollector(col) {
			delete(s.collectors, id)
			delete(s.metricsCache, id)
			changed = true
		}
	}
	s.collectorsMu.Unlock()
	if changed {
		s.post(s.publishMetricsSnapshotLocked)
	}
}

// RefreshMetrics collects live telemetry for machineID at scope and updates MetricsByMachine.
func (s *AppState) RefreshMetrics(ctx context.Context, machineID uuid.UUID, scope domain.MonitorScope) (*domain.ServerStatusInfo, error) {
	return s.refreshMetrics(ctx, machineID, scope, false)
}

// RefreshMetricsBackground collects live telemetry using the restricted
// background dialer (no TOFU or ProxyCommand).
func (s *AppState) RefreshMetricsBackground(ctx context.Context, machineID uuid.UUID, scope domain.MonitorScope) (*domain.ServerStatusInfo, error) {
	return s.refreshMetrics(ctx, machineID, scope, true)
}

func (s *AppState) refreshMetrics(ctx context.Context, machineID uuid.UUID, scope domain.MonitorScope, background bool) (*domain.ServerStatusInfo, error) {
	s.setMachinePolling(machineID, true)
	defer s.setMachinePolling(machineID, false)

	s.collectorsMu.Lock()
	m, err := s.vault.Machine(machineID)
	if err != nil {
		s.collectorsMu.Unlock()
		return nil, err
	}
	col := s.collectors[machineID]
	replaced := col != nil && !s.matchesCollector(col)
	if col == nil || replaced {
		if replaced {
			delete(s.metricsCache, machineID)
		}
		col = &metricsCollector{Collector: monitor.NewCollector(machineID.String()), machine: m, login: s.metricsLogin(m)}
		s.collectors[machineID] = col
	}
	s.collectorsMu.Unlock()

	if replaced {
		s.post(s.publishMetricsSnapshotLocked)
	}
	client, err := s.DialTerminalSnapshot(ctx, col.machine, background)
	if err != nil {
		return nil, err
	}
	defer func() { _ = client.Close() }()

	info, err := col.Collect(ctx, client, scope)
	if err != nil {
		return nil, err
	}
	return s.commitMetrics(col, &info)
}

func (s *AppState) commitMetrics(col *metricsCollector, info *domain.ServerStatusInfo) (*domain.ServerStatusInfo, error) {
	machineID := col.machine.ID
	s.collectorsMu.Lock()
	// Reject in-flight work from an old configuration, including delete and
	// recreate of the same UUID. Never delete a newer collector's reading.
	if s.collectors[machineID] != col || !s.matchesCollector(col) {
		s.collectorsMu.Unlock()
		return nil, store.ErrNotFound
	}
	col.nextMCPAttempt = time.Time{}
	s.metricsCache[machineID] = info
	s.collectorsMu.Unlock()

	s.post(s.publishMetricsSnapshotLocked)
	return info, nil
}

// publishMetricsSnapshotLocked reads the latest canonical metricsCache under
// collectorsMu on the UI thread so out-of-order async post callbacks can never
// re-publish a stale snapshot containing a deleted machine.
func (s *AppState) publishMetricsSnapshotLocked() {
	s.collectorsMu.Lock()
	snap := maps.Clone(s.metricsCache)
	s.collectorsMu.Unlock()
	s.MetricsByMachine.Set(snap)
}

// FetchProcesses retrieves the top remote processes for the displayed server snapshot.
func (s *AppState) FetchProcesses(ctx context.Context, target domain.Machine) ([]domain.ProcessInfo, error) {
	client, err := s.DialTerminalSnapshot(ctx, target, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = client.Close() }()
	return monitor.FetchProcesses(ctx, client)
}

// FetchContainers retrieves Docker/Podman containers and runtime name for the displayed server snapshot.
func (s *AppState) FetchContainers(ctx context.Context, target domain.Machine) ([]domain.ContainerInfo, string, error) {
	client, err := s.DialTerminalSnapshot(ctx, target, false)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = client.Close() }()
	return monitor.FetchContainers(ctx, client)
}

// RunCommandSnapshot uses the same target as the process or container list.
// Re-resolving a UUID after a confirmation could send the command to a new host.
func (s *AppState) RunCommandSnapshot(ctx context.Context, target domain.Machine, command string) (string, string, int, error) {
	client, err := s.DialTerminalSnapshot(ctx, target, false)
	if err != nil {
		return "", "", -1, err
	}
	defer func() { _ = client.Close() }()
	return client.RunCommand(ctx, command)
}

// RunRemoteCommand executes command on machineID over SSH and returns stdout, stderr, exitCode.
func (s *AppState) RunRemoteCommand(ctx context.Context, machineID uuid.UUID, command string) (string, string, int, error) {
	client, err := s.DialMachine(ctx, machineID)
	if err != nil {
		return "", "", -1, err
	}
	defer func() { _ = client.Close() }()
	return client.RunCommand(ctx, command)
}

// RunSnippetOnMachines runs a saved snippet across the specified machines in parallel.
func (s *AppState) RunSnippetOnMachines(ctx context.Context, snippetID uuid.UUID, machineIDs []uuid.UUID) ([]SnippetRunResult, error) {
	snip, err := s.vault.Snippet(snippetID)
	if err != nil {
		return nil, err
	}
	if len(machineIDs) == 0 {
		return nil, fmt.Errorf("state: no target machines selected for snippet %s", snippetID)
	}
	results := make([]SnippetRunResult, len(machineIDs))
	var wg sync.WaitGroup
	for i, mid := range machineIDs {
		wg.Add(1)
		go func(idx int, id uuid.UUID) {
			defer wg.Done()
			start := time.Now()
			name := id.String()
			if m, ok := s.MachineByID(id); ok && m.Name != "" {
				name = m.Name
			}
			stdout, stderr, code, runErr := s.RunRemoteCommand(ctx, id, snip.Code)
			res := SnippetRunResult{
				MachineID:   id,
				MachineName: name,
				Stdout:      stdout,
				Stderr:      stderr,
				ExitCode:    code,
				Duration:    time.Since(start),
			}
			if runErr != nil {
				res.Err = runErr.Error()
			}
			results[idx] = res
		}(i, mid)
	}
	wg.Wait()
	return results, nil
}

// --- Identities CRUD (strictly redacted in UI signals) ---

// RedactedIdentities returns secret-free projections of all saved identities.
func (s *AppState) RedactedIdentities() []domain.RedactedIdentity {
	raw := s.vault.Identities()
	out := make([]domain.RedactedIdentity, len(raw))
	for i, id := range raw {
		out[i] = id.Redacted()
	}
	return out
}

// IdentityByID returns the secret-free projection of an identity by ID.
func (s *AppState) IdentityByID(id uuid.UUID) (domain.RedactedIdentity, bool) {
	found, err := s.vault.Identity(id)
	if err != nil {
		return domain.RedactedIdentity{}, false
	}
	return found.Redacted(), true
}

// SaveIdentity validates and persists an Identity (write-only secrets; UI signal only sees RedactedIdentity).
func (s *AppState) SaveIdentity(id domain.Identity) error {
	if id.ID == uuid.Nil {
		id.ID = uuid.New()
	}
	if err := s.vault.UpsertIdentity(id); err != nil {
		return err
	}
	s.pruneMetrics()
	redacted := s.RedactedIdentities()
	s.post(func() { s.Identities.Set(redacted) })
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// DeleteIdentity removes an Identity by ID.
func (s *AppState) DeleteIdentity(id uuid.UUID) error {
	if err := s.vault.DeleteIdentity(id); err != nil {
		return err
	}
	s.pruneMetrics()
	redacted := s.RedactedIdentities()
	s.post(func() { s.Identities.Set(redacted) })
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// GenerateEd25519Key generates a new OpenSSH Ed25519 key pair.
func (s *AppState) GenerateEd25519Key(comment string) (privatePEM, publicAuthorized string, err error) {
	return tssh.GenerateEd25519Key(comment)
}

// GenerateEd25519KeyWithPassphrase generates a new OpenSSH Ed25519 key pair,
// encrypting the private key PEM when passphrase is non-empty.
func (s *AppState) GenerateEd25519KeyWithPassphrase(comment, passphrase string) (privatePEM, publicAuthorized string, err error) {
	return tssh.GenerateEd25519KeyWithPassphrase(comment, passphrase)
}

// --- Snippets CRUD ---

// SaveSnippet validates and persists a Snippet.
func (s *AppState) SaveSnippet(sn domain.Snippet) error {
	if sn.ID == uuid.Nil {
		sn.ID = uuid.New()
	}
	if err := s.vault.UpsertSnippet(sn); err != nil {
		return err
	}
	snippets := s.vault.Snippets()
	s.post(func() { s.Snippets.Set(snippets) })
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// DeleteSnippet removes a Snippet by ID.
func (s *AppState) DeleteSnippet(id uuid.UUID) error {
	if err := s.vault.DeleteSnippet(id); err != nil {
		return err
	}
	snippets := s.vault.Snippets()
	s.post(func() { s.Snippets.Set(snippets) })
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// --- Port Forwards CRUD & Runtime Control ---

// SavePortForward validates and persists a PortForward rule.
func (s *AppState) SavePortForward(pf domain.PortForward) error {
	if pf.ID == uuid.Nil {
		pf.ID = uuid.New()
	}
	if err := s.vault.UpsertPortForward(pf); err != nil {
		return err
	}
	forwards := s.vault.PortForwards()
	s.post(func() { s.PortForwards.Set(forwards) })
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// DeletePortForward stops any active tunnel and deletes the PortForward rule.
func (s *AppState) DeletePortForward(id uuid.UUID) error {
	_ = s.tunnels.Stop(id)
	if err := s.vault.DeletePortForward(id); err != nil {
		return err
	}
	forwards := s.vault.PortForwards()
	s.post(func() {
		s.PortForwards.Set(forwards)
		cur := maps.Clone(s.ForwardStatuses.Peek())
		delete(cur, id)
		s.ForwardStatuses.Set(cur)
	})
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// StartPortForward starts the SSH tunnel for the saved PortForward rule id.
func (s *AppState) StartPortForward(ctx context.Context, id uuid.UUID) error {
	pf, err := s.vault.PortForward(id)
	if err != nil {
		return err
	}
	return s.tunnels.Start(ctx, pf)
}

// StopPortForward stops an active SSH tunnel by ID.
func (s *AppState) StopPortForward(id uuid.UUID) error {
	return s.tunnels.Stop(id)
}

// --- Known Hosts ---

// ForgetKnownHost removes a trusted host key by host and port.
func (s *AppState) ForgetKnownHost(host string, port int) error {
	if err := s.tofu.Forget(host, port); err != nil {
		return err
	}
	s.refreshKnownHosts()
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// ForgetKnownHostByID removes a trusted host key by its KnownHost UUID.
func (s *AppState) ForgetKnownHostByID(id uuid.UUID) error {
	if err := s.vault.DeleteKnownHost(id); err != nil {
		return err
	}
	s.refreshKnownHosts()
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// --- Terminal & SFTP Launch Hooks ---

// OpenTerminalForMachine queues a terminal launch request and switches to RouteTerminal.
func (s *AppState) OpenTerminalForMachine(machineID uuid.UUID) {
	s.enqueueTerminalRequest(machineID, "", false)
}

// OpenTerminalWithSnippet queues a terminal launch request (optionally running code) and navigates to RouteTerminal.
func (s *AppState) OpenTerminalWithSnippet(machineID uuid.UUID, snippetCode string) {
	s.enqueueTerminalRequest(machineID, snippetCode, false)
}

func (s *AppState) enqueueTerminalRequest(machineID uuid.UUID, snippetCode string, reuseExisting bool) {
	m, ok := s.MachineByID(machineID)
	if !ok {
		return
	}
	s.OpenTerminalSnapshot(m, snippetCode, reuseExisting)
}

// OpenTerminalSnapshot binds a launch (including its command) to the
// chosen configuration before it crosses any UI dispatch boundary.
func (s *AppState) OpenTerminalSnapshot(m domain.Machine, snippetCode string, reuseExisting bool) {
	target := launchTarget(&m)
	if !s.MatchesMachine(target) {
		return
	}
	machineID := target.ID
	req := TerminalRequest{
		target:        &target,
		ID:            s.seq.Add(1),
		MachineID:     machineID,
		SnippetCode:   snippetCode,
		ReuseExisting: reuseExisting,
		RequestedAt:   time.Now().UTC(),
	}
	s.reqMu.Lock()
	s.pendingTermReqs = append(s.pendingTermReqs, req)
	snap := append([]TerminalRequest(nil), s.pendingTermReqs...)
	s.reqMu.Unlock()

	autoOpen := reuseExisting || s.vault.Preferences().OpenInterfaceAutomatically
	s.post(func() {
		s.TerminalRequests.Set(snap)
		if autoOpen {
			id := machineID
			s.ActiveSessionMachineID.Set(&id)
			s.ActiveRoute.Set(RouteTerminal)
		}
	})
}

// ConsumeTerminalRequests atomically pops and returns pending terminal launch requests.
func (s *AppState) ConsumeTerminalRequests() []TerminalRequest {
	s.reqMu.Lock()
	if len(s.pendingTermReqs) == 0 {
		s.reqMu.Unlock()
		return nil
	}
	out := append([]TerminalRequest(nil), s.pendingTermReqs...)
	s.pendingTermReqs = nil
	s.reqMu.Unlock()

	s.post(func() {
		s.reqMu.Lock()
		snap := append([]TerminalRequest(nil), s.pendingTermReqs...)
		s.reqMu.Unlock()
		s.TerminalRequests.Set(snap)
	})
	valid := out[:0]
	for _, req := range out {
		if req.Local || (req.target != nil && s.MatchesMachine(*req.target)) {
			valid = append(valid, req)
		}
	}
	return valid
}

// Target returns an independent copy of the selected remote configuration.
func (r TerminalRequest) Target() domain.Machine { return launchTarget(r.target) }

// OpenSFTPForMachine queues an SFTP pane launch request and navigates to RouteFiles.
func (s *AppState) OpenSFTPForMachine(machineID uuid.UUID) {
	s.enqueueSFTPRequest(machineID, "", false)
}

// OpenSFTPAtPath queues an SFTP pane launch request at initialPath and navigates to RouteFiles.
func (s *AppState) OpenSFTPAtPath(machineID uuid.UUID, initialPath string) {
	s.enqueueSFTPRequest(machineID, initialPath, false)
}

func (s *AppState) enqueueSFTPRequest(machineID uuid.UUID, initialPath string, reuseExisting bool) {
	if m, ok := s.MachineByID(machineID); ok {
		s.OpenSFTPSnapshot(m, initialPath, reuseExisting)
	}
}

// Target returns the configuration selected by the caller, independent of
// later edits to the server or the caller's own copy.
func (r SFTPRequest) Target() domain.Machine {
	return launchTarget(r.target)
}

func launchTarget(target *domain.Machine) domain.Machine {
	if target == nil {
		return domain.Machine{}
	}
	m := target.SyncContent()
	if m.AssociatedIdentity != nil {
		id := *m.AssociatedIdentity
		m.AssociatedIdentity = &id
	}
	return m
}

// OpenSFTPSnapshot keeps the terminal's selected endpoint with its path until
// the Files view consumes the launch, including when it opens off-route.
func (s *AppState) OpenSFTPSnapshot(m domain.Machine, initialPath string, reuseExisting bool) {
	machineID := m.ID
	target, ok := s.MachineByID(machineID)
	if !ok || !reflect.DeepEqual(target.SyncContent(), m.SyncContent()) {
		return
	}
	req := SFTPRequest{
		target:        &target,
		ID:            s.seq.Add(1),
		MachineID:     machineID,
		InitialPath:   initialPath,
		ReuseExisting: reuseExisting,
		RequestedAt:   time.Now().UTC(),
	}
	s.reqMu.Lock()
	s.pendingSFTPReqs = append(s.pendingSFTPReqs, req)
	snap := append([]SFTPRequest(nil), s.pendingSFTPReqs...)
	s.reqMu.Unlock()

	autoOpen := reuseExisting || s.vault.Preferences().OpenInterfaceAutomatically
	s.post(func() {
		s.SFTPRequests.Set(snap)
		if autoOpen {
			id := machineID
			s.ActiveSessionMachineID.Set(&id)
			s.ActiveRoute.Set(RouteFiles)
		}
	})
}

// ConsumeSFTPRequests atomically pops and returns pending SFTP launch requests.
func (s *AppState) ConsumeSFTPRequests() []SFTPRequest {
	s.reqMu.Lock()
	if len(s.pendingSFTPReqs) == 0 {
		s.reqMu.Unlock()
		return nil
	}
	out := append([]SFTPRequest(nil), s.pendingSFTPReqs...)
	s.pendingSFTPReqs = nil
	s.reqMu.Unlock()

	s.post(func() {
		s.reqMu.Lock()
		snap := append([]SFTPRequest(nil), s.pendingSFTPReqs...)
		s.reqMu.Unlock()
		s.SFTPRequests.Set(snap)
	})
	valid := out[:0]
	for _, req := range out {
		if req.target != nil && s.MatchesMachine(*req.target) {
			valid = append(valid, req)
		}
	}
	return valid
}

// ToggleSidebar collapses or expands the desktop navigation sidebar.
func (s *AppState) ToggleSidebar() {
	s.post(func() {
		s.SidebarCollapsed.Set(!s.SidebarCollapsed.Peek())
	})
}

// OpenLocalTerminal enqueues a local shell terminal request and switches to RouteTerminal.
func (s *AppState) OpenLocalTerminal() {
	req := TerminalRequest{
		ID:          s.seq.Add(1),
		Local:       true,
		RequestedAt: time.Now().UTC(),
	}
	s.reqMu.Lock()
	s.pendingTermReqs = append(s.pendingTermReqs, req)
	snap := append([]TerminalRequest(nil), s.pendingTermReqs...)
	s.reqMu.Unlock()

	s.post(func() {
		s.TerminalRequests.Set(snap)
		s.ActiveSessionMachineID.Set(nil)
		s.ActiveRoute.Set(RouteTerminal)
	})
}

// ForgetKnownHostForMachine removes any TOFU known_host entry matching m's address and port.
// Returns true if an entry was found and removed.
func (s *AppState) ForgetKnownHostForMachine(m domain.Machine) (bool, error) {
	addr := strings.TrimSpace(m.RemoteAddress)
	if addr == "" {
		return false, nil
	}
	portNum, err := m.Port()
	if err != nil {
		portNum = domain.DefaultSSHPort
	}
	canonical := domain.KnownHostName(addr, portNum)
	bracketed := fmt.Sprintf("[%s]:%d", addr, portNum)
	plain := fmt.Sprintf("%s:%d", addr, portNum)
	removed := false
	for _, kh := range s.vault.KnownHosts() {
		name := strings.TrimSpace(kh.Name)
		if strings.EqualFold(name, canonical) || strings.EqualFold(name, bracketed) || strings.EqualFold(name, plain) || (portNum == domain.DefaultSSHPort && strings.EqualFold(name, addr)) {
			if err := s.vault.DeleteKnownHost(kh.ID); err != nil {
				return removed, err
			}
			removed = true
		}
	}
	if removed {
		s.refreshKnownHosts()
		s.scheduleAutoSyncIfEnabled()
	}
	return removed, nil
}

// OpenMonitorForMachine adds machineID to OpenMonitorIDs (if not already present)
// and switches to RouteMonitor for that server.
func (s *AppState) OpenMonitorForMachine(machineID uuid.UUID) {
	s.post(func() {
		cur := s.OpenMonitorIDs.Peek()
		found := false
		for _, id := range cur {
			if id == machineID {
				found = true
				break
			}
		}
		if !found {
			next := append(append([]uuid.UUID(nil), cur...), machineID)
			s.monitorSessions[machineID] = uuid.New()
			s.OpenMonitorIDs.Set(next)
		}
		id := machineID
		s.ActiveSessionMachineID.Set(&id)
		s.ActiveRoute.Set(RouteMonitor)
	})
}

// CloseMonitorForMachine removes machineID from OpenMonitorIDs and navigates back
// to RouteHome if it was the active monitor session.
func (s *AppState) CloseMonitorForMachine(machineID uuid.UUID) {
	s.CloseMonitorSession(machineID, uuid.Nil)
}

// MonitorSessionID identifies the currently open monitor on the UI thread.
// Read OpenMonitorIDs first to subscribe to session changes.
func (s *AppState) MonitorSessionID(machineID uuid.UUID) uuid.UUID {
	return s.monitorSessions[machineID]
}

// CloseMonitorSession checks the captured token at dispatch time so a queued
// confirmation cannot close a newly reopened monitor on the same machine.
func (s *AppState) CloseMonitorSession(machineID, sessionID uuid.UUID) {
	s.post(func() {
		if sessionID != uuid.Nil && s.monitorSessions[machineID] != sessionID {
			return
		}
		delete(s.monitorSessions, machineID)
		cur := s.OpenMonitorIDs.Peek()
		next := make([]uuid.UUID, 0, len(cur))
		for _, id := range cur {
			if id != machineID {
				next = append(next, id)
			}
		}
		s.OpenMonitorIDs.Set(next)
		if s.ActiveRoute.Peek() == RouteMonitor {
			if active := s.ActiveSessionMachineID.Peek(); active != nil && *active == machineID {
				s.ActiveSessionMachineID.Set(nil)
				s.ActiveRoute.Set(RouteHome)
			}
		}
	})
}

// SetActiveSessionMachine updates ActiveSessionMachineID (nil clears it).
func (s *AppState) SetActiveSessionMachine(machineID *uuid.UUID) {
	var cp *uuid.UUID
	if machineID != nil {
		v := *machineID
		cp = &v
	}
	s.post(func() { s.ActiveSessionMachineID.Set(cp) })
}

// SwitchServerTool switches between Terminal, Files, and Monitor for machineID,
// reusing an existing session tab/pane for that machine when already open.
func (s *AppState) SwitchServerTool(machineID uuid.UUID, tool ServerTool) {
	switch tool {
	case ToolTerminal:
		s.enqueueTerminalRequest(machineID, "", true)
	case ToolFiles:
		s.enqueueSFTPRequest(machineID, "", true)
	case ToolMonitor:
		s.OpenMonitorForMachine(machineID)
	}
}

// OpenServerEditor opens the global Server Editor modal (nil = new server, non-nil = edit).
func (s *AppState) OpenServerEditor(machineID *uuid.UUID) {
	var cp *uuid.UUID
	if machineID != nil {
		v := *machineID
		cp = &v
	}
	s.post(func() { s.EditorTarget.Set(&EditorRequest{MachineID: cp}) })
}

// CloseServerEditor closes the global Server Editor modal.
func (s *AppState) CloseServerEditor() {
	s.post(func() { s.EditorTarget.Set(nil) })
}

// --- Preferences & i18n ---

// UpdatePreferences mutates a copy of Preferences, validates and persists it,
// mirrors synced preference keys to PreferenceItems, and updates the signal.
func (s *AppState) UpdatePreferences(fn func(*domain.Preferences)) error {
	if fn == nil {
		return errors.New("state: UpdatePreferences callback must not be nil")
	}
	prev := s.vault.Preferences()
	prefs := prev
	fn(&prefs)
	if err := s.vault.SetPreferences(prefs); err != nil {
		return err
	}
	if err := persistSyncedPreferenceItems(s.vault, prefs); err != nil {
		return err
	}
	if loc, err := i18n.ParseLocale(prefs.Locale); err == nil {
		if err := s.catalog.SetLocale(loc); err == nil {
			s.post(func() { s.Locale.Set(loc) })
		}
	}
	s.post(func() { s.Preferences.Set(prefs) })
	if prev.LiveMonitorEnabled != prefs.LiveMonitorEnabled || prev.MonitorIntervalSeconds != prefs.MonitorIntervalSeconds {
		s.ReconfigureLiveMonitor()
	}
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// SetLocale validates and switches the active UI locale and persists it to Preferences.
func (s *AppState) SetLocale(loc i18n.Locale) error {
	if err := s.catalog.SetLocale(loc); err != nil {
		return err
	}
	prefs := s.vault.Preferences()
	prefs.Locale = string(loc)
	if err := s.vault.SetPreferences(prefs); err != nil {
		return err
	}
	if err := persistSyncedPreferenceItems(s.vault, prefs); err != nil {
		return err
	}
	s.post(func() {
		s.Locale.Set(loc)
		s.Preferences.Set(prefs)
	})
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// T resolves a localized string using the reactive Locale signal (safe inside MyGo view bindings!).
func (s *AppState) T(key i18n.Key) string {
	loc := s.Locale.Get()
	val, err := s.catalog.Lookup(loc, key)
	if err != nil {
		panic(err.Error())
	}
	return val
}

// Tf formats a localized string template using the reactive Locale signal.
func (s *AppState) Tf(key i18n.Key, args ...any) string {
	return fmt.Sprintf(s.T(key), args...)
}

// TLoc resolves a localized string for an explicit locale (safe inside DynamicOn(Locale.Get) builders).
func (s *AppState) TLoc(loc i18n.Locale, key i18n.Key) string {
	val, err := s.catalog.Lookup(loc, key)
	if err != nil {
		panic(err.Error())
	}
	return val
}

// TfLoc formats a localized string template for an explicit locale.
func (s *AppState) TfLoc(loc i18n.Locale, key i18n.Key, args ...any) string {
	return fmt.Sprintf(s.TLoc(loc, key), args...)
}

// TPeek resolves a localized string without subscribing to the Locale signal
// (use inside event handlers, context menus, and background callbacks).
func (s *AppState) TPeek(key i18n.Key) string {
	return s.TLoc(s.Locale.Peek(), key)
}

// TfPeek formats a localized string template without subscribing to Locale.
func (s *AppState) TfPeek(key i18n.Key, args ...any) string {
	return fmt.Sprintf(s.TPeek(key), args...)
}

// vaultKnownHostStore adapts store.VaultStore to ssh.KnownHostStore.
type vaultKnownHostStore struct {
	vault    *store.VaultStore
	onMutate func()
}

func (v *vaultKnownHostStore) LookupKnownHost(host string, port int) (domain.KnownHost, bool, error) {
	name := domain.KnownHostName(host, port)
	kh, err := v.vault.KnownHostByName(name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return domain.KnownHost{}, false, nil
		}
		return domain.KnownHost{}, false, err
	}
	return kh, true, nil
}

func (v *vaultKnownHostStore) SaveKnownHost(entry domain.KnownHost) error {
	if err := v.vault.UpsertKnownHost(entry); err != nil {
		return err
	}
	if v.onMutate != nil {
		v.onMutate()
	}
	return nil
}

func (v *vaultKnownHostStore) DeleteKnownHost(host string, port int) error {
	name := domain.KnownHostName(host, port)
	if err := v.vault.DeleteKnownHostByName(name); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	if v.onMutate != nil {
		v.onMutate()
	}
	return nil
}
