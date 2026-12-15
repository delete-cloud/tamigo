package servers

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	tssh "github.com/delete-cloud/tamio-mygo/internal/ssh"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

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
										return fmt.Sprintf("Parsed %d host(s) · %d selected", len(cands), selCount)
									}).Style(theme.FBodyStrong)

									ui.Row().Style(s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
										theme.SmallButton("Select All", theme.ButtonGhost, func() {
											for _, ic := range c.importCandidates.Peek() {
												ic.Selected.Set(true)
											}
										})
										theme.SmallButton("Deselect All", theme.ButtonGhost, func() {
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
												if cand.Exists {
													theme.Tag("Exists", "", theme.TagWarning)
												} else {
													theme.Tag("Ready", theme.IconCheck, theme.TagSuccess)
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
	raw, err := readLocalSSHConfig()
	if err != nil {
		c.importErr.Set(err.Error())
		return
	}
	c.importText.Set(raw)
	c.parseImportPreview()
}

func (c *controller) parseImportPreview() {
	raw := strings.TrimSpace(c.importText.Peek())
	if raw == "" {
		c.importErr.Set("SSH config text is empty")
		c.importCandidates.Set([]importCandidate{})
		return
	}
	parsed, err := tssh.ParseSSHConfig(strings.NewReader(raw))
	if err != nil {
		c.importErr.Set("Parse failed: " + err.Error())
		c.importCandidates.Set([]importCandidate{})
		return
	}
	if len(parsed) == 0 {
		c.importErr.Set("No concrete Host entries found in SSH config")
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
		cands[i] = importCandidate{
			Machine:  m,
			Selected: ui.NewSignal(!exists),
			Exists:   exists,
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
		c.importErr.Set("Select at least one host to import")
		return
	}

	linkedAuth := c.linkImportedAuth(selected)

	n, err := c.app.ImportMachines(selected)
	if err != nil {
		c.importErr.Set("Import failed: " + err.Error())
		return
	}
	c.importErr.Set("")
	c.importCandidates.Set([]importCandidate{})
	c.importText.Set("")
	c.importOpen.Set(false)
	if linkedAuth > 0 {
		c.app.ShowToast(fmt.Sprintf("Imported %d server(s) (%d linked to SSH keys/agents)", n, linkedAuth), theme.ToneOK)
	} else {
		c.app.ShowToast(fmt.Sprintf("Imported %d server(s)", n), theme.ToneOK)
	}
}

// linkImportedAuth resolves openssh.identity_agent and desktop openssh.identity_file
// directives into deduplicated vault Identities so imported hosts can dial cleanly.
func (c *controller) linkImportedAuth(machines []domain.Machine) int {
	if c.app == nil {
		return 0
	}
	agentBySock := make(map[string]uuid.UUID)
	keyByPub := make(map[string]uuid.UUID)
	keyByPath := make(map[string]uuid.UUID)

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

	linked := 0
	for i := range machines {
		m := &machines[i]
		if m.AssociatedIdentity != nil && *m.AssociatedIdentity != "" {
			continue
		}
		if m.SignsInWithoutCredentials() {
			continue
		}

		// 1. Prefer IdentityAgent if explicitly configured (and not "none").
		if rawAgent := strings.TrimSpace(m.Attachment["openssh.identity_agent"]); rawAgent != "" && !strings.EqualFold(rawAgent, "none") {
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
				linked++
				continue
			}
		}

		// 2. On desktop, import readable IdentityFile private keys into deduplicated Identities.
		if rawKeyFile := strings.TrimSpace(m.Attachment["openssh.identity_file"]); rawKeyFile != "" && canLoadLocalSSHConfig() {
			if id, ok := keyByPath[rawKeyFile]; ok {
				sID := id.String()
				m.AssociatedIdentity = &sID
				linked++
				continue
			}
			pemText, err := readLocalSSHKeyFile(rawKeyFile)
			if err != nil || strings.TrimSpace(pemText) == "" {
				continue
			}
			pubKey := ""
			if derived, dErr := tssh.PublicKeyFromPrivate(pemText, ""); dErr == nil {
				pubKey = strings.TrimSpace(derived)
			} else if pubRaw, pErr := readLocalSSHKeyFile(rawKeyFile + ".pub"); pErr == nil {
				pubKey = strings.TrimSpace(pubRaw)
			}
			if pubKey != "" {
				if existingID, ok := keyByPub[pubKey]; ok {
					keyByPath[rawKeyFile] = existingID
					sID := existingID.String()
					m.AssociatedIdentity = &sID
					linked++
					continue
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
				linked++
			}
		}
	}
	return linked
}
