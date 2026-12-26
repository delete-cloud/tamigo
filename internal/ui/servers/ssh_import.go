package servers

import (
	"os"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type importCandidate struct {
	Machine                                domain.Machine
	Existing                               *domain.Machine
	Preview                                string
	Generation                             uint64
	Selected, Replace, TrustProxy, CopyKey *ui.Signal[bool]
	ConfirmWithoutInclude                  *ui.Signal[bool]
	Credential, Passphrase                 *ui.Signal[string]
	Options                                []theme.Option[string]
}

func (c *controller) clearImportPreview() {
	for _, cand := range c.importCandidates.Peek() {
		cand.Passphrase.Set("")
	}
	c.importCandidates.Set([]importCandidate{})
}

func (c *controller) openImport() {
	c.importErr.Set("")
	c.clearImportPreview()
	c.importOpen.Set(true)
}

func (c *controller) importDialog() {
	ui.Watch(c.importOpen.Get, func(open, _ bool) {
		if !open {
			c.clearImportPreview()
		}
	})
	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompactSize(winSize.Get())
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
				return theme.S6
			}),
			s.PaddingBottom(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Bottom
				}
				return theme.S6
			}),
			s.PaddingLeft(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Left
				}
				return theme.S6
			}),
			s.PaddingRight(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Right
				}
				return theme.S6
			}),
		)
		panel.Style(
			s.Width(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(680)
			}),
			s.Height(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(540)
			}),
			s.MaxHeight(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(540)
			}),
			s.MinHeight(func() float32 {
				if isCompact.Get() {
					return 0
				}
				return 540
			}),
			s.Background(theme.CSurfaceSolid),
			s.Radius(func() float32 {
				if isCompact.Get() {
					return 0
				}
				return theme.RadiusCard
			}),
			s.BorderWidth(0.5),
			s.BorderColor(theme.CHairlineSolid),
			s.Shadow(s.BoxShadow{Y: 16, Blur: 60, Color: s.RGBA(0, 0, 0, 0.22)}),
			s.Overflow(s.Clip),
		)

		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Shrink(0)).Children(func() {
				ui.Row().Style(
					s.Width(s.Fill),
					s.Height(theme.ToolbarBand),
					s.PaddingX(theme.S5),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Shrink(0),
				).Children(func() {
					ui.Text(func() string { return c.app.T(i18n.KeyServersImportTitle) }).Style(theme.FSheetTitle)
				})
				theme.Hairline(false)
			})

			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(theme.S5), s.Gap(theme.S4), s.When(theme.Compact, s.Padding(theme.S4), s.Gap(theme.S3))).Children(func() {
					ui.Text(func() string { return c.app.T("servers.parity.importLeadExact") }).Style(theme.FBody, s.TextColor(s.Palette.Text), s.Width(s.Fill))

					ui.Show(func() bool { return c.importErr.Get() != "" }, func() {
						ui.Row().Style(errorBannerStyle).Children(func() {
							theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
							ui.Text(c.importErr).Style(theme.FHelp, s.TextColor(theme.CDanger))
						})
					})

					ui.TextArea(c.importText).
						Placeholder("Host prod-web\n  HostName 203.0.113.10\n  User ubuntu\n  Port 22").
						Lines(3, 5).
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
							theme.SmallButton(func() string { return c.app.T("servers.parity.useDefaultConfig") }, theme.ButtonSecondary, c.loadLocalSSHConfig)
						}
						theme.SmallButton(func() string { return c.app.T("servers.parity.importPreview") }, theme.ButtonSecondary, c.parseImportPreview)
					})

					ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
						ui.Text(func() string { return c.app.T(i18n.KeyServersImportNote) }).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
						ui.Text(func() string { return c.app.T("servers.parity.importKnownHostsNote") }).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
					})

					ui.Show(func() bool { return len(c.importCandidates.Get()) > 0 }, func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3), s.PaddingTop(theme.S1)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
								ui.Text(func() string {
									cands := c.importCandidates.Get()
									selCount := 0
									for _, ic := range cands {
										if ic.Selected.Get() {
											selCount++
										}
									}
									return c.app.Tf(i18n.KeyServersImportParsedCount, len(cands), selCount)
								}).Style(theme.FBodyStrong, s.TextColor(s.Palette.Text))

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

							ui.For(c.importCandidates, func(ic importCandidate) *ui.Signal[bool] { return ic.Selected }, func(ic importCandidate) {
								cand := ic
								title := displayMachineName(cand.Machine)
								flag := theme.Flag(title)
								endpoint := formatEndpoint(cand.Machine, nil)
								theme.CardChrome(func() {
									ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2), s.When(theme.Compact, s.Direction(s.Vertical), s.Align(s.Start))).Children(func() {
										ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.Grow(1), s.MinWidth(0), s.When(theme.Compact, s.Grow(0), s.Width(s.Fill))).Children(func() {
											ui.Checkbox(cand.Selected, title)
											if flag != "" {
												ui.Text(flag).Style(s.FontSize(13), s.Shrink(0))
											}
										})
										ui.Text(func() string {
											if cand.Existing != nil {
												return c.app.T("servers.parity.importAlreadyExists")
											}
											return c.app.T(i18n.KeyCommonReady)
										}).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted), s.Shrink(0))
									})
									ui.Text(endpoint).Style(theme.FCode, s.TextColor(s.Palette.TextMuted))
									c.importCredentials(cand)
								}, s.Padding(theme.S3), s.Radius(theme.RadiusLG))
							})
						})
					})
				})
			})

			theme.Hairline(false)
			ui.Column().Style(s.Width(s.Fill), s.PaddingLeft(theme.S5), s.PaddingRight(theme.S5), s.PaddingBottom(theme.S4), s.Shrink(0)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(44), s.Align(s.Center), s.Gap(theme.S2), s.When(theme.Compact, s.Height(s.Auto), s.PaddingTop(theme.S2), s.Direction(s.Vertical), s.Align(s.Stretch))).Children(func() {
					ui.Text(func() string { return c.app.T(i18n.KeyServersImportFooterNote) }).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					ui.Box().Style(s.Grow(1), s.Height(1))
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.When(theme.Compact, s.Width(s.Fill))).Children(func() {
						theme.Button(func() string { return c.app.T(i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
							c.importOpen.Set(false)
						}).Style(s.When(theme.Compact, s.Grow(1)))
						theme.Button(func() string { return c.app.T(i18n.KeyServersImportSelected) }, theme.ButtonPrimary, c.commitImport).
							Style(s.When(theme.Compact, s.Grow(1)))
					})
				})
			})
		})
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
		c.clearImportPreview()
		return
	}
	c.importText.Set(string(rawBytes))

	c.populateImportCandidates(tssh.ParseSSHConfigFile(path))
}

func (c *controller) parseImportPreview() {
	raw := strings.TrimSpace(c.importText.Peek())
	if raw == "" {
		c.importErr.Set(c.app.TPeek(i18n.KeyServersImportEmpty))
		c.clearImportPreview()
		return
	}
	c.populateImportCandidates(tssh.ParseSSHConfig(strings.NewReader(raw)))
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

func (c *controller) importTextFor(en, zh string) string {
	if c.app.Locale.Peek() == i18n.LocaleZHCN {
		return zh
	}
	return en
}

func (c *controller) importCredentials(cand importCandidate) {
	tr := c.importTextFor
	if cand.ConfirmWithoutInclude != nil {
		ui.Checkbox(cand.ConfirmWithoutInclude, tr("Use only the pasted settings, without Include files", "仅使用粘贴的设置，不读取 Include 文件"))
	}
	if old := cand.Existing; old != nil {
		ui.Checkbox(cand.Replace, tr("Replace existing server", "替换原服务器"))
		ui.Text(func() string {
			if c.redaction.Get() != domain.RedactedNone {
				return redactedText + " · " + redactedText
			}
			return old.Name + " · " + formatEndpoint(*old, nil)
		}).Style(theme.FHelp)
	}
	if cmd := cand.Machine.ProxyCommand(); cmd != "" {
		ui.Text(cmd).Style(theme.FCode)
		ui.Checkbox(cand.TrustProxy, tr("Allow this command when connecting", "允许连接时执行此命令"))
		theme.HelpText(tr("Runs locally. Jump hosts use your local SSH config, keys and trust settings.", "此命令在本地执行。跳板机使用本地 SSH 配置、密钥和信任设置。"), false)
	}
	theme.Picker(cand.Credential, cand.Options).Style(s.Width(s.Fill))
	ui.Watch(cand.Credential.Get, func(next, old string) {
		if next != old {
			cand.CopyKey.Set(false)
			cand.Passphrase.Set("")
		}
	})
	ui.Show(func() bool { return strings.HasPrefix(cand.Credential.Get(), "file:") }, func() {
		ui.Text(func() string { return strings.TrimPrefix(cand.Credential.Get(), "file:") }).Style(theme.FCode)
		ui.Checkbox(cand.CopyKey, tr("Copy this private key and passphrase to the vault", "复制此私钥和口令到保险库"))
		theme.TextField(cand.Passphrase, tr("Passphrase if encrypted", "如已加密，请输入口令"), true).Password(true).Label(tr("Key passphrase", "私钥口令"))
	})
}

func (c *controller) populateImportCandidates(parsed []domain.Machine, parseErr error) {
	c.clearImportPreview()
	var warnings []string
	diagnostic, partial := parseErr.(*tssh.SSHConfigDiagnostics)
	if parseErr != nil {
		if !partial || len(parsed) == 0 {
			c.importErr.Set(c.app.TfPeek(i18n.KeyServersImportParseFailed, parseErr.Error()))
			return
		}
		warnings = append(warnings, diagnostic.Warnings...)
	}
	if len(parsed) == 0 {
		c.importErr.Set(c.app.TPeek(i18n.KeyServersImportNoHosts))
		return
	}
	generation := c.app.Vault().SyncGeneration()
	existing := c.app.Vault().Machines()
	// Reuse the editor's UUID-based, disambiguated labels for shared identities.
	shared := (&editorController{app: c.app}).sharedIdentityOptions()[1:]
	cands := make([]importCandidate, 0, len(parsed))
	for _, m := range parsed {
		old, ambiguous := existingImportServer(m, existing)
		if ambiguous {
			warnings = append(warnings, m.Name+c.importTextFor(" · Multiple servers match. Resolve the duplicate names first.", " · 匹配到多台服务器，请先处理重名记录。"))
			continue
		}
		choice := ""
		if old != nil {
			choice = "keep"
		}
		var confirmWithoutInclude *ui.Signal[bool]
		if partial && diagnostic.UnexpandedInclude {
			confirmWithoutInclude = ui.NewSignal(false)
		}
		cands = append(cands, importCandidate{
			ConfirmWithoutInclude: confirmWithoutInclude,
			Machine:               m, Existing: old, Preview: c.importText.Peek(), Generation: generation,
			Selected: ui.NewSignal(old == nil), Replace: ui.NewSignal(false), TrustProxy: ui.NewSignal(false),
			CopyKey: ui.NewSignal(false), Credential: ui.NewSignal(choice), Passphrase: ui.NewSignal(""),
			Options: c.importOptions(m, old != nil, shared),
		})
	}
	c.importErr.Set("")
	if len(warnings) > 0 {
		c.importErr.Set(c.importTextFor("Skipped hosts or rules", "已跳过以下主机或规则") + "\n" + strings.Join(warnings, "\n"))
	}
	c.importCandidates.Set(cands)
}

func (c *controller) commitImport() {
	cands := c.importCandidates.Peek()
	if len(cands) == 0 {
		c.importErr.Set(c.app.TPeek(i18n.KeyServersImportSelectOne))
		return
	}
	generation := cands[0].Generation
	if c.importText.Peek() != cands[0].Preview || generation != c.app.Vault().SyncGeneration() {
		c.importErr.Set(c.importTextFor("Config or vault changed. Preview again.", "配置或保险库已变更，请重新预览。"))
		return
	}
	batch := importBatch{known: c.app.RedactedIdentities()}
	var selected []domain.Machine
	linked := 0
	for _, cand := range cands {
		if !cand.Selected.Peek() {
			continue
		}
		if cand.ConfirmWithoutInclude != nil && !cand.ConfirmWithoutInclude.Peek() {
			c.importErr.Set(cand.Machine.Name + c.importTextFor(" · Include settings may be missing. Confirm the pasted settings or load the file.", " · Include 设置可能缺失，请确认使用粘贴的设置或加载原文件。"))
			return
		}
		m, err := batch.prepare(cand, c.importTextFor)
		if err != nil {
			c.importErr.Set(cand.Machine.Name + " · " + err.Error())
			return
		}
		if m.AssociatedIdentity != nil {
			linked++
		}
		selected = append(selected, m)
	}
	if len(selected) == 0 {
		c.importErr.Set(c.app.TPeek(i18n.KeyServersImportSelectOne))
		return
	}
	if err := c.app.CommitSSHImport(generation, selected, batch.created); err != nil {
		c.importErr.Set(c.app.TfPeek(i18n.KeyServersImportFailed, err.Error()))
		return
	}
	c.importErr.Set("")
	c.clearImportPreview()
	c.importText.Set("")
	c.importOpen.Set(false)
	if linked > 0 {
		c.app.ShowToast(c.app.TfPeek(i18n.KeyServersImportedLinked, len(selected), linked), theme.ToneOK)
	} else {
		c.app.ShowToast(c.app.TfPeek(i18n.KeyServersImportedCount, len(selected)), theme.ToneOK)
	}
}
