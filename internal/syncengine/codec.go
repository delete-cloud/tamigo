package syncengine

import (
	"errors"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

var (
	// ErrWrongPassphrase indicates the supplied passphrase does not verify against repo.json.
	ErrWrongPassphrase = errors.New("syncengine: wrong passphrase")
	// ErrTamperedHead indicates a remote device head failed HMAC verification.
	ErrTamperedHead = errors.New("syncengine: tampered sync head")
	// ErrCorruptSnapshot indicates a remote snapshot failed integrity or decryption checks.
	ErrCorruptSnapshot = errors.New("syncengine: corrupt snapshot")
	// ErrStaleSync indicates a newer sync round superseded this in-flight round.
	ErrStaleSync = errors.New("syncengine: superseded by newer sync round")
	// ErrInvalidDeviceID indicates an empty or unsafe device identifier.
	ErrInvalidDeviceID = errors.New("syncengine: invalid device id")
	// ErrEmptyPassphrase indicates an empty sync passphrase was supplied.
	ErrEmptyPassphrase = errors.New("syncengine: empty passphrase")
)

// SyncCodec abstracts cryptographic sealing, opening, head authentication, and
// legacy Tamio v2 envelope decryption. Implemented by internal/crypto.SyncCodec.
type SyncCodec interface {
	DeriveRepoMetadata(passphrase string, params domain.KDFParams) (domain.SyncRepoMetadata, []byte, error)
	VerifyPassphrase(passphrase string, meta domain.SyncRepoMetadata) ([]byte, error)
	SealV3(masterKey []byte, snapshotID, deviceID string, doc domain.SyncDocument) (ciphertext []byte, sha256Hex string, err error)
	OpenV3(masterKey []byte, snapshotID, deviceID string, ciphertext []byte, expectedSHA256 string) (domain.SyncDocument, error)
	SignHead(masterKey []byte, head domain.SyncHead) (hmacHex string, err error)
	VerifyHead(masterKey []byte, head domain.SyncHead) error
	OpenV2(passphrase string, rawEnvelopeJSON []byte) (domain.SyncDocument, error)
}
