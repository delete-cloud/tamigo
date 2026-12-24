package servers

import (
	"encoding/pem"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/google/uuid"
	xssh "golang.org/x/crypto/ssh"
)

// Prefer the original source and alias (even after a rename). Never guess
// between two matching records or silently create a duplicate on re-import.
func existingImportServer(m domain.Machine, existing []domain.Machine) (*domain.Machine, bool) {
	var source, name *domain.Machine
	duplicateName := false
	for i := range existing {
		old := &existing[i]
		if alias := old.Attachment[tssh.AttachmentKeyOpenSSHAlias]; alias != "" && strings.EqualFold(alias, m.Attachment[tssh.AttachmentKeyOpenSSHAlias]) && old.Attachment[tssh.AttachmentKeyOpenSSHSource] == m.Attachment[tssh.AttachmentKeyOpenSSHSource] {
			if source != nil {
				return nil, true
			}
			source = old
		}
		if strings.EqualFold(old.Name, m.Name) {
			duplicateName = name != nil
			name = old
		}
	}
	if source != nil {
		return source, false
	}
	return name, duplicateName
}

func updatedImportServer(old, parsed domain.Machine) domain.Machine {
	old.Attachment = maps.Clone(old.Attachment)
	old.RemoteAddress, old.RemotePort = parsed.RemoteAddress, parsed.RemotePort
	old.SetUsername(parsed.Username())
	old.SetProxyCommand(parsed.ProxyCommand())
	for _, k := range []string{tssh.AttachmentKeyOpenSSHAlias, tssh.AttachmentKeyOpenSSHSource, tssh.AttachmentKeyIdentityAgent, tssh.AttachmentKeyIdentityFile, tssh.AttachmentKeyIdentityFiles} {
		delete(old.Attachment, k)
		if v := parsed.Attachment[k]; v != "" {
			old.Attachment[k] = v
		}
	}
	return old
}

func (c *controller) importOptions(m domain.Machine, existing bool, shared []theme.Option[string]) []theme.Option[string] {
	tr := c.importTextFor
	options := []theme.Option[string]{{Value: "", Label: tr("Configure credentials later", "稍后配置凭据")}}
	if existing {
		options = append(options, theme.Option[string]{Value: "keep", Label: tr("Keep existing credentials", "保留原有凭据")})
	}
	for _, o := range shared {
		o.Value = "id:" + o.Value
		o.Label = tr("Saved · ", "已有身份 · ") + o.Label
		options = append(options, o)
	}
	if !canLoadLocalSSHConfig() {
		return options
	}
	files := candidateIdentityFiles(m)
	socket := m.Attachment[tssh.AttachmentKeyIdentityAgent]
	if socket != "" && !strings.EqualFold(socket, "none") {
		if len(files) == 0 {
			options = append(options, theme.Option[string]{Value: "agent:", Label: "SSH Agent · " + socket})
		}
		for _, file := range files {
			options = append(options, theme.Option[string]{Value: "agent:" + file, Label: "SSH Agent · " + publicKeyPath(file) + " · " + socket})
		}
	}
	for _, file := range files {
		if !strings.HasSuffix(file, ".pub") {
			options = append(options, theme.Option[string]{Value: "file:" + file, Label: tr("Copy key · ", "复制私钥 · ") + file})
		}
	}
	return options
}

func importAgentSocket(raw string) (string, bool) {
	if raw == "SSH_AUTH_SOCK" || raw == "$SSH_AUTH_SOCK" {
		return "", true
	}
	if strings.ContainsAny(raw, "$%") || (!strings.HasPrefix(raw, "~/") && !filepath.IsAbs(raw)) {
		return "", false
	}
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(raw, home+"/") {
		raw = "~" + strings.TrimPrefix(raw, home)
	}
	return raw, true
}

func publicKeyPath(file string) string {
	if strings.HasSuffix(file, ".pub") {
		return file
	}
	return file + ".pub"
}

type importBatch struct {
	known   []domain.RedactedIdentity
	created []domain.Identity
}

func (b *importBatch) prepare(cand importCandidate, tr func(string, string) string) (domain.Machine, error) {
	m := cand.Machine
	m.Attachment = maps.Clone(m.Attachment)
	if cand.Existing != nil {
		if !cand.Replace.Peek() {
			return m, errors.New(tr("Confirm replacement before importing.", "请确认替换原服务器。"))
		}
		m = updatedImportServer(*cand.Existing, m)
	}
	if m.ProxyCommand() != "" && !cand.TrustProxy.Peek() {
		return m, errors.New(tr("Review and allow the proxy command first.", "请先检查并允许执行代理命令。"))
	}
	choice := cand.Credential.Peek()
	invalid := errors.New(tr("Select a valid credential.", "请选择有效凭据。"))
	if !slices.ContainsFunc(cand.Options, func(o theme.Option[string]) bool { return o.Value == choice }) {
		return m, invalid
	}
	if choice == "keep" {
		return m, nil
	}
	m.AssociatedIdentity = nil
	m.SetSignsInWithoutCredentials(false)
	if choice == "" {
		return m, nil
	}

	kind, arg, _ := strings.Cut(choice, ":")
	if kind == "id" {
		for _, id := range b.known {
			if !id.IsPrivate && arg == id.ID.String() {
				m.AssociatedIdentity = &arg
				return m, nil
			}
		}
		return m, invalid
	}

	id := domain.Identity{ID: uuid.New(), Username: m.Username()}
	switch kind {
	case "agent":
		socket, ok := importAgentSocket(m.Attachment[tssh.AttachmentKeyIdentityAgent])
		if !ok {
			return m, errors.New(tr("Unsupported agent socket. Select a saved identity.", "不支持此代理套接字，请选择已有身份。"))
		}
		id.SetAgentSocket(&socket)
		id.SetName(id.AgentName())
		if arg != "" {
			raw, err := readLocalSSHKeyFile(publicKeyPath(arg))
			pub := canonicalImportedKey(raw)
			if err != nil || pub == "" {
				return m, errors.New(tr("Provide the matching .pub file or select a saved identity.", "请提供匹配的 .pub 公钥文件，或选择已有身份。"))
			}
			id.PublicKey = pub
			id.SetName(id.AgentName() + " · " + filepath.Base(arg))
		}
	case "file":
		if !cand.CopyKey.Peek() {
			return m, errors.New(tr("Confirm private key copy first.", "请先确认复制私钥。"))
		}
		raw, err := readLocalSSHKeyFile(arg)
		raw = strings.TrimSpace(raw)
		block, rest := pem.Decode([]byte(raw))
		if err != nil || block == nil || len(rest) > 0 || !strings.HasPrefix(raw, "-----BEGIN "+block.Type+"-----") {
			return m, errors.New(tr("Cannot read a single private key from this file.", "无法从文件读取单个有效私钥。"))
		}
		pub, err := tssh.PublicKeyFromPrivate(raw, "")
		var missing *xssh.PassphraseMissingError
		if errors.As(err, &missing) {
			id.Password = cand.Passphrase.Peek()
			if id.Password == "" {
				return m, errors.New(tr("Passphrase required.", "请输入私钥口令。"))
			}
			pub, err = tssh.PublicKeyFromPrivate(raw, id.Password)
		}
		if err != nil {
			return m, errors.New(tr("Invalid key or incorrect passphrase.", "私钥无效或口令不正确。"))
		}
		id.PublicKey, id.PrivateKey = pub, raw
		id.SetName(filepath.Base(arg))
	default:
		return m, invalid
	}
	linked := b.link(id).String()
	m.AssociatedIdentity = &linked
	return m, nil
}

func canonicalImportedKey(raw string) string {
	key, _, err := tssh.ParseAgentPublicKey(raw)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(xssh.MarshalAuthorizedKey(key)))
}

// An unspecified agent key only matches another unspecified key. A missing
// or malformed public file cannot turn a pinned request into an unpinned one.
func (b *importBatch) link(id domain.Identity) uuid.UUID {
	socket, agent := id.AgentSocket()
	for _, known := range b.known {
		if known.IsPrivate || known.UsesAgent != agent {
			continue
		}
		if agent {
			if known.AgentSocket == nil || *known.AgentSocket != socket {
				continue
			}
		} else if !known.HasPrivateKey {
			continue
		}
		if id.PublicKey == "" {
			if known.PublicKey != "" {
				continue
			}
		} else if canonicalImportedKey(known.PublicKey) != id.PublicKey {
			continue
		}
		return known.ID
	}
	b.created = append(b.created, id)
	b.known = append(b.known, id.Redacted())
	return id.ID
}
