package state

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/backup"
	"github.com/delete-cloud/tamio-mygo/internal/crypto"
	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/opendalnative"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/delete-cloud/tamio-mygo/internal/syncengine"
	"github.com/google/uuid"
)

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
	if err := s.vault.UpsertBackupProfile(profile); err != nil {
		return err
	}
	secret.ProfileID = profile.ID
	if err := s.vault.SetBackupSecret(secret); err != nil {
		return err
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

// DeleteBackupProfile removes a BackupProfile and its associated BackupSecret.
func (s *AppState) DeleteBackupProfile(id uuid.UUID) error {
	_ = s.vault.DeleteBackupSecret(id)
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

// HasSyncPassphrase reports whether a sync passphrase is saved in KeyStore.
func (s *AppState) HasSyncPassphrase() bool {
	p, err := s.vault.SyncPassphrase()
	return err == nil && p != ""
}

// GenerateSyncPassphrase generates a Tamio 6×4 ~119-bit random passphrase.
func (s *AppState) GenerateSyncPassphrase() (string, error) {
	return crypto.GeneratePassphrase()
}

// TriggerSync executes an OpenDAL E2EE v3 sync round against the active BackupProfile,
// applies remote changes atomically to VaultStore, and updates SyncStatus + entity signals.
// Overlapping calls are serialized via syncRunMu, and if the local vault generation
// advances during remote I/O the reconciliation retries once to avoid clobbering concurrent edits.
func (s *AppState) TriggerSync(ctx context.Context) (syncengine.SyncResult, error) {
	s.syncRunMu.Lock()
	defer s.syncRunMu.Unlock()

	profile := s.ActiveBackupProfile()
	if profile == nil {
		return syncengine.SyncResult{}, ErrNoActiveBackupProfile
	}
	passphrase, err := s.vault.SyncPassphrase()
	if err != nil || passphrase == "" {
		s.setSyncStatus(domain.BackupStatusLocked, &profile.ID, "sync passphrase required", "", nil)
		return syncengine.SyncResult{}, ErrSyncPassphraseRequired
	}
	secret, err := s.vault.BackupSecret(profile.ID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			return syncengine.SyncResult{}, err
		}
		secret = domain.BackupSecret{ProfileID: profile.ID}
	}

	s.setSyncStatus(domain.BackupStatusSyncing, &profile.ID, "", "", nil)

	objStore, err := s.openStore(*profile, secret)
	if err != nil {
		msg := backup.ScrubString(err.Error(), secret)
		s.setSyncStatus(domain.BackupStatusFailed, &profile.ID, msg, "", nil)
		return syncengine.SyncResult{}, errors.New(msg)
	}
	defer func() { _ = objStore.Close() }()

	eng, err := syncengine.NewEngine(syncengine.Config{
		DeviceID:       s.vault.DeviceID(),
		Store:          objStore,
		Codec:          s.codec,
		RetentionCount: profile.RetentionCount,
	})
	if err != nil {
		s.setSyncStatus(domain.BackupStatusFailed, &profile.ID, err.Error(), "", nil)
		return syncengine.SyncResult{}, err
	}

	const maxSyncCASAttempts = 3
	var res syncengine.SyncResult
	for attempt := 0; attempt < maxSyncCASAttempts; attempt++ {
		genBefore := s.vault.Generation()
		local := s.localSnapshot()
		syncState := s.vault.SyncState()
		toggles := s.vault.Preferences().SyncKinds

		res, err = eng.SyncOnce(ctx, passphrase, local, syncState, toggles)
		if err != nil {
			status := domain.BackupStatusFailed
			switch {
			case errors.Is(err, syncengine.ErrWrongPassphrase), errors.Is(err, crypto.ErrWrongPassphrase):
				status = domain.BackupStatusLocked
			case errors.Is(err, syncengine.ErrCorruptSnapshot), errors.Is(err, syncengine.ErrTamperedHead):
				status = domain.BackupStatusUnreadable
			}
			msg := backup.ScrubString(err.Error(), secret)
			s.setSyncStatus(status, &profile.ID, msg, "", nil)
			return syncengine.SyncResult{}, fmt.Errorf("%w: %s", err, msg)
		}

		applyErr := s.applySyncResultCAS(genBefore, res)
		if applyErr == nil {
			now := time.Now().UTC()
			s.setSyncStatus(domain.BackupStatusSynced, &profile.ID, "", res.SnapshotID, &now)
			return res, nil
		}
		if errors.Is(applyErr, store.ErrVaultGenerationMismatch) && attempt+1 < maxSyncCASAttempts {
			continue
		}
		s.setSyncStatus(domain.BackupStatusFailed, &profile.ID, applyErr.Error(), "", nil)
		return syncengine.SyncResult{}, applyErr
	}

	return res, nil
}

// ImportLegacyV2 decrypts a legacy Tamio v0.2.21 iCloud KVS SyncEnvelope v2 JSON blob,
// merges it into VaultStore via LWW rules, and refreshes all UI signals.
func (s *AppState) ImportLegacyV2(ctx context.Context, passphrase string, rawEnvelopeJSON []byte) (syncengine.SyncResult, error) {
	if err := ctx.Err(); err != nil {
		return syncengine.SyncResult{}, err
	}
	eng, err := syncengine.NewEngine(syncengine.Config{
		DeviceID: s.vault.DeviceID(),
		Store:    backup.NewMemStore(), // unused by ImportLegacyV2
		Codec:    s.codec,
	})
	if err != nil {
		return syncengine.SyncResult{}, err
	}
	res, err := eng.ImportLegacyV2(
		passphrase,
		rawEnvelopeJSON,
		s.localSnapshot(),
		s.vault.SyncState(),
		s.vault.Preferences().SyncKinds,
	)
	if err != nil {
		return syncengine.SyncResult{}, err
	}
	if err := s.applySyncResult(res); err != nil {
		return syncengine.SyncResult{}, err
	}
	s.scheduleAutoSyncIfEnabled()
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

func (s *AppState) applySyncResultCAS(expectedGen uint64, res syncengine.SyncResult) error {
	batch := store.SyncApplyBatch{
		Machines:        res.Changes.Machines,
		Identities:      res.Changes.Identities,
		Snippets:        res.Changes.Snippets,
		PortForwards:    res.Changes.PortForwards,
		KnownHosts:      res.Changes.KnownHosts,
		PreferenceItems: res.Changes.Preferences,
		Activity:        res.Changes.Activity,
		NextSyncState:   res.NextState,
	}
	var prevPrefs, nextPrefs domain.Preferences
	var prefsChanged bool
	err := s.vault.ApplySyncBatchCAS(expectedGen, func(d *store.VaultData) {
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

func (s *AppState) applySyncResult(res syncengine.SyncResult) error {
	batch := store.SyncApplyBatch{
		Machines:        res.Changes.Machines,
		Identities:      res.Changes.Identities,
		Snippets:        res.Changes.Snippets,
		PortForwards:    res.Changes.PortForwards,
		KnownHosts:      res.Changes.KnownHosts,
		PreferenceItems: res.Changes.Preferences,
		Activity:        res.Changes.Activity,
		NextSyncState:   res.NextState,
	}
	prevPrefs := s.vault.Preferences()
	if err := s.vault.ApplySyncBatch(batch); err != nil {
		return err
	}
	var nextPrefs domain.Preferences
	var prefsChanged bool
	if len(res.Changes.Preferences) > 0 {
		merged, changed := applySyncItemsToPreferences(prevPrefs, s.vault.PreferenceItems())
		if changed {
			if err := s.vault.SetPreferences(merged); err != nil {
				return err
			}
			nextPrefs = merged
			prefsChanged = true
		}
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
