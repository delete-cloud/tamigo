package domain

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// TombstoneLifetime is how long deleted items remain tombstoned in sync (180 days).
const TombstoneLifetime = 180 * 24 * time.Hour

// SyncItem is implemented by domain entities synchronized with per-item LWW + tombstones.
type SyncItem[T any] interface {
	SyncID() uuid.UUID
	SyncContent() T
	ArrivingOver(local *T) T
}

// SyncEntry wraps one synchronized item or deletion tombstone (Value == nil).
type SyncEntry[T any] struct {
	Modified time.Time `json:"modified"`
	Value    *T        `json:"value"` // nil indicates deletion tombstone
}

// IsTombstone reports whether this entry records a deletion.
func (e SyncEntry[T]) IsTombstone() bool {
	return e.Value == nil
}

// SyncDocument is the canonical payload encrypted into each backup snapshot.
type SyncDocument struct {
	Machines     map[string]SyncEntry[Machine]        `json:"machines"`
	Identities   map[string]SyncEntry[Identity]       `json:"identities"`
	Snippets     map[string]SyncEntry[Snippet]        `json:"snippets"`
	PortForwards map[string]SyncEntry[PortForward]    `json:"portForwards"`
	KnownHosts   map[string]SyncEntry[KnownHost]      `json:"knownHosts"`
	Preferences  map[string]SyncEntry[PreferenceItem] `json:"preferences"`
	Activity     []AgentActivity                      `json:"activity"`
}

// NewSyncDocument allocates an empty SyncDocument with initialized maps.
func NewSyncDocument() SyncDocument {
	return SyncDocument{
		Machines:     make(map[string]SyncEntry[Machine]),
		Identities:   make(map[string]SyncEntry[Identity]),
		Snippets:     make(map[string]SyncEntry[Snippet]),
		PortForwards: make(map[string]SyncEntry[PortForward]),
		KnownHosts:   make(map[string]SyncEntry[KnownHost]),
		Preferences:  make(map[string]SyncEntry[PreferenceItem]),
		Activity:     []AgentActivity{},
	}
}

// SyncStamp records this device's last-known digest and timestamp for one item.
// Digest == nil represents a locally known deletion tombstone.
type SyncStamp struct {
	Digest   *string   `json:"digest"`
	Modified time.Time `json:"modified"`
}

// SyncState tracks per-item sync history on this device only (never uploaded).
type SyncState struct {
	Machines          map[string]SyncStamp `json:"machines"`
	Identities        map[string]SyncStamp `json:"identities"`
	Snippets          map[string]SyncStamp `json:"snippets"`
	PortForwards      map[string]SyncStamp `json:"portForwards"`
	KnownHosts        map[string]SyncStamp `json:"knownHosts"`
	Preferences       map[string]SyncStamp `json:"preferences"`
	ActivityClearedAt *time.Time           `json:"activityClearedAt,omitempty"`
	// PendingPublished holds locally-authored SyncStamps that were already published
	// to a remote backup scope (keyed by profile/repository scope) whose local CAS
	// commit has not yet succeeded. Never uploaded; cleared atomically on CAS commit.
	PendingPublished map[string]SyncState `json:"pendingPublished,omitempty"`
}

// NewSyncState allocates an empty SyncState with initialized maps.
func NewSyncState() SyncState {
	return SyncState{
		Machines:     make(map[string]SyncStamp),
		Identities:   make(map[string]SyncStamp),
		Snippets:     make(map[string]SyncStamp),
		PortForwards: make(map[string]SyncStamp),
		KnownHosts:   make(map[string]SyncStamp),
		Preferences:  make(map[string]SyncStamp),
	}
}

// SyncChangeKind discriminates local store mutations emitted by sync reconciliation.
type SyncChangeKind string

const (
	SyncChangePut    SyncChangeKind = "put"
	SyncChangeRemove SyncChangeKind = "remove"
)

// SyncChange represents a single put or remove mutation to apply to local storage.
type SyncChange[T any] struct {
	Kind  SyncChangeKind `json:"kind"`
	ID    uuid.UUID      `json:"id"`
	Value *T             `json:"value,omitempty"`
}

// SyncEnvelopeV2 is the legacy Tamio v0.2.21 iCloud KVS encrypted wire envelope
// supported for read/import compatibility.
type SyncEnvelopeV2 struct {
	Version int    `json:"version"`
	Salt    []byte `json:"salt"`
	Rounds  int    `json:"rounds"`
	Sealed  []byte `json:"sealed"`
}

// Validate checks SyncEnvelopeV2 fields against Tamio's accepted PBKDF2 bounds.
func (e SyncEnvelopeV2) Validate() error {
	if e.Version != 2 {
		return fmt.Errorf("%w: unsupported legacy sync envelope version %d", ErrValidation, e.Version)
	}
	if len(e.Salt) != 16 {
		return fmt.Errorf("%w: legacy sync envelope salt length %d, want 16", ErrValidation, len(e.Salt))
	}
	if e.Rounds < 100_000 || e.Rounds > 10_000_000 {
		return fmt.Errorf("%w: legacy sync envelope rounds %d out of accepted range [100000, 10000000]", ErrValidation, e.Rounds)
	}
	// Minimum AES-GCM sealed payload: 12B nonce + 16B tag.
	if len(e.Sealed) < 28 {
		return fmt.Errorf("%w: legacy sync envelope sealed payload too short (%d bytes)", ErrValidation, len(e.Sealed))
	}
	return nil
}

const (
	// MaxArgon2Time caps Argon2id time cost accepted from untrusted repo.json metadata.
	MaxArgon2Time uint32 = 16
	// MaxArgon2MemoryKiB caps Argon2id memory cost (512 MiB) accepted from untrusted repo.json metadata.
	MaxArgon2MemoryKiB uint32 = 512 * 1024
	// MaxArgon2Threads caps Argon2id parallelism accepted from untrusted repo.json metadata.
	MaxArgon2Threads uint8 = 16
	// MaxKDFSaltLen caps KDF salt byte length accepted from untrusted repo.json metadata.
	MaxKDFSaltLen = 64
)

// KDFParams stores key derivation parameters persisted in v3 repo metadata and snapshot headers.
type KDFParams struct {
	Algorithm string `json:"algorithm"` // "argon2id"
	Time      uint32 `json:"time"`      // iterations (e.g. 3)
	MemoryKiB uint32 `json:"memoryKiB"` // memory in KiB (e.g. 32768 = 32 MiB)
	Threads   uint8  `json:"threads"`   // parallelism (e.g. 2)
	Salt      []byte `json:"salt"`      // 16-byte random salt
}

// Validate checks KDFParams fail-fast against both lower security bounds and upper DoS bounds.
func (k KDFParams) Validate() error {
	if k.Algorithm != "argon2id" {
		return fmt.Errorf("%w: unsupported KDF algorithm %q", ErrValidation, k.Algorithm)
	}
	if k.Time < 1 || k.MemoryKiB < 8*1024 || k.Threads < 1 {
		return fmt.Errorf("%w: unsafe KDF parameters (time=%d memoryKiB=%d threads=%d)",
			ErrValidation, k.Time, k.MemoryKiB, k.Threads)
	}
	if k.Time > MaxArgon2Time || k.MemoryKiB > MaxArgon2MemoryKiB || k.Threads > MaxArgon2Threads {
		return fmt.Errorf("%w: KDF parameters exceed safety limits (time=%d/%d memoryKiB=%d/%d threads=%d/%d)",
			ErrValidation, k.Time, MaxArgon2Time, k.MemoryKiB, MaxArgon2MemoryKiB, k.Threads, MaxArgon2Threads)
	}
	if len(k.Salt) < 16 || len(k.Salt) > MaxKDFSaltLen {
		return fmt.Errorf("%w: KDF salt length %d out of accepted range [16, %d]", ErrValidation, len(k.Salt), MaxKDFSaltLen)
	}
	return nil
}

// SyncRepoMetadata is stored at <root>/tamio-sync/v3/repo.json (contains no secrets).
type SyncRepoMetadata struct {
	SchemaVersion int       `json:"schemaVersion"` // 3
	KDF           KDFParams `json:"kdf"`
	KeyVerifier   []byte    `json:"keyVerifier"` // HMAC-SHA256 over constant domain label
	CreatedAt     time.Time `json:"createdAt"`
}

// Validate checks SyncRepoMetadata invariants fail-fast.
func (m SyncRepoMetadata) Validate() error {
	if m.SchemaVersion != 3 {
		return fmt.Errorf("%w: unsupported sync repo schemaVersion %d, want 3", ErrValidation, m.SchemaVersion)
	}
	if err := m.KDF.Validate(); err != nil {
		return err
	}
	if len(m.KeyVerifier) == 0 {
		return fmt.Errorf("%w: sync repo keyVerifier must not be empty", ErrValidation)
	}
	return nil
}

// SyncHead is stored at <root>/tamio-sync/v3/heads/<device_id>.json, written
// exclusively by its owning device to prevent multi-writer races on object stores.
type SyncHead struct {
	DeviceID   string    `json:"deviceId"`
	SnapshotID string    `json:"snapshotId"`
	Seq        uint64    `json:"seq"`
	SHA256     string    `json:"sha256"`
	ParentID   string    `json:"parentId,omitempty"`
	UpdatedAt  time.Time `json:"updatedAt"`
	HMAC       string    `json:"hmac"`
}

// Validate checks SyncHead invariants fail-fast.
func (h SyncHead) Validate() error {
	if strings.TrimSpace(h.DeviceID) == "" {
		return fmt.Errorf("%w: sync head deviceId must not be empty", ErrValidation)
	}
	if strings.TrimSpace(h.SnapshotID) == "" {
		return fmt.Errorf("%w: sync head snapshotId must not be empty", ErrValidation)
	}
	if strings.TrimSpace(h.SHA256) == "" {
		return fmt.Errorf("%w: sync head sha256 must not be empty", ErrValidation)
	}
	if strings.TrimSpace(h.HMAC) == "" {
		return fmt.Errorf("%w: sync head hmac must not be empty", ErrValidation)
	}
	return nil
}
