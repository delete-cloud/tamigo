package domain

import (
	"encoding/base64"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// AgentSocketAttachmentKey is the Attachment key indicating SSH agent authentication.
	AgentSocketAttachmentKey = "agent.socket"
	// OnePasswordAgentSocket is the default macOS 1Password SSH agent socket path.
	OnePasswordAgentSocket = "~/Library/Group Containers/2BUA8C4S2C.com.1password/t/agent.sock"
)

// IdentityAuthKind classifies how an Identity authenticates.
type IdentityAuthKind string

const (
	IdentityAuthAgent    IdentityAuthKind = "agent"
	IdentityAuthKey      IdentityAuthKind = "key"
	IdentityAuthPassword IdentityAuthKind = "password"
	IdentityAuthNone     IdentityAuthKind = "none"
)

// Identity represents an SSH credential (compatible with Tamio's RDIdentity).
// Secret fields (Password, PrivateKey) are write-only outside the local vault
// and SSH dialer: use Redacted() for UI lists, logs, and MCP responses.
type Identity struct {
	ID                     uuid.UUID         `json:"id"`
	Username               string            `json:"username"`
	Password               string            `json:"password"`
	PrivateKey             string            `json:"privateKey"`
	PublicKey              string            `json:"publicKey"`
	LastRecentUsed         time.Time         `json:"lastRecentUsed"`
	Comment                string            `json:"comment"`
	Group                  string            `json:"group"`
	AuthenticAutomatically bool              `json:"authenticAutomatically"`
	Attachment             map[string]string `json:"attachment"`
}

// RedactedIdentity is the write-only safe projection of Identity.
// It physically omits Password and PrivateKey so secrets cannot leak via JSON or logs.
type RedactedIdentity struct {
	ID                     uuid.UUID        `json:"id"`
	Name                   string           `json:"name"`
	DisplayName            string           `json:"displayName"`
	Username               string           `json:"username"`
	PublicKey              string           `json:"publicKey,omitempty"`
	Comment                string           `json:"comment"`
	Group                  string           `json:"group"`
	AuthenticAutomatically bool             `json:"authenticAutomatically"`
	LastRecentUsed         time.Time        `json:"lastRecentUsed"`
	AuthKind               IdentityAuthKind `json:"authKind"`
	HasPassword            bool             `json:"hasPassword"`
	HasPrivateKey          bool             `json:"hasPrivateKey"`
	UsesAgent              bool             `json:"usesAgent"`
	AgentSocket            *string          `json:"agentSocket,omitempty"`
	AgentName              string           `json:"agentName,omitempty"`
	KeyAlgorithm           string           `json:"keyAlgorithm,omitempty"`
	IsPrivate              bool             `json:"isPrivate"`
}

// Redacted returns a secret-free projection of Identity.
func (id Identity) Redacted() RedactedIdentity {
	var sock *string
	if s, ok := id.AgentSocket(); ok {
		v := s
		sock = &v
	}
	return RedactedIdentity{
		ID:                     id.ID,
		Name:                   id.Name(),
		DisplayName:            id.DisplayName(),
		Username:               id.Username,
		PublicKey:              id.PublicKey,
		Comment:                id.Comment,
		Group:                  id.Group,
		AuthenticAutomatically: id.AuthenticAutomatically,
		LastRecentUsed:         id.LastRecentUsed,
		AuthKind:               id.AuthKind(),
		HasPassword:            id.Password != "",
		HasPrivateKey:          id.PrivateKey != "",
		UsesAgent:              id.UsesAgent(),
		AgentSocket:            sock,
		AgentName:              id.AgentName(),
		KeyAlgorithm:           id.KeyAlgorithm(),
		IsPrivate:              id.IsPrivate(),
	}
}

// String implements fmt.Stringer with secret fields redacted.
func (id Identity) String() string {
	return fmt.Sprintf("Identity{id=%s name=%q auth=%s hasPassword=%t hasPrivateKey=%t}",
		id.ID, id.DisplayName(), id.AuthKind(), id.Password != "", id.PrivateKey != "")
}

// GoString implements fmt.GoStringer so %#v never leaks secrets.
func (id Identity) GoString() string {
	return id.String()
}

// Validate checks Identity invariants fail-fast.
func (id Identity) Validate() error {
	if id.ID == uuid.Nil {
		return fmt.Errorf("%w: identity id must not be nil", ErrValidation)
	}
	if !id.HasCredentials() {
		return fmt.Errorf("%w: identity %s must specify password, privateKey, or SSH agent", ErrValidation, id.ID)
	}
	return nil
}

func (id *Identity) ensureAttachment() {
	if id.Attachment == nil {
		id.Attachment = make(map[string]string)
	}
}

// Name returns Attachment["name"] if present, otherwise legacy Username.
func (id Identity) Name() string {
	if n, ok := id.Attachment["name"]; ok {
		return n
	}
	return id.Username
}

// SetName sets the identity display name in Attachment["name"].
func (id *Identity) SetName(name string) {
	id.ensureAttachment()
	id.Attachment["name"] = name
}

// DisplayName returns Name if non-blank, else AuthDescription.
func (id Identity) DisplayName() string {
	if t := strings.TrimSpace(id.Name()); t != "" {
		return t
	}
	return id.AuthDescription()
}

// HasCredentials reports whether this identity holds any usable authentication mechanism.
func (id Identity) HasCredentials() bool {
	return id.UsesAgent() || id.Password != "" || id.PrivateKey != ""
}

// AuthKind returns the primary authentication mechanism of this identity.
func (id Identity) AuthKind() IdentityAuthKind {
	switch {
	case id.UsesAgent():
		return IdentityAuthAgent
	case id.PrivateKey != "":
		return IdentityAuthKey
	case id.Password != "":
		return IdentityAuthPassword
	default:
		return IdentityAuthNone
	}
}

// UsesAgent reports whether authentication delegates to an SSH agent.
func (id Identity) UsesAgent() bool {
	if id.Attachment == nil {
		return false
	}
	_, ok := id.Attachment[AgentSocketAttachmentKey]
	return ok
}

// AgentSocket returns the configured agent socket path ("" means SSH_AUTH_SOCK)
// and whether agent mode is enabled.
func (id Identity) AgentSocket() (string, bool) {
	if id.Attachment == nil {
		return "", false
	}
	v, ok := id.Attachment[AgentSocketAttachmentKey]
	return v, ok
}

// SetAgentSocket enables agent mode ("" for default SSH_AUTH_SOCK) or disables it when nil.
func (id *Identity) SetAgentSocket(socket *string) {
	id.ensureAttachment()
	if socket == nil {
		delete(id.Attachment, AgentSocketAttachmentKey)
		return
	}
	id.Attachment[AgentSocketAttachmentKey] = *socket
}

// AgentName returns "1Password" or "SSH agent" when UsesAgent is true, else "".
func (id Identity) AgentName() string {
	sock, ok := id.AgentSocket()
	if !ok {
		return ""
	}
	if sock == OnePasswordAgentSocket {
		return "1Password"
	}
	return "SSH agent"
}

// IsPrivate reports whether this identity is scoped to a single server editor.
func (id Identity) IsPrivate() bool {
	return id.Attachment["private"] == "1"
}

// SetPrivate marks or unmarks this identity as server-private.
func (id *Identity) SetPrivate(private bool) {
	id.ensureAttachment()
	if private {
		id.Attachment["private"] = "1"
		return
	}
	delete(id.Attachment, "private")
}

// AuthDescription formats a concise label such as "Key pair · ed25519" or "Password".
func (id Identity) AuthDescription() string {
	if agent := id.AgentName(); agent != "" {
		if algo := id.KeyAlgorithm(); algo != "" {
			return agent + " · " + algo
		}
		return agent
	}
	if id.PrivateKey != "" {
		if algo := id.KeyAlgorithm(); algo != "" {
			return "Key pair · " + algo
		}
		return "Key pair"
	}
	if id.Password != "" {
		return "Password"
	}
	return "No credentials"
}

// KeyAlgorithm detects "ed25519", "ecdsa", or "rsa" from PublicKey or PrivateKey.
func (id Identity) KeyAlgorithm() string {
	return DetectKeyAlgorithm(id.PublicKey, id.PrivateKey)
}

// DetectKeyAlgorithm inspects public and private SSH key material for its algorithm family.
func DetectKeyAlgorithm(publicKey, privateKey string) string {
	markers := [][2]string{
		{"ssh-ed25519", "ed25519"},
		{"ecdsa-sha2", "ecdsa"},
		{"ssh-rsa", "rsa"},
		{"BEGIN RSA", "rsa"},
		{"BEGIN EC", "ecdsa"},
	}
	for _, m := range markers {
		if strings.Contains(publicKey, m[0]) {
			return m[1]
		}
	}
	for _, m := range markers {
		if strings.Contains(privateKey, m[0]) {
			return m[1]
		}
	}
	// OpenSSH private keys embed the key type string inside the base64 body.
	var body strings.Builder
	for _, line := range strings.Split(privateKey, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "-----") {
			continue
		}
		body.WriteString(line)
	}
	if body.Len() > 0 {
		if decoded, err := base64.StdEncoding.DecodeString(body.String()); err == nil {
			text := string(decoded)
			for _, m := range markers {
				if strings.Contains(text, m[0]) {
					return m[1]
				}
			}
		}
	}
	return ""
}

// SyncID implements SyncItem[Identity].
func (id Identity) SyncID() uuid.UUID { return id.ID }

// SyncContent strips device-local LastRecentUsed before sync hashing.
func (id Identity) SyncContent() Identity {
	cp := id
	cp.LastRecentUsed = time.Time{}
	if id.Attachment != nil {
		cp.Attachment = maps.Clone(id.Attachment)
	}
	return cp
}

// ArrivingOver preserves device-local LastRecentUsed when adopting a remote Identity.
func (id Identity) ArrivingOver(local *Identity) Identity {
	cp := id
	if id.Attachment != nil {
		cp.Attachment = maps.Clone(id.Attachment)
	}
	if local != nil {
		cp.LastRecentUsed = local.LastRecentUsed
	}
	return cp
}
