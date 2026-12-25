package state

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/google/uuid"
)

// ServerDraft belongs to one Save or Connect attempt. Keep it off UI signals.
// Only newly created or edited credentials go in PendingIdentity.
type ServerDraft struct {
	Machine         domain.Machine
	PendingIdentity *domain.Identity

	generation uint64
	previousID uuid.UUID
	firstHost  *domain.KnownHost
}

func (s *AppState) NewServerDraft(id uuid.UUID) (*ServerDraft, error) {
	d := &ServerDraft{generation: s.vault.SyncGeneration()}
	if id == uuid.Nil {
		d.Machine.ID = uuid.New()
		return d, nil
	}
	m, err := s.vault.Machine(id)
	if err != nil {
		return nil, err
	}
	d.Machine = m
	d.previousID, _, _ = m.AssociatedIdentityID()
	return d, nil
}

func (d *ServerDraft) validate() error {
	if err := d.Machine.Validate(); err != nil {
		return err
	}
	if pending := d.PendingIdentity; pending != nil {
		id, ok, _ := d.Machine.AssociatedIdentityID()
		if !ok || id != pending.ID || d.Machine.SignsInWithoutCredentials() {
			return domain.ErrValidation
		}
		return pending.Validate()
	}
	return nil
}

// VerifyServerDraft authenticates without recording a connection against the
// saved machine. Match foreground TOFU, but stage a first key until Save.
func (s *AppState) VerifyServerDraft(ctx context.Context, d *ServerDraft) error {
	if err := d.validate(); err != nil {
		return err
	}
	m := d.Machine
	identity := d.PendingIdentity
	if !m.SignsInWithoutCredentials() && identity == nil {
		id, ok, _ := m.AssociatedIdentityID()
		if !ok {
			return tssh.ErrNoAuthMethods
		}
		saved, err := s.vault.Identity(id)
		if err != nil {
			return err
		}
		identity = &saved
	}

	port, _ := m.Port()
	host := strings.TrimSpace(m.RemoteAddress)
	keys := tssh.NewMemoryKnownHostStore()
	known, err := s.vault.KnownHostByName(domain.KnownHostName(host, port))
	firstUse := errors.Is(err, store.ErrNotFound)
	if !firstUse {
		if err != nil {
			return err
		}
		if err := keys.SaveKnownHost(known); err != nil {
			return err
		}
	}
	checker, err := tssh.NewTOFUChecker(keys, true)
	if err != nil {
		return err
	}
	timeout := time.Duration(s.vault.Preferences().SSHTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = tssh.DefaultTimeout
	}
	client, err := s.dialFn(ctx, tssh.DialOptions{
		Machine: m, Identity: identity, HostKeyChecker: checker, Timeout: timeout,
	})
	if err != nil {
		return err
	}
	if client != nil && client.RawClient() != nil {
		defer client.Close()
		d.Machine.LastBanner = strings.TrimSpace(client.ServerVersion())
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	d.Machine.LastConnection = time.Now().UTC()
	if firstUse {
		if entry, found, err := keys.LookupKnownHost(host, port); err != nil {
			return err
		} else if found {
			d.firstHost = &entry
		}
	}
	return nil
}

// SaveServerDraft commits the machine, credentials and any new host key in
// one mutation. A concurrent configuration change invalidates the attempt,
// while routine local connection telemetry does not.
func (s *AppState) SaveServerDraft(d *ServerDraft) error {
	if err := d.validate(); err != nil {
		return err
	}
	err := s.vault.ApplySyncBatchCASBySyncGen(d.generation, func(data *store.VaultData) {
		m := d.Machine
		m.Attachment = maps.Clone(m.Attachment)
		if m.AssociatedIdentity != nil {
			id := *m.AssociatedIdentity
			m.AssociatedIdentity = &id
		}
		i := slices.IndexFunc(data.Machines, func(v domain.Machine) bool { return v.ID == m.ID })
		if i < 0 {
			data.Machines = append(data.Machines, m)
		} else {
			if old := data.Machines[i]; old.LastConnection.After(m.LastConnection) {
				m.LastConnection, m.LastBanner = old.LastConnection, old.LastBanner
			}
			data.Machines[i] = m
		}
		if d.PendingIdentity != nil {
			id := *d.PendingIdentity
			id.Attachment = maps.Clone(id.Attachment)
			j := slices.IndexFunc(data.Identities, func(v domain.Identity) bool { return v.ID == id.ID })
			if j < 0 {
				data.Identities = append(data.Identities, id)
			} else {
				data.Identities[j] = id
			}
		}
		if d.previousID != uuid.Nil && !slices.ContainsFunc(data.Machines, func(v domain.Machine) bool {
			id, ok, _ := v.AssociatedIdentityID()
			return ok && id == d.previousID
		}) {
			data.Identities = slices.DeleteFunc(data.Identities, func(v domain.Identity) bool {
				return v.ID == d.previousID && v.IsPrivate()
			})
		}
		if d.firstHost != nil {
			data.KnownHosts = append(data.KnownHosts, *d.firstHost)
		}
	})
	if err != nil {
		return err
	}
	s.pruneMetrics()
	machines, identities := s.vault.Machines(), s.RedactedIdentities()
	s.post(func() {
		s.Machines.Set(machines)
		s.Identities.Set(identities)
	})
	if d.firstHost != nil {
		s.refreshKnownHosts()
	}
	s.scheduleAutoSyncIfEnabled()
	return nil
}

// PrivateIdentityGuard detects replacements under the same UUID without
// keeping the credential in editor state. A fresh, memory-only key keeps
// the comparison token unlinkable across dialogs. Ignore local usage data.
func (s *AppState) PrivateIdentityGuard(id uuid.UUID) func() bool {
	var key [32]byte
	_, _ = rand.Read(key[:])
	revision := func() []byte {
		v, err := s.vault.Identity(id)
		if err != nil || !v.IsPrivate() {
			return nil
		}
		h := hmac.New(sha256.New, key[:])
		if err := json.NewEncoder(h).Encode(v.SyncContent()); err != nil {
			return nil
		}
		return h.Sum(nil)
	}
	initial := revision()
	return func() bool { return initial != nil && hmac.Equal(initial, revision()) }
}
