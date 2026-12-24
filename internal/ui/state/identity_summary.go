package state

import (
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
)

// IdentityLabels formats only the redacted projection. An unnamed identity
// already uses the authentication method as its title, so don't repeat it.
func (s *AppState) IdentityLabels(loc i18n.Locale, id domain.RedactedIdentity) (title, subtitle string) {
	var auth string
	switch id.AuthKind {
	case domain.IdentityAuthAgent:
		auth = id.AgentName
		if auth == "" || strings.EqualFold(auth, "SSH agent") {
			auth = s.TLoc(loc, i18n.KeyIdentitiesAuthAgent)
		}
	case domain.IdentityAuthKey:
		auth = s.TLoc(loc, i18n.KeyIdentitiesKeyPair)
	case domain.IdentityAuthPassword:
		auth = s.TLoc(loc, i18n.KeyIdentitiesAuthPassword)
	default:
		auth = s.TLoc(loc, i18n.KeyIdentitiesNoCredentials)
	}
	if id.KeyAlgorithm != "" && (id.AuthKind == domain.IdentityAuthAgent || id.AuthKind == domain.IdentityAuthKey) {
		auth += " · " + id.KeyAlgorithm
	}
	comment := strings.TrimSpace(id.Comment)
	if strings.TrimSpace(id.Name) == "" {
		return auth, comment
	}
	if comment != "" {
		auth += " · " + comment
	}
	return id.DisplayName, auth
}
