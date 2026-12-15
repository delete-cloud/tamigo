package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
	"golang.org/x/crypto/argon2"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

const (
	// SyncV3Magic identifies the binary frame format of Tamio OpenDAL v3 snapshots.
	SyncV3Magic = "TMO3"
	// SyncV3Version is the wire format version byte stored after SyncV3Magic.
	SyncV3Version byte = 3
	// SyncV3SchemaVersion is the schemaVersion persisted in repo.json.
	SyncV3SchemaVersion = 3
	// DefaultMaxDecompressedBytes caps decompressed snapshot payloads to prevent zip bombs (64 MiB).
	DefaultMaxDecompressedBytes int64 = 64 << 20

	// Default Argon2id parameters tuned for both Desktop and Mobile devices.
	DefaultArgon2Time      uint32 = 3
	DefaultArgon2MemoryKiB uint32 = 32 * 1024 // 32 MiB
	DefaultArgon2Threads   uint8  = 2
	DefaultKDFSaltSize            = 16

	syncV3KeyCheckInfo = "tamio.v3.keycheck"
	syncV3EncInfoPref  = "tamio.v3.enc|"
	syncV3HeadInfo     = "tamio.v3.head"
	syncV3AADPrefix    = "tamio.v3|"
)

var syncV3MagicBytes = []byte(SyncV3Magic)

// DefaultKDFParams returns the default mobile-friendly Argon2id parameters
// without a salt (DeriveRepoMetadata generates a random 16-byte salt when empty).
func DefaultKDFParams() domain.KDFParams {
	return domain.KDFParams{
		Algorithm: "argon2id",
		Time:      DefaultArgon2Time,
		MemoryKiB: DefaultArgon2MemoryKiB,
		Threads:   DefaultArgon2Threads,
	}
}

// SyncCodec implements v3 OpenDAL snapshot encryption/signing and legacy Tamio v2
// iCloud envelope decryption. It satisfies internal/syncengine.SyncCodec.
type SyncCodec struct {
	// MaxDecompressedBytes caps decompressed bytes during OpenV3 and OpenV2.
	// When <= 0, DefaultMaxDecompressedBytes (64 MiB) is used.
	MaxDecompressedBytes int64
}

// NewSyncCodec returns a SyncCodec with default safety limits.
func NewSyncCodec() *SyncCodec {
	return &SyncCodec{
		MaxDecompressedBytes: DefaultMaxDecompressedBytes,
	}
}

func (c *SyncCodec) maxDecompressed() int64 {
	if c != nil && c.MaxDecompressedBytes > 0 {
		return c.MaxDecompressedBytes
	}
	return DefaultMaxDecompressedBytes
}

// DeriveRepoMetadata initializes v3 repository metadata from a passphrase and
// Argon2id KDF parameters, returning the persisted metadata (no secrets) and
// the derived 32-byte master key.
func (c *SyncCodec) DeriveRepoMetadata(passphrase string, params domain.KDFParams) (domain.SyncRepoMetadata, []byte, error) {
	if err := ValidatePassphrase(passphrase); err != nil {
		return domain.SyncRepoMetadata{}, nil, err
	}

	resolved := params
	if resolved.Algorithm == "" && resolved.Time == 0 && resolved.MemoryKiB == 0 && resolved.Threads == 0 {
		defaults := DefaultKDFParams()
		resolved.Algorithm = defaults.Algorithm
		resolved.Time = defaults.Time
		resolved.MemoryKiB = defaults.MemoryKiB
		resolved.Threads = defaults.Threads
	}
	if len(resolved.Salt) == 0 {
		salt := make([]byte, DefaultKDFSaltSize)
		if _, err := io.ReadFull(rand.Reader, salt); err != nil {
			return domain.SyncRepoMetadata{}, nil, fmt.Errorf("crypto: generate kdf salt: %w", err)
		}
		resolved.Salt = salt
	} else {
		resolved.Salt = append([]byte(nil), resolved.Salt...)
	}

	if err := resolved.Validate(); err != nil {
		return domain.SyncRepoMetadata{}, nil, err
	}

	normalized := NormalizePassphrase(passphrase)
	masterKey := argon2.IDKey([]byte(normalized), resolved.Salt, resolved.Time, resolved.MemoryKiB, resolved.Threads, MasterKeySize)

	verifier, err := computeKeyVerifier(masterKey, resolved.Salt)
	if err != nil {
		ZeroBytes(masterKey)
		return domain.SyncRepoMetadata{}, nil, err
	}

	meta := domain.SyncRepoMetadata{
		SchemaVersion: SyncV3SchemaVersion,
		KDF:           resolved,
		KeyVerifier:   verifier,
		CreatedAt:     time.Now().UTC(),
	}
	if err := meta.Validate(); err != nil {
		ZeroBytes(masterKey)
		return domain.SyncRepoMetadata{}, nil, err
	}
	return meta, masterKey, nil
}

// VerifyPassphrase derives the master key from passphrase using meta.KDF and
// checks it in constant time against meta.KeyVerifier. Returns ErrWrongPassphrase
// if the verifier does not match.
func (c *SyncCodec) VerifyPassphrase(passphrase string, meta domain.SyncRepoMetadata) ([]byte, error) {
	if meta.SchemaVersion > SyncV3SchemaVersion {
		return nil, fmt.Errorf("%w: sync repo schemaVersion %d", ErrUnsupportedVersion, meta.SchemaVersion)
	}
	if err := meta.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorruptedData, err)
	}
	if meta.KDF.Time > domain.MaxArgon2Time ||
		meta.KDF.MemoryKiB > domain.MaxArgon2MemoryKiB ||
		meta.KDF.Threads > domain.MaxArgon2Threads ||
		len(meta.KDF.Salt) > domain.MaxKDFSaltLen {
		return nil, fmt.Errorf("%w: kdf parameters exceed safety bounds", ErrCorruptedData)
	}
	normalized := NormalizePassphrase(passphrase)
	if normalized == "" {
		return nil, ErrWrongPassphrase
	}

	masterKey := argon2.IDKey([]byte(normalized), meta.KDF.Salt, meta.KDF.Time, meta.KDF.MemoryKiB, meta.KDF.Threads, MasterKeySize)
	expected, err := computeKeyVerifier(masterKey, meta.KDF.Salt)
	if err != nil {
		ZeroBytes(masterKey)
		return nil, err
	}
	if !hmac.Equal(expected, meta.KeyVerifier) {
		ZeroBytes(masterKey)
		return nil, ErrWrongPassphrase
	}
	return masterKey, nil
}

// SealV3 serializes doc to canonical JSON, compresses it with zstd, derives a
// per-snapshot AES-256-GCM key via HKDF-SHA256, and seals it into a TMO3 frame
// bound to (snapshotID, deviceID) via AAD. Returns ciphertext and its lowercase SHA-256 hex.
func (c *SyncCodec) SealV3(masterKey []byte, snapshotID, deviceID string, doc domain.SyncDocument) ([]byte, string, error) {
	if len(masterKey) != MasterKeySize {
		return nil, "", fmt.Errorf("%w: master key must be %d bytes, got %d", ErrInvalidKey, MasterKeySize, len(masterKey))
	}
	if strings.TrimSpace(snapshotID) == "" || strings.ContainsRune(snapshotID, '|') {
		return nil, "", fmt.Errorf("%w: snapshotID must not be empty or contain '|'", domain.ErrValidation)
	}
	if strings.TrimSpace(deviceID) == "" || strings.ContainsRune(deviceID, '|') {
		return nil, "", fmt.Errorf("%w: deviceID must not be empty or contain '|'", domain.ErrValidation)
	}

	normalizedDoc := normalizeSyncDocument(doc)
	plainJSON, err := json.Marshal(normalizedDoc)
	if err != nil {
		return nil, "", fmt.Errorf("crypto: marshal sync document: %w", err)
	}
	defer ZeroBytes(plainJSON)
	if maxBytes := c.maxDecompressed(); int64(len(plainJSON)) > maxBytes {
		return nil, "", fmt.Errorf("%w: sync document JSON (%d bytes) exceeds limit (%d bytes)", ErrDecompressedTooLarge, len(plainJSON), maxBytes)
	}

	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		return nil, "", fmt.Errorf("crypto: create zstd encoder: %w", err)
	}
	defer enc.Close()
	compressed := enc.EncodeAll(plainJSON, make([]byte, 0, len(plainJSON)))

	snapKey, err := hkdf.Key(sha256.New, masterKey, nil, syncV3EncInfoPref+snapshotID, MasterKeySize)
	if err != nil {
		return nil, "", fmt.Errorf("crypto: derive snapshot key: %w", err)
	}
	defer ZeroBytes(snapKey)

	block, err := aes.NewCipher(snapKey)
	if err != nil {
		return nil, "", fmt.Errorf("crypto: init snapshot aes: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, "", fmt.Errorf("crypto: init snapshot gcm: %w", err)
	}

	nonce := make([]byte, GCMNonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, "", fmt.Errorf("crypto: generate snapshot nonce: %w", err)
	}

	aad := snapshotAAD(snapshotID, deviceID)
	frame := make([]byte, 0, len(syncV3MagicBytes)+1+GCMNonceSize+len(compressed)+GCMTagSize)
	frame = append(frame, syncV3MagicBytes...)
	frame = append(frame, SyncV3Version)
	frame = append(frame, nonce...)
	frame = aead.Seal(frame, nonce, compressed, aad)

	sum := sha256.Sum256(frame)
	return frame, hex.EncodeToString(sum[:]), nil
}

// OpenV3 verifies the ciphertext SHA-256 digest (when expectedSHA256 is non-empty),
// validates the TMO3 frame, decrypts via HKDF per-snapshot AES-256-GCM bound to
// (snapshotID, deviceID), decompresses zstd with a zip-bomb cap, and unmarshals doc.
func (c *SyncCodec) OpenV3(masterKey []byte, snapshotID, deviceID string, ciphertext []byte, expectedSHA256 string) (domain.SyncDocument, error) {
	if len(masterKey) != MasterKeySize {
		return domain.SyncDocument{}, fmt.Errorf("%w: master key must be %d bytes, got %d", ErrInvalidKey, MasterKeySize, len(masterKey))
	}
	if strings.TrimSpace(snapshotID) == "" || strings.ContainsRune(snapshotID, '|') {
		return domain.SyncDocument{}, fmt.Errorf("%w: snapshotID must not be empty or contain '|'", domain.ErrValidation)
	}
	if strings.TrimSpace(deviceID) == "" || strings.ContainsRune(deviceID, '|') {
		return domain.SyncDocument{}, fmt.Errorf("%w: deviceID must not be empty or contain '|'", domain.ErrValidation)
	}

	if expectedSHA256 != "" {
		expectedBytes, err := hex.DecodeString(strings.TrimSpace(expectedSHA256))
		if err != nil || len(expectedBytes) != sha256.Size {
			return domain.SyncDocument{}, fmt.Errorf("%w: malformed expected sha256", ErrHashMismatch)
		}
		actual := sha256.Sum256(ciphertext)
		if !hmac.Equal(actual[:], expectedBytes) {
			return domain.SyncDocument{}, ErrHashMismatch
		}
	}

	headerLen := len(syncV3MagicBytes) + 1
	minLen := headerLen + GCMNonceSize + GCMTagSize
	if len(ciphertext) < minLen {
		return domain.SyncDocument{}, fmt.Errorf("%w: v3 snapshot too short (%d bytes)", ErrCorruptedData, len(ciphertext))
	}
	if !bytes.Equal(ciphertext[:len(syncV3MagicBytes)], syncV3MagicBytes) {
		return domain.SyncDocument{}, fmt.Errorf("%w: invalid v3 snapshot magic", ErrCorruptedData)
	}
	ver := ciphertext[len(syncV3MagicBytes)]
	if ver > SyncV3Version {
		return domain.SyncDocument{}, fmt.Errorf("%w: v3 snapshot version %d", ErrUnsupportedVersion, ver)
	}
	if ver != SyncV3Version {
		return domain.SyncDocument{}, fmt.Errorf("%w: unexpected v3 snapshot version %d", ErrCorruptedData, ver)
	}

	snapKey, err := hkdf.Key(sha256.New, masterKey, nil, syncV3EncInfoPref+snapshotID, MasterKeySize)
	if err != nil {
		return domain.SyncDocument{}, fmt.Errorf("crypto: derive snapshot key: %w", err)
	}
	defer ZeroBytes(snapKey)

	block, err := aes.NewCipher(snapKey)
	if err != nil {
		return domain.SyncDocument{}, fmt.Errorf("crypto: init snapshot aes: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return domain.SyncDocument{}, fmt.Errorf("crypto: init snapshot gcm: %w", err)
	}

	nonce := ciphertext[headerLen : headerLen+GCMNonceSize]
	sealed := ciphertext[headerLen+GCMNonceSize:]
	compressed, err := aead.Open(nil, nonce, sealed, snapshotAAD(snapshotID, deviceID))
	if err != nil {
		return domain.SyncDocument{}, fmt.Errorf("%w: snapshot open failed: %v", ErrAuthFailed, err)
	}

	plainJSON, err := decompressZstdLimited(compressed, c.maxDecompressed())
	if err != nil {
		return domain.SyncDocument{}, err
	}
	defer ZeroBytes(plainJSON)

	doc := domain.NewSyncDocument()
	if err := json.Unmarshal(plainJSON, &doc); err != nil {
		return domain.SyncDocument{}, fmt.Errorf("%w: decode v3 sync document: %v", ErrCorruptedData, err)
	}
	return normalizeSyncDocument(doc), nil
}

// SignHead computes the canonical HMAC-SHA256 hex digest for head using an
// HKDF-SHA256 key derived from masterKey with info "tamio.v3.head".
func (c *SyncCodec) SignHead(masterKey []byte, head domain.SyncHead) (string, error) {
	if len(masterKey) != MasterKeySize {
		return "", fmt.Errorf("%w: master key must be %d bytes, got %d", ErrInvalidKey, MasterKeySize, len(masterKey))
	}
	if strings.TrimSpace(head.DeviceID) == "" || strings.ContainsRune(head.DeviceID, '|') {
		return "", fmt.Errorf("%w: sync head deviceId must not be empty or contain '|'", domain.ErrValidation)
	}
	if strings.TrimSpace(head.SnapshotID) == "" || strings.ContainsRune(head.SnapshotID, '|') {
		return "", fmt.Errorf("%w: sync head snapshotId must not be empty or contain '|'", domain.ErrValidation)
	}
	if strings.TrimSpace(head.SHA256) == "" || strings.ContainsRune(head.SHA256, '|') {
		return "", fmt.Errorf("%w: sync head sha256 must not be empty or contain '|'", domain.ErrValidation)
	}
	if strings.ContainsRune(head.ParentID, '|') {
		return "", fmt.Errorf("%w: sync head parentId must not contain '|'", domain.ErrValidation)
	}

	headKey, err := hkdf.Key(sha256.New, masterKey, nil, syncV3HeadInfo, MasterKeySize)
	if err != nil {
		return "", fmt.Errorf("crypto: derive head key: %w", err)
	}
	defer ZeroBytes(headKey)

	mac := hmac.New(sha256.New, headKey)
	mac.Write([]byte(canonicalHeadPayload(head)))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// VerifyHead validates head and checks head.HMAC in constant time.
func (c *SyncCodec) VerifyHead(masterKey []byte, head domain.SyncHead) error {
	if err := head.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrTamperedHead, err)
	}
	provided, err := hex.DecodeString(strings.TrimSpace(head.HMAC))
	if err != nil || len(provided) != sha256.Size {
		return fmt.Errorf("%w: malformed head hmac", ErrTamperedHead)
	}
	expectedHex, err := c.SignHead(masterKey, head)
	if err != nil {
		return err
	}
	expected, err := hex.DecodeString(expectedHex)
	if err != nil {
		return fmt.Errorf("crypto: decode computed head hmac: %w", err)
	}
	if !hmac.Equal(provided, expected) {
		return ErrTamperedHead
	}
	return nil
}

func computeKeyVerifier(masterKey, salt []byte) ([]byte, error) {
	verifierKey, err := hkdf.Key(sha256.New, masterKey, salt, syncV3KeyCheckInfo, MasterKeySize)
	if err != nil {
		return nil, fmt.Errorf("crypto: derive key verifier key: %w", err)
	}
	defer ZeroBytes(verifierKey)

	mac := hmac.New(sha256.New, verifierKey)
	mac.Write([]byte(syncV3KeyCheckInfo))
	sum := mac.Sum(nil)
	return []byte(hex.EncodeToString(sum)), nil
}

func snapshotAAD(snapshotID, deviceID string) []byte {
	return []byte(syncV3AADPrefix + snapshotID + "|" + deviceID)
}

func canonicalHeadPayload(head domain.SyncHead) string {
	return fmt.Sprintf("%s|%s|%d|%s|%s|%s",
		head.DeviceID,
		head.SnapshotID,
		head.Seq,
		head.SHA256,
		head.ParentID,
		head.UpdatedAt.UTC().Format(time.RFC3339Nano),
	)
}

func decompressZstdLimited(compressed []byte, maxBytes int64) ([]byte, error) {
	dec, err := zstd.NewReader(bytes.NewReader(compressed), zstd.WithDecoderMaxMemory(uint64(maxBytes)))
	if err != nil {
		return nil, fmt.Errorf("%w: init zstd decoder: %v", ErrCorruptedData, err)
	}
	defer dec.Close()

	limited := io.LimitReader(dec, maxBytes+1)
	out, err := io.ReadAll(limited)
	if err != nil {
		if errors.Is(err, zstd.ErrDecoderSizeExceeded) {
			return nil, fmt.Errorf("%w: %v", ErrDecompressedTooLarge, err)
		}
		return nil, fmt.Errorf("%w: zstd decompress: %v", ErrCorruptedData, err)
	}
	if int64(len(out)) > maxBytes {
		return nil, fmt.Errorf("%w: exceeded %d bytes", ErrDecompressedTooLarge, maxBytes)
	}
	return out, nil
}

func normalizeSyncDocument(doc domain.SyncDocument) domain.SyncDocument {
	if doc.Machines == nil {
		doc.Machines = make(map[string]domain.SyncEntry[domain.Machine])
	}
	if doc.Identities == nil {
		doc.Identities = make(map[string]domain.SyncEntry[domain.Identity])
	}
	if doc.Snippets == nil {
		doc.Snippets = make(map[string]domain.SyncEntry[domain.Snippet])
	}
	if doc.PortForwards == nil {
		doc.PortForwards = make(map[string]domain.SyncEntry[domain.PortForward])
	}
	if doc.KnownHosts == nil {
		doc.KnownHosts = make(map[string]domain.SyncEntry[domain.KnownHost])
	}
	if doc.Preferences == nil {
		doc.Preferences = make(map[string]domain.SyncEntry[domain.PreferenceItem])
	}
	if doc.Activity == nil {
		doc.Activity = []domain.AgentActivity{}
	}
	return doc
}
