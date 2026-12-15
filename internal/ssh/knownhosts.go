package ssh

import (
	"fmt"
	"net"
	"sort"
	"sync"

	"golang.org/x/crypto/ssh"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

// KnownHostStore persists trusted SSH server host keys keyed by [host]:port.
type KnownHostStore interface {
	LookupKnownHost(host string, port int) (domain.KnownHost, bool, error)
	SaveKnownHost(entry domain.KnownHost) error
	DeleteKnownHost(host string, port int) error
}

// HostKeyChecker negotiates preferred host-key algorithms and verifies presented
// server host keys using strict TOFU semantics.
type HostKeyChecker interface {
	PreferredAlgorithms(host string, port int) ([]string, error)
	VerifyHostKey(host string, port int, key ssh.PublicKey) error
	HostKeyCallback(host string, port int) ssh.HostKeyCallback
}

// MemoryKnownHostStore is a thread-safe in-memory KnownHostStore.
type MemoryKnownHostStore struct {
	mu      sync.RWMutex
	entries map[string]domain.KnownHost
}

// NewMemoryKnownHostStore constructs an empty in-memory KnownHostStore.
func NewMemoryKnownHostStore() *MemoryKnownHostStore {
	return &MemoryKnownHostStore{
		entries: make(map[string]domain.KnownHost),
	}
}

// LookupKnownHost returns the saved entry for [host]:port if present.
func (s *MemoryKnownHostStore) LookupKnownHost(host string, port int) (domain.KnownHost, bool, error) {
	name := domain.KnownHostName(host, port)
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[name]
	return e, ok, nil
}

// SaveKnownHost validates and stores an entry.
func (s *MemoryKnownHostStore) SaveKnownHost(entry domain.KnownHost) error {
	if err := entry.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[entry.Name] = entry
	return nil
}

// DeleteKnownHost removes any saved key for [host]:port.
func (s *MemoryKnownHostStore) DeleteKnownHost(host string, port int) error {
	name := domain.KnownHostName(host, port)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, name)
	return nil
}

// Entries returns all saved known-host entries sorted by Name.
func (s *MemoryKnownHostStore) Entries() []domain.KnownHost {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.KnownHost, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ForgetAll removes all saved entries.
func (s *MemoryKnownHostStore) ForgetAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.entries)
}

// TOFUChecker implements strict Trust-On-First-Use host key verification backed
// by a KnownHostStore. Changed keys are NEVER silently accepted.
type TOFUChecker struct {
	store           KnownHostStore
	trustOnFirstUse bool

	mu      sync.Mutex
	refused map[string]domain.HostKey
}

// NewTOFUChecker creates a HostKeyChecker backed by store.
// When trustOnFirstUse is true, the first key seen for a [host]:port is saved and
// trusted; subsequent connections MUST present the exact same key or fail with
// ErrHostKeyMismatch. When trustOnFirstUse is false, unseen keys fail with
// ErrHostKeyUnknown.
func NewTOFUChecker(store KnownHostStore, trustOnFirstUse bool) (*TOFUChecker, error) {
	if store == nil {
		return nil, fmt.Errorf("ssh: known host store must not be nil")
	}
	return &TOFUChecker{
		store:           store,
		trustOnFirstUse: trustOnFirstUse,
		refused:         make(map[string]domain.HostKey),
	}, nil
}

var defaultHostKeyAlgorithms = []string{
	ssh.KeyAlgoED25519,
	ssh.KeyAlgoECDSA256,
	ssh.KeyAlgoECDSA384,
	ssh.KeyAlgoECDSA521,
	ssh.KeyAlgoRSASHA512,
	ssh.KeyAlgoRSASHA256,
	ssh.KeyAlgoRSA,
}

// PreferredAlgorithms returns the SSH host-key algorithms prioritizing the saved key
// for [host]:port first, followed by remaining standard algorithms so a server that
// rotates to a different key type still completes KEX and triggers ErrHostKeyMismatch.
func (c *TOFUChecker) PreferredAlgorithms(host string, port int) ([]string, error) {
	entry, ok, err := c.store.LookupKnownHost(host, port)
	if err != nil {
		return nil, fmt.Errorf("ssh: lookup known host %s:%d: %w", host, port, err)
	}
	if !ok {
		return nil, nil
	}
	hk, err := entry.ParseHostKey()
	if err != nil {
		return nil, fmt.Errorf("ssh: parse saved host key for %s:%d: %w", host, port, err)
	}
	preferred := hk.Algorithms()
	if len(preferred) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(preferred)+len(defaultHostKeyAlgorithms))
	out := make([]string, 0, len(preferred)+len(defaultHostKeyAlgorithms))
	for _, a := range preferred {
		if _, dup := seen[a]; !dup {
			seen[a] = struct{}{}
			out = append(out, a)
		}
	}
	for _, a := range defaultHostKeyAlgorithms {
		if _, dup := seen[a]; !dup {
			seen[a] = struct{}{}
			out = append(out, a)
		}
	}
	return out, nil
}

// VerifyHostKey checks key against the stored key for [host]:port.
func (c *TOFUChecker) VerifyHostKey(host string, port int, key ssh.PublicKey) error {
	if key == nil {
		return fmt.Errorf("ssh: server presented nil host key")
	}
	offered := domain.HostKey{
		Type: key.Type(),
		Key:  key.Marshal(),
	}
	name := domain.KnownHostName(host, port)

	c.mu.Lock()
	defer c.mu.Unlock()

	savedEntry, found, err := c.store.LookupKnownHost(host, port)
	if err != nil {
		return fmt.Errorf("ssh: lookup known host %s: %w", name, err)
	}
	if !found {
		if !c.trustOnFirstUse {
			c.refused[name] = offered
			return &HostKeyError{
				Host:    host,
				Port:    port,
				Offered: offered,
				Err:     ErrHostKeyUnknown,
			}
		}
		entry := domain.NewKnownHost(name, offered.Line())
		if err := c.store.SaveKnownHost(entry); err != nil {
			return fmt.Errorf("ssh: save known host %s: %w", name, err)
		}
		delete(c.refused, name)
		return nil
	}

	if savedEntry.Line == offered.Line() {
		delete(c.refused, name)
		return nil
	}

	var savedPtr *domain.HostKey
	if parsed, parseErr := savedEntry.ParseHostKey(); parseErr == nil {
		savedPtr = &parsed
	}
	c.refused[name] = offered
	return &HostKeyError{
		Host:    host,
		Port:    port,
		Saved:   savedPtr,
		Offered: offered,
		Err:     ErrHostKeyMismatch,
	}
}

// HostKeyCallback returns an ssh.HostKeyCallback bound to the logical target host and port.
func (c *TOFUChecker) HostKeyCallback(host string, port int) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		return c.VerifyHostKey(host, port, key)
	}
}

// RefusedKey returns the most recently refused key for [host]:port, if any.
func (c *TOFUChecker) RefusedKey(host string, port int) (domain.HostKey, bool) {
	name := domain.KnownHostName(host, port)
	c.mu.Lock()
	defer c.mu.Unlock()
	hk, ok := c.refused[name]
	return hk, ok
}

// Forget removes the saved host key and any recorded refusal for [host]:port.
func (c *TOFUChecker) Forget(host string, port int) error {
	name := domain.KnownHostName(host, port)
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.refused, name)
	return c.store.DeleteKnownHost(host, port)
}
