package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/delete-cloud/tamio-mygo/internal/crypto"
	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

const (
	// VaultFileName is the encrypted vault filename inside the application data directory.
	VaultFileName = "vault.enc"
	// CorruptSuffix is appended once when preserving an unreadable vault.enc.
	CorruptSuffix = ".corrupt"
	// VaultSchemaVersion is the current on-disk JSON schema version inside vault.enc.
	VaultSchemaVersion = 1
	// DefaultDebounceDuration matches Tamio's 1.5s encrypted write coalescing window.
	DefaultDebounceDuration = 1500 * time.Millisecond
	// maxFlushRetryDelay caps exponential backoff when a debounced Flush fails transiently.
	maxFlushRetryDelay = 30 * time.Second
)

// VaultData is the plaintext JSON structure encrypted inside vault.enc.
type VaultData struct {
	SchemaVersion    int                     `json:"schemaVersion"`
	DeviceID         string                  `json:"deviceId"`
	Machines         []domain.Machine        `json:"machines"`
	Identities       []domain.Identity       `json:"identities"`
	Snippets         []domain.Snippet        `json:"snippets"`
	PortForwards     []domain.PortForward    `json:"portForwards"`
	KnownHosts       []domain.KnownHost      `json:"knownHosts"`
	Preferences      domain.Preferences      `json:"preferences"`
	PreferenceItems  []domain.PreferenceItem `json:"preferenceItems"`
	Activity         []domain.AgentActivity  `json:"activity"`
	SyncState        domain.SyncState        `json:"syncState"`
	BackupProfiles   []domain.BackupProfile  `json:"backupProfiles"`
	BackupSecrets    []domain.BackupSecret   `json:"backupSecrets"`
	MCPAlwaysAllowed []string                `json:"mcpAlwaysAllowed"`
}

func newDefaultVaultData() VaultData {
	return VaultData{
		SchemaVersion:    VaultSchemaVersion,
		DeviceID:         uuid.NewString(),
		Machines:         []domain.Machine{},
		Identities:       []domain.Identity{},
		Snippets:         []domain.Snippet{},
		PortForwards:     []domain.PortForward{},
		KnownHosts:       []domain.KnownHost{},
		Preferences:      domain.DefaultPreferences(),
		PreferenceItems:  []domain.PreferenceItem{},
		Activity:         []domain.AgentActivity{},
		SyncState:        domain.NewSyncState(),
		BackupProfiles:   []domain.BackupProfile{},
		BackupSecrets:    []domain.BackupSecret{},
		MCPAlwaysAllowed: []string{},
	}
}

func normalizeVaultData(d *VaultData) {
	if d.SchemaVersion == 0 {
		d.SchemaVersion = VaultSchemaVersion
	}
	if strings.TrimSpace(d.DeviceID) == "" {
		d.DeviceID = uuid.NewString()
	}
	if d.Machines == nil {
		d.Machines = []domain.Machine{}
	}
	if d.Identities == nil {
		d.Identities = []domain.Identity{}
	}
	if d.Snippets == nil {
		d.Snippets = []domain.Snippet{}
	}
	if d.PortForwards == nil {
		d.PortForwards = []domain.PortForward{}
	}
	if d.KnownHosts == nil {
		d.KnownHosts = []domain.KnownHost{}
	}
	if d.Preferences.Appearance == "" {
		d.Preferences = domain.DefaultPreferences()
	}
	if d.PreferenceItems == nil {
		d.PreferenceItems = []domain.PreferenceItem{}
	}
	if d.Activity == nil {
		d.Activity = []domain.AgentActivity{}
	}
	normalizeSyncState(&d.SyncState, true)
	if d.BackupProfiles == nil {
		d.BackupProfiles = []domain.BackupProfile{}
	}
	if d.BackupSecrets == nil {
		d.BackupSecrets = []domain.BackupSecret{}
	}
	if d.MCPAlwaysAllowed == nil {
		d.MCPAlwaysAllowed = []string{}
	}
}

func normalizeSyncState(st *domain.SyncState, allowPending bool) {
	if st.Machines == nil {
		st.Machines = make(map[string]domain.SyncStamp)
	}
	if st.Identities == nil {
		st.Identities = make(map[string]domain.SyncStamp)
	}
	if st.Snippets == nil {
		st.Snippets = make(map[string]domain.SyncStamp)
	}
	if st.PortForwards == nil {
		st.PortForwards = make(map[string]domain.SyncStamp)
	}
	if st.KnownHosts == nil {
		st.KnownHosts = make(map[string]domain.SyncStamp)
	}
	if st.Preferences == nil {
		st.Preferences = make(map[string]domain.SyncStamp)
	}
	if !allowPending || len(st.PendingPublished) == 0 {
		st.PendingPublished = nil
		return
	}
	cleaned := make(map[string]domain.SyncState, len(st.PendingPublished))
	for scope, sub := range st.PendingPublished {
		if strings.TrimSpace(scope) == "" {
			continue
		}
		normalizeSyncState(&sub, false)
		cleaned[scope] = sub
	}
	if len(cleaned) == 0 {
		st.PendingPublished = nil
	} else {
		st.PendingPublished = cleaned
	}
}

// VaultOption configures VaultStore behavior.
type VaultOption func(*vaultOptions)

type vaultOptions struct {
	debounce time.Duration
}

// WithDebounce overrides the default 1.5s write debounce interval (useful in tests).
func WithDebounce(d time.Duration) VaultOption {
	return func(o *vaultOptions) {
		if d > 0 {
			o.debounce = d
		}
	}
}

// VaultStore is the thread-safe encrypted local store for all Tamio entities,
// backup profiles/secrets, sync state, and preferences.
type VaultStore struct {
	dataDir   string
	vaultPath string
	ks        KeyStore
	debounce  time.Duration

	mu                    sync.RWMutex
	writeMu               sync.Mutex
	cipher                *crypto.VaultCipher
	data                  VaultData
	dirty                 bool
	closed                bool
	generation            uint64
	syncGeneration        uint64
	readOnly              bool
	readOnlyReason        error
	recoveredFromCorrupt  bool
	corruptBackupPath     string
	debounceTimer        *time.Timer
	flushRetryDelay      time.Duration
	onChangeHooks        []func()
	lastAsyncFlushErr    error
}

// OpenVault initializes a VaultStore backed by <dataDir>/vault.enc and ks.
//
// Safety guarantees (matching Tamio):
//   - Only the 32-byte master key (and optional sync passphrase) live in ks.
//   - If ks is unavailable or vault.enc exists while its master key is missing,
//     VaultStore enters read-only safety mode with an ephemeral key so existing
//     encrypted bytes are never overwritten.
//   - If vault.enc exists and cannot be decrypted or decoded, the original raw
//     bytes are preserved once at vault.enc.corrupt (mode 0600) before recovery.
func OpenVault(dataDir string, ks KeyStore, opts ...VaultOption) (*VaultStore, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, fmt.Errorf("store: dataDir must not be empty")
	}
	if ks == nil {
		return nil, fmt.Errorf("store: keystore must not be nil")
	}

	cfg := vaultOptions{debounce: DefaultDebounceDuration}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("store: create data dir: %w", err)
	}
	if err := restrictPathPermissions(dataDir); err != nil {
		return nil, err
	}

	vaultPath := filepath.Join(dataDir, VaultFileName)
	vaultInfo, statErr := os.Lstat(vaultPath)
	vaultExists := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, fmt.Errorf("store: stat vault file: %w", statErr)
	}
	if vaultExists && !vaultInfo.Mode().IsRegular() {
		return nil, fmt.Errorf("store: vault path %s is not a regular file (mode %s)", vaultPath, vaultInfo.Mode())
	}

	vs := &VaultStore{
		dataDir:   dataDir,
		vaultPath: vaultPath,
		ks:        ks,
		debounce:  cfg.debounce,
		data:      newDefaultVaultData(),
	}

	// Step 1: Load or initialize the 32-byte vault master key.
	masterKey, getErr := ks.Get(MasterKeyName)
	switch {
	case getErr == nil:
		if len(masterKey) != crypto.MasterKeySize {
			crypto.ZeroBytes(masterKey)
			return nil, fmt.Errorf("%w: stored vault master key has invalid length %d", crypto.ErrInvalidKey, len(masterKey))
		}
		vc, err := crypto.NewVaultCipher(masterKey)
		crypto.ZeroBytes(masterKey)
		if err != nil {
			return nil, err
		}
		vs.cipher = vc

	case errors.Is(getErr, ErrKeyNotFound):
		if vaultExists {
			// A vault file exists on disk without its master key: never overwrite it.
			// Preserve a .corrupt backup copy once and start in read-only safety mode.
			if raw, readErr := os.ReadFile(vaultPath); readErr == nil {
				if backupPath, bErr := backupCorruptOnce(vaultPath, raw); bErr == nil {
					vs.corruptBackupPath = backupPath
				}
			}
			if err := vs.enterReadOnlySafetyMode(fmt.Errorf("vault file exists without master key in keystore: %w", getErr)); err != nil {
				return nil, err
			}
			return vs, nil
		}
		newKey, err := crypto.GenerateMasterKey()
		if err != nil {
			return nil, err
		}
		if setErr := ks.Set(MasterKeyName, newKey); setErr != nil {
			crypto.ZeroBytes(newKey)
			if err := vs.enterReadOnlySafetyMode(fmt.Errorf("failed to persist new master key: %w", setErr)); err != nil {
				return nil, err
			}
			return vs, nil
		}
		vc, err := crypto.NewVaultCipher(newKey)
		crypto.ZeroBytes(newKey)
		if err != nil {
			return nil, err
		}
		vs.cipher = vc

	default:
		// Keystore read failed (e.g., locked keychain / user denied / unsupported OS):
		// stay read-only with an ephemeral key so disk data is left untouched.
		if err := vs.enterReadOnlySafetyMode(fmt.Errorf("master key unavailable from keystore: %w", getErr)); err != nil {
			return nil, err
		}
		return vs, nil
	}

	// Step 2: Load existing vault.enc if present.
	if vaultExists {
		raw, err := os.ReadFile(vaultPath)
		if err != nil {
			vs.cipher.Zeroize()
			return nil, fmt.Errorf("store: read vault file: %w", err)
		}
		plain, openErr := vs.cipher.Open(raw)
		if openErr != nil {
			backupPath, bErr := backupCorruptOnce(vaultPath, raw)
			if bErr != nil {
				vs.cipher.Zeroize()
				return nil, fmt.Errorf("store: vault decryption failed (%v) and corrupt backup failed: %w", openErr, bErr)
			}
			vs.recoveredFromCorrupt = true
			vs.corruptBackupPath = backupPath
			return vs, nil
		}
		defer crypto.ZeroBytes(plain)

		var loaded VaultData
		if decErr := json.Unmarshal(plain, &loaded); decErr != nil {
			backupPath, bErr := backupCorruptOnce(vaultPath, raw)
			if bErr != nil {
				vs.cipher.Zeroize()
				return nil, fmt.Errorf("store: vault decode failed (%v) and corrupt backup failed: %w", decErr, bErr)
			}
			vs.recoveredFromCorrupt = true
			vs.corruptBackupPath = backupPath
			return vs, nil
		}
		normalizeVaultData(&loaded)
		vs.data = loaded
	}

	return vs, nil
}

func (s *VaultStore) enterReadOnlySafetyMode(reason error) error {
	ephemeralKey, err := crypto.GenerateMasterKey()
	if err != nil {
		return err
	}
	vc, err := crypto.NewVaultCipher(ephemeralKey)
	crypto.ZeroBytes(ephemeralKey)
	if err != nil {
		return err
	}
	s.cipher = vc
	s.readOnly = true
	s.readOnlyReason = reason
	return nil
}

func backupCorruptOnce(vaultPath string, raw []byte) (string, error) {
	backupPath := vaultPath + CorruptSuffix
	if info, err := os.Lstat(backupPath); err == nil {
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("corrupt backup path %s is not a regular file", backupPath)
		}
		// Preserve the first corrupt snapshot intact; never overwrite it.
		return backupPath, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("stat corrupt backup: %w", err)
	}
	if err := atomicWriteFile(backupPath, raw, 0o600); err != nil {
		return "", fmt.Errorf("write corrupt backup: %w", err)
	}
	return backupPath, nil
}

func atomicWriteFile(dstPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dstPath)
	base := filepath.Base(dstPath)

	tmp, err := os.CreateTemp(dir, base+".tmp.*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := restrictPathPermissions(tmpPath); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("fsync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return fmt.Errorf("atomic rename: %w", err)
	}
	cleanup = false

	// Best-effort parent directory fsync on filesystems that support it.
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// --- Status & lifecycle ---

// VaultPath returns the full path to vault.enc.
func (s *VaultStore) VaultPath() string { return s.vaultPath }

// IsReadOnly reports whether the vault is running with an ephemeral key in read-only safety mode.
func (s *VaultStore) IsReadOnly() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readOnly
}

// SavesChanges reports whether changes are persisted to disk (inverse of IsReadOnly).
func (s *VaultStore) SavesChanges() bool { return !s.IsReadOnly() }

// ReadOnlyReason returns the underlying reason when IsReadOnly() is true, else nil.
func (s *VaultStore) ReadOnlyReason() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readOnlyReason
}

// RecoveredFromCorruption reports whether OpenVault encountered an unreadable vault.enc
// and backed it up to CorruptBackupPath().
func (s *VaultStore) RecoveredFromCorruption() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.recoveredFromCorrupt
}

// CorruptBackupPath returns the path of vault.enc.corrupt if a corrupt backup was created.
func (s *VaultStore) CorruptBackupPath() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.corruptBackupPath
}

// DeviceID returns the persistent unique identifier for this device.
func (s *VaultStore) DeviceID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data.DeviceID
}

// Generation returns the monotonically increasing mutation counter.
func (s *VaultStore) Generation() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.generation
}

// SyncGeneration returns the monotonically increasing counter bumped ONLY on
// sync-relevant mutations (excluding pure device-local connection telemetry,
// backup profile/secret updates, and MCP always-allowed client updates).
func (s *VaultStore) SyncGeneration() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.syncGeneration
}

// LastAsyncFlushError returns the last error encountered by a debounced background flush, if any.
func (s *VaultStore) LastAsyncFlushError() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastAsyncFlushErr
}

// OnChange registers a callback invoked asynchronously after every committed mutation.
func (s *VaultStore) OnChange(fn func()) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onChangeHooks = append(s.onChangeHooks, fn)
}

// Flush immediately encrypts and atomically persists any pending changes to vault.enc.
// Returns ErrReadOnly in read-only safety mode.
func (s *VaultStore) Flush() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return fmt.Errorf("store: vault is closed")
	}
	if s.readOnly {
		s.mu.Unlock()
		return ErrReadOnly
	}
	if s.debounceTimer != nil {
		s.debounceTimer.Stop()
		s.debounceTimer = nil
	}
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}
	snapshot := cloneVaultData(s.data)
	snapGen := s.generation
	cipherRef := s.cipher
	s.mu.Unlock()

	var flushErr error
	plain, err := json.Marshal(snapshot)
	if err != nil {
		flushErr = fmt.Errorf("store: marshal vault: %w", err)
	} else {
		sealed, sealErr := cipherRef.Seal(plain)
		crypto.ZeroBytes(plain)
		if sealErr != nil {
			flushErr = fmt.Errorf("store: encrypt vault: %w", sealErr)
		} else if writeErr := atomicWriteFile(s.vaultPath, sealed, 0o600); writeErr != nil {
			flushErr = fmt.Errorf("store: write vault: %w", writeErr)
		}
	}

	s.mu.Lock()
	if flushErr != nil {
		s.rearmFlushRetryLocked(flushErr)
		s.mu.Unlock()
		return flushErr
	}
	if s.generation == snapGen {
		s.dirty = false
	}
	s.lastAsyncFlushErr = nil
	s.flushRetryDelay = 0
	s.mu.Unlock()
	return nil
}

// Close marks the vault closed before flushing any pending dirty changes so no
// concurrent committed mutation can be dropped, then zeroizes key material.
func (s *VaultStore) Close() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	if s.debounceTimer != nil {
		s.debounceTimer.Stop()
		s.debounceTimer = nil
	}
	s.closed = true
	shouldFlush := !s.readOnly && s.dirty
	var snapshot VaultData
	var cipherRef *crypto.VaultCipher
	if shouldFlush {
		snapshot = cloneVaultData(s.data)
		cipherRef = s.cipher
	}
	s.mu.Unlock()

	var flushErr error
	if shouldFlush && cipherRef != nil {
		plain, err := json.Marshal(snapshot)
		if err != nil {
			flushErr = fmt.Errorf("store: marshal vault: %w", err)
		} else {
			sealed, sealErr := cipherRef.Seal(plain)
			crypto.ZeroBytes(plain)
			if sealErr != nil {
				flushErr = fmt.Errorf("store: encrypt vault: %w", sealErr)
			} else if writeErr := atomicWriteFile(s.vaultPath, sealed, 0o600); writeErr != nil {
				flushErr = fmt.Errorf("store: write vault: %w", writeErr)
			}
		}
	}

	s.mu.Lock()
	if flushErr == nil && shouldFlush {
		s.dirty = false
		s.lastAsyncFlushErr = nil
	}
	if s.cipher != nil {
		s.cipher.Zeroize()
	}
	s.mu.Unlock()
	return flushErr
}

// mutate runs fn under write lock, enforces read-only safety mode,
// bumps both generation and syncGeneration, schedules debounced persistence,
// and fires change hooks.
func (s *VaultStore) mutate(fn func(d *VaultData) error) error {
	return s.mutateWithScope(true, func(d *VaultData) (bool, error) {
		if err := fn(d); err != nil {
			return false, err
		}
		return true, nil
	})
}

// mutateLocal runs a device-local mutation under write lock. When changed is true,
// it bumps generation and schedules debounced persistence WITHOUT bumping syncGeneration.
func (s *VaultStore) mutateLocal(fn func(d *VaultData) (bool, error)) error {
	return s.mutateWithScope(false, fn)
}

func (s *VaultStore) mutateWithScope(syncRelevant bool, fn func(d *VaultData) (bool, error)) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return fmt.Errorf("store: vault is closed")
	}
	if s.readOnly {
		s.mu.Unlock()
		return ErrReadOnly
	}
	changed, err := fn(&s.data)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if !changed {
		s.mu.Unlock()
		return nil
	}
	s.dirty = true
	s.generation++
	if syncRelevant {
		s.syncGeneration++
	}
	s.flushRetryDelay = 0
	s.scheduleDebounceLocked(s.debounce)
	hooks := append([]func(){}, s.onChangeHooks...)
	s.mu.Unlock()

	for _, h := range hooks {
		h()
	}
	return nil
}

func (s *VaultStore) rearmFlushRetryLocked(err error) {
	if s.closed || s.readOnly {
		return
	}
	s.lastAsyncFlushErr = err
	if !s.dirty {
		return
	}
	nextDelay := s.flushRetryDelay * 2
	if nextDelay < s.debounce {
		nextDelay = s.debounce
	}
	if nextDelay > maxFlushRetryDelay {
		nextDelay = maxFlushRetryDelay
	}
	s.flushRetryDelay = nextDelay
	s.scheduleDebounceLocked(nextDelay)
}

func (s *VaultStore) scheduleDebounceLocked(delay time.Duration) {
	if s.debounceTimer != nil {
		s.debounceTimer.Stop()
	}
	s.debounceTimer = time.AfterFunc(delay, func() {
		_ = s.Flush()
	})
}

// --- Sync passphrase helpers (stored directly in OS KeyStore, <= 2560B) ---

// HasSyncPassphrase checks presence without making a string copy of the secret.
func (s *VaultStore) HasSyncPassphrase() (bool, error) {
	raw, err := s.ks.Get(SyncPassphraseKeyName)
	defer crypto.ZeroBytes(raw)
	if errors.Is(err, ErrKeyNotFound) {
		return false, nil
	}
	return err == nil && len(raw) != 0, err
}

// SyncPassphrase reads the sync passphrase from KeyStore.
func (s *VaultStore) SyncPassphrase() (string, error) {
	raw, err := s.ks.Get(SyncPassphraseKeyName)
	if err != nil {
		return "", err
	}
	defer crypto.ZeroBytes(raw)
	return string(raw), nil
}

// SetSyncPassphrase validates and persists the sync passphrase in KeyStore.
func (s *VaultStore) SetSyncPassphrase(passphrase string) error {
	if err := crypto.ValidatePassphrase(passphrase); err != nil {
		return err
	}
	buf := []byte(crypto.NormalizePassphrase(passphrase))
	defer crypto.ZeroBytes(buf)
	return s.ks.Set(SyncPassphraseKeyName, buf)
}

// DeleteSyncPassphrase removes the sync passphrase from KeyStore.
func (s *VaultStore) DeleteSyncPassphrase() error {
	return s.ks.Delete(SyncPassphraseKeyName)
}

// --- Machines ---

func (s *VaultStore) Machines() []domain.Machine {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneMachines(s.data.Machines)
}

func (s *VaultStore) Machine(id uuid.UUID) (domain.Machine, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, m := range s.data.Machines {
		if m.ID == id {
			return cloneMachine(m), nil
		}
	}
	return domain.Machine{}, fmt.Errorf("%w: machine %s", ErrNotFound, id)
}

func (s *VaultStore) UpsertMachine(m domain.Machine) error {
	if err := m.Validate(); err != nil {
		return err
	}
	cp := cloneMachine(m)
	return s.mutate(func(d *VaultData) error {
		for i := range d.Machines {
			if d.Machines[i].ID == cp.ID {
				d.Machines[i] = cp
				return nil
			}
		}
		d.Machines = append(d.Machines, cp)
		return nil
	})
}

func (s *VaultStore) DeleteMachine(id uuid.UUID) error {
	return s.mutate(func(d *VaultData) error {
		d.Machines = slices.DeleteFunc(d.Machines, func(m domain.Machine) bool { return m.ID == id })
		return nil
	})
}

// RecordMachineConnection atomically updates ONLY LastConnection and LastBanner
// for machine id if it still exists. Returns nil (no-op) if the machine has been
// deleted, never resurrects deleted machines, never clobbers concurrent edits,
// and does NOT bump SyncGeneration().
func (s *VaultStore) RecordMachineConnection(id uuid.UUID, when time.Time, banner string) error {
	trimmedBanner := strings.TrimSpace(banner)
	return s.mutateLocal(func(d *VaultData) (bool, error) {
		for i := range d.Machines {
			if d.Machines[i].ID == id {
				changed := false
				if !when.IsZero() {
					ts := when.UTC()
					if !d.Machines[i].LastConnection.Equal(ts) {
						d.Machines[i].LastConnection = ts
						changed = true
					}
				}
				if trimmedBanner != "" && d.Machines[i].LastBanner != trimmedBanner {
					d.Machines[i].LastBanner = trimmedBanner
					changed = true
				}
				return changed, nil
			}
		}
		return false, nil
	})
}

// --- Identities ---

func (s *VaultStore) Identities() []domain.Identity {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneIdentities(s.data.Identities)
}

func (s *VaultStore) SharedIdentities() []domain.Identity {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Identity, 0, len(s.data.Identities))
	for _, id := range s.data.Identities {
		if !id.IsPrivate() {
			out = append(out, cloneIdentity(id))
		}
	}
	return out
}

func (s *VaultStore) Identity(id uuid.UUID) (domain.Identity, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.data.Identities {
		if item.ID == id {
			return cloneIdentity(item), nil
		}
	}
	return domain.Identity{}, fmt.Errorf("%w: identity %s", ErrNotFound, id)
}

func (s *VaultStore) UpsertIdentity(id domain.Identity) error {
	if err := id.Validate(); err != nil {
		return err
	}
	cp := cloneIdentity(id)
	return s.mutate(func(d *VaultData) error {
		for i := range d.Identities {
			if d.Identities[i].ID == cp.ID {
				d.Identities[i] = cp
				return nil
			}
		}
		d.Identities = append(d.Identities, cp)
		return nil
	})
}

func (s *VaultStore) DeleteIdentity(id uuid.UUID) error {
	return s.mutate(func(d *VaultData) error {
		d.Identities = slices.DeleteFunc(d.Identities, func(item domain.Identity) bool { return item.ID == id })
		return nil
	})
}

// --- Snippets ---

func (s *VaultStore) Snippets() []domain.Snippet {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneSnippets(s.data.Snippets)
}

func (s *VaultStore) Snippet(id uuid.UUID) (domain.Snippet, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, sn := range s.data.Snippets {
		if sn.ID == id {
			return cloneSnippet(sn), nil
		}
	}
	return domain.Snippet{}, fmt.Errorf("%w: snippet %s", ErrNotFound, id)
}

func (s *VaultStore) UpsertSnippet(sn domain.Snippet) error {
	if err := sn.Validate(); err != nil {
		return err
	}
	cp := cloneSnippet(sn)
	return s.mutate(func(d *VaultData) error {
		for i := range d.Snippets {
			if d.Snippets[i].ID == cp.ID {
				d.Snippets[i] = cp
				return nil
			}
		}
		d.Snippets = append(d.Snippets, cp)
		return nil
	})
}

func (s *VaultStore) DeleteSnippet(id uuid.UUID) error {
	return s.mutate(func(d *VaultData) error {
		d.Snippets = slices.DeleteFunc(d.Snippets, func(sn domain.Snippet) bool { return sn.ID == id })
		return nil
	})
}

// --- PortForwards ---

func (s *VaultStore) PortForwards() []domain.PortForward {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return clonePortForwards(s.data.PortForwards)
}

func (s *VaultStore) PortForward(id uuid.UUID) (domain.PortForward, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, pf := range s.data.PortForwards {
		if pf.ID == id {
			return clonePortForward(pf), nil
		}
	}
	return domain.PortForward{}, fmt.Errorf("%w: portForward %s", ErrNotFound, id)
}

func (s *VaultStore) UpsertPortForward(pf domain.PortForward) error {
	if err := pf.Validate(); err != nil {
		return err
	}
	cp := clonePortForward(pf)
	return s.mutate(func(d *VaultData) error {
		for i := range d.PortForwards {
			if d.PortForwards[i].ID == cp.ID {
				d.PortForwards[i] = cp
				return nil
			}
		}
		d.PortForwards = append(d.PortForwards, cp)
		return nil
	})
}

func (s *VaultStore) DeletePortForward(id uuid.UUID) error {
	return s.mutate(func(d *VaultData) error {
		d.PortForwards = slices.DeleteFunc(d.PortForwards, func(pf domain.PortForward) bool { return pf.ID == id })
		return nil
	})
}

// --- KnownHosts ---

func (s *VaultStore) KnownHosts() []domain.KnownHost {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.KnownHost, len(s.data.KnownHosts))
	copy(out, s.data.KnownHosts)
	return out
}

func (s *VaultStore) KnownHostByName(name string) (domain.KnownHost, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, kh := range s.data.KnownHosts {
		if kh.Name == name {
			return kh, nil
		}
	}
	return domain.KnownHost{}, fmt.Errorf("%w: knownHost %q", ErrNotFound, name)
}

func (s *VaultStore) UpsertKnownHost(kh domain.KnownHost) error {
	if err := kh.Validate(); err != nil {
		return err
	}
	return s.mutate(func(d *VaultData) error {
		for i := range d.KnownHosts {
			if d.KnownHosts[i].ID == kh.ID || d.KnownHosts[i].Name == kh.Name {
				d.KnownHosts[i] = kh
				return nil
			}
		}
		d.KnownHosts = append(d.KnownHosts, kh)
		return nil
	})
}

func (s *VaultStore) DeleteKnownHost(id uuid.UUID) error {
	return s.mutate(func(d *VaultData) error {
		d.KnownHosts = slices.DeleteFunc(d.KnownHosts, func(kh domain.KnownHost) bool { return kh.ID == id })
		return nil
	})
}

func (s *VaultStore) DeleteKnownHostByName(name string) error {
	return s.mutate(func(d *VaultData) error {
		d.KnownHosts = slices.DeleteFunc(d.KnownHosts, func(kh domain.KnownHost) bool { return kh.Name == name })
		return nil
	})
}

func (s *VaultStore) ForgetAllKnownHosts() error {
	return s.mutate(func(d *VaultData) error {
		d.KnownHosts = []domain.KnownHost{}
		return nil
	})
}

// --- Preferences & PreferenceItems ---

func (s *VaultStore) Preferences() domain.Preferences {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return clonePreferences(s.data.Preferences)
}

func (s *VaultStore) SetPreferences(p domain.Preferences) error {
	if err := p.Validate(); err != nil {
		return err
	}
	cp := clonePreferences(p)
	return s.mutate(func(d *VaultData) error {
		d.Preferences = cp
		return nil
	})
}

func (s *VaultStore) PreferenceItems() []domain.PreferenceItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return clonePreferenceItems(s.data.PreferenceItems)
}

func (s *VaultStore) UpsertPreferenceItem(pi domain.PreferenceItem) error {
	if err := pi.Validate(); err != nil {
		return err
	}
	cp := clonePreferenceItem(pi)
	return s.mutate(func(d *VaultData) error {
		for i := range d.PreferenceItems {
			if d.PreferenceItems[i].ID == cp.ID || d.PreferenceItems[i].Key == cp.Key {
				d.PreferenceItems[i] = cp
				return nil
			}
		}
		d.PreferenceItems = append(d.PreferenceItems, cp)
		return nil
	})
}

func (s *VaultStore) DeletePreferenceItem(id uuid.UUID) error {
	return s.mutate(func(d *VaultData) error {
		d.PreferenceItems = slices.DeleteFunc(d.PreferenceItems, func(pi domain.PreferenceItem) bool { return pi.ID == id })
		return nil
	})
}

// --- AgentActivity ---

func (s *VaultStore) Activity() []domain.AgentActivity {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneActivities(s.data.Activity)
}

func (s *VaultStore) ActivityForMachine(machineID uuid.UUID) []domain.AgentActivity {
	s.mu.RLock()
	defer s.mu.RUnlock()
	target := machineID.String()
	out := make([]domain.AgentActivity, 0)
	for _, a := range s.data.Activity {
		if slices.Contains(a.Hosts, target) {
			out = append(out, cloneActivity(a))
		}
	}
	return out
}

// RecordActivity appends or updates an activity entry, sorting oldest-first and capping at ActivityLocalLimit.
func (s *VaultStore) RecordActivity(a domain.AgentActivity) error {
	if err := a.Validate(); err != nil {
		return err
	}
	cp := cloneActivity(a)
	return s.mutate(func(d *VaultData) error {
		insertOrMergeActivity(&d.Activity, cp)
		return nil
	})
}

// MergeActivity merges an incoming synced activity entry if it is newer than any existing entry with the same ID.
func (s *VaultStore) MergeActivity(a domain.AgentActivity) error {
	if err := a.Validate(); err != nil {
		return err
	}
	cp := cloneActivity(a)
	return s.mutate(func(d *VaultData) error {
		insertOrMergeActivity(&d.Activity, cp)
		return nil
	})
}

// ClearActivity removes all local activity entries and records SyncState.ActivityClearedAt.
func (s *VaultStore) ClearActivity(clearedAt time.Time) error {
	ts := clearedAt.UTC()
	return s.mutate(func(d *VaultData) error {
		d.Activity = []domain.AgentActivity{}
		d.SyncState.ActivityClearedAt = &ts
		return nil
	})
}

func insertOrMergeActivity(entries *[]domain.AgentActivity, incoming domain.AgentActivity) {
	for i := range *entries {
		if (*entries)[i].ID == incoming.ID {
			if incoming.LastChange().After((*entries)[i].LastChange()) {
				(*entries)[i] = incoming
			}
			return
		}
	}
	*entries = append(*entries, incoming)
	sort.SliceStable(*entries, func(i, j int) bool {
		if (*entries)[i].Date.Equal((*entries)[j].Date) {
			return (*entries)[i].ID.String() < (*entries)[j].ID.String()
		}
		return (*entries)[i].Date.Before((*entries)[j].Date)
	})
	if len(*entries) > domain.ActivityLocalLimit {
		*entries = append([]domain.AgentActivity(nil), (*entries)[len(*entries)-domain.ActivityLocalLimit:]...)
	}
}

// --- SyncState ---

func (s *VaultStore) SyncState() domain.SyncState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneSyncState(s.data.SyncState)
}

func (s *VaultStore) SetSyncState(state domain.SyncState) error {
	cp := cloneSyncState(state)
	return s.mutate(func(d *VaultData) error {
		d.SyncState = cp
		return nil
	})
}

// PendingPublishedSyncState returns locally-authored SyncStamps that were
// previously published to scope but not yet committed via ApplySyncBatchCAS.
func (s *VaultStore) PendingPublishedSyncState(scope string) (domain.SyncState, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.data.SyncState.PendingPublished == nil {
		return domain.SyncState{}, false
	}
	st, ok := s.data.SyncState.PendingPublished[scope]
	if !ok {
		return domain.SyncState{}, false
	}
	return cloneSyncStateWithoutPending(st), true
}

// SetPendingPublishedSyncState persists locally-authored published SyncStamps
// for scope inside the encrypted vault WITHOUT bumping SyncGeneration(), so
// recording them does not invalidate an in-flight sync CAS generation.
func (s *VaultStore) SetPendingPublishedSyncState(scope string, state domain.SyncState) error {
	trimmed := strings.TrimSpace(scope)
	if trimmed == "" {
		return fmt.Errorf("%w: pending published sync scope must not be empty", domain.ErrValidation)
	}
	cp := cloneSyncStateWithoutPending(state)
	return s.mutateLocal(func(d *VaultData) (bool, error) {
		if d.SyncState.PendingPublished == nil {
			d.SyncState.PendingPublished = make(map[string]domain.SyncState)
		}
		d.SyncState.PendingPublished[trimmed] = cp
		return true, nil
	})
}

// --- BackupProfiles & BackupSecrets ---

func (s *VaultStore) BackupProfiles() []domain.BackupProfile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneBackupProfiles(s.data.BackupProfiles)
}

func (s *VaultStore) BackupProfile(id uuid.UUID) (domain.BackupProfile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.data.BackupProfiles {
		if p.ID == id {
			return cloneBackupProfile(p), nil
		}
	}
	return domain.BackupProfile{}, fmt.Errorf("%w: backupProfile %s", ErrNotFound, id)
}

func (s *VaultStore) UpsertBackupProfile(p domain.BackupProfile) error {
	if err := p.Validate(); err != nil {
		return err
	}
	cp := cloneBackupProfile(p)
	return s.mutateLocal(func(d *VaultData) (bool, error) {
		for i := range d.BackupProfiles {
			if d.BackupProfiles[i].ID == cp.ID {
				d.BackupProfiles[i] = cp
				return true, nil
			}
		}
		d.BackupProfiles = append(d.BackupProfiles, cp)
		return true, nil
	})
}

// SaveBackupProfileAndSecret atomically validates and saves a BackupProfile and
// its optional paired BackupSecret under a single write lock, advancing
// CredentialVersion identically on both so concurrent sync readers can never
// observe a new endpoint paired with an old secret.
func (s *VaultStore) SaveBackupProfileAndSecret(profile domain.BackupProfile, secret *domain.BackupSecret) error {
	if err := profile.Validate(); err != nil {
		return err
	}
	cp := cloneBackupProfile(profile)
	var secCopy domain.BackupSecret
	hasSecret := secret != nil
	if hasSecret {
		secCopy = *secret
		if secCopy.ProfileID == uuid.Nil {
			secCopy.ProfileID = cp.ID
		}
		if secCopy.ProfileID != cp.ID {
			return fmt.Errorf("%w: backupSecret profileId %s does not match backupProfile id %s",
				domain.ErrValidation, secCopy.ProfileID, cp.ID)
		}
		if err := secCopy.Validate(); err != nil {
			return err
		}
	}
	return s.mutateLocal(func(d *VaultData) (bool, error) {
		var maxVer uint64
		profIdx := -1
		for i := range d.BackupProfiles {
			if d.BackupProfiles[i].ID == cp.ID {
				profIdx = i
				if d.BackupProfiles[i].CredentialVersion > maxVer {
					maxVer = d.BackupProfiles[i].CredentialVersion
				}
				break
			}
		}
		secIdx := -1
		for i := range d.BackupSecrets {
			if d.BackupSecrets[i].ProfileID == cp.ID {
				secIdx = i
				if d.BackupSecrets[i].CredentialVersion > maxVer {
					maxVer = d.BackupSecrets[i].CredentialVersion
				}
				break
			}
		}
		if cp.CredentialVersion > maxVer {
			maxVer = cp.CredentialVersion
		}
		if hasSecret && secCopy.CredentialVersion > maxVer {
			maxVer = secCopy.CredentialVersion
		}
		nextVer := maxVer + 1
		cp.CredentialVersion = nextVer

		if profIdx >= 0 {
			d.BackupProfiles[profIdx] = cp
		} else {
			d.BackupProfiles = append(d.BackupProfiles, cp)
		}

		if hasSecret {
			secCopy.CredentialVersion = nextVer
			if secIdx >= 0 {
				d.BackupSecrets[secIdx] = secCopy
			} else {
				d.BackupSecrets = append(d.BackupSecrets, secCopy)
			}
		} else if secIdx >= 0 {
			d.BackupSecrets[secIdx].CredentialVersion = nextVer
		}
		return true, nil
	})
}

// ActiveBackupProfileWithSecret atomically reads the active BackupProfile and
// its version-bound BackupSecret under a single read lock. Returns false if no
// backup profile is configured or if stored profile/secret CredentialVersions disagree.
func (s *VaultStore) ActiveBackupProfileWithSecret() (domain.BackupProfile, domain.BackupSecret, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.data.BackupProfiles) == 0 {
		return domain.BackupProfile{}, domain.BackupSecret{}, false
	}
	idx := 0
	if rawID := strings.TrimSpace(s.data.Preferences.ActiveBackupProfileID); rawID != "" {
		if parsed, err := uuid.Parse(rawID); err == nil && parsed != uuid.Nil {
			for i := range s.data.BackupProfiles {
				if s.data.BackupProfiles[i].ID == parsed {
					idx = i
					break
				}
			}
		}
	}
	prof := cloneBackupProfile(s.data.BackupProfiles[idx])
	sec := domain.BackupSecret{
		ProfileID:         prof.ID,
		CredentialVersion: prof.CredentialVersion,
	}
	for i := range s.data.BackupSecrets {
		if s.data.BackupSecrets[i].ProfileID == prof.ID {
			sec = s.data.BackupSecrets[i]
			if prof.CredentialVersion != sec.CredentialVersion {
				return domain.BackupProfile{}, domain.BackupSecret{}, false
			}
			break
		}
	}
	return prof, sec, true
}

// BackupProfileWithSecret atomically reads BackupProfile id and its version-bound
// BackupSecret under a single read lock.
func (s *VaultStore) BackupProfileWithSecret(id uuid.UUID) (domain.BackupProfile, domain.BackupSecret, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.data.BackupProfiles {
		if s.data.BackupProfiles[i].ID != id {
			continue
		}
		prof := cloneBackupProfile(s.data.BackupProfiles[i])
		sec := domain.BackupSecret{
			ProfileID:         prof.ID,
			CredentialVersion: prof.CredentialVersion,
		}
		for j := range s.data.BackupSecrets {
			if s.data.BackupSecrets[j].ProfileID == prof.ID {
				sec = s.data.BackupSecrets[j]
				if prof.CredentialVersion != sec.CredentialVersion {
					return domain.BackupProfile{}, domain.BackupSecret{}, fmt.Errorf(
						"%w: backupProfile %s credentialVersion %d does not match backupSecret credentialVersion %d",
						domain.ErrValidation, id, prof.CredentialVersion, sec.CredentialVersion,
					)
				}
				break
			}
		}
		return prof, sec, nil
	}
	return domain.BackupProfile{}, domain.BackupSecret{}, fmt.Errorf("%w: backupProfile %s", ErrNotFound, id)
}

func (s *VaultStore) DeleteBackupProfile(id uuid.UUID) error {
	return s.mutateLocal(func(d *VaultData) (bool, error) {
		d.BackupProfiles = slices.DeleteFunc(d.BackupProfiles, func(p domain.BackupProfile) bool { return p.ID == id })
		d.BackupSecrets = slices.DeleteFunc(d.BackupSecrets, func(sec domain.BackupSecret) bool { return sec.ProfileID == id })
		if len(d.SyncState.PendingPublished) > 0 {
			idStr := id.String()
			prefix := idStr + "|"
			for scope := range d.SyncState.PendingPublished {
				if scope == idStr || strings.HasPrefix(scope, prefix) {
					delete(d.SyncState.PendingPublished, scope)
				}
			}
			if len(d.SyncState.PendingPublished) == 0 {
				d.SyncState.PendingPublished = nil
			}
		}
		return true, nil
	})
}

func (s *VaultStore) BackupSecrets() []domain.BackupSecret {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.BackupSecret, len(s.data.BackupSecrets))
	copy(out, s.data.BackupSecrets)
	return out
}

func (s *VaultStore) BackupSecret(profileID uuid.UUID) (domain.BackupSecret, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, sec := range s.data.BackupSecrets {
		if sec.ProfileID == profileID {
			return sec, nil
		}
	}
	return domain.BackupSecret{}, fmt.Errorf("%w: backupSecret %s", ErrNotFound, profileID)
}

func (s *VaultStore) SetBackupSecret(sec domain.BackupSecret) error {
	if err := sec.Validate(); err != nil {
		return err
	}
	return s.mutateLocal(func(d *VaultData) (bool, error) {
		for i := range d.BackupSecrets {
			if d.BackupSecrets[i].ProfileID == sec.ProfileID {
				d.BackupSecrets[i] = sec
				return true, nil
			}
		}
		d.BackupSecrets = append(d.BackupSecrets, sec)
		return true, nil
	})
}

func (s *VaultStore) DeleteBackupSecret(profileID uuid.UUID) error {
	return s.mutateLocal(func(d *VaultData) (bool, error) {
		d.BackupSecrets = slices.DeleteFunc(d.BackupSecrets, func(sec domain.BackupSecret) bool { return sec.ProfileID == profileID })
		return true, nil
	})
}

// --- MCP Always-Allowed Clients (device-local, never synced) ---

func (s *VaultStore) MCPAlwaysAllowed() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := append([]string(nil), s.data.MCPAlwaysAllowed...)
	sort.Strings(out)
	return out
}

func (s *VaultStore) AllowMCPClientAlways(client string) error {
	trimmed := strings.TrimSpace(client)
	if trimmed == "" {
		return fmt.Errorf("%w: mcp client name must not be empty", domain.ErrValidation)
	}
	return s.mutateLocal(func(d *VaultData) (bool, error) {
		if !slices.Contains(d.MCPAlwaysAllowed, trimmed) {
			d.MCPAlwaysAllowed = append(d.MCPAlwaysAllowed, trimmed)
			sort.Strings(d.MCPAlwaysAllowed)
		}
		return true, nil
	})
}

func (s *VaultStore) RevokeMCPClientAlways(client string) error {
	trimmed := strings.TrimSpace(client)
	return s.mutateLocal(func(d *VaultData) (bool, error) {
		d.MCPAlwaysAllowed = slices.DeleteFunc(d.MCPAlwaysAllowed, func(c string) bool { return c == trimmed })
		return true, nil
	})
}

// --- Atomic Sync Apply ---

// SyncApplyBatch groups all entity changes produced by a sync reconciliation round.
type SyncApplyBatch struct {
	Machines          []domain.SyncChange[domain.Machine]
	Identities        []domain.SyncChange[domain.Identity]
	Snippets          []domain.SyncChange[domain.Snippet]
	PortForwards      []domain.SyncChange[domain.PortForward]
	KnownHosts        []domain.SyncChange[domain.KnownHost]
	PreferenceItems   []domain.SyncChange[domain.PreferenceItem]
	Activity          []domain.AgentActivity
	NextSyncState     domain.SyncState
	ClearPendingScope string // optional: PendingPublished scope cleared atomically on apply
}

// ApplySyncBatch atomically applies all changes from a sync round and updates SyncState.
func (s *VaultStore) ApplySyncBatch(batch SyncApplyBatch) error {
	return s.mutate(func(d *VaultData) error {
		ApplyBatchToVaultData(d, batch)
		return nil
	})
}

// ApplySyncBatchCAS atomically applies fn to VaultData ONLY if the vault's
// mutation generation still equals expectedGen. Returns ErrVaultGenerationMismatch
// without invoking fn if concurrent local mutations occurred since expectedGen.
func (s *VaultStore) ApplySyncBatchCAS(expectedGen uint64, fn func(*VaultData)) error {
	return s.mutate(func(d *VaultData) error {
		if s.generation != expectedGen {
			return fmt.Errorf("%w: expected generation %d, current %d", ErrVaultGenerationMismatch, expectedGen, s.generation)
		}
		if fn != nil {
			fn(d)
			normalizeVaultData(d)
		}
		return nil
	})
}

// ApplySyncBatchCASBySyncGen atomically applies fn to VaultData ONLY if the
// vault's sync-relevant generation still equals expectedSyncGen. Pure device-local
// telemetry (e.g. RecordMachineConnection) does not bump SyncGeneration() and
// therefore does not starve or abort concurrent sync commits.
func (s *VaultStore) ApplySyncBatchCASBySyncGen(expectedSyncGen uint64, fn func(*VaultData)) error {
	return s.mutate(func(d *VaultData) error {
		if s.syncGeneration != expectedSyncGen {
			return fmt.Errorf("%w: expected syncGeneration %d, current %d", ErrVaultGenerationMismatch, expectedSyncGen, s.syncGeneration)
		}
		if fn != nil {
			fn(d)
			normalizeVaultData(d)
		}
		return nil
	})
}

// ApplyBatchToVaultData applies a SyncApplyBatch onto d in place.
func ApplyBatchToVaultData(d *VaultData, batch SyncApplyBatch) {
	for _, ch := range batch.Machines {
		switch ch.Kind {
		case domain.SyncChangePut:
			if ch.Value != nil {
				cp := cloneMachine(*ch.Value)
				replaced := false
				for i := range d.Machines {
					if d.Machines[i].ID == cp.ID {
						if d.Machines[i].LastConnection.After(cp.LastConnection) {
							cp.LastConnection = d.Machines[i].LastConnection
						}
						if d.Machines[i].LastBanner != "" {
							cp.LastBanner = d.Machines[i].LastBanner
						}
						d.Machines[i] = cp
						replaced = true
						break
					}
				}
				if !replaced {
					d.Machines = append(d.Machines, cp)
				}
			}
		case domain.SyncChangeRemove:
			d.Machines = slices.DeleteFunc(d.Machines, func(m domain.Machine) bool { return m.ID == ch.ID })
		}
	}
	for _, ch := range batch.Identities {
		switch ch.Kind {
		case domain.SyncChangePut:
			if ch.Value != nil {
				cp := cloneIdentity(*ch.Value)
				replaced := false
				for i := range d.Identities {
					if d.Identities[i].ID == cp.ID {
						d.Identities[i] = cp
						replaced = true
						break
					}
				}
				if !replaced {
					d.Identities = append(d.Identities, cp)
				}
			}
		case domain.SyncChangeRemove:
			d.Identities = slices.DeleteFunc(d.Identities, func(item domain.Identity) bool { return item.ID == ch.ID })
		}
	}
	for _, ch := range batch.Snippets {
		switch ch.Kind {
		case domain.SyncChangePut:
			if ch.Value != nil {
				cp := cloneSnippet(*ch.Value)
				replaced := false
				for i := range d.Snippets {
					if d.Snippets[i].ID == cp.ID {
						d.Snippets[i] = cp
						replaced = true
						break
					}
				}
				if !replaced {
					d.Snippets = append(d.Snippets, cp)
				}
			}
		case domain.SyncChangeRemove:
			d.Snippets = slices.DeleteFunc(d.Snippets, func(sn domain.Snippet) bool { return sn.ID == ch.ID })
		}
	}
	for _, ch := range batch.PortForwards {
		switch ch.Kind {
		case domain.SyncChangePut:
			if ch.Value != nil {
				cp := clonePortForward(*ch.Value)
				replaced := false
				for i := range d.PortForwards {
					if d.PortForwards[i].ID == cp.ID {
						d.PortForwards[i] = cp
						replaced = true
						break
					}
				}
				if !replaced {
					d.PortForwards = append(d.PortForwards, cp)
				}
			}
		case domain.SyncChangeRemove:
			d.PortForwards = slices.DeleteFunc(d.PortForwards, func(pf domain.PortForward) bool { return pf.ID == ch.ID })
		}
	}
	for _, ch := range batch.KnownHosts {
		switch ch.Kind {
		case domain.SyncChangePut:
			if ch.Value != nil {
				kh := *ch.Value
				replaced := false
				for i := range d.KnownHosts {
					if d.KnownHosts[i].ID == kh.ID || d.KnownHosts[i].Name == kh.Name {
						d.KnownHosts[i] = kh
						replaced = true
						break
					}
				}
				if !replaced {
					d.KnownHosts = append(d.KnownHosts, kh)
				}
			}
		case domain.SyncChangeRemove:
			d.KnownHosts = slices.DeleteFunc(d.KnownHosts, func(kh domain.KnownHost) bool { return kh.ID == ch.ID })
		}
	}
	for _, ch := range batch.PreferenceItems {
		switch ch.Kind {
		case domain.SyncChangePut:
			if ch.Value != nil {
				cp := clonePreferenceItem(*ch.Value)
				replaced := false
				for i := range d.PreferenceItems {
					if d.PreferenceItems[i].ID == cp.ID || d.PreferenceItems[i].Key == cp.Key {
						d.PreferenceItems[i] = cp
						replaced = true
						break
					}
				}
				if !replaced {
					d.PreferenceItems = append(d.PreferenceItems, cp)
				}
			}
		case domain.SyncChangeRemove:
			d.PreferenceItems = slices.DeleteFunc(d.PreferenceItems, func(pi domain.PreferenceItem) bool { return pi.ID == ch.ID })
		}
	}
	for _, act := range batch.Activity {
		insertOrMergeActivity(&d.Activity, cloneActivity(act))
	}
	existingPending := clonePendingPublishedMap(d.SyncState.PendingPublished)
	next := cloneSyncState(batch.NextSyncState)
	if len(existingPending) > 0 {
		if next.PendingPublished == nil {
			next.PendingPublished = make(map[string]domain.SyncState, len(existingPending))
		}
		for scope, pending := range existingPending {
			if _, exists := next.PendingPublished[scope]; !exists {
				next.PendingPublished[scope] = pending
			}
		}
	}
	if batch.ClearPendingScope != "" && next.PendingPublished != nil {
		delete(next.PendingPublished, batch.ClearPendingScope)
	}
	if len(next.PendingPublished) == 0 {
		next.PendingPublished = nil
	}
	d.SyncState = next
}

// --- Deep-copy helpers ---

func cloneVaultData(d VaultData) VaultData {
	return VaultData{
		SchemaVersion:    d.SchemaVersion,
		DeviceID:         d.DeviceID,
		Machines:         cloneMachines(d.Machines),
		Identities:       cloneIdentities(d.Identities),
		Snippets:         cloneSnippets(d.Snippets),
		PortForwards:     clonePortForwards(d.PortForwards),
		KnownHosts:       append([]domain.KnownHost(nil), d.KnownHosts...),
		Preferences:      clonePreferences(d.Preferences),
		PreferenceItems:  clonePreferenceItems(d.PreferenceItems),
		Activity:         cloneActivities(d.Activity),
		SyncState:        cloneSyncState(d.SyncState),
		BackupProfiles:   cloneBackupProfiles(d.BackupProfiles),
		BackupSecrets:    append([]domain.BackupSecret(nil), d.BackupSecrets...),
		MCPAlwaysAllowed: append([]string(nil), d.MCPAlwaysAllowed...),
	}
}

func cloneMachine(m domain.Machine) domain.Machine {
	cp := m
	if m.AssociatedIdentity != nil {
		v := *m.AssociatedIdentity
		cp.AssociatedIdentity = &v
	}
	if m.Attachment != nil {
		cp.Attachment = maps.Clone(m.Attachment)
	}
	return cp
}

func cloneMachines(in []domain.Machine) []domain.Machine {
	out := make([]domain.Machine, len(in))
	for i, m := range in {
		out[i] = cloneMachine(m)
	}
	return out
}

func cloneIdentity(id domain.Identity) domain.Identity {
	cp := id
	if id.Attachment != nil {
		cp.Attachment = maps.Clone(id.Attachment)
	}
	return cp
}

func cloneIdentities(in []domain.Identity) []domain.Identity {
	out := make([]domain.Identity, len(in))
	for i, item := range in {
		out[i] = cloneIdentity(item)
	}
	return out
}

func cloneSnippet(sn domain.Snippet) domain.Snippet {
	cp := sn
	if sn.Attachment != nil {
		cp.Attachment = maps.Clone(sn.Attachment)
	}
	return cp
}

func cloneSnippets(in []domain.Snippet) []domain.Snippet {
	out := make([]domain.Snippet, len(in))
	for i, sn := range in {
		out[i] = cloneSnippet(sn)
	}
	return out
}

func clonePortForward(pf domain.PortForward) domain.PortForward {
	cp := pf
	if pf.UsingMachine != nil {
		v := *pf.UsingMachine
		cp.UsingMachine = &v
	}
	if pf.Attachment != nil {
		cp.Attachment = maps.Clone(pf.Attachment)
	}
	return cp
}

func clonePortForwards(in []domain.PortForward) []domain.PortForward {
	out := make([]domain.PortForward, len(in))
	for i, pf := range in {
		out[i] = clonePortForward(pf)
	}
	return out
}

func clonePreferences(p domain.Preferences) domain.Preferences {
	cp := p
	if p.GhosttyConfig != nil {
		cp.GhosttyConfig = make([]byte, len(p.GhosttyConfig))
		copy(cp.GhosttyConfig, p.GhosttyConfig)
	}
	return cp
}

func clonePreferenceItem(pi domain.PreferenceItem) domain.PreferenceItem {
	cp := pi
	if pi.Value.Bool != nil {
		v := *pi.Value.Bool
		cp.Value.Bool = &v
	}
	if pi.Value.Int != nil {
		v := *pi.Value.Int
		cp.Value.Int = &v
	}
	if pi.Value.String != nil {
		v := *pi.Value.String
		cp.Value.String = &v
	}
	if pi.Value.Data != nil {
		cp.Value.Data = make([]byte, len(pi.Value.Data))
		copy(cp.Value.Data, pi.Value.Data)
	}
	return cp
}

func clonePreferenceItems(in []domain.PreferenceItem) []domain.PreferenceItem {
	out := make([]domain.PreferenceItem, len(in))
	for i, pi := range in {
		out[i] = clonePreferenceItem(pi)
	}
	return out
}

func cloneActivity(a domain.AgentActivity) domain.AgentActivity {
	cp := a
	if a.Hosts != nil {
		cp.Hosts = append([]string(nil), a.Hosts...)
	}
	if a.HostNames != nil {
		cp.HostNames = append([]string(nil), a.HostNames...)
	}
	if a.Results != nil {
		cp.Results = make([]domain.AgentActivityResult, len(a.Results))
		for i, r := range a.Results {
			if r.ExitCode != nil {
				v := *r.ExitCode
				r.ExitCode = &v
			}
			cp.Results[i] = r
		}
	}
	if a.Task != nil {
		v := *a.Task
		cp.Task = &v
	}
	if a.Updated != nil {
		v := *a.Updated
		cp.Updated = &v
	}
	if a.Steps != nil {
		cp.Steps = make([]domain.AgentActivityStep, len(a.Steps))
		for i, st := range a.Steps {
			if st.Results != nil {
				res := make([]domain.AgentActivityResult, len(st.Results))
				for j, r := range st.Results {
					if r.ExitCode != nil {
						v := *r.ExitCode
						r.ExitCode = &v
					}
					res[j] = r
				}
				st.Results = res
			}
			cp.Steps[i] = st
		}
	}
	return cp
}

func cloneActivities(in []domain.AgentActivity) []domain.AgentActivity {
	out := make([]domain.AgentActivity, len(in))
	for i, a := range in {
		out[i] = cloneActivity(a)
	}
	return out
}

func cloneStampMap(in map[string]domain.SyncStamp) map[string]domain.SyncStamp {
	out := make(map[string]domain.SyncStamp, len(in))
	for k, v := range in {
		if v.Digest != nil {
			s := *v.Digest
			v.Digest = &s
		}
		out[k] = v
	}
	return out
}

func cloneSyncStateWithoutPending(st domain.SyncState) domain.SyncState {
	out := domain.SyncState{
		Machines:     cloneStampMap(st.Machines),
		Identities:   cloneStampMap(st.Identities),
		Snippets:     cloneStampMap(st.Snippets),
		PortForwards: cloneStampMap(st.PortForwards),
		KnownHosts:   cloneStampMap(st.KnownHosts),
		Preferences:  cloneStampMap(st.Preferences),
	}
	if st.ActivityClearedAt != nil {
		v := *st.ActivityClearedAt
		out.ActivityClearedAt = &v
	}
	return out
}

func clonePendingPublishedMap(in map[string]domain.SyncState) map[string]domain.SyncState {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]domain.SyncState, len(in))
	for k, v := range in {
		out[k] = cloneSyncStateWithoutPending(v)
	}
	return out
}

func cloneSyncState(st domain.SyncState) domain.SyncState {
	out := cloneSyncStateWithoutPending(st)
	out.PendingPublished = clonePendingPublishedMap(st.PendingPublished)
	return out
}

func cloneBackupProfile(p domain.BackupProfile) domain.BackupProfile {
	cp := p
	if p.Options != nil {
		cp.Options = maps.Clone(p.Options)
	}
	return cp
}

func cloneBackupProfiles(in []domain.BackupProfile) []domain.BackupProfile {
	out := make([]domain.BackupProfile, len(in))
	for i, p := range in {
		out[i] = cloneBackupProfile(p)
	}
	return out
}
