package syncengine

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/backup"
	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/oklog/ulid/v2"
)

const (
	// Layout paths under any OpenDAL ObjectStore root.
	RepoMetadataPath = "tamio-sync/v3/repo.json"
	SnapshotsPrefix  = "tamio-sync/v3/snapshots/"
	HeadsPrefix      = "tamio-sync/v3/heads/"

	// DefaultRetentionCount is the number of snapshots kept per device during GC.
	DefaultRetentionCount = 10
	// DefaultGCGraceWindow protects recent unreferenced snapshots from premature GC.
	DefaultGCGraceWindow = 24 * time.Hour

	defaultArgonTime      uint32 = 3
	defaultArgonMemoryKiB uint32 = 32 * 1024 // 32 MiB (mobile-friendly)
	defaultArgonThreads   uint8  = 2
	defaultSaltLen               = 16
)

// Config configures a Sync Engine instance.
type Config struct {
	DeviceID       string
	Store          backup.ObjectStore
	Codec          SyncCodec
	RetentionCount int              // <=0 defaults to DefaultRetentionCount (10)
	GCGraceWindow  time.Duration    // <0 uses 0; 0 defaults to DefaultGCGraceWindow (24h)
	Now            func() time.Time // optional clock override for deterministic tests
}

// SyncOptions configures optional pre-publish checks and CAS retry state for
// Engine.SyncOnceWithOptions.
type SyncOptions struct {
	// BeforePublish, if non-nil, is called immediately before writing a new
	// snapshot and device head to the remote ObjectStore. Returning a non-nil
	// error (for example, store.ErrVaultGenerationMismatch when local sync-relevant
	// vault state changed during remote fetch) aborts publishing so stale merges
	// are never written to remote.
	BeforePublish func(ctx context.Context) error

	// PriorPublishedState optionally carries locally-authored SyncStamps from an
	// earlier attempt in the same CAS retry loop whose remote publish succeeded
	// before local VaultStore CAS commit failed. Merging these stamps into the
	// reconciliation baseline ensures concurrent local edits/deletions to newly
	// created items always win via monotonic timestamps instead of being clobbered
	// by this device's own stale first-attempt snapshot.
	PriorPublishedState *domain.SyncState
}

// SyncResult summarizes one completed SyncOnce, SyncOnceWithOptions, or ImportLegacyV2 execution.
type SyncResult struct {
	Merged              domain.SyncDocument
	NextState           domain.SyncState
	PublishedLocalState domain.SyncState
	Changes             SyncChanges
	Published           bool
	SnapshotID          string
	RemoteHeads         int
	PrunedCount         int
	GCErr               error
}

// Engine orchestrates race-free encrypted multi-device sync over any backup.ObjectStore.
type Engine struct {
	deviceID       string
	store          backup.ObjectStore
	codec          SyncCodec
	retentionCount int
	gcGraceWindow  time.Duration
	now            func() time.Time
	generation     atomic.Uint64
	publishMu      sync.Mutex
}

func validateDeviceID(raw string) (string, error) {
	devID := strings.TrimSpace(raw)
	if devID == "" || devID == "." || devID == ".." || strings.ContainsAny(devID, "/\\ \t\r\n_|") {
		return "", fmt.Errorf("%w: %q (must be non-empty and contain no slashes, whitespace, underscores, or '|')", ErrInvalidDeviceID, raw)
	}
	return devID, nil
}

// NewEngine validates cfg and constructs a Sync Engine.
func NewEngine(cfg Config) (*Engine, error) {
	devID, err := validateDeviceID(cfg.DeviceID)
	if err != nil {
		return nil, err
	}
	if cfg.Store == nil {
		return nil, fmt.Errorf("%w: ObjectStore must not be nil", backup.ErrInvalidConfig)
	}
	if cfg.Codec == nil {
		return nil, fmt.Errorf("%w: SyncCodec must not be nil", backup.ErrInvalidConfig)
	}
	ret := cfg.RetentionCount
	if ret <= 0 {
		ret = DefaultRetentionCount
	}
	grace := cfg.GCGraceWindow
	if grace == 0 {
		grace = DefaultGCGraceWindow
	} else if grace < 0 {
		grace = 0
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Engine{
		deviceID:       devID,
		store:          cfg.Store,
		codec:          cfg.Codec,
		retentionCount: ret,
		gcGraceWindow:  grace,
		now:            nowFn,
	}, nil
}

// CurrentGeneration returns the latest started sync generation counter.
func (e *Engine) CurrentGeneration() uint64 {
	return e.generation.Load()
}

// SyncOnce performs one full encrypted sync cycle:
//  1. Bootstrap or verify tamio-sync/v3/repo.json against passphrase.
//  2. Discover all device heads (falling back to snapshots/ if heads/ is empty).
//  3. Verify each head's HMAC, download & verify SHA-256 + AEAD of each referenced snapshot.
//  4. Combine remote documents and reconcile with local data via Tamio LWW + 180d tombstones.
//  5. If dirty or this device's head lags/is missing, publish an immutable snapshot FIRST,
//     then atomically update heads/<deviceID>.json.
//  6. Run safe GC keeping all live-head snapshots, latest N per device, and the grace window.
func (e *Engine) SyncOnce(
	ctx context.Context,
	passphrase string,
	local LocalSnapshot,
	state domain.SyncState,
	toggles domain.SyncKindToggles,
) (SyncResult, error) {
	return e.SyncOnceWithOptions(ctx, passphrase, local, state, toggles, SyncOptions{})
}

// SyncOnceWithOptions performs one full encrypted sync cycle with optional
// pre-publish CAS guard (BeforePublish) and prior-attempt retry baseline
// (PriorPublishedState).
func (e *Engine) SyncOnceWithOptions(
	ctx context.Context,
	passphrase string,
	local LocalSnapshot,
	state domain.SyncState,
	toggles domain.SyncKindToggles,
	opts SyncOptions,
) (SyncResult, error) {
	if passphrase == "" {
		return SyncResult{}, ErrEmptyPassphrase
	}
	gen := e.generation.Add(1)
	now := e.now().UTC()

	// 1. Bootstrap or verify repo.json.
	masterKey, err := e.ensureRepoAndMasterKey(ctx, passphrase, now)
	if err != nil {
		return SyncResult{}, err
	}
	defer clear(masterKey)
	if e.isStale(gen) {
		return SyncResult{}, ErrStaleSync
	}

	// 2. Discover remote heads (with snapshots/ fallback when heads/ is empty).
	heads, err := e.loadVerifiedHeads(ctx, masterKey)
	if err != nil {
		return SyncResult{}, err
	}
	if e.isStale(gen) {
		return SyncResult{}, ErrStaleSync
	}

	var (
		remoteDocs  []domain.SyncDocument
		ownPrevHead *domain.SyncHead
		ownPrevDoc  *domain.SyncDocument
	)
	if len(heads) > 0 {
		// Sort deterministically by UpdatedAt, DeviceID, SnapshotID.
		slices.SortFunc(heads, func(a, b domain.SyncHead) int {
			if !a.UpdatedAt.Equal(b.UpdatedAt) {
				if a.UpdatedAt.Before(b.UpdatedAt) {
					return -1
				}
				return 1
			}
			if c := strings.Compare(a.DeviceID, b.DeviceID); c != 0 {
				return c
			}
			return strings.Compare(a.SnapshotID, b.SnapshotID)
		})

		seenSnapshots := make(map[string]domain.SyncDocument, len(heads))
		for i := range heads {
			h := heads[i]
			doc, cached := seenSnapshots[h.SnapshotID]
			if !cached {
				snapPath := SnapshotPath(h.SnapshotID)
				raw, err := e.store.Read(ctx, snapPath)
				if err != nil {
					return SyncResult{}, fmt.Errorf("%w: read %s: %w", ErrCorruptSnapshot, snapPath, err)
				}
				doc, err = e.codec.OpenV3(masterKey, h.SnapshotID, h.DeviceID, raw, h.SHA256)
				if err != nil {
					return SyncResult{}, fmt.Errorf("%w: open %s: %w", ErrCorruptSnapshot, snapPath, err)
				}
				seenSnapshots[h.SnapshotID] = doc
			}
			remoteDocs = append(remoteDocs, doc)
			if h.DeviceID == e.deviceID {
				hc := h
				dc := doc
				ownPrevHead = &hc
				ownPrevDoc = &dc
			}
		}
	} else {
		// Fallback: heads/ is empty (e.g. partial upload or external restore) — inspect snapshots/.
		fallbackDocs, err := e.loadFallbackSnapshots(ctx, masterKey)
		if err != nil {
			return SyncResult{}, err
		}
		remoteDocs = fallbackDocs
	}

	combinedRemote, err := CombineRemoteDocuments(remoteDocs)
	if err != nil {
		return SyncResult{}, err
	}
	pinnedLive := CollectLiveRemoteIDs(remoteDocs)

	// 3. Reconcile local snapshot against combined remote document.
	effectiveState := state
	if opts.PriorPublishedState != nil {
		effectiveState = MergeRetrySyncState(state, *opts.PriorPublishedState)
	}
	outcome, err := MergeSnapshotWithPinned(local, effectiveState, combinedRemote, pinnedLive, toggles, now)
	if err != nil {
		return SyncResult{}, err
	}
	if e.isStale(gen) {
		return SyncResult{}, ErrStaleSync
	}

	// 4. Decide whether this device must publish a new immutable snapshot + head.
	needPublish := outcome.Dirty || ownPrevHead == nil
	if !needPublish && ownPrevDoc != nil {
		changed, err := documentsDiffer(outcome.Document, *ownPrevDoc)
		if err != nil {
			return SyncResult{}, err
		}
		needPublish = changed
	}

	var publishedID string
	publishedLocal := domain.NewSyncState()
	if needPublish {
		e.publishMu.Lock()
		if opts.BeforePublish != nil {
			if err := opts.BeforePublish(ctx); err != nil {
				e.publishMu.Unlock()
				return SyncResult{}, err
			}
		}
		publishedID, err = e.publishLocked(ctx, gen, masterKey, ownPrevHead, outcome.Document, now)
		e.publishMu.Unlock()
		if err != nil {
			return SyncResult{}, err
		}
		publishedLocal = outcome.PublishedLocalState
	}

	// 5. Run safe GC (own device only; non-fatal if GC fails after merge/publish already succeeded).
	pruned, gcErr := e.RunGC(ctx, masterKey)

	return SyncResult{
		Merged:              outcome.Document,
		NextState:           outcome.NextState,
		PublishedLocalState: publishedLocal,
		Changes:             outcome.Changes,
		Published:           needPublish,
		SnapshotID:          publishedID,
		RemoteHeads:         len(heads),
		PrunedCount:         pruned,
		GCErr:               gcErr,
	}, nil
}

func (e *Engine) publishLocked(
	ctx context.Context,
	gen uint64,
	masterKey []byte,
	ownPrevHead *domain.SyncHead,
	doc domain.SyncDocument,
	now time.Time,
) (string, error) {
	if e.isStale(gen) {
		return "", ErrStaleSync
	}
	snapID, err := e.newSnapshotID(now)
	if err != nil {
		return "", err
	}
	ciphertext, shaHex, err := e.codec.SealV3(masterKey, snapID, e.deviceID, doc)
	if err != nil {
		return "", fmt.Errorf("syncengine: seal snapshot %s: %w", snapID, err)
	}
	// Phase 1: Write immutable snapshot first.
	if err := e.store.Write(ctx, SnapshotPath(snapID), ciphertext); err != nil {
		return "", fmt.Errorf("syncengine: write snapshot %s: %w", snapID, err)
	}

	// Phase 2: Update own single-writer head pointer.
	var (
		seq      uint64 = 1
		parentID string
	)
	if ownPrevHead != nil {
		seq = ownPrevHead.Seq + 1
		parentID = ownPrevHead.SnapshotID
	}
	head := domain.SyncHead{
		DeviceID:   e.deviceID,
		SnapshotID: snapID,
		Seq:        seq,
		SHA256:     shaHex,
		ParentID:   parentID,
		UpdatedAt:  now,
	}
	hmacHex, err := e.codec.SignHead(masterKey, head)
	if err != nil {
		return "", fmt.Errorf("syncengine: sign head: %w", err)
	}
	head.HMAC = hmacHex
	if err := head.Validate(); err != nil {
		return "", err
	}
	headBytes, err := json.Marshal(head)
	if err != nil {
		return "", fmt.Errorf("syncengine: marshal head: %w", err)
	}
	if e.isStale(gen) {
		return "", ErrStaleSync
	}
	if err := e.store.Write(ctx, HeadPath(e.deviceID), headBytes); err != nil {
		return "", fmt.Errorf("syncengine: write head: %w", err)
	}
	return snapID, nil
}

// RetireDeviceHead safely removes a retired remote device's head pointer
// (heads/<deviceID>.json) so its stale snapshot no longer pins expired tombstones.
// Refuses to retire this engine's own active deviceID.
func (e *Engine) RetireDeviceHead(ctx context.Context, deviceID string) error {
	devID, err := validateDeviceID(deviceID)
	if err != nil {
		return err
	}
	if devID == e.deviceID {
		return fmt.Errorf("%w: refusing to retire active device head %q", ErrInvalidDeviceID, devID)
	}
	if err := e.store.Delete(ctx, HeadPath(devID)); err != nil {
		return fmt.Errorf("syncengine: retire head %s: %w", devID, err)
	}
	return nil
}

// ImportLegacyV2 decrypts a Tamio v0.2.21 iCloud KVS SyncEnvelopeV2 JSON blob
// and merges its items into the local snapshot using Tamio's LWW rules.
func (e *Engine) ImportLegacyV2(
	passphrase string,
	rawEnvelopeJSON []byte,
	local LocalSnapshot,
	state domain.SyncState,
	toggles domain.SyncKindToggles,
) (SyncResult, error) {
	if passphrase == "" {
		return SyncResult{}, ErrEmptyPassphrase
	}
	legacyDoc, err := e.codec.OpenV2(passphrase, rawEnvelopeJSON)
	if err != nil {
		return SyncResult{}, err
	}
	outcome, err := MergeSnapshot(local, state, legacyDoc, toggles, e.now().UTC())
	if err != nil {
		return SyncResult{}, err
	}
	return SyncResult{
		Merged:    outcome.Document,
		NextState: outcome.NextState,
		Changes:   outcome.Changes,
		Published: false,
	}, nil
}

// RunGC deletes unreferenced snapshots belonging to THIS device older than
// GCGraceWindow beyond RetentionCount. It lists snapshots/ BEFORE reading heads/
// to eliminate head-update TOCTOU, never touches other devices' snapshots, never
// deletes any snapshot referenced by any live head, and requires BOTH filename
// timestamp and storage LastModified (when present) to be older than cutoff.
func (e *Engine) RunGC(ctx context.Context, masterKey []byte) (int, error) {
	// List snapshots FIRST, then read verified heads SECOND so any snapshot whose
	// head was published concurrently is guaranteed to be in protected.
	snaps, err := e.store.List(ctx, SnapshotsPrefix)
	if err != nil {
		return 0, fmt.Errorf("syncengine: list snapshots for GC: %w", err)
	}

	heads, err := e.loadVerifiedHeads(ctx, masterKey)
	if err != nil {
		return 0, err
	}
	protected := make(map[string]struct{}, len(heads))
	for _, h := range heads {
		protected[h.SnapshotID] = struct{}{}
	}

	type parsedSnap struct {
		path         string
		snapshotID   string
		createdAt    time.Time
		lastModified time.Time
	}
	var ownSnaps []parsedSnap
	for _, obj := range snaps {
		if obj.IsDir || !strings.HasSuffix(obj.Path, ".tbk") {
			continue
		}
		snapID := strings.TrimSuffix(path.Base(obj.Path), ".tbk")
		tsMs, devID, ok := parseSnapshotID(snapID)
		if !ok || devID != e.deviceID {
			continue
		}
		ownSnaps = append(ownSnaps, parsedSnap{
			path:         obj.Path,
			snapshotID:   snapID,
			createdAt:    time.UnixMilli(tsMs).UTC(),
			lastModified: obj.LastModified.UTC(),
		})
	}

	cutoff := e.now().UTC().Add(-e.gcGraceWindow)
	// Sort newest first.
	slices.SortFunc(ownSnaps, func(a, b parsedSnap) int {
		if !a.createdAt.Equal(b.createdAt) {
			if a.createdAt.After(b.createdAt) {
				return -1
			}
			return 1
		}
		return strings.Compare(b.snapshotID, a.snapshotID)
	})

	pruned := 0
	for idx, snap := range ownSnaps {
		if idx < e.retentionCount {
			continue
		}
		if _, isLive := protected[snap.snapshotID]; isLive {
			continue
		}
		if !snap.createdAt.Before(cutoff) {
			continue
		}
		if !snap.lastModified.IsZero() && !snap.lastModified.Before(cutoff) {
			continue
		}
		if err := e.store.Delete(ctx, snap.path); err != nil {
			return pruned, fmt.Errorf("syncengine: gc delete %s: %w", snap.path, err)
		}
		pruned++
	}
	return pruned, nil
}

func (e *Engine) ensureRepoAndMasterKey(ctx context.Context, passphrase string, now time.Time) ([]byte, error) {
	raw, err := e.store.Read(ctx, RepoMetadataPath)
	if err != nil {
		if !errors.Is(err, backup.ErrNotFound) {
			return nil, fmt.Errorf("syncengine: read repo metadata: %w", err)
		}
		salt := make([]byte, defaultSaltLen)
		if _, rerr := rand.Read(salt); rerr != nil {
			return nil, fmt.Errorf("syncengine: generate kdf salt: %w", rerr)
		}
		params := domain.KDFParams{
			Algorithm: "argon2id",
			Time:      defaultArgonTime,
			MemoryKiB: defaultArgonMemoryKiB,
			Threads:   defaultArgonThreads,
			Salt:      salt,
		}
		meta, masterKey, derr := e.codec.DeriveRepoMetadata(passphrase, params)
		if derr != nil {
			return nil, fmt.Errorf("syncengine: derive repo metadata: %w", derr)
		}
		if meta.CreatedAt.IsZero() {
			meta.CreatedAt = now
		}
		if verr := meta.Validate(); verr != nil {
			clear(masterKey)
			return nil, verr
		}
		metaBytes, merr := json.Marshal(meta)
		if merr != nil {
			clear(masterKey)
			return nil, fmt.Errorf("syncengine: marshal repo metadata: %w", merr)
		}
		werr := e.store.WriteIfNotExists(ctx, RepoMetadataPath, metaBytes)
		switch {
		case werr == nil:
			return masterKey, nil
		case errors.Is(werr, backup.ErrConflict):
			// Another device atomically bootstrapped repo.json first; discard our
			// local salt/key and adopt the winning metadata so all devices converge.
			clear(masterKey)
			winningRaw, rerr := e.store.Read(ctx, RepoMetadataPath)
			if rerr != nil {
				return nil, fmt.Errorf("syncengine: read winning repo metadata after conflict: %w", rerr)
			}
			raw = winningRaw
		case errors.Is(werr, errors.ErrUnsupported):
			// Backend does not support conditional create-if-absent (e.g. OAuth2 drives).
			// Re-read first so an already-created repo.json is never overwritten; only
			// fall back to Write + verify-after-write if still absent.
			existingRaw, rerr := e.store.Read(ctx, RepoMetadataPath)
			if rerr == nil {
				clear(masterKey)
				raw = existingRaw
			} else if !errors.Is(rerr, backup.ErrNotFound) {
				clear(masterKey)
				return nil, fmt.Errorf("syncengine: re-check repo metadata after unsupported if_not_exists: %w", rerr)
			} else {
				if ferr := e.store.Write(ctx, RepoMetadataPath, metaBytes); ferr != nil {
					clear(masterKey)
					return nil, fmt.Errorf("syncengine: write repo metadata (fallback): %w", ferr)
				}
				confirmedRaw, cerr := e.store.Read(ctx, RepoMetadataPath)
				if cerr != nil {
					clear(masterKey)
					return nil, fmt.Errorf("syncengine: verify repo metadata after fallback bootstrap: %w", cerr)
				}
				if bytes.Equal(confirmedRaw, metaBytes) {
					return masterKey, nil
				}
				clear(masterKey)
				raw = confirmedRaw
			}
		default:
			clear(masterKey)
			return nil, fmt.Errorf("syncengine: write repo metadata: %w", werr)
		}
	}

	var meta domain.SyncRepoMetadata
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, fmt.Errorf("%w: parse repo.json: %w", ErrCorruptSnapshot, err)
	}
	if err := meta.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCorruptSnapshot, err)
	}
	masterKey, err := e.codec.VerifyPassphrase(passphrase, meta)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrWrongPassphrase, err)
	}
	return masterKey, nil
}

func (e *Engine) loadVerifiedHeads(ctx context.Context, masterKey []byte) ([]domain.SyncHead, error) {
	objs, err := e.store.List(ctx, HeadsPrefix)
	if err != nil {
		return nil, fmt.Errorf("syncengine: list heads: %w", err)
	}
	var heads []domain.SyncHead
	for _, obj := range objs {
		if obj.IsDir || !strings.HasSuffix(obj.Path, ".json") {
			continue
		}
		raw, err := e.store.Read(ctx, obj.Path)
		if err != nil {
			return nil, fmt.Errorf("syncengine: read head %s: %w", obj.Path, err)
		}
		var h domain.SyncHead
		if err := json.Unmarshal(raw, &h); err != nil {
			return nil, fmt.Errorf("%w: parse %s: %w", ErrTamperedHead, obj.Path, err)
		}
		if err := h.Validate(); err != nil {
			return nil, fmt.Errorf("%w: validate %s: %w", ErrTamperedHead, obj.Path, err)
		}
		if path.Base(obj.Path) != h.DeviceID+".json" {
			return nil, fmt.Errorf("%w: head path %s does not match deviceId %q", ErrTamperedHead, obj.Path, h.DeviceID)
		}
		if err := e.codec.VerifyHead(masterKey, h); err != nil {
			return nil, fmt.Errorf("%w: verify %s: %w", ErrTamperedHead, obj.Path, err)
		}
		heads = append(heads, h)
	}
	return heads, nil
}

func (e *Engine) loadFallbackSnapshots(ctx context.Context, masterKey []byte) ([]domain.SyncDocument, error) {
	objs, err := e.store.List(ctx, SnapshotsPrefix)
	if err != nil {
		return nil, fmt.Errorf("syncengine: list fallback snapshots: %w", err)
	}
	type latestSnap struct {
		tsMs       int64
		snapshotID string
		deviceID   string
		path       string
	}
	latestByDev := make(map[string]latestSnap)
	for _, obj := range objs {
		if obj.IsDir || !strings.HasSuffix(obj.Path, ".tbk") {
			continue
		}
		snapID := strings.TrimSuffix(path.Base(obj.Path), ".tbk")
		tsMs, devID, ok := parseSnapshotID(snapID)
		if !ok {
			continue
		}
		cur, exists := latestByDev[devID]
		if !exists || tsMs > cur.tsMs || (tsMs == cur.tsMs && snapID > cur.snapshotID) {
			latestByDev[devID] = latestSnap{tsMs: tsMs, snapshotID: snapID, deviceID: devID, path: obj.Path}
		}
	}
	if len(latestByDev) == 0 {
		return nil, nil
	}
	devs := make([]string, 0, len(latestByDev))
	for d := range latestByDev {
		devs = append(devs, d)
	}
	slices.Sort(devs)
	docs := make([]domain.SyncDocument, 0, len(devs))
	for _, d := range devs {
		s := latestByDev[d]
		raw, err := e.store.Read(ctx, s.path)
		if err != nil {
			return nil, fmt.Errorf("%w: read fallback %s: %w", ErrCorruptSnapshot, s.path, err)
		}
		doc, err := e.codec.OpenV3(masterKey, s.snapshotID, s.deviceID, raw, "")
		if err != nil {
			return nil, fmt.Errorf("%w: open fallback %s: %w", ErrCorruptSnapshot, s.path, err)
		}
		docs = append(docs, doc)
	}
	return docs, nil
}

func (e *Engine) isStale(gen uint64) bool {
	return e.generation.Load() != gen
}

func (e *Engine) newSnapshotID(now time.Time) (string, error) {
	id, err := ulid.New(ulid.Timestamp(now), rand.Reader)
	if err != nil {
		return "", fmt.Errorf("syncengine: generate ulid: %w", err)
	}
	return fmt.Sprintf("%d_%s_%s", now.UnixMilli(), e.deviceID, id.String()), nil
}

// SnapshotPath returns the canonical object key for a snapshot ID.
func SnapshotPath(snapshotID string) string {
	return SnapshotsPrefix + snapshotID + ".tbk"
}

// HeadPath returns the canonical object key for a device's head file.
func HeadPath(deviceID string) string {
	return HeadsPrefix + deviceID + ".json"
}

func parseSnapshotID(snapshotID string) (unixMs int64, deviceID string, ok bool) {
	parts := strings.Split(snapshotID, "_")
	if len(parts) != 3 {
		return 0, "", false
	}
	ms, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || parts[1] == "" || parts[2] == "" {
		return 0, "", false
	}
	return ms, parts[1], true
}

func documentsDiffer(a, b domain.SyncDocument) (bool, error) {
	ab, err := json.Marshal(a)
	if err != nil {
		return false, err
	}
	bb, err := json.Marshal(b)
	if err != nil {
		return false, err
	}
	return string(ab) != string(bb), nil
}
