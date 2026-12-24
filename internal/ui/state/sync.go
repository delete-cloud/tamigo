package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/backup"
	"github.com/delete-cloud/tamigo/internal/crypto"
	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/opendalnative"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/syncengine"
	"github.com/google/uuid"
)

// scrubbedError exposes ONLY a secret-scrubbed message via Error() while
// optionally allowing errors.Is() checks against a known safe sentinel error.
// It NEVER wraps or retains the raw underlying error text.
type scrubbedError struct {
	msg      string
	sentinel error
}

func (e *scrubbedError) Error() string { return e.msg }
func (e *scrubbedError) Unwrap() error { return e.sentinel }

func safeSyncSentinel(err error) error {
	switch {
	case errors.Is(err, syncengine.ErrWrongPassphrase):
		return syncengine.ErrWrongPassphrase
	case errors.Is(err, crypto.ErrWrongPassphrase):
		return crypto.ErrWrongPassphrase
	case errors.Is(err, syncengine.ErrCorruptSnapshot):
		return syncengine.ErrCorruptSnapshot
	case errors.Is(err, syncengine.ErrTamperedHead):
		return syncengine.ErrTamperedHead
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func scrubSyncError(err error, secret domain.BackupSecret, passphrase string) error {
	if err == nil {
		return nil
	}
	msg := backup.ScrubString(err.Error(), secret)
	if passphrase != "" {
		msg = strings.ReplaceAll(msg, passphrase, "[REDACTED]")
	}
	return &scrubbedError{
		msg:      msg,
		sentinel: safeSyncSentinel(err),
	}
}

// syncGeneration returns the sync-relevant vault generation checked by sync/import CAS.
// Pure device-local telemetry (e.g. RecordMachineConnection) does not bump SyncGeneration.
func (s *AppState) syncGeneration() uint64 {
	return s.vault.SyncGeneration()
}

// saveBackupProfileAndSecret persists a BackupProfile and its BackupSecret atomically
// under a single VaultStore lock with matching CredentialVersion.
func (s *AppState) saveBackupProfileAndSecret(profile domain.BackupProfile, secret domain.BackupSecret) error {
	secret.ProfileID = profile.ID
	return s.vault.SaveBackupProfileAndSecret(profile, &secret)
}

// activeBackupProfileWithSecret atomically reads the active BackupProfile paired
// with its version-bound BackupSecret under a single VaultStore read lock.
func (s *AppState) activeBackupProfileWithSecret() (domain.BackupProfile, domain.BackupSecret, bool, error) {
	if prof, sec, ok := s.vault.ActiveBackupProfileWithSecret(); ok {
		return prof, sec, true, nil
	}
	s.syncMu.Lock()
	activeID := copyUUIDPtr(s.activeProfileID)
	s.syncMu.Unlock()
	if activeID != nil {
		prof, sec, err := s.vault.BackupProfileWithSecret(*activeID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return domain.BackupProfile{}, domain.BackupSecret{}, false, nil
			}
			return domain.BackupProfile{}, domain.BackupSecret{}, false, err
		}
		return prof, sec, true, nil
	}
	return domain.BackupProfile{}, domain.BackupSecret{}, false, nil
}

// BackupProfileWithSecret atomically reads a BackupProfile paired with its version-bound
// BackupSecret for safe target-change secret preservation in Settings.
func (s *AppState) BackupProfileWithSecret(profileID uuid.UUID) (domain.BackupProfile, domain.BackupSecret, error) {
	return s.vault.BackupProfileWithSecret(profileID)
}

// DefaultOpenStore opens an Apache OpenDAL ObjectStore via internal/opendalnative.
// When the native OpenDAL library is unavailable on a dev host AND scheme is "fs",
// it explicitly uses backup.NewLocalFSStore; all remote schemes fail fast.
// Inline SFTP PEM keys are materialized to a 0600 temp file cleaned up on Close().
func DefaultOpenStore(profile domain.BackupProfile, secret domain.BackupSecret) (backup.ObjectStore, error) {
	scheme, opts, err := backup.BuildOperatorConfig(profile, secret)
	if err != nil {
		return nil, backup.ScrubError(err, secret)
	}
	var cleanup func()
	if scheme == string(backup.SchemeSFTP) && backup.IsInlinePrivateKey(secret.PrivateKey) {
		keyPath, cleanFn, kErr := backup.MaterializeTempKeyFile(secret.PrivateKey)
		if kErr != nil {
			return nil, backup.ScrubError(kErr, secret)
		}
		opts["key"] = keyPath
		cleanup = cleanFn
	}
	st, err := opendalnative.Open(scheme, opts)
	if err == nil {
		return backup.WrapStoreCleanup(st, cleanup), nil
	}
	if cleanup != nil {
		cleanup()
	}
	if errors.Is(err, opendalnative.ErrUnavailable) && scheme == string(backup.SchemeFS) {
		return backup.NewLocalFSStore(opts["root"])
	}
	return nil, backup.ScrubError(err, secret)
}

// SaveBackupProfile persists a non-secret BackupProfile and its BackupSecret
// (encrypted in VaultStore), and selects it as active if none is active yet.
func (s *AppState) SaveBackupProfile(profile domain.BackupProfile, secret domain.BackupSecret) error {
	if profile.ID == uuid.Nil {
		profile.ID = uuid.New()
	}
	now := time.Now().UTC()
	if profile.CreatedAt.IsZero() {
		profile.CreatedAt = now
	}
	profile.UpdatedAt = now
	if _, err := backup.ValidateProfile(profile); err != nil {
		return err
	}
	secret.ProfileID = profile.ID
	if err := s.saveBackupProfileAndSecret(profile, secret); err != nil {
		return scrubSyncError(err, secret, "")
	}

	s.syncMu.Lock()
	delete(s.syncEngines, profile.ID)
	if s.activeProfileID == nil {
		id := profile.ID
		s.activeProfileID = &id
	}
	activeID := copyUUIDPtr(s.activeProfileID)
	s.syncMu.Unlock()
	_ = s.persistActiveBackupProfileID(activeID)

	profiles := s.vault.BackupProfiles()
	s.post(func() {
		s.BackupProfiles.Set(profiles)
		cur := s.SyncStatus.Peek()
		cur.ActiveProfileID = activeID
		if cur.Status == domain.BackupStatusOff {
			cur.Status = domain.BackupStatusIdle
		}
		s.SyncStatus.Set(cur)
	})
	return nil
}

// DeleteBackupProfile removes a BackupProfile and its associated BackupSecret atomically.
func (s *AppState) DeleteBackupProfile(id uuid.UUID) error {
	if err := s.vault.DeleteBackupProfile(id); err != nil {
		return err
	}
	profiles := s.vault.BackupProfiles()

	s.syncMu.Lock()
	delete(s.syncEngines, id)
	if s.activeProfileID != nil && *s.activeProfileID == id {
		if len(profiles) > 0 {
			next := profiles[0].ID
			s.activeProfileID = &next
		} else {
			s.activeProfileID = nil
		}
	}
	activeID := copyUUIDPtr(s.activeProfileID)
	s.syncMu.Unlock()
	_ = s.persistActiveBackupProfileID(activeID)

	s.post(func() {
		s.BackupProfiles.Set(profiles)
		cur := s.SyncStatus.Peek()
		cur.ActiveProfileID = activeID
		if activeID == nil {
			cur.Status = domain.BackupStatusOff
		}
		s.SyncStatus.Set(cur)
	})
	return nil
}

// SetActiveBackupProfile selects which saved BackupProfile is used for sync.
func (s *AppState) SetActiveBackupProfile(id uuid.UUID) error {
	if _, err := s.vault.BackupProfile(id); err != nil {
		return err
	}
	s.syncMu.Lock()
	cp := id
	s.activeProfileID = &cp
	s.syncMu.Unlock()
	if err := s.persistActiveBackupProfileID(&cp); err != nil {
		return err
	}

	s.post(func() {
		cur := s.SyncStatus.Peek()
		idCopy := id
		cur.ActiveProfileID = &idCopy
		if cur.Status == domain.BackupStatusOff {
			cur.Status = domain.BackupStatusIdle
		}
		s.SyncStatus.Set(cur)
	})
	return nil
}

// ActiveBackupProfile returns the currently selected BackupProfile, or nil if none.
func (s *AppState) ActiveBackupProfile() *domain.BackupProfile {
	s.syncMu.Lock()
	activeID := copyUUIDPtr(s.activeProfileID)
	s.syncMu.Unlock()
	if activeID == nil {
		return nil
	}
	p, err := s.vault.BackupProfile(*activeID)
	if err != nil {
		return nil
	}
	return &p
}

// BackupSecretStatus returns the secret-free redaction status for a profile's credentials.
func (s *AppState) BackupSecretStatus(profileID uuid.UUID) (domain.RedactedBackupSecret, bool) {
	sec, err := s.vault.BackupSecret(profileID)
	if err != nil {
		return domain.RedactedBackupSecret{}, false
	}
	return sec.Redacted(), true
}

// TestBackupProfile validates and tests connectivity against profile+secret via Check().
// Secrets are scrubbed from any returned error string.
func (s *AppState) TestBackupProfile(ctx context.Context, profile domain.BackupProfile, secret domain.BackupSecret) error {
	if profile.ID == uuid.Nil {
		profile.ID = uuid.New()
	}
	secret.ProfileID = profile.ID
	objStore, err := s.openStore(profile, secret)
	if err != nil {
		return errors.New(backup.ScrubString(err.Error(), secret))
	}
	defer func() { _ = objStore.Close() }()
	if err := objStore.Check(ctx); err != nil {
		return errors.New(backup.ScrubString(err.Error(), secret))
	}
	return nil
}

// SetSyncPassphrase validates and persists the E2EE sync passphrase in KeyStore,
// clears any BackupStatusLocked state, and triggers auto-sync if enabled.
func (s *AppState) SetSyncPassphrase(passphrase string) error {
	if err := crypto.ValidatePassphrase(passphrase); err != nil {
		return err
	}
	if err := s.vault.SetSyncPassphrase(passphrase); err != nil {
		return err
	}
	s.post(func() {
		cur := s.SyncStatus.Peek()
		if cur.Status == domain.BackupStatusLocked {
			cur.Status = domain.BackupStatusIdle
			cur.Message = ""
			s.SyncStatus.Set(cur)
		}
	})
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// TriggerAutoSyncNow triggers an immediate serialized sync through the scheduler
// when an active profile has AutoSync enabled and a sync passphrase is set.
func (s *AppState) TriggerAutoSyncNow() {
	prof := s.ActiveBackupProfile()
	if prof != nil && prof.AutoSync && s.HasSyncPassphrase() && s.scheduler != nil {
		s.scheduler.TriggerNow()
	}
}

// SyncPassphraseStatus distinguishes a missing passphrase from a KeyStore error.
// It may block on OS credential storage, so keep it out of view construction.
func (s *AppState) SyncPassphraseStatus() (bool, error) {
	return s.vault.HasSyncPassphrase()
}

// HasSyncPassphrase reports whether a sync passphrase is saved in KeyStore.
func (s *AppState) HasSyncPassphrase() bool {
	saved, _ := s.SyncPassphraseStatus()
	return saved
}

// GenerateSyncPassphrase generates a Tamio 6×4 ~119-bit random passphrase.
func (s *AppState) GenerateSyncPassphrase() (string, error) {
	return crypto.GeneratePassphrase()
}

// TriggerSync executes an OpenDAL E2EE v3 sync round against the active BackupProfile,
// applies remote changes atomically to VaultStore, and updates SyncStatus + entity signals.
// Overlapping calls are serialized via syncRunMu, and if the local vault generation
// advances during remote I/O the reconciliation retries to avoid clobbering concurrent edits.
func (s *AppState) TriggerSync(ctx context.Context) (syncengine.SyncResult, error) {
	s.syncRunMu.Lock()
	defer s.syncRunMu.Unlock()

	profile, secret, hasProfile, err := s.activeBackupProfileWithSecret()
	if err != nil {
		return syncengine.SyncResult{}, scrubSyncError(err, secret, "")
	}
	if !hasProfile {
		return syncengine.SyncResult{}, ErrNoActiveBackupProfile
	}
	passphrase, err := s.vault.SyncPassphrase()
	if err != nil || passphrase == "" {
		s.setSyncStatus(domain.BackupStatusLocked, &profile.ID, "sync passphrase required", "", nil)
		return syncengine.SyncResult{}, ErrSyncPassphraseRequired
	}

	s.setSyncStatus(domain.BackupStatusSyncing, &profile.ID, "", "", nil)

	objStore, err := s.openStore(profile, secret)
	if err != nil {
		scrubbed := scrubSyncError(err, secret, passphrase)
		s.setSyncStatus(domain.BackupStatusFailed, &profile.ID, scrubbed.Error(), "", nil)
		return syncengine.SyncResult{}, scrubbed
	}
	defer func() { _ = objStore.Close() }()

	eng, err := syncengine.NewEngine(syncengine.Config{
		DeviceID:       s.vault.DeviceID(),
		Store:          objStore,
		Codec:          s.codec,
		RetentionCount: profile.RetentionCount,
	})
	if err != nil {
		scrubbed := scrubSyncError(err, secret, passphrase)
		s.setSyncStatus(domain.BackupStatusFailed, &profile.ID, scrubbed.Error(), "", nil)
		return syncengine.SyncResult{}, scrubbed
	}

	const maxSyncCASAttempts = 3
	scopeKey := pendingPublishedScopeKey(profile)
	var (
		res            syncengine.SyncResult
		priorPublished = s.pendingPublishedState(scopeKey)
	)
	for attempt := 0; attempt < maxSyncCASAttempts; attempt++ {
		genBefore := s.syncGeneration()
		local := s.localSnapshot()
		syncState := s.vault.SyncState()
		toggles := s.vault.Preferences().SyncKinds

		res, err = eng.SyncOnceWithOptions(ctx, passphrase, local, syncState, toggles, syncengine.SyncOptions{
			BeforePublish: func(context.Context) error {
				if s.syncGeneration() != genBefore {
					return store.ErrVaultGenerationMismatch
				}
				return nil
			},
			PriorPublishedState: priorPublished,
		})
		if err != nil {
			if errors.Is(err, store.ErrVaultGenerationMismatch) && attempt+1 < maxSyncCASAttempts {
				continue
			}
			status := domain.BackupStatusFailed
			switch {
			case errors.Is(err, syncengine.ErrWrongPassphrase), errors.Is(err, crypto.ErrWrongPassphrase):
				status = domain.BackupStatusLocked
			case errors.Is(err, syncengine.ErrCorruptSnapshot), errors.Is(err, syncengine.ErrTamperedHead):
				status = domain.BackupStatusUnreadable
			}
			scrubbed := scrubSyncError(err, secret, passphrase)
			s.setSyncStatus(status, &profile.ID, scrubbed.Error(), "", nil)
			return syncengine.SyncResult{}, scrubbed
		}

		// Scrub any non-fatal GC error before surfacing or storing SyncResult.
		res.GCErr = scrubSyncError(res.GCErr, secret, passphrase)

		// Persist locally-authored published stamps inside the encrypted VaultStore
		// (without bumping SyncGeneration) so they survive CAS failures, retries,
		// and full app restarts until ApplySyncBatchCAS atomically commits and clears them.
		if res.Published {
			var persistErr error
			priorPublished, persistErr = s.mergePendingPublishedState(scopeKey, res.PublishedLocalState)
			if persistErr != nil {
				scrubbed := scrubSyncError(persistErr, secret, passphrase)
				s.setSyncStatus(domain.BackupStatusFailed, &profile.ID, scrubbed.Error(), "", nil)
				return syncengine.SyncResult{}, scrubbed
			}
		}

		applyErr := s.applySyncResultCAS(genBefore, res, scopeKey)
		if applyErr == nil {
			now := time.Now().UTC()
			s.setSyncStatus(domain.BackupStatusSynced, &profile.ID, "", res.SnapshotID, &now)
			return res, nil
		}
		// Flush pending published stamps to disk immediately on CAS failure so an
		// abrupt exit or crash never drops them before the 1.5s debounce timer fires.
		if priorPublished != nil {
			if flushErr := s.vault.Flush(); flushErr != nil {
				scrubbed := scrubSyncError(
					fmt.Errorf("persist pending published sync state after CAS failure (%w): %w", applyErr, flushErr),
					secret,
					passphrase,
				)
				s.setSyncStatus(domain.BackupStatusFailed, &profile.ID, scrubbed.Error(), "", nil)
				return syncengine.SyncResult{}, scrubbed
			}
		}
		if errors.Is(applyErr, store.ErrVaultGenerationMismatch) && attempt+1 < maxSyncCASAttempts {
			continue
		}
		scrubbed := scrubSyncError(applyErr, secret, passphrase)
		s.setSyncStatus(domain.BackupStatusFailed, &profile.ID, scrubbed.Error(), "", nil)
		return syncengine.SyncResult{}, scrubbed
	}

	return res, nil
}

func pendingPublishedScopeKey(p domain.BackupProfile) string {
	type scopeOption struct {
		K string `json:"k"`
		V string `json:"v"`
	}
	var opts []scopeOption
	if len(p.Options) > 0 {
		opts = make([]scopeOption, 0, len(p.Options))
		for k, v := range p.Options {
			if domain.IsForbiddenProfileOptionKey(strings.TrimSpace(k)) {
				continue
			}
			opts = append(opts, scopeOption{
				K: k,
				V: v,
			})
		}
		sort.Slice(opts, func(i, j int) bool {
			if opts[i].K != opts[j].K {
				return opts[i].K < opts[j].K
			}
			return opts[i].V < opts[j].V
		})
	}
	payload := struct {
		ID          string        `json:"id"`
		Scheme      string        `json:"scheme"`
		Endpoint    string        `json:"endpoint,omitempty"`
		Bucket      string        `json:"bucket,omitempty"`
		Region      string        `json:"region,omitempty"`
		Host        string        `json:"host,omitempty"`
		Port        int           `json:"port,omitempty"`
		Root        string        `json:"root,omitempty"`
		Username    string        `json:"username,omitempty"`
		AccessKeyID string        `json:"accessKeyId,omitempty"`
		ClientID    string        `json:"clientId,omitempty"`
		Options     []scopeOption `json:"options,omitempty"`
	}{
		ID:          p.ID.String(),
		Scheme:      p.Scheme,
		Endpoint:    p.Endpoint,
		Bucket:      p.Bucket,
		Region:      p.Region,
		Host:        p.Host,
		Port:        p.Port,
		Root:        p.Root,
		Username:    p.Username,
		AccessKeyID: p.AccessKeyID,
		ClientID:    p.ClientID,
		Options:     opts,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Sprintf("%s|%s|%s|%s|%s|%s|%d|%s|%s",
			p.ID.String(),
			payload.Scheme,
			payload.Endpoint,
			payload.Bucket,
			payload.Region,
			payload.Host,
			payload.Port,
			payload.Root,
			payload.Username,
		)
	}
	return p.ID.String() + "|" + string(raw)
}

func (s *AppState) pendingPublishedState(scopeKey string) *domain.SyncState {
	st, ok := s.vault.PendingPublishedSyncState(scopeKey)
	if !ok {
		return nil
	}
	cp := syncengine.MergeRetrySyncState(domain.NewSyncState(), st)
	return &cp
}

func (s *AppState) mergePendingPublishedState(scopeKey string, published domain.SyncState) (*domain.SyncState, error) {
	base, ok := s.vault.PendingPublishedSyncState(scopeKey)
	if !ok {
		base = domain.NewSyncState()
	}
	merged := syncengine.MergeRetrySyncState(base, published)
	if err := s.vault.SetPendingPublishedSyncState(scopeKey, merged); err != nil {
		return nil, err
	}
	cp := syncengine.MergeRetrySyncState(domain.NewSyncState(), merged)
	return &cp, nil
}

// ImportLegacyV2 decrypts a legacy Tamio v0.2.21 iCloud KVS SyncEnvelope v2 JSON blob,
// merges it into VaultStore via LWW rules serialized with TriggerSync and guarded by
// generation CAS, and refreshes all UI signals.
func (s *AppState) ImportLegacyV2(ctx context.Context, passphrase string, rawEnvelopeJSON []byte) (syncengine.SyncResult, error) {
	s.syncRunMu.Lock()
	defer s.syncRunMu.Unlock()

	if err := ctx.Err(); err != nil {
		return syncengine.SyncResult{}, err
	}
	eng, err := syncengine.NewEngine(syncengine.Config{
		DeviceID: s.vault.DeviceID(),
		Store:    backup.NewMemStore(), // unused by ImportLegacyV2
		Codec:    s.codec,
	})
	if err != nil {
		return syncengine.SyncResult{}, scrubSyncError(err, domain.BackupSecret{}, passphrase)
	}

	const maxSyncCASAttempts = 3
	var res syncengine.SyncResult
	for attempt := 0; attempt < maxSyncCASAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return syncengine.SyncResult{}, err
		}
		genBefore := s.syncGeneration()
		res, err = eng.ImportLegacyV2(
			passphrase,
			rawEnvelopeJSON,
			s.localSnapshot(),
			s.vault.SyncState(),
			s.vault.Preferences().SyncKinds,
		)
		if err != nil {
			return syncengine.SyncResult{}, scrubSyncError(err, domain.BackupSecret{}, passphrase)
		}
		applyErr := s.applySyncResultCAS(genBefore, res, "")
		if applyErr == nil {
			s.scheduleAutoSyncIfEnabled()
			return res, nil
		}
		if errors.Is(applyErr, store.ErrVaultGenerationMismatch) && attempt+1 < maxSyncCASAttempts {
			continue
		}
		return syncengine.SyncResult{}, scrubSyncError(applyErr, domain.BackupSecret{}, passphrase)
	}
	return res, nil
}

func (s *AppState) localSnapshot() syncengine.LocalSnapshot {
	return syncengine.LocalSnapshot{
		Machines:     s.vault.Machines(),
		Identities:   s.vault.Identities(),
		Snippets:     s.vault.Snippets(),
		PortForwards: s.vault.PortForwards(),
		KnownHosts:   s.vault.KnownHosts(),
		Preferences:  s.vault.PreferenceItems(),
		Activity:     s.vault.Activity(),
	}
}

func (s *AppState) persistActiveBackupProfileID(id *uuid.UUID) error {
	prefs := s.vault.Preferences()
	if id != nil && *id != uuid.Nil {
		prefs.ActiveBackupProfileID = id.String()
	} else {
		prefs.ActiveBackupProfileID = ""
	}
	if err := s.vault.SetPreferences(prefs); err != nil {
		return err
	}
	s.post(func() { s.Preferences.Set(prefs) })
	return nil
}

func (s *AppState) applySyncResultCAS(expectedGen uint64, res syncengine.SyncResult, clearPendingScope string) error {
	batch := store.SyncApplyBatch{
		Machines:          res.Changes.Machines,
		Identities:        res.Changes.Identities,
		Snippets:          res.Changes.Snippets,
		PortForwards:      res.Changes.PortForwards,
		KnownHosts:        res.Changes.KnownHosts,
		PreferenceItems:   res.Changes.Preferences,
		Activity:          res.Changes.Activity,
		NextSyncState:     res.NextState,
		ClearPendingScope: clearPendingScope,
	}
	var prevPrefs, nextPrefs domain.Preferences
	var prefsChanged bool
	err := s.vault.ApplySyncBatchCASBySyncGen(expectedGen, func(d *store.VaultData) {
		prevPrefs = d.Preferences
		store.ApplyBatchToVaultData(d, batch)
		if len(res.Changes.Preferences) > 0 {
			merged, changed := applySyncItemsToPreferences(d.Preferences, d.PreferenceItems)
			if changed {
				d.Preferences = merged
				nextPrefs = merged
				prefsChanged = true
			}
		}
	})
	if err != nil {
		return err
	}
	s.finalizeAppliedPreferences(prevPrefs, nextPrefs, prefsChanged)
	s.reloadAllSignals()
	return nil
}

func (s *AppState) finalizeAppliedPreferences(prevPrefs, nextPrefs domain.Preferences, prefsChanged bool) {
	if !prefsChanged {
		return
	}
	if loc, err := i18n.ParseLocale(nextPrefs.Locale); err == nil {
		if err := s.catalog.SetLocale(loc); err == nil {
			s.post(func() { s.Locale.Set(loc) })
		}
	}
	if prevPrefs.LiveMonitorEnabled != nextPrefs.LiveMonitorEnabled || prevPrefs.MonitorIntervalSeconds != nextPrefs.MonitorIntervalSeconds {
		s.ReconfigureLiveMonitor()
	}
}

func (s *AppState) setSyncStatus(
	status domain.BackupSyncStatus,
	profileID *uuid.UUID,
	msg string,
	snapshotID string,
	syncedAt *time.Time,
) {
	s.post(func() {
		prev := s.SyncStatus.Peek()
		s.recordDiagnostic("Sync", string(status))
		next := SyncStatusInfo{
			Status:          status,
			LastSyncedAt:    prev.LastSyncedAt,
			ActiveProfileID: copyUUIDPtr(profileID),
			Message:         msg,
			SnapshotID:      snapshotID,
		}
		if syncedAt != nil {
			t := *syncedAt
			next.LastSyncedAt = &t
		}
		if snapshotID == "" {
			next.SnapshotID = prev.SnapshotID
		}
		s.SyncStatus.Set(next)
	})
}

func copyUUIDPtr(in *uuid.UUID) *uuid.UUID {
	if in == nil {
		return nil
	}
	v := *in
	return &v
}
