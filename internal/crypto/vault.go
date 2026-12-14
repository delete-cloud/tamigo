package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"fmt"
	"io"
)

const (
	// VaultMagic identifies Tamio-MyGo's local encrypted vault binary format.
	VaultMagic = "TMV1"
	// VaultAAD is the explicit additional authenticated data bound to local vault ciphertexts.
	VaultAAD = "tamio.vault.v1"
	// MasterKeySize is the required AES-256 key size in bytes.
	MasterKeySize = 32
	// GCMNonceSize is the standard 96-bit AES-GCM nonce size in bytes.
	GCMNonceSize = 12
	// GCMTagSize is the standard 128-bit AES-GCM authentication tag size in bytes.
	GCMTagSize = 16
)

var (
	vaultMagicBytes = []byte(VaultMagic)
	vaultAADBytes   = []byte(VaultAAD)
)

// GenerateMasterKey generates a fresh 32-byte random AES-256 master key.
func GenerateMasterKey() ([]byte, error) {
	key := make([]byte, MasterKeySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("crypto: generate master key: %w", err)
	}
	return key, nil
}

// VaultCipher encrypts and decrypts local vault blobs using AES-256-GCM
// framed as ("TMV1" || 12B nonce || ciphertext || 16B tag) with AAD "tamio.vault.v1".
type VaultCipher struct {
	key  []byte
	aead cipher.AEAD
}

// NewVaultCipher constructs a VaultCipher from a 32-byte master key.
func NewVaultCipher(masterKey []byte) (*VaultCipher, error) {
	if len(masterKey) != MasterKeySize {
		return nil, fmt.Errorf("%w: vault master key must be %d bytes, got %d", ErrInvalidKey, MasterKeySize, len(masterKey))
	}
	keyCopy := make([]byte, MasterKeySize)
	copy(keyCopy, masterKey)

	block, err := aes.NewCipher(keyCopy)
	if err != nil {
		ZeroBytes(keyCopy)
		return nil, fmt.Errorf("crypto: init aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		ZeroBytes(keyCopy)
		return nil, fmt.Errorf("crypto: init aes-gcm: %w", err)
	}
	return &VaultCipher{
		key:  keyCopy,
		aead: aead,
	}, nil
}

// Seal encrypts plaintext with a fresh random 12-byte nonce and VaultAAD.
func (v *VaultCipher) Seal(plaintext []byte) ([]byte, error) {
	if v == nil || v.aead == nil {
		return nil, fmt.Errorf("%w: vault cipher is closed or uninitialized", ErrInvalidKey)
	}
	nonce := make([]byte, GCMNonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("crypto: generate vault nonce: %w", err)
	}

	out := make([]byte, 0, len(vaultMagicBytes)+GCMNonceSize+len(plaintext)+GCMTagSize)
	out = append(out, vaultMagicBytes...)
	out = append(out, nonce...)
	out = v.aead.Seal(out, nonce, plaintext, vaultAADBytes)
	return out, nil
}

// Open validates the TMV1 frame and decrypts the payload using VaultAAD.
func (v *VaultCipher) Open(sealed []byte) ([]byte, error) {
	if v == nil || v.aead == nil {
		return nil, fmt.Errorf("%w: vault cipher is closed or uninitialized", ErrInvalidKey)
	}
	minLen := len(vaultMagicBytes) + GCMNonceSize + GCMTagSize
	if len(sealed) < minLen {
		return nil, fmt.Errorf("%w: vault blob too short (%d bytes)", ErrCorruptedData, len(sealed))
	}
	if !bytes.Equal(sealed[:len(vaultMagicBytes)], vaultMagicBytes) {
		return nil, fmt.Errorf("%w: invalid vault magic", ErrCorruptedData)
	}
	nonceStart := len(vaultMagicBytes)
	nonceEnd := nonceStart + GCMNonceSize
	nonce := sealed[nonceStart:nonceEnd]
	ciphertext := sealed[nonceEnd:]

	plain, err := v.aead.Open(nil, nonce, ciphertext, vaultAADBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: vault decryption failed: %v", ErrAuthFailed, err)
	}
	return plain, nil
}

// Zeroize wipes the in-memory master key copy and disables further operations.
func (v *VaultCipher) Zeroize() {
	if v == nil {
		return
	}
	ZeroBytes(v.key)
	v.key = nil
	v.aead = nil
}
