package state

import "github.com/delete-cloud/tamigo/internal/domain"

// CommitSSHImport publishes a single redacted snapshot after an atomic import.
func (s *AppState) CommitSSHImport(generation uint64, machines []domain.Machine, created []domain.Identity) error {
	if err := s.vault.ImportSSH(generation, machines, created); err != nil {
		return err
	}
	s.pruneMetrics()
	all, identities := s.vault.Machines(), s.RedactedIdentities()
	s.post(func() { s.Machines.Set(all); s.Identities.Set(identities) })
	s.scheduleAutoSyncIfEnabled()
	return nil
}
