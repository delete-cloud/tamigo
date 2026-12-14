package mcp

import (
	"regexp"
	"sort"
	"strings"
)

const redactedPlaceholder = "[REDACTED]"

var (
	// pemPrivateKeyRe matches any PEM-armored private key block across multiple lines.
	pemPrivateKeyRe = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	// pemPrivateKeyHeaderRe catches truncated or partial private key armor lines.
	pemPrivateKeyHeaderRe = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
)

// RedactText removes any PEM private key blocks and any known secret literals from text.
// This is a defense-in-depth guard for error messages and activity logs; primary protection
// is structural via domain.AgentHost and domain.RedactedIdentity.
func RedactText(text string, knownSecrets []string) string {
	if text == "" {
		return ""
	}
	out := pemPrivateKeyRe.ReplaceAllString(text, redactedPlaceholder)
	out = pemPrivateKeyHeaderRe.ReplaceAllString(out, redactedPlaceholder)

	if len(knownSecrets) == 0 {
		return out
	}
	// Replace longest secrets first so substrings do not leave fragments behind.
	cleaned := make([]string, 0, len(knownSecrets))
	for _, s := range knownSecrets {
		if len(s) == 0 {
			continue
		}
		cleaned = append(cleaned, s)
		if trimmed := strings.TrimSpace(s); trimmed != "" && trimmed != s {
			cleaned = append(cleaned, trimmed)
		}
		if body := extractPEMBody(s); body != "" {
			cleaned = append(cleaned, body)
		}
	}
	sort.Slice(cleaned, func(i, j int) bool {
		return len(cleaned[i]) > len(cleaned[j])
	})
	for _, secret := range cleaned {
		if strings.Contains(out, secret) {
			out = strings.ReplaceAll(out, secret, redactedPlaceholder)
		}
	}
	return out
}

// extractPEMBody returns the concatenated base64 body lines of a PEM key block,
// plus individual non-header lines >= 24 chars, if input looks like a PEM private key.
func extractPEMBody(pem string) string {
	if !strings.Contains(pem, "PRIVATE KEY") {
		return ""
	}
	var b strings.Builder
	for _, line := range strings.Split(pem, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "-----") {
			continue
		}
		b.WriteString(t)
	}
	return b.String()
}

// collectIdentitySecrets extracts all secret strings from identities for defense-in-depth redaction.
func collectIdentitySecrets(passwords, privateKeys []string) []string {
	out := make([]string, 0, len(passwords)+len(privateKeys)*2)
	for _, p := range passwords {
		if p != "" {
			out = append(out, p)
		}
	}
	for _, k := range privateKeys {
		if k == "" {
			continue
		}
		out = append(out, k)
		for _, line := range strings.Split(k, "\n") {
			t := strings.TrimSpace(line)
			if len(t) >= 24 && !strings.HasPrefix(t, "-----") {
				out = append(out, t)
			}
		}
	}
	return out
}
