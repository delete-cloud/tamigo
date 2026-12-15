package servers

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	tssh "github.com/delete-cloud/tamio-mygo/internal/ssh"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	xssh "golang.org/x/crypto/ssh"
)

type keyFileStatus int

const (
	keyFileInvalid keyFileStatus = iota
	keyFileValid
	keyFileEncrypted
)

type importAuthSummary struct {
	Linked         int
	EncryptedFiles []string
	RejectedFiles  []string
}

func (c *controller) openImport() {
	c.importErr.Set("")
	c.importCandidates.Set([]importCandidate{})
	c.importOpen.Set(true)
}

func (c *controller) importDialog() {
	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompact(winSize.Get().Width)
	})

	ui.DialogBase(c.importOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(
			s.Background(theme.CScrim),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.PaddingTop(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Top
				}
				return theme.S5
			}),
			s.PaddingBottom(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Bottom
				}
				return theme.S5
			}),
			s.PaddingLeft(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Left
				}
				return theme.S5
			}),
			s.PaddingRight(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Right
				}
				return theme.S5
			}),
		)
		panel.Style(
			s.Width(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(640)
			}),
			s.Height(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Auto
			}),
			s.MaxHeight(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(720)
			}),
			s.Overflow(s.Clip),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Opacity: true, Pose: true}),
			s.Enter(s.Opacity(0), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Scale(0.96)),
		)

		loc := c.app.Locale.Peek()
		theme.Sheet(
			c.app.TLoc(loc, i18n.KeyServersImportTitle),
			c.app.TLoc(loc, i18n.KeyServersImportLead),
			func() {
				ui.ScrollView().Style(
					s.Width(s.Fill),
					s.Grow(1),
					s.MinHeight(0),
					s.MaxHeight(func() s.Length {
						if isCompact.Get() {
							return s.Fill
						}
						return s.Px(480)
					}),
				).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
						ui.Show(func() bool { return c.importErr.Get() != "" }, func() {
							ui.Row().Style(errorBannerStyle).Children(func() {
								theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
								ui.Text(c.importErr).Style(theme.FHelp, s.TextColor(theme.CDanger))
							})
						})

						ui.TextArea(c.importText).
							Placeholder("Host prod-web\n  HostName 203.0.113.10\n  User ubuntu\n  Port 22").
							Lines(4, 9).
							Label("SSH Config").
							Style(
								s.Width(s.Fill),
								s.Font("monospace"),
								s.FontSize(theme.FontCode),
								s.Radius(theme.RadiusLG),
								s.Background(theme.CFill6),
								s.BorderWidth(0.5),
								s.BorderColor(theme.CFill8),
							)

						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
							if canLoadLocalSSHConfig() {
								theme.ButtonWith(c.app.TLoc(loc, i18n.KeyServersImportLoadFile), theme.IconFolderOpen, theme.ButtonSecondary, theme.ButtonSmall, c.loadLocalSSHConfig)
							}
							theme.ButtonWith(c.app.TLoc(loc, i18n.KeyServersImportPreview), theme.IconSearch, theme.ButtonSecondary, theme.ButtonSmall, c.parseImportPreview)
						})

						theme.HelpText(c.app.TLoc(loc, i18n.KeyServersImportNote), false)

						ui.Show(func() bool { return len(c.importCandidates.Get()) > 0 }, func() {
							ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2), s.PaddingTop(theme.S2)).Children(func() {
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
									ui.Text(func() string {
										cands := c.importCandidates.Get()
										selCount := 0
										for _, ic := range cands {
											if ic.Selected.Get() {
												selCount++
											}
										}
										return c.app.Tf(i18n.KeyServersImportParsedCount, len(cands), selCount)
									}).Style(theme.FBodyStrong)

									ui.Row().Style(s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
										theme.SmallButton(func() string { return c.app.T(i18n.KeyCommonSelectAll) }, theme.ButtonGhost, func() {
											for _, ic := range c.importCandidates.Peek() {
												ic.Selected.Set(true)
											}
										})
										theme.SmallButton(func() string { return c.app.T(i18n.KeyCommonDeselectAll) }, theme.ButtonGhost, func() {
											for _, ic := range c.importCandidates.Peek() {
												ic.Selected.Set(false)
											}
										})
									})
								})

								ui.For(c.importCandidates, func(ic importCandidate) uuid.UUID { return ic.Machine.ID }, func(ic importCandidate) {
									cand := ic
									title := displayMachineName(cand.Machine)
									flag := theme.Flag(title)
									endpoint := formatEndpoint(cand.Machine, nil)
									theme.Box(func() {
										ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
											ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.Grow(1), s.MinWidth(0)).Children(func() {
												ui.Checkbox(cand.Selected, title)
												if flag != "" {
													ui.Text(flag).Style(s.FontSize(13), s.Shrink(0))
												}
											})
											ui.Row().Style(s.Align(s.Center), s.Gap(theme.S1), s.Shrink(0)).Children(func() {
												if cand.Machine.ProxyCommand() != "" {
													theme.Tag("ProxyCommand", theme.IconLink, theme.TagAccent)
												}
												if len(cand.EncryptedKeys) > 0 {
													theme.Tag(func() string { return c.app.T(i18n.KeyServersImportPassphraseReq) }, theme.IconLock, theme.TagWarning)
												}
												if cand.Exists {
													theme.Tag(func() string { return c.app.T(i18n.KeyServersImportExists) }, "", theme.TagWarning)
												} else {
													theme.Tag(func() string { return c.app.T(i18n.KeyCommonReady) }, theme.IconCheck, theme.TagSuccess)
												}
											})
										})
										ui.Text(endpoint).Style(theme.FCode, s.TextColor(s.Palette.TextMuted))
									})
								})
							})
						})
					})
				})
			},
			func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
					theme.HelpText(c.app.TLoc(loc, i18n.KeyServersImportFooterNote), false)
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						theme.Button(func() string { return c.app.T(i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
							c.importOpen.Set(false)
						})
						theme.Button(func() string { return c.app.T(i18n.KeyServersImportSelected) }, theme.ButtonPrimary, c.commitImport)
					})
				})
			},
		)
	})
}

func (c *controller) loadLocalSSHConfig() {
	path, err := defaultLocalSSHConfigPath()
	if err != nil {
		c.importErr.Set(err.Error())
		return
	}
	c.loadSSHConfigFile(path)
}

// loadSSHConfigFile loads a desktop OpenSSH config file using ssh.ParseSSHConfigFile
// so Include directives are expanded cleanly while displaying the primary file text.
func (c *controller) loadSSHConfigFile(path string) {
	rawBytes, err := os.ReadFile(path)
	if err != nil {
		c.importErr.Set(err.Error())
		c.importCandidates.Set([]importCandidate{})
		return
	}
	c.importText.Set(string(rawBytes))

	parsed, err := tssh.ParseSSHConfigFile(path)
	if err != nil {
		c.importErr.Set(c.app.TfPeek(i18n.KeyServersImportParseFailed, err.Error()))
		c.importCandidates.Set([]importCandidate{})
		return
	}
	c.populateImportCandidates(parsed)
}

func (c *controller) parseImportPreview() {
	raw := strings.TrimSpace(c.importText.Peek())
	if raw == "" {
		c.importErr.Set(c.app.TPeek(i18n.KeyServersImportEmpty))
		c.importCandidates.Set([]importCandidate{})
		return
	}
	parsed, err := tssh.ParseSSHConfig(strings.NewReader(raw))
	if err != nil {
		c.importErr.Set(c.app.TfPeek(i18n.KeyServersImportParseFailed, err.Error()))
		c.importCandidates.Set([]importCandidate{})
		return
	}
	c.populateImportCandidates(parsed)
}

func (c *controller) populateImportCandidates(parsed []domain.Machine) {
	if len(parsed) == 0 {
		c.importErr.Set(c.app.TPeek(i18n.KeyServersImportNoHosts))
		c.importCandidates.Set([]importCandidate{})
		return
	}

	existing := c.app.Machines.Peek()
	cands := make([]importCandidate, len(parsed))
	for i, m := range parsed {
		exists := false
		for _, ex := range existing {
			if strings.EqualFold(ex.Name, m.Name) && strings.EqualFold(ex.RemoteAddress, m.RemoteAddress) {
				exists = true
				break
			}
		}
		var encKeys []string
		if canLoadLocalSSHConfig() && strings.TrimSpace(m.Attachment[tssh.AttachmentKeyIdentityAgent]) == "" {
			hasUsablePlain := false
			for _, keyPath := range candidateIdentityFiles(m) {
				status, _, _ := inspectLocalSSHKeyFile(keyPath)
				if status == keyFileValid {
					hasUsablePlain = true
					break
				}
				if status == keyFileEncrypted {
					encKeys = append(encKeys, filepath.Base(keyPath))
				}
			}
			if hasUsablePlain {
				encKeys = nil
			}
		}
		cands[i] = importCandidate{
			Machine:       m,
			Selected:      ui.NewSignal(!exists),
			Exists:        exists,
			EncryptedKeys: encKeys,
		}
	}
	c.importErr.Set("")
	c.importCandidates.Set(cands)
}

func (c *controller) commitImport() {
	cands := c.importCandidates.Peek()
	selected := make([]domain.Machine, 0, len(cands))
	for _, cand := range cands {
		if cand.Selected.Peek() {
			selected = append(selected, cand.Machine)
		}
	}
	if len(selected) == 0 {
		c.importErr.Set(c.app.TPeek(i18n.KeyServersImportSelectOne))
		return
	}

	summary := c.linkImportedAuthDetailed(selected)

	n, err := c.app.ImportMachines(selected)
	if err != nil {
		c.importErr.Set(c.app.TfPeek(i18n.KeyServersImportFailed, err.Error()))
		return
	}
	c.importErr.Set("")
	c.importCandidates.Set([]importCandidate{})
	c.importText.Set("")
	c.importOpen.Set(false)

	switch {
	case len(summary.EncryptedFiles) > 0:
		c.app.ShowToast(
			c.app.TfPeek(i18n.KeyServersImportedEncryptedNote, n, strings.Join(summary.EncryptedFiles, ", ")),
			theme.ToneWarn,
		)
	case summary.Linked > 0:
		c.app.ShowToast(c.app.TfPeek(i18n.KeyServersImportedLinked, n, summary.Linked), theme.ToneOK)
	default:
		c.app.ShowToast(c.app.TfPeek(i18n.KeyServersImportedCount, n), theme.ToneOK)
	}
}

func candidateIdentityFiles(m domain.Machine) []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || strings.EqualFold(p, "none") {
			return
		}
		if _, dup := seen[p]; dup {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	if multi := m.Attachment[tssh.AttachmentKeyIdentityFiles]; multi != "" {
		for _, line := range strings.Split(multi, "\n") {
			add(line)
		}
	}
	add(m.Attachment[tssh.AttachmentKeyIdentityFile])
	return out
}

func inspectLocalSSHKeyFile(keyPath string) (status keyFileStatus, pemText string, pubKey string) {
	raw, err := readLocalSSHKeyFile(keyPath)
	if err != nil {
		return keyFileInvalid, "", ""
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return keyFileInvalid, "", ""
	}
	_, parseErr := xssh.ParseRawPrivateKey([]byte(trimmed))
	if parseErr != nil {
		var missing *xssh.PassphraseMissingError
		if errors.As(parseErr, &missing) {
			return keyFileEncrypted, "", ""
		}
		// Reject unreadable/unrecognized/corrupt key files instead of storing garbage PEM.
		return keyFileInvalid, "", ""
	}
	derived, err := tssh.PublicKeyFromPrivate(trimmed, "")
	if err != nil {
		return keyFileInvalid, "", ""
	}
	return keyFileValid, trimmed, strings.TrimSpace(derived)
}

// linkImportedAuth resolves openssh.identity_agent and desktop openssh.identity_files
// directives into deduplicated vault Identities, returning the count linked.
func (c *controller) linkImportedAuth(machines []domain.Machine) int {
	return c.linkImportedAuthDetailed(machines).Linked
}

func (c *controller) linkImportedAuthDetailed(machines []domain.Machine) importAuthSummary {
	var summary importAuthSummary
	if c.app == nil {
		return summary
	}
	agentBySock := make(map[string]uuid.UUID)
	keyByPub := make(map[string]uuid.UUID)
	keyByPath := make(map[string]uuid.UUID)
	seenEncrypted := make(map[string]struct{})
	seenRejected := make(map[string]struct{})

	for _, existing := range c.app.Identities.Peek() {
		if existing.UsesAgent {
			sock := ""
			if existing.AgentSocket != nil {
				sock = strings.TrimSpace(*existing.AgentSocket)
			}
			agentBySock[sock] = existing.ID
		}
		if pub := strings.TrimSpace(existing.PublicKey); pub != "" {
			keyByPub[pub] = existing.ID
		}
	}

	for i := range machines {
		m := &machines[i]
		if m.AssociatedIdentity != nil && *m.AssociatedIdentity != "" {
			continue
		}
		if m.SignsInWithoutCredentials() {
			continue
		}

		// 1. Prefer IdentityAgent if explicitly configured (and not "none").
		if rawAgent := strings.TrimSpace(m.Attachment[tssh.AttachmentKeyIdentityAgent]); rawAgent != "" && !strings.EqualFold(rawAgent, "none") {
			sock := rawAgent
			if strings.EqualFold(sock, "SSH_AUTH_SOCK") {
				sock = ""
			}
			id, ok := agentBySock[sock]
			if !ok {
				ident := domain.Identity{
					ID:       uuid.New(),
					Username: m.Username(),
				}
				sockCopy := sock
				ident.SetAgentSocket(&sockCopy)
				switch sock {
				case "":
					ident.SetName("System SSH Agent")
				case domain.OnePasswordAgentSocket:
					ident.SetName("1Password SSH Agent")
				default:
					ident.SetName("SSH Agent · " + filepath.Base(sock))
				}
				if err := c.app.SaveIdentity(ident); err == nil {
					id = ident.ID
					agentBySock[sock] = id
					ok = true
				}
			}
			if ok {
				sID := id.String()
				m.AssociatedIdentity = &sID
				summary.Linked++
				continue
			}
		}

		// 2. On desktop, iterate ALL candidate IdentityFile paths, rejecting unreadable/garbage
		// files and surfacing passphrase-encrypted keys cleanly without writing broken PEM.
		if !canLoadLocalSSHConfig() {
			continue
		}
		var hostEncrypted []string
		var hostRejected []string
		linkedHost := false
		for _, rawKeyFile := range candidateIdentityFiles(*m) {
			if id, ok := keyByPath[rawKeyFile]; ok {
				sID := id.String()
				m.AssociatedIdentity = &sID
				summary.Linked++
				linkedHost = true
				break
			}
			status, pemText, pubKey := inspectLocalSSHKeyFile(rawKeyFile)
			switch status {
			case keyFileEncrypted:
				hostEncrypted = append(hostEncrypted, filepath.Base(rawKeyFile))
				continue
			case keyFileInvalid:
				hostRejected = append(hostRejected, filepath.Base(rawKeyFile))
				continue
			}
			if pubKey != "" {
				if existingID, ok := keyByPub[pubKey]; ok {
					keyByPath[rawKeyFile] = existingID
					sID := existingID.String()
					m.AssociatedIdentity = &sID
					summary.Linked++
					linkedHost = true
					break
				}
			}
			ident := domain.Identity{
				ID:         uuid.New(),
				Username:   m.Username(),
				PrivateKey: pemText,
				PublicKey:  pubKey,
			}
			ident.SetName(filepath.Base(rawKeyFile))
			if err := c.app.SaveIdentity(ident); err == nil {
				keyByPath[rawKeyFile] = ident.ID
				if pubKey != "" {
					keyByPub[pubKey] = ident.ID
				}
				sID := ident.ID.String()
				m.AssociatedIdentity = &sID
				summary.Linked++
				linkedHost = true
				break
			}
		}
		if !linkedHost {
			for _, f := range hostEncrypted {
				if _, dup := seenEncrypted[f]; !dup {
					seenEncrypted[f] = struct{}{}
					summary.EncryptedFiles = append(summary.EncryptedFiles, f)
				}
			}
			for _, f := range hostRejected {
				if _, dup := seenRejected[f]; !dup {
					seenRejected[f] = struct{}{}
					summary.RejectedFiles = append(summary.RejectedFiles, f)
				}
			}
		}
	}
	return summary
}
