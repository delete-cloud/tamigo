package servers

import (
	"fmt"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const (
	noIdentityOption = "(None)"
	noSnippetOption  = "(None)"
)

var authModeOptions = []string{
	authModeIdentity,
	authModeSSHAgent,
	authMode1Password,
	authModeNone,
}

func (c *controller) openCreate() {
	c.importOpen.Set(false)
	c.editingID.Set(uuid.Nil)
	c.name.Set("")
	c.address.Set("")
	c.port.Set("22")
	c.username.Set(domain.DefaultSSHUsername)
	c.group.Set("")
	c.tags.Set("")
	c.authMode.Set(authModeIdentity)
	c.identityChoice.Set(noIdentityOption)
	c.proxyCommand.Set("")
	c.sftpStartDir.Set("")
	c.snippetChoice.Set(noSnippetOption)
	c.shellIntegration.Set(false)
	c.comment.Set("")
	c.editorErr.Set("")
	c.editorOpen.Set(true)
}

func (c *controller) openEdit(m domain.Machine) {
	c.importOpen.Set(false)
	c.editingID.Set(m.ID)
	c.name.Set(m.Name)
	c.address.Set(m.RemoteAddress)
	port := strings.TrimSpace(m.RemotePort)
	if port == "" {
		port = "22"
	}
	c.port.Set(port)
	user := strings.TrimSpace(m.Username())
	if user == "" {
		user = domain.DefaultSSHUsername
	}
	c.username.Set(user)
	c.group.Set(m.Group)
	c.tags.Set(strings.Join(m.Tags(), ", "))
	c.proxyCommand.Set(m.ProxyCommand())
	c.sftpStartDir.Set(m.FileTransferLoginPath())
	c.shellIntegration.Set(m.ShellIntegration())
	c.comment.Set(m.Comment)
	c.editorErr.Set("")

	// Resolve auth mode from machine + redacted identity.
	if m.SignsInWithoutCredentials() {
		c.authMode.Set(authModeNone)
		c.identityChoice.Set(noIdentityOption)
	} else if ident := c.lookupRedactedIdentity(m); ident != nil {
		if ident.UsesAgent {
			if ident.AgentName == "1Password" {
				c.authMode.Set(authMode1Password)
			} else {
				c.authMode.Set(authModeSSHAgent)
			}
			c.identityChoice.Set(noIdentityOption)
		} else {
			c.authMode.Set(authModeIdentity)
			c.identityChoice.Set(identityOptionLabel(*ident))
		}
	} else {
		c.authMode.Set(authModeIdentity)
		c.identityChoice.Set(noIdentityOption)
	}

	if snID, ok := m.StartupSnippet(); ok {
		c.snippetChoice.Set(c.snippetLabelByID(snID))
	} else {
		c.snippetChoice.Set(noSnippetOption)
	}
	c.editorOpen.Set(true)
}

func (c *controller) editorPanel() {
	identityOptions := func() []string {
		all := c.app.Identities.Get()
		opts := make([]string, 0, len(all)+1)
		opts = append(opts, noIdentityOption)
		for _, id := range all {
			if id.IsPrivate {
				continue
			}
			opts = append(opts, identityOptionLabel(id))
		}
		return opts
	}
	snippetOptions := func() []string {
		all := c.app.Snippets.Get()
		opts := make([]string, 0, len(all)+1)
		opts = append(opts, noSnippetOption)
		for _, sn := range all {
			opts = append(opts, snippetOptionLabel(sn))
		}
		return opts
	}

	theme.Card(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				if c.editingID.Get() == uuid.Nil {
					return "Add SSH Server"
				}
				return "Edit SSH Server"
			}).Style(theme.SectionTitleStyle)
			theme.Button("Close", theme.ButtonGhost, func() { c.editorOpen.Set(false) })
		})

		ui.Show(func() bool { return c.editorErr.Get() != "" }, func() {
			ui.Row().Style(errorBannerStyle).Children(func() {
				ui.Text(c.editorErr).Style(s.FontSize(theme.FontSM), s.TextColor(s.Palette.Danger))
			})
		})

		// Primary identity & endpoint fields.
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM), s.Wrap(true)).Children(func() {
			labeledInput("Label / Name", c.name, "prod-tokyo-01", 220)
			labeledInput("Host / Address", c.address, "203.0.113.10", 220)
			labeledInput("Port", c.port, "22", 90)
			labeledInput("Username", c.username, "root", 140)
		})

		// Group & Tags.
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM), s.Wrap(true)).Children(func() {
			labeledInput("Group", c.group, "Production", 180)
			labeledInput("Tags (comma-separated)", c.tags, "prod, tokyo, web", 260)
		})

		// Auth Mode & Identity picker.
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM), s.Wrap(true), s.Align(s.End)).Children(func() {
			ui.Field("Authentication", func() {
				ui.Select(c.authMode, authModeOptions)
			}).Style(s.MinWidth(200))
			ui.Show(func() bool { return c.authMode.Get() == authModeIdentity }, func() {
				ui.Field("Identity", func() {
					ui.Select(c.identityChoice, identityOptions)
				}).Style(s.MinWidth(240))
			})
		})

		// Advanced SSH / SFTP options.
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM), s.Wrap(true)).Children(func() {
			labeledInput("ProxyCommand", c.proxyCommand, "cloudflared access ssh --hostname %h", 300)
			labeledInput("SFTP Start Directory", c.sftpStartDir, "/var/www (blank = home)", 220)
			ui.Field("Startup Snippet", func() {
				ui.Select(c.snippetChoice, snippetOptions)
			}).Style(s.MinWidth(200))
		})

		ui.Switch(c.shellIntegration, "OSC 7 Shell Integration (sync SFTP directory with terminal CWD)")

		ui.Field("Comment", func() {
			ui.TextArea(c.comment).Placeholder("Notes about this server…").Lines(2, 4).Style(s.Width(s.Fill))
		}).Style(s.Width(s.Fill))

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.SpaceSM)).Children(func() {
			theme.Button(func() string { return c.app.T(i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
				c.editorOpen.Set(false)
			})
			theme.Button(func() string { return c.app.T(i18n.KeyCommonSave) }, theme.ButtonPrimary, c.saveEditor)
		})
	})
}

func (c *controller) saveEditor() {
	id := c.editingID.Peek()
	var m domain.Machine
	if id != uuid.Nil {
		if existing, ok := c.app.MachineByID(id); ok {
			m = existing
		} else {
			m.ID = id
		}
	} else {
		m.ID = uuid.New()
	}

	m.Name = strings.TrimSpace(c.name.Peek())
	m.RemoteAddress = strings.TrimSpace(c.address.Peek())
	m.RemotePort = strings.TrimSpace(c.port.Peek())
	if m.RemotePort == "" {
		m.RemotePort = "22"
	}
	m.Group = strings.TrimSpace(c.group.Peek())
	m.Comment = strings.TrimSpace(c.comment.Peek())
	m.SetUsername(strings.TrimSpace(c.username.Peek()))
	m.SetProxyCommand(c.proxyCommand.Peek())
	m.SetFileTransferLoginPath(strings.TrimSpace(c.sftpStartDir.Peek()))
	m.SetShellIntegration(c.shellIntegration.Peek())

	rawTags := strings.Split(c.tags.Peek(), ",")
	m.SetTags(rawTags)

	if snID, ok := c.resolveSnippetByLabel(c.snippetChoice.Peek()); ok {
		m.SetStartupSnippet(&snID)
	} else {
		m.SetStartupSnippet(nil)
	}

	// Resolve authentication binding.
	switch c.authMode.Peek() {
	case authModeNone:
		m.SetSignsInWithoutCredentials(true)
		m.AssociatedIdentity = nil
	case authModeSSHAgent:
		m.SetSignsInWithoutCredentials(false)
		agentID, err := c.ensureAgentIdentity("")
		if err != nil {
			c.editorErr.Set(err.Error())
			return
		}
		sID := agentID.String()
		m.AssociatedIdentity = &sID
	case authMode1Password:
		m.SetSignsInWithoutCredentials(false)
		agentID, err := c.ensureAgentIdentity(domain.OnePasswordAgentSocket)
		if err != nil {
			c.editorErr.Set(err.Error())
			return
		}
		sID := agentID.String()
		m.AssociatedIdentity = &sID
	default:
		m.SetSignsInWithoutCredentials(false)
		if identID, ok := c.resolveIdentityByLabel(c.identityChoice.Peek()); ok {
			sID := identID.String()
			m.AssociatedIdentity = &sID
		} else {
			m.AssociatedIdentity = nil
		}
	}

	// Fail-fast domain validation before saving.
	if err := m.Validate(); err != nil {
		c.editorErr.Set(err.Error())
		return
	}
	if err := c.app.SaveMachine(m); err != nil {
		c.editorErr.Set(err.Error())
		return
	}
	c.editorErr.Set("")
	c.editorOpen.Set(false)
	label := m.Name
	if label == "" {
		label = m.RemoteAddress
	}
	c.app.ShowToast("Saved server "+label, theme.ToneOK)
}

func (c *controller) ensureAgentIdentity(socket string) (uuid.UUID, error) {
	for _, existing := range c.app.Identities.Peek() {
		if existing.UsesAgent {
			existingSock := ""
			if existing.AgentSocket != nil {
				existingSock = *existing.AgentSocket
			}
			if existingSock == socket {
				return existing.ID, nil
			}
		}
	}
	ident := domain.Identity{
		ID:       uuid.New(),
		Username: strings.TrimSpace(c.username.Peek()),
	}
	sockCopy := socket
	ident.SetAgentSocket(&sockCopy)
	if socket == domain.OnePasswordAgentSocket {
		ident.SetName("1Password SSH Agent")
	} else {
		ident.SetName("System SSH Agent")
	}
	if err := c.app.SaveIdentity(ident); err != nil {
		return uuid.Nil, fmt.Errorf("create agent identity: %w", err)
	}
	return ident.ID, nil
}

func identityOptionLabel(id domain.RedactedIdentity) string {
	return fmt.Sprintf("%s [%s]", id.DisplayName, id.ID.String()[:8])
}

func (c *controller) resolveIdentityByLabel(label string) (uuid.UUID, bool) {
	if label == "" || label == noIdentityOption {
		return uuid.Nil, false
	}
	for _, id := range c.app.Identities.Peek() {
		if identityOptionLabel(id) == label {
			return id.ID, true
		}
	}
	return uuid.Nil, false
}

func snippetOptionLabel(sn domain.Snippet) string {
	return fmt.Sprintf("%s [%s]", sn.Name, sn.ID.String()[:8])
}

func (c *controller) snippetLabelByID(id uuid.UUID) string {
	for _, sn := range c.app.Snippets.Peek() {
		if sn.ID == id {
			return snippetOptionLabel(sn)
		}
	}
	return noSnippetOption
}

func (c *controller) resolveSnippetByLabel(label string) (uuid.UUID, bool) {
	if label == "" || label == noSnippetOption {
		return uuid.Nil, false
	}
	for _, sn := range c.app.Snippets.Peek() {
		if snippetOptionLabel(sn) == label {
			return sn.ID, true
		}
	}
	return uuid.Nil, false
}

func labeledInput(label string, sig *ui.Signal[string], placeholder string, width float32) {
	ui.Field(label, func() {
		ui.TextInput(sig).Placeholder(placeholder).Style(s.Width(s.Fill))
	}).Style(s.MinWidth(width), s.Grow(1))
}
