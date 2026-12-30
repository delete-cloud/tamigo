package vault

import (
	"encoding/base64"
	"os"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func identParityField(label string, control func(), help ...string) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		theme.CapsLabel(label, theme.CInkTertiary)
		control()
		for _, h := range help {
			if h != "" {
				theme.HelpText(h, false)
			}
		}
	})
}

type identParityFormOpts struct {
	nameLabel, groupLabel, privAreaLabel, passLabel, commentLabel string
	storedAlg                                                     string
	allowsPassword                                                bool
	storedKey                                                     bool
	storedPass                                                    bool
	isCompact                                                     bool
	authOptions                                                   []theme.Option[identAuthMode]
	generateFn                                                    func()
	clearGenExtra                                                 func()
}

type identParityFormRefs struct {
	name, username, group, comment *ui.Signal[string]
	mode                           *ui.Signal[identAuthMode]
	password, privKey, pubKey      *ui.Signal[string]
	replacingKey, hasGenKey        *ui.Signal[bool]
	fileLoaded                     *ui.Signal[bool]
	agent                          *identityAgentEditor
	agentSource                    *ui.Signal[string]
	err                            *ui.Signal[string]
}

type identParityMetaKey struct {
	id                         uuid.UUID
	hasKey, hasPass, usesAgent bool
	kind                       domain.IdentityAuthKind
	alg, pub                   string
}

func (c *identitiesController) identParityFormFields(loc i18n.Locale, opts identParityFormOpts, refs identParityFormRefs) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
		nameControl := func() {
			theme.TextField(refs.name, c.app.TLoc(loc, "identities.parity.deploy_key"), false).Label(opts.nameLabel)
		}
		groupControl := func() {
			theme.TextField(refs.group, c.app.TLoc(loc, i18n.KeyCommonDefault), false).Label(opts.groupLabel)
		}
		if opts.isCompact {
			identParityField(c.app.TLoc(loc, i18n.KeyCommonName), nameControl)
			identParityField(c.app.TLoc(loc, i18n.KeyCommonGroup), groupControl)
			identParityField(c.app.TLoc(loc, i18n.KeyIdentitiesDefaultUser), func() {
				theme.TextField(refs.username, domain.DefaultSSHUsername, true).Label("Sheet Username")
			})
		} else {
			ui.Row().Style(s.Width(s.Fill), s.Gap(16), s.Align(s.Start)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					identParityField(c.app.TLoc(loc, i18n.KeyCommonName), nameControl)
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					identParityField(c.app.TLoc(loc, i18n.KeyCommonGroup), groupControl)
				})
			})
		}

		identParityField(c.app.TLoc(loc, i18n.KeyIdentitiesAuth), func() {
			theme.Segmented(refs.mode, opts.authOptions, true)
		})

		// Loaded-key seal lives alongside the draft signals (not inside DynamicOn)
		// so switching auth modes or compact/locale rebuilds never unseal a loaded PEM.
		loadedSeal := refs.fileLoaded
		if loadedSeal == nil {
			loadedSeal = ui.NewSignal(false)
		}
		ui.DynamicOn(refs.mode.Get, func(m identAuthMode) {
			switch m {
			case identModeKey:
				clearGen := func() {
					refs.hasGenKey.Set(false)
					loadedSeal.Set(false)
					if opts.clearGenExtra != nil {
						opts.clearGenExtra()
					}
				}
				applyClear := func() {
					c.bumpKeyFileGen(refs.privKey)
					c.bumpKeyFileGen(refs.pubKey)
					refs.privKey.Set("")
					refs.pubKey.Set("")
					refs.password.Set("")
					refs.hasGenKey.Set(false)
					loadedSeal.Set(false)
					if opts.clearGenExtra != nil {
						opts.clearGenExtra()
					}
					refs.replacingKey.Set(true)
				}
				onReplace := func() {
					if !opts.storedKey {
						applyClear()
						return
					}
					c.confirm.Set(&theme.Confirm{
						Title:     c.app.TPeek("identities.parity.replace_title"),
						Message:   c.app.TPeek("identities.parity.replace_message"),
						Cancel:    c.app.TPeek(i18n.KeyCommonCancel),
						Action:    c.app.TPeek("identities.parity.replace_action"),
						OnConfirm: applyClear,
					})
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
					identParityField(c.app.TLoc(loc, "identities.parity.private_key"), func() {
						showSealed := func() bool {
							return (opts.storedKey && !refs.replacingKey.Get() && strings.TrimSpace(refs.privKey.Get()) == "") || refs.hasGenKey.Get() || loadedSeal.Get()
						}
						ui.Show(showSealed, func() {
							ui.Row().Style(
								s.Width(s.Fill), s.Height(40), s.Radius(theme.RadiusLG),
								s.Background(theme.CFill6), s.PaddingX(theme.S3), s.Align(s.Center), s.Justify(s.SpaceBetween),
							).Children(func() {
								ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
									theme.Icon(theme.IconLock, 12, theme.CInkTertiary)
									ui.Text("••••••").Style(theme.FCode, s.TextColor(theme.CInkTertiary))
									ui.Text(func() string {
										if refs.hasGenKey.Get() {
											return "Ed25519"
										}
										if loadedSeal.Get() {
											return identParityLoadedKeyLabel(loc, c.app, opts.storedAlg, refs.pubKey.Get(), refs.privKey.Get())
										}
										return identParitySealedLabel(loc, c.app, opts.storedAlg, false)
									}).Style(theme.FBody)
								})
								theme.SmallButton(c.app.TLoc(loc, i18n.KeyIdentitiesReplace), theme.ButtonSecondary, onReplace)
							})
						}, func() {
							ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
								ui.TextArea(refs.privKey).
									Placeholder(c.app.TLoc(loc, i18n.KeyIdentitiesPrivKeyPlaceholder)).
									Capitalize(ui.CapitalizeNone).
									Autocorrect(false).
									Label(opts.privAreaLabel).
									Style(
										s.Width(s.Fill), s.Height(110), s.Font("monospace"), s.FontSize(theme.FontCode),
										s.Radius(theme.RadiusLG), s.Background(theme.CFill6), s.BorderWidth(0.5), s.BorderColor(theme.CFill8),
									)
								ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
									theme.ButtonWith(c.app.TLoc(loc, "identities.parity.load_from_file"), theme.IconFolderOpen, theme.ButtonSecondary, theme.ButtonSmall, func() {
										c.loadKeyFileInto(refs.privKey, refs.pubKey, refs.password, refs.err, clearGen, func() { loadedSeal.Set(true) })
									})
									theme.ButtonWith(c.app.TLoc(loc, i18n.KeyIdentitiesGenKeyBtn), theme.IconSparkles, theme.ButtonSecondary, theme.ButtonSmall, func() {
										c.bumpKeyFileGen(refs.privKey)
										loadedSeal.Set(false)
										if opts.generateFn != nil {
											opts.generateFn()
										}
									})
								})
							})
						})
					}, c.app.TLoc(loc, "identities.parity.private_key_help"))

					identParityField(c.app.TLoc(loc, "identities.parity.public_key"), func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
							ui.TextArea(refs.pubKey).
								Placeholder("").
								Label("Public Key").
								Style(
									s.Width(s.Fill), s.Height(54), s.Font("monospace"), s.FontSize(theme.FontCode),
									s.Radius(theme.RadiusLG), s.Background(theme.CFill6), s.BorderWidth(0.5), s.BorderColor(theme.CFill8),
								)
							ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
								theme.ButtonWith(c.app.TLoc(loc, "identities.parity.load_from_file"), theme.IconFolderOpen, theme.ButtonSecondary, theme.ButtonSmall, func() {
									identParityLoadPublicKeyFile(c, refs.pubKey, refs.err)
								})
								ui.Show(func() bool { return strings.TrimSpace(refs.pubKey.Get()) != "" }, func() {
									theme.CopyAction(c.app.TLoc(loc, "identities.parity.copy"), refs.pubKey.Peek, c.reportPublicCopy)
								})
							})
						})
					}, c.app.TLoc(loc, "identities.parity.public_key_help"))

					identParityField(c.app.TLoc(loc, "identities.parity.passphrase"), func() {
						ph := c.app.TLoc(loc, "common.none")
						if opts.storedPass {
							ph = c.app.TLoc(loc, i18n.KeyIdentitiesPassphrasePlaceholder)
						}
						theme.TextField(refs.password, ph, true).Password(true).Label(opts.passLabel)
					})
				})
			case identModeSSHAgent, identMode1Password:
				ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
					agentSrcOpts := []theme.Option[string]{
						{Value: "system", Label: c.app.TLoc(loc, "identities.parity.system_agent")},
						{Value: "1password", Label: "1Password"},
						{Value: "custom", Label: c.app.TLoc(loc, "identities.parity.other_socket")},
					}
					identParityField(c.app.TLoc(loc, "identities.parity.agent"), func() {
						theme.Picker(refs.agentSource, agentSrcOpts).Style(s.Width(s.Fill))
					})
					c.agentFields(loc, m, refs.agent)
				})
			case identModePassword:
				identParityField(c.app.TLoc(loc, i18n.KeyIdentitiesAuthPassword), func() {
					ph := c.app.TLoc(loc, "identities.parity.required")
					if opts.storedPass {
						ph = c.app.TLoc(loc, i18n.KeyIdentitiesPassphrasePlaceholder)
					}
					theme.TextField(refs.password, ph, true).Password(true).Label(opts.passLabel)
				})
			}
		})

		identParityField(c.app.TLoc(loc, i18n.KeyCommonComment), func() {
			theme.TextField(refs.comment, c.app.TLoc(loc, "terminal.optional"), false).Label(opts.commentLabel)
		})

		ui.Dynamic(func() {
			kept := (opts.storedKey && !refs.replacingKey.Get() && strings.TrimSpace(refs.privKey.Get()) == "") || refs.hasGenKey.Get()
			msg, show, _ := identParityEvalProblem(loc, c.app, refs.mode.Get(), refs.privKey.Get(), kept, refs.password.Get(), opts.storedPass)
			if show && msg != "" {
				theme.HelpText(msg, true)
			}
		})
		ui.Show(func() bool { return refs.err.Get() != "" }, func() {
			theme.HelpText(refs.err, true)
		})
	})
}

// identParityBindAgentSource keeps the Agent source picker and auth mode in sync.
// NewWatch runs apply immediately on creation; only override mode when mode is already
// an agent mode so initial mount and loadDetail/openCreate syncs never clobber key/password mode.
func identParityBindAgentSource(src *ui.Signal[string], mode *ui.Signal[identAuthMode], a *identityAgentEditor) {
	ui.Watch(src.Get, func(v, _ string) {
		inAgent := mode.Peek() == identModeSSHAgent || mode.Peek() == identMode1Password
		switch v {
		case "1password":
			if inAgent && mode.Peek() != identMode1Password {
				mode.Set(identMode1Password)
			}
			if a.custom.Peek() {
				a.custom.Set(false)
			}
		case "custom":
			if inAgent && mode.Peek() != identModeSSHAgent {
				mode.Set(identModeSSHAgent)
			}
			if !a.custom.Peek() {
				a.custom.Set(true)
			}
		default: // "system"
			if inAgent && mode.Peek() != identModeSSHAgent {
				mode.Set(identModeSSHAgent)
			}
			if a.custom.Peek() {
				a.custom.Set(false)
			}
		}
	})
	ui.Watch(mode.Get, func(m, _ identAuthMode) {
		s := src.Peek()
		if m == identMode1Password && s != "1password" {
			src.Set("1password")
		}
		if m == identModeSSHAgent && s == "1password" {
			src.Set("system")
		}
	})
}

func identParityRowLabels(loc i18n.Locale, app *state.AppState, red domain.RedactedIdentity) (title, subtitle string) {
	title = red.DisplayName
	if strings.TrimSpace(title) == "" {
		title = red.Name
	}
	var kind string
	switch {
	case red.UsesAgent:
		if red.AgentName == "1Password" ||
			(red.AgentSocket != nil && *red.AgentSocket == domain.OnePasswordAgentSocket) {
			kind = "1Password"
		} else {
			kind = app.TLoc(loc, "identities.parity.ssh_agent")
		}
	case red.KeyAlgorithm != "":
		kind = strings.ToUpper(red.KeyAlgorithm)
	case red.HasPrivateKey:
		kind = app.TLoc(loc, "identities.parity.ssh_key")
	default:
		kind = app.TLoc(loc, i18n.KeyIdentitiesAuthPassword)
	}
	if red.Comment != "" {
		subtitle = kind + " · " + red.Comment
	} else {
		subtitle = kind
	}
	return title, subtitle
}

func identParityRowIcon(red domain.RedactedIdentity) theme.IconName {
	if red.UsesAgent {
		return theme.IconKeySquare
	}
	return theme.IconKeyRound
}

func identParitySealedLabel(loc i18n.Locale, app *state.AppState, storedAlg string, hasGenKey bool) string {
	if hasGenKey {
		return "Ed25519"
	}
	alg := strings.ToLower(strings.TrimSpace(storedAlg))
	switch alg {
	case "ed25519":
		return "Ed25519"
	case "":
		return app.TLoc(loc, "identities.parity.private_key")
	default:
		return strings.ToUpper(alg)
	}
}

func identParityLoadedKeyLabel(loc i18n.Locale, app *state.AppState, fallbackAlg, pubKey, privKey string) string {
	switch alg := identParityDraftKeyAlg(pubKey, privKey); alg {
	case "ed25519":
		return "Ed25519"
	case "":
		return identParitySealedLabel(loc, app, fallbackAlg, false)
	default:
		return strings.ToUpper(alg)
	}
}

// Mirrors native RDIdentity.keyAlgorithm (RDIdentity.swift:186-200): public key
// markers, private key markers, then key type bytes inside base64 OpenSSH body.
func identParityDraftKeyAlg(pubKey, privKey string) string {
	markers := []struct{ mark, name string }{
		{"ssh-ed25519", "ed25519"},
		{"ecdsa-sha2", "ecdsa"},
		{"ssh-rsa", "rsa"},
		{"BEGIN RSA", "rsa"},
		{"BEGIN EC", "ecdsa"},
	}
	match := func(s string) string {
		for _, m := range markers {
			if strings.Contains(s, m.mark) {
				return m.name
			}
		}
		return ""
	}
	if alg := match(pubKey); alg != "" {
		return alg
	}
	if alg := match(privKey); alg != "" {
		return alg
	}
	var b strings.Builder
	for _, line := range strings.Split(privKey, "\n") {
		if !strings.HasPrefix(line, "-----") {
			b.WriteString(strings.TrimSpace(line))
		}
	}
	if raw, err := base64.StdEncoding.DecodeString(b.String()); err == nil {
		return match(string(raw))
	}
	return ""
}

func identParityAuthOptions(loc i18n.Locale, app *state.AppState, allowsPassword bool) []theme.Option[identAuthMode] {
	opts := []theme.Option[identAuthMode]{
		{Value: identModeKey, Label: app.TLoc(loc, "identities.parity.ssh_key")},
		{Value: identModeSSHAgent, Label: app.TLoc(loc, "identities.parity.ssh_agent")},
	}
	if allowsPassword {
		opts = append(opts, theme.Option[identAuthMode]{Value: identModePassword, Label: app.TLoc(loc, i18n.KeyIdentitiesAuthPassword)})
	}
	return opts
}

func identParityCompactAuthOptions(loc i18n.Locale, app *state.AppState) []theme.Option[identAuthMode] {
	return []theme.Option[identAuthMode]{
		{Value: identModeKey, Label: app.TLoc(loc, "identities.parity.ssh_key")},
		{Value: identModeSSHAgent, Label: app.TLoc(loc, "identities.parity.ssh_agent")},
		{Value: identMode1Password, Label: "1Password"},
		{Value: identModePassword, Label: app.TLoc(loc, i18n.KeyIdentitiesAuthPassword)},
	}
}

func identParityKeyProblem(loc i18n.Locale, app *state.AppState, rawPriv string, hasKeptOrGenerated bool) (string, bool, bool) {
	t := strings.TrimSpace(rawPriv)
	if t == "" {
		if hasKeptOrGenerated {
			return "", false, true
		}
		return app.TLoc(loc, "identities.parity.err_key_empty"), false, false
	}
	if strings.Contains(t, "PRIVATE KEY") {
		return "", false, true
	}
	if strings.HasPrefix(t, "ssh-") || strings.HasPrefix(t, "ecdsa-") {
		return app.TLoc(loc, "identities.parity.err_public_key"), true, false
	}
	return app.TLoc(loc, "identities.parity.err_bad_key"), true, false
}

func identParityEvalProblem(loc i18n.Locale, app *state.AppState, mode identAuthMode, privText string, hasKeptOrGenerated bool, pwText string, hasStoredPassword bool) (string, bool, bool) {
	switch mode {
	case identModeKey:
		return identParityKeyProblem(loc, app, privText, hasKeptOrGenerated)
	case identModeSSHAgent, identMode1Password:
		return "", false, true
	case identModePassword:
		if strings.TrimSpace(pwText) != "" || hasStoredPassword {
			return "", false, true
		}
		return app.TLoc(loc, "identities.parity.err_password"), true, false
	default:
		return "", false, true
	}
}

func identParityDetailValid(c *identitiesController, red domain.RedactedIdentity, peek bool) bool {
	m := identParitySigVal(c.detailMode, peek)
	priv := identParitySigVal(c.detailPrivKey, peek)
	kept := (red.HasPrivateKey && !identParitySigVal(c.detailReplacingKey, peek) && strings.TrimSpace(priv) == "") || identParitySigVal(c.detailHasGenKey, peek)
	if m == identModeSSHAgent && identParitySigVal(c.detailAgent.custom, peek) && strings.TrimSpace(identParitySigVal(c.detailAgent.path, peek)) == "" {
		return false
	}
	_, _, valid := identParityEvalProblem(c.app.Locale.Peek(), c.app, m, priv, kept, identParitySigVal(c.detailPassword, peek), red.HasPassword)
	return valid
}

func identParitySigVal[T comparable](s *ui.Signal[T], peek bool) T {
	if peek {
		return s.Peek()
	}
	return s.Get()
}

func identParityDetailDirty(c *identitiesController, red domain.RedactedIdentity, peek bool) bool {
	if identParitySigVal(c.detailName, peek) != red.Name ||
		identParitySigVal(c.detailGroup, peek) != red.Group ||
		identParitySigVal(c.detailComment, peek) != red.Comment {
		return true
	}
	m := identParitySigVal(c.detailMode, peek)
	if m != authModeFromRedacted(red) {
		return true
	}
	if identParitySigVal(c.detailPassword, peek) != "" || strings.TrimSpace(identParitySigVal(c.detailPrivKey, peek)) != "" {
		return true
	}
	if identParitySigVal(c.detailReplacingKey, peek) != (!red.HasPrivateKey) || identParitySigVal(c.detailHasGenKey, peek) {
		return true
	}
	if m == identModeKey {
		return identParitySigVal(c.detailPublicKey, peek) != c.detailBaselinePub
	}
	if identParitySigVal(c.detailAgent.selected, peek) != red.PublicKey {
		return true
	}
	wantSock := ""
	if m == identMode1Password {
		wantSock = domain.OnePasswordAgentSocket
	} else if identParitySigVal(c.detailAgent.custom, peek) {
		wantSock = strings.TrimSpace(identParitySigVal(c.detailAgent.path, peek))
	}
	origSock := ""
	if red.AgentSocket != nil {
		origSock = *red.AgentSocket
	}
	return wantSock != origSock
}

func identParityUsageText(loc i18n.Locale, app *state.AppState, users []string) string {
	if len(users) == 0 {
		return app.TLoc(loc, i18n.KeyIdentitiesUnused)
	}
	n := len(users)
	if n > 4 {
		n = 4
	}
	out := app.TfLoc(loc, "identities.parity.used_by", strings.Join(users[:n], ", "))
	if len(users) > 4 {
		out += " " + app.TfLoc(loc, "identities.parity.and_more", len(users)-4)
	}
	return out
}

func identParitySheetFrame(title string, isCompact func() bool, content, footer func()) ui.Element {
	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.CSurfaceSolid)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(52), s.Shrink(0), s.PaddingX(theme.S5), s.Align(s.Center)).Children(func() {
			ui.Text(title).Style(s.FontSize(theme.FontSheetTitle), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		})
		theme.Hairline(false)
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Gap(14), s.PaddingTop(theme.S4), s.PaddingBottom(theme.S4),
				s.PaddingLeft(func() float32 {
					if isCompact() {
						return theme.S4
					}
					return theme.S5
				}),
				s.PaddingRight(func() float32 {
					if isCompact() {
						return theme.S4
					}
					return theme.S5
				}),
			).Children(content)
		})
		theme.Hairline(false)
		ui.Row().Style(
			s.Width(s.Fill), s.MinHeight(44), s.Shrink(0), s.PaddingX(theme.S5), s.PaddingY(theme.S2),
			s.Align(s.Center), s.Justify(s.End), s.Gap(theme.S2), s.Wrap(true),
		).Children(footer)
	})
}

func identParityLoadPublicKeyFile(c *identitiesController, pubSig, errSig *ui.Signal[string]) {
	// Bind public-key imports to the draft generation too so a late read cannot
	// write into another identity or a sheet that was closed and reopened.
	gen := c.bumpKeyFileGen(pubSig)
	uiCtx := ui.Current()
	app := c.app
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: app.TPeek("identities.parity.load_from_file")})
		if err != nil || len(paths) == 0 || uiCtx == nil {
			return
		}
		raw, rErr := os.ReadFile(paths[0])
		if rErr != nil {
			msg := "Read key file failed: " + rErr.Error()
			uiCtx.Post(identParityPubKeyFileResult(c, pubSig, errSig, gen, "", msg))
			return
		}
		uiCtx.Post(identParityPubKeyFileResult(c, pubSig, errSig, gen, strings.TrimSpace(string(raw)), ""))
	}()
}

func identParityPubKeyFileResult(c *identitiesController, pubSig, errSig *ui.Signal[string], gen uint64, txt, errMsg string) func() {
	return func() {
		if !c.keyFileGenCurrent(pubSig, gen) {
			return
		}
		if errMsg != "" {
			errSig.Set(errMsg)
			return
		}
		pubSig.Set(txt)
		errSig.Set("")
	}
}

func (c *identitiesController) reportPublicCopy(err error) {
	if err != nil {
		c.app.ShowToast(err.Error(), theme.ToneDanger)
		return
	}
	c.app.ShowToast(c.app.TPeek(i18n.KeyIdentitiesCopiedPubKey), theme.ToneOK)
}
