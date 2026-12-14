package crypto

import "errors"

var (
	// ErrWrongPassphrase indicates the provided passphrase cannot open the encrypted payload or verify the repo key check.
	ErrWrongPassphrase = errors.New("crypto: wrong passphrase")
	// ErrCorruptedData indicates the ciphertext frame, header, compression stream, or encoded payload is malformed or damaged.
	ErrCorruptedData = errors.New("crypto: corrupted data")
	// ErrAuthFailed indicates AEAD authentication failed (wrong key, tampered ciphertext, or mismatched AAD).
	ErrAuthFailed = errors.New("crypto: authentication failed")
	// ErrInvalidKey indicates a cryptographic key has an invalid length or is missing.
	ErrInvalidKey = errors.New("crypto: invalid key")
	// ErrInvalidPassphrase indicates a passphrase violates length or normalization rules.
	ErrInvalidPassphrase = errors.New("crypto: invalid passphrase")
	// ErrUnsupportedVersion indicates an envelope or frame was produced by an unsupported newer format version.
	ErrUnsupportedVersion = errors.New("crypto: unsupported format version")
	// ErrTamperedHead indicates a SyncHead HMAC failed verification.
	ErrTamperedHead = errors.New("crypto: tampered sync head")
	// ErrDecompressedTooLarge indicates a compressed payload exceeded the configured maximum decompressed size cap.
	ErrDecompressedTooLarge = errors.New("crypto: decompressed payload exceeds limit")
	// ErrHashMismatch indicates a ciphertext payload's SHA-256 digest does not match the expected digest.
	ErrHashMismatch = errors.New("crypto: sha256 digest mismatch")
)
