package store

import (
	"errors"
	"slices"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/google/uuid"
)

// ImportSSH saves only a fully validated preview. Changes to other credentials
// or machines require a new preview, but connection telemetry is preserved.
func (s *VaultStore) ImportSSH(generation uint64, machines []domain.Machine, created []domain.Identity) error {
	return s.mutate(func(d *VaultData) error {
		if generation != s.syncGeneration {
			return ErrVaultGenerationMismatch
		}
		known := make(map[uuid.UUID]bool)
		for _, id := range d.Identities {
			known[id.ID] = true
		}
		for _, id := range created {
			if err := id.Validate(); err != nil {
				return err
			}
			if known[id.ID] {
				return errors.New("duplicate SSH identity")
			}
			known[id.ID] = true
		}
		seen := make(map[uuid.UUID]bool)
		for _, m := range machines {
			if err := m.Validate(); err != nil {
				return err
			}
			if seen[m.ID] {
				return errors.New("duplicate SSH server")
			}
			seen[m.ID] = true
			if id, ok, _ := m.AssociatedIdentityID(); ok && !known[id] {
				return errors.New("missing SSH identity")
			}
		}

		existing := make(map[uuid.UUID]int)
		for i, m := range d.Machines {
			existing[m.ID] = i
		}
		detached := make(map[uuid.UUID]bool)
		for _, m := range machines {
			if i, ok := existing[m.ID]; ok {
				old := d.Machines[i]
				if id, ok, _ := old.AssociatedIdentityID(); ok {
					detached[id] = true
				}
				m.LastConnection, m.LastBanner = old.LastConnection, old.LastBanner
				d.Machines[i] = cloneMachine(m)
			} else {
				d.Machines = append(d.Machines, cloneMachine(m))
			}
		}
		// Only remove server-private credentials that this import detached and
		// that no server now uses. Shared identities are never changed.
		for _, m := range d.Machines {
			if id, ok, _ := m.AssociatedIdentityID(); ok {
				delete(detached, id)
			}
		}
		d.Identities = slices.DeleteFunc(d.Identities, func(id domain.Identity) bool { return detached[id.ID] && id.IsPrivate() })
		d.Identities = append(d.Identities, cloneIdentities(created)...)
		return nil
	})
}
