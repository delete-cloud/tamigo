package store

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

const (
	// MaxSecretBytes mirrors mygo.MaxSecretSize (2560 bytes across all 5 OSes).
	MaxSecretBytes = mygo.MaxSecretSize
	// MasterKeyName is the KeyStore entry holding the 32-byte local vault master key.
	MasterKeyName = "tamio.vault.masterKey"
	// SyncPassphraseKeyName is the KeyStore entry holding the optional sync passphrase.
	SyncPassphraseKeyName = "tamio.sync.passphrase"
)

var (
	// ErrKeyNotFound indicates no secret is stored under the requested key.
	ErrKeyNotFound = errors.New("store: key not found")
	// ErrSecretTooLarge indicates a secret exceeds MaxSecretBytes (2560 bytes).
	ErrSecretTooLarge = errors.New("store: secret exceeds max size")
	// ErrReadOnly indicates the vault is running in read-only safety mode (ephemeral key)
	// so mutations and disk writes are refused to protect persisted encrypted data.
	ErrReadOnly = errors.New("store: vault is read-only (ephemeral master key)")
	// ErrNotFound indicates a requested domain entity does not exist in the vault.
	ErrNotFound = errors.New("store: entity not found")
	// ErrVaultGenerationMismatch indicates a CAS sync write-back observed concurrent local mutations.
	ErrVaultGenerationMismatch = errors.New("store: vault generation mismatch")
)

// KeyStore abstracts OS credential storage (Keychain, Credential Manager,
// Secret Service, Android Keystore) for small secrets (<= 2560 bytes).
type KeyStore interface {
	Get(key string) ([]byte, error)
	Set(key string, val []byte) error
	Delete(key string) error
}

// MyGoKeyStore adapts mygo.Secrets to KeyStore while enforcing MaxSecretBytes.
type MyGoKeyStore struct {
	mod mygo.SecretsModule
}

// NewMyGoKeyStore returns a KeyStore backed by the default mygo.Secrets service.
func NewMyGoKeyStore() *MyGoKeyStore {
	return &MyGoKeyStore{mod: mygo.Secrets}
}

// NewMyGoKeyStoreWithService returns a KeyStore scoped to an explicit service name.
func NewMyGoKeyStoreWithService(service string) (*MyGoKeyStore, error) {
	if strings.TrimSpace(service) == "" {
		return nil, fmt.Errorf("store: keystore service name must not be empty")
	}
	return &MyGoKeyStore{mod: mygo.Secrets.Service(service)}, nil
}

// Get retrieves the secret bytes stored under key.
func (s *MyGoKeyStore) Get(key string) ([]byte, error) {
	if strings.TrimSpace(key) == "" {
		return nil, fmt.Errorf("store: keystore key must not be empty")
	}
	val, err := s.mod.Get(key)
	if err != nil {
		if errors.Is(err, mygo.ErrSecretNotFound) {
			return nil, fmt.Errorf("%w: %s", ErrKeyNotFound, key)
		}
		return nil, fmt.Errorf("store: keystore get %q: %w", key, err)
	}
	return val, nil
}

// Set stores val under key, failing fast if val exceeds MaxSecretBytes (2560B).
func (s *MyGoKeyStore) Set(key string, val []byte) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("store: keystore key must not be empty")
	}
	if len(val) > MaxSecretBytes {
		return fmt.Errorf("%w: %d bytes > %d max", ErrSecretTooLarge, len(val), MaxSecretBytes)
	}
	if err := s.mod.Set(key, val); err != nil {
		return fmt.Errorf("store: keystore set %q: %w", key, err)
	}
	return nil
}

// Delete removes key from the OS credential store.
func (s *MyGoKeyStore) Delete(key string) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("store: keystore key must not be empty")
	}
	if err := s.mod.Delete(key); err != nil {
		if errors.Is(err, mygo.ErrSecretNotFound) {
			return nil
		}
		return fmt.Errorf("store: keystore delete %q: %w", key, err)
	}
	return nil
}

// MemoryKeyStore is a thread-safe in-memory KeyStore for unit tests.
// Optional error hooks allow deterministic simulation of locked/unsupported keychains.
type MemoryKeyStore struct {
	mu        sync.RWMutex
	entries   map[string][]byte
	GetErr    error
	SetErr    error
	DeleteErr error
}

// NewMemoryKeyStore constructs an empty in-memory KeyStore.
func NewMemoryKeyStore() *MemoryKeyStore {
	return &MemoryKeyStore{
		entries: make(map[string][]byte),
	}
}

// Get returns a defensive copy of the stored secret.
func (m *MemoryKeyStore) Get(key string) ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.GetErr != nil {
		return nil, m.GetErr
	}
	if strings.TrimSpace(key) == "" {
		return nil, fmt.Errorf("store: keystore key must not be empty")
	}
	v, ok := m.entries[key]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrKeyNotFound, key)
	}
	cp := make([]byte, len(v))
	copy(cp, v)
	return cp, nil
}

// Set stores a defensive copy of val, enforcing MaxSecretBytes.
func (m *MemoryKeyStore) Set(key string, val []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.SetErr != nil {
		return m.SetErr
	}
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("store: keystore key must not be empty")
	}
	if len(val) > MaxSecretBytes {
		return fmt.Errorf("%w: %d bytes > %d max", ErrSecretTooLarge, len(val), MaxSecretBytes)
	}
	cp := make([]byte, len(val))
	copy(cp, val)
	m.entries[key] = cp
	return nil
}

// Delete removes key from memory.
func (m *MemoryKeyStore) Delete(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.DeleteErr != nil {
		return m.DeleteErr
	}
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("store: keystore key must not be empty")
	}
	delete(m.entries, key)
	return nil
}
