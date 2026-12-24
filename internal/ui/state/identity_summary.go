package state

import (
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
)

// IdentityLabels formats only the redacted projection. Avoid repeating an
// authentication label already used as the title, including explicit names.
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
	title = strings.TrimSpace(id.DisplayName)
	named := strings.TrimSpace(id.Name) != ""
	if named && strings.EqualFold(title, auth) {
		auth = ""
	}
	if id.KeyAlgorithm != "" && (id.AuthKind == domain.IdentityAuthAgent || id.AuthKind == domain.IdentityAuthKey) {
		if auth != "" {
			auth += " · "
		}
		auth += id.KeyAlgorithm
	}
	comment := strings.TrimSpace(id.Comment)
	if !named {
		return auth, comment
	}
	if auth == "" || strings.EqualFold(title, auth) {
		return title, comment
	}
	if comment != "" {
		auth += " · " + comment
	}
	return title, auth
}
