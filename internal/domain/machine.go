package domain

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// DefaultSSHUsername is the SSH login user when neither Machine nor its legacy
// Identity specifies one, matching Tamio's RDMachine.defaultUsername.
const DefaultSSHUsername = "root"

// DefaultSSHPort is the standard SSH port.
const DefaultSSHPort = 22

// RedactedLevel controls UI masking of host details (matches RDMachine.RedactedLevel).
type RedactedLevel int

const (
	RedactedNone      RedactedLevel = 0
	RedactedSensitive RedactedLevel = 1
	RedactedAll       RedactedLevel = 2
)

// Machine represents an SSH host entry (compatible with Tamio's RDMachine).
type Machine struct {
	ID                 uuid.UUID         `json:"id"`
	RemoteAddress      string            `json:"remoteAddress"`
	RemotePort         string            `json:"remotePort"`
	Name               string            `json:"name"`
	Group              string            `json:"group"`
	LastConnection     time.Time         `json:"lastConnection"`
	LastBanner         string            `json:"lastBanner"`
	Comment            string            `json:"comment"`
	AssociatedIdentity *string           `json:"associatedIdentity,omitempty"`
	Attachment         map[string]string `json:"attachment"`
}

// Validate checks required Machine invariants fail-fast.
func (m Machine) Validate() error {
	if m.ID == uuid.Nil {
		return fmt.Errorf("%w: machine id must not be nil", ErrValidation)
	}
	if strings.TrimSpace(m.RemoteAddress) == "" {
		return fmt.Errorf("%w: machine %s remoteAddress must not be empty", ErrValidation, m.ID)
	}
	if _, err := m.Port(); err != nil {
		return fmt.Errorf("%w: machine %s: %w", ErrValidation, m.ID, err)
	}
	if m.AssociatedIdentity != nil && *m.AssociatedIdentity != "" {
		if _, err := uuid.Parse(*m.AssociatedIdentity); err != nil {
			return fmt.Errorf("%w: machine %s associatedIdentity %q is not a valid UUID", ErrValidation, m.ID, *m.AssociatedIdentity)
		}
	}
	return nil
}

// Port parses RemotePort as an integer in [1, 65535].
func (m Machine) Port() (int, error) {
	raw := strings.TrimSpace(m.RemotePort)
	if raw == "" {
		return 0, fmt.Errorf("remotePort must not be empty")
	}
	p, err := strconv.Atoi(raw)
	if err != nil || p < 1 || p > 65535 {
		return 0, fmt.Errorf("remotePort %q must be an integer between 1 and 65535", m.RemotePort)
	}
	return p, nil
}

// AssociatedIdentityID parses AssociatedIdentity if set.
func (m Machine) AssociatedIdentityID() (uuid.UUID, bool, error) {
	if m.AssociatedIdentity == nil || *m.AssociatedIdentity == "" {
		return uuid.Nil, false, nil
	}
	id, err := uuid.Parse(*m.AssociatedIdentity)
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("%w: invalid associatedIdentity %q: %w", ErrValidation, *m.AssociatedIdentity, err)
	}
	return id, true, nil
}

func (m *Machine) ensureAttachment() {
	if m.Attachment == nil {
		m.Attachment = make(map[string]string)
	}
}

// Username returns the per-machine login username stored in Attachment["username"].
func (m Machine) Username() string {
	return m.Attachment["username"]
}

// SetUsername sets or clears the per-machine login username.
func (m *Machine) SetUsername(user string) {
	m.ensureAttachment()
	if user == "" {
		delete(m.Attachment, "username")
		return
	}
	m.Attachment["username"] = user
}

// LoginUsername resolves the effective SSH user: machine username, then legacy
// identity username, else DefaultSSHUsername ("root").
func (m Machine) LoginUsername(identity *Identity) string {
	if u := strings.TrimSpace(m.Username()); u != "" {
		return u
	}
	if identity != nil {
		if u := strings.TrimSpace(identity.Username); u != "" {
			return u
		}
	}
	return DefaultSSHUsername
}

// FileTransferLoginPath returns the initial SFTP directory (empty = home).
func (m Machine) FileTransferLoginPath() string {
	return m.Attachment["sftp.login.path"]
}

// SetFileTransferLoginPath updates the initial SFTP directory.
func (m *Machine) SetFileTransferLoginPath(path string) {
	m.ensureAttachment()
	m.Attachment["sftp.login.path"] = path
}

// StartsInHomeFolder reports whether SFTP should open in the remote home folder.
func (m Machine) StartsInHomeFolder() bool {
	p := strings.TrimSpace(m.FileTransferLoginPath())
	return p == "" || p == "/"
}

// Tags returns free-form labels parsed from Attachment["tags"].
func (m Machine) Tags() []string {
	raw := m.Attachment["tags"]
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// SetTags stores normalized comma-separated tags in Attachment["tags"].
func (m *Machine) SetTags(tags []string) {
	m.ensureAttachment()
	cleaned := make([]string, 0, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(strings.ReplaceAll(t, ",", " "))
		if t != "" {
			cleaned = append(cleaned, t)
		}
	}
	if len(cleaned) == 0 {
		delete(m.Attachment, "tags")
		return
	}
	m.Attachment["tags"] = strings.Join(cleaned, ",")
}

// StartupSnippet returns the UUID of the snippet run on login, if set.
func (m Machine) StartupSnippet() (uuid.UUID, bool) {
	raw := m.Attachment["startup.snippet"]
	if raw == "" {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, false
	}
	return id, true
}

// SetStartupSnippet sets or clears the startup snippet UUID.
func (m *Machine) SetStartupSnippet(id *uuid.UUID) {
	m.ensureAttachment()
	if id == nil || *id == uuid.Nil {
		delete(m.Attachment, "startup.snippet")
		return
	}
	m.Attachment["startup.snippet"] = id.String()
}

// ProxyCommand returns the configured OpenSSH ProxyCommand, if any.
func (m Machine) ProxyCommand() string {
	return m.Attachment["proxy.command"]
}

// SetProxyCommand sets or clears ProxyCommand.
func (m *Machine) SetProxyCommand(cmd string) {
	m.ensureAttachment()
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		delete(m.Attachment, "proxy.command")
		return
	}
	m.Attachment["proxy.command"] = trimmed
}

// ShellIntegration reports whether OSC 7 CWD reporting is enabled.
func (m Machine) ShellIntegration() bool {
	return m.Attachment["shell.integration"] == "1"
}

// SetShellIntegration toggles OSC 7 shell integration.
func (m *Machine) SetShellIntegration(enabled bool) {
	m.ensureAttachment()
	if enabled {
		m.Attachment["shell.integration"] = "1"
		return
	}
	delete(m.Attachment, "shell.integration")
}

// SignsInWithoutCredentials reports whether SSH "none" auth (e.g. Tailscale SSH) is enabled.
func (m Machine) SignsInWithoutCredentials() bool {
	return m.Attachment["auth"] == "none"
}

// SetSignsInWithoutCredentials toggles SSH "none" auth.
func (m *Machine) SetSignsInWithoutCredentials(enabled bool) {
	m.ensureAttachment()
	if enabled {
		m.Attachment["auth"] = "none"
		return
	}
	delete(m.Attachment, "auth")
}

// MatchesSearch reports whether query matches key fields of Machine (case-insensitive).
func (m Machine) MatchesSearch(query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	fields := []string{
		m.RemoteAddress,
		m.RemotePort,
		m.Name,
		m.Group,
		m.LastBanner,
		m.Comment,
		m.ProxyCommand(),
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	for _, tag := range m.Tags() {
		if strings.Contains(strings.ToLower(tag), q) {
			return true
		}
	}
	return false
}

// SSHCommand formats an equivalent OpenSSH command line (contains no secrets).
func (m Machine) SSHCommand(identity *Identity, includeLeadingSSH bool) string {
	var b strings.Builder
	if includeLeadingSSH {
		b.WriteString("ssh ")
	}
	user := m.LoginUsername(identity)
	if user != "" {
		b.WriteString(user)
		b.WriteByte('@')
	}
	b.WriteString(m.RemoteAddress)
	if m.RemotePort != "" && m.RemotePort != "22" {
		b.WriteString(" -p ")
		b.WriteString(m.RemotePort)
	}
	if pc := m.ProxyCommand(); pc != "" {
		b.WriteString(` -o ProxyCommand="`)
		b.WriteString(strings.ReplaceAll(pc, `"`, `\"`))
		b.WriteByte('"')
	}
	return b.String()
}

// SyncID implements SyncItem[Machine].
func (m Machine) SyncID() uuid.UUID { return m.ID }

// SyncContent strips device-local fields (LastConnection, LastBanner) so sync
// digests compare only shared configuration.
func (m Machine) SyncContent() Machine {
	cp := m
	cp.LastConnection = time.Time{}
	cp.LastBanner = ""
	if m.Attachment != nil {
		cp.Attachment = maps.Clone(m.Attachment)
	}
	return cp
}

// ArrivingOver preserves device-local fields when adopting a remote Machine.
func (m Machine) ArrivingOver(local *Machine) Machine {
	cp := m
	if m.Attachment != nil {
		cp.Attachment = maps.Clone(m.Attachment)
	}
	if local != nil {
		cp.LastConnection = local.LastConnection
		cp.LastBanner = local.LastBanner
	}
	return cp
}

// AgentHost is the strict, secret-free projection of Machine exposed to MCP
// clients. By construction it has NO password, private key, or passphrase field.
type AgentHost struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Address       string   `json:"address"`
	Port          int      `json:"port"`
	Username      string   `json:"username"`
	Group         string   `json:"group"`
	Tags          []string `json:"tags"`
	Comment       string   `json:"comment"`
	Auth          string   `json:"auth"` // "key", "agent", "password", "none", or "missing"
	Identity      *string  `json:"identity,omitempty"`
	KeyType       *string  `json:"keyType,omitempty"`
	LastConnected *string  `json:"lastConnected,omitempty"`
	ProxyCommand  string   `json:"proxyCommand"`
}

// NewAgentHost builds a secret-free AgentHost projection from Machine and its optional Identity.
func NewAgentHost(m Machine, identity *Identity) (AgentHost, error) {
	port, err := m.Port()
	if err != nil {
		return AgentHost{}, fmt.Errorf("%w: machine %s: %w", ErrValidation, m.ID, err)
	}
	tags := m.Tags()
	if tags == nil {
		tags = []string{}
	}
	h := AgentHost{
		ID:           m.ID.String(),
		Name:         m.Name,
		Address:      m.RemoteAddress,
		Port:         port,
		Username:     m.LoginUsername(identity),
		Group:        m.Group,
		Tags:         tags,
		Comment:      m.Comment,
		ProxyCommand: m.ProxyCommand(),
	}
	switch {
	case m.SignsInWithoutCredentials():
		h.Auth = "none"
	case identity != nil:
		switch {
		case identity.UsesAgent():
			h.Auth = "agent"
		case identity.PrivateKey != "":
			h.Auth = "key"
		case identity.Password != "":
			h.Auth = "password"
		default:
			h.Auth = "missing"
		}
		if !identity.IsPrivate() {
			dn := identity.DisplayName()
			h.Identity = &dn
		}
		if algo := identity.KeyAlgorithm(); algo != "" {
			h.KeyType = &algo
		}
	default:
		h.Auth = "missing"
	}
	if !m.LastConnection.IsZero() && m.LastConnection.Unix() > 0 {
		s := m.LastConnection.UTC().Format(time.RFC3339)
		h.LastConnected = &s
	}
	return h, nil
}

// SSHConfigBlock renders a secret-free OpenSSH Host block for this host.
func (h AgentHost) SSHConfigBlock() string {
	var alias strings.Builder
	for _, r := range strings.ToLower(h.Name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '.' {
			alias.WriteRune(r)
		} else {
			alias.WriteByte('-')
		}
	}
	hostAlias := alias.String()
	if hostAlias == "" {
		hostAlias = h.Address
	}
	lines := []string{
		"Host " + hostAlias,
		"    HostName " + h.Address,
	}
	if h.Port != DefaultSSHPort {
		lines = append(lines, fmt.Sprintf("    Port %d", h.Port))
	}
	lines = append(lines, "    User "+h.Username)
	if h.ProxyCommand != "" {
		lines = append(lines, "    ProxyCommand "+h.ProxyCommand)
	}
	return strings.Join(lines, "\n")
}
