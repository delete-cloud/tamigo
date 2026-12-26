package vault

import (
	"errors"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	xssh "golang.org/x/crypto/ssh"
)

type identityAgentEditor struct {
	custom   *ui.Signal[bool]
	path     *ui.Signal[string]
	selected *ui.Signal[string]
	result   *ui.Signal[*agentKeyResult]
	list     func(string) ([]string, error)
}

type agentKeyResult struct {
	loading bool
	lines   []string
	err     error
}

func newIdentityAgentEditor() *identityAgentEditor {
	return &identityAgentEditor{
		custom:   ui.NewSignal(false),
		path:     ui.NewSignal(""),
		selected: ui.NewSignal(""),
		result:   ui.NewSignal[*agentKeyResult](nil),
		list:     tssh.ListAgentKeys,
	}
}

// Keep agent pins separate from public keys derived from private key inputs.
func (a *identityAgentEditor) load(red domain.RedactedIdentity, localKey *ui.Signal[string]) {
	a.result.Set(nil)
	var path, pin, local string
	if red.AuthKind == domain.IdentityAuthAgent {
		pin = red.PublicKey
		if red.AgentSocket != nil && *red.AgentSocket != domain.OnePasswordAgentSocket {
			path = *red.AgentSocket
		}
	} else {
		local = red.PublicKey
	}
	a.path.Set(path)
	a.custom.Set(path != "")
	a.selected.Set(pin)
	localKey.Set(local)
}

func agentText(loc i18n.Locale, en, zh string) string {
	if loc == i18n.LocaleZHCN {
		return zh
	}
	return en
}

func (a *identityAgentEditor) socket(mode identAuthMode, loc i18n.Locale) (string, error) {
	if mode == identMode1Password {
		return domain.OnePasswordAgentSocket, nil
	}
	if !a.custom.Peek() {
		return "", nil
	}
	path := a.path.Peek()
	if strings.TrimSpace(path) == "" {
		return "", errors.New(agentText(loc, "Enter an agent socket path.", "请输入 Agent 套接字路径。"))
	}
	return path, nil
}

func (a *identityAgentEditor) refresh(mode identAuthMode, loc i18n.Locale) {
	path, err := a.socket(mode, loc)
	if err != nil {
		a.result.Set(&agentKeyResult{err: err})
		return
	}
	ctx := ui.Current()
	list := a.list
	pending := &agentKeyResult{loading: true}
	a.result.Set(pending)
	go func() {
		lines, err := list(path)
		ctx.Post(func() {
			// A different editor session, socket or later refresh supersedes us.
			if a.result.Peek() == pending {
				a.result.Set(&agentKeyResult{lines: lines, err: err})
			}
		})
	}()
}

func agentKeyLabel(loc i18n.Locale, line string) (string, string) {
	key, comment, err := tssh.ParseAgentPublicKey(line)
	if err != nil {
		return agentText(loc, "Invalid saved public key", "保存的公钥无效"), ""
	}
	fp := xssh.FingerprintSHA256(key)
	label := strings.TrimPrefix(key.Type(), "ssh-") + " · " + strings.TrimPrefix(fp, "SHA256:")[:12]
	if comment != "" {
		label += " · " + comment
	}
	return label, fp
}

func agentKeyOptions(loc i18n.Locale, selected string, result *agentKeyResult) []theme.Option[string] {
	options := []theme.Option[string]{{Label: agentText(loc, "Any key in this agent", "此 Agent 中的任意密钥")}}
	var savedLabel, savedFP string
	found := selected == ""
	if !found {
		savedLabel, savedFP = agentKeyLabel(loc, selected)
	}
	if result != nil && result.err == nil && !result.loading {
		for _, line := range result.lines {
			label, fp := agentKeyLabel(loc, line)
			if fp == "" {
				continue
			}
			if fp == savedFP {
				// Preserve the stored comment even when the agent changed it.
				line, found = selected, true
			}
			options = append(options, theme.Option[string]{Value: line, Label: label})
		}
		if !found && savedFP != "" {
			savedLabel += agentText(loc, " (not in agent)", "（Agent 中未找到）")
		}
	}
	if !found {
		options = append(options, theme.Option[string]{Value: selected, Label: savedLabel})
	}
	return options
}

func (c *identitiesController) agentFields(loc i18n.Locale, mode identAuthMode, a *identityAgentEditor) {
	tr := func(en, zh string) string { return agentText(loc, en, zh) }
	ui.OnCleanup(func() { a.result.Set(nil) })
	ui.Watch(a.path.Get, func(_, _ string) { a.result.Set(nil) })
	ui.Watch(a.custom.Get, func(_, _ bool) { a.result.Set(nil) })
	if mode == identModeSSHAgent {
		ui.Show(a.custom, func() {
			identParityField(c.app.TLoc(loc, "identities.parity.socket"), func() {
				theme.TextField(a.path, "~/.ssh/agent.sock", true).Label("Agent Socket")
			})
		})
	}
	identParityField(c.app.TLoc(loc, "identities.parity.key"), func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Dynamic(func() {
						theme.Picker(a.selected, agentKeyOptions(loc, a.selected.Get(), a.result.Get())).Style(s.Width(s.Fill), s.Overflow(s.Clip))
					})
				})
				theme.ButtonWith(tr("Refresh keys", "刷新公钥"), theme.IconRefreshCW, theme.ButtonSecondary, theme.ButtonSmall, func() {
					a.refresh(mode, loc)
				})
			})
			ui.Dynamic(func() {
				result := a.result.Get()
				if result == nil {
					return
				}
				switch {
				case result.loading:
					theme.HelpText(tr("Refreshing keys…", "正在刷新公钥…"), false)
				case errors.Is(result.err, tssh.ErrAgentUnsupported):
					theme.HelpText(tr("SSH agent is unavailable on this platform.", "此平台不支持 SSH Agent。"), false)
				case result.err != nil:
					theme.HelpText(tr("Unable to refresh keys. ", "无法刷新公钥。")+result.err.Error(), true)
				case len(result.lines) == 0:
					theme.HelpText(c.app.TLoc(loc, "identities.parity.agent_empty"), false)
				}
			})
		})
	})
}
