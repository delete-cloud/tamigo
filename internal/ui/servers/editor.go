package servers

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type credMode string

const (
	credIdentity credMode = "identity"
	credPassword credMode = "password"
	credAgent    credMode = "agent"
	credNone     credMode = "none"
)

type agentChoice string

const (
	agentPrivate   agentChoice = "private"
	agentSystem    agentChoice = "system"
	agent1Password agentChoice = "1password"
)

type editorSnapshot struct {
	address          string
	label            string
	group            string
	tags             string
	username         string
	port             string
	cred             credMode
	identityID       string
	agent            agentChoice
	proxyCommand     string
	sftpStartDir     string
	snippetID        string
	shellIntegration bool
	comment          string
}

type editorController struct {
	app *state.AppState

	editingID         *ui.Signal[uuid.UUID]
	address           *ui.Signal[string]
	label             *ui.Signal[string]
	group             *ui.Signal[string]
	tags              *ui.Signal[string]
	username          *ui.Signal[string]
	port              *ui.Signal[string]
	cred              *ui.Signal[credMode]
	identityID        *ui.Signal[string]
	passwordInput     *ui.Signal[string] // STRICTLY WRITE-ONLY: never pre-populated from vault
	hasStoredPassword *ui.Signal[bool]
	showPassword      *ui.Signal[bool]
	agent             *ui.Signal[agentChoice]
	privateAgent      *ui.Signal[uuid.UUID]
	proxyCommand      *ui.Signal[string]
	sftpStartDir      *ui.Signal[string]
	snippetID         *ui.Signal[string]
	shellIntegration  *ui.Signal[bool]
	comment           *ui.Signal[string]
	lastBanner        *ui.Signal[string]
	showsAdvanced     *ui.Signal[bool]
	editorErr         *ui.Signal[string]
	confirmDiscard    *ui.Signal[bool]
	connecting        *ui.Signal[bool]
	cancel            context.CancelFunc
	post              func(func())

	existingPrivateID *uuid.UUID
	loadedMachine     domain.Machine
	credentialCurrent func() bool
	initial           editorSnapshot
	allowClose        bool
}

func newEditorController(app *state.AppState) *editorController {
	return &editorController{
		app:               app,
		post:              func(fn func()) { fn() }, // EditorHost binds the UI dispatcher.
		editingID:         ui.NewSignal(uuid.Nil),
		address:           ui.NewSignal(""),
		label:             ui.NewSignal(""),
		group:             ui.NewSignal(""),
		tags:              ui.NewSignal(""),
		username:          ui.NewSignal(domain.DefaultSSHUsername),
		port:              ui.NewSignal("22"),
		cred:              ui.NewSignal(credIdentity),
		identityID:        ui.NewSignal(""),
		passwordInput:     ui.NewSignal(""),
		hasStoredPassword: ui.NewSignal(false),
		showPassword:      ui.NewSignal(false),
		agent:             ui.NewSignal(agentSystem),
		privateAgent:      ui.NewSignal(uuid.Nil),
		proxyCommand:      ui.NewSignal(""),
		sftpStartDir:      ui.NewSignal(""),
		snippetID:         ui.NewSignal(""),
		shellIntegration:  ui.NewSignal(false),
		comment:           ui.NewSignal(""),
		lastBanner:        ui.NewSignal(""),
		showsAdvanced:     ui.NewSignal(false),
		editorErr:         ui.NewSignal(""),
		confirmDiscard:    ui.NewSignal(false),
		connecting:        ui.NewSignal(false),
	}
}

func (e *editorController) captureSnapshot() editorSnapshot {
	return editorSnapshot{
		address:          e.address.Peek(),
		label:            e.label.Peek(),
		group:            e.group.Peek(),
		tags:             e.tags.Peek(),
		username:         e.username.Peek(),
		port:             e.port.Peek(),
		cred:             e.cred.Peek(),
		identityID:       e.identityID.Peek(),
		agent:            e.agent.Peek(),
		proxyCommand:     e.proxyCommand.Peek(),
		sftpStartDir:     e.sftpStartDir.Peek(),
		snippetID:        e.snippetID.Peek(),
		shellIntegration: e.shellIntegration.Peek(),
		comment:          e.comment.Peek(),
	}
}

func (e *editorController) isDirty() bool {
	if e.passwordInput.Peek() != "" {
		return true
	}
	return e.captureSnapshot() != e.initial
}

func (e *editorController) loadRequest(req *state.EditorRequest) {
	e.cancelConnect()
	e.allowClose = false
	e.confirmDiscard.Set(false)
	e.editorErr.Set("")
	e.passwordInput.Set("")
	e.hasStoredPassword.Set(false)
	e.showPassword.Set(false)
	e.existingPrivateID = nil
	e.loadedMachine = domain.Machine{}
	e.credentialCurrent = nil
	e.privateAgent.Set(uuid.Nil)

	if req == nil || req.MachineID == nil || *req.MachineID == uuid.Nil {
		e.editingID.Set(uuid.Nil)
		e.address.Set("")
		e.label.Set("")
		e.group.Set("")
		e.tags.Set("")
		e.username.Set(domain.DefaultSSHUsername)
		e.port.Set("22")
		e.cred.Set(credIdentity)
		// Default to first shared identity if one exists.
		firstIdent := ""
		for _, id := range e.app.Identities.Peek() {
			if !id.IsPrivate && !id.UsesAgent {
				firstIdent = id.ID.String()
				break
			}
		}
		e.identityID.Set(firstIdent)
		e.agent.Set(agentSystem)
		e.proxyCommand.Set("")
		e.sftpStartDir.Set("")
		e.snippetID.Set("")
		e.shellIntegration.Set(false)
		e.comment.Set("")
		e.lastBanner.Set("")
		e.showsAdvanced.Set(false)
		e.initial = e.captureSnapshot()
		return
	}

	m, ok := e.app.MachineByID(*req.MachineID)
	if !ok {
		e.editingID.Set(*req.MachineID)
		e.address.Set("")
		e.label.Set("")
		e.initial = e.captureSnapshot()
		return
	}

	e.loadedMachine = m.SyncContent()
	e.editingID.Set(m.ID)
	e.address.Set(m.RemoteAddress)
	if m.Name == m.RemoteAddress {
		e.label.Set("")
	} else {
		e.label.Set(m.Name)
	}
	port := strings.TrimSpace(m.RemotePort)
	if port == "" {
		port = "22"
	}
	e.port.Set(port)
	user := strings.TrimSpace(m.Username())
	if user == "" {
		user = domain.DefaultSSHUsername
	}
	e.username.Set(user)
	e.group.Set(m.Group)
	e.tags.Set(strings.Join(m.Tags(), ", "))
	e.proxyCommand.Set(m.ProxyCommand())
	e.sftpStartDir.Set(m.FileTransferLoginPath())
	e.shellIntegration.Set(m.ShellIntegration())
	e.comment.Set(m.Comment)
	e.lastBanner.Set(strings.TrimSpace(m.LastBanner))

	if snID, hasSnip := m.StartupSnippet(); hasSnip {
		e.snippetID.Set(snID.String())
	} else {
		e.snippetID.Set("")
	}

	hasAdv := m.ProxyCommand() != "" ||
		!m.StartsInHomeFolder() ||
		m.ShellIntegration() ||
		strings.TrimSpace(m.Comment) != "" ||
		e.snippetID.Peek() != ""
	e.showsAdvanced.Set(hasAdv)

	// Resolve credentials without ever reading secret material into UI signals.
	e.identityID.Set("")
	e.agent.Set(agentSystem)
	if m.SignsInWithoutCredentials() {
		e.cred.Set(credNone)
	} else if aid, hasID, err := m.AssociatedIdentityID(); err == nil && hasID {
		if red, found := e.app.IdentityByID(aid); found {
			if red.IsPrivate {
				e.credentialCurrent = e.app.PrivateIdentityGuard(aid)
			}
			// Keep the matching preset ready if the user switches to Agent.
			if red.AgentSocket != nil && *red.AgentSocket == domain.OnePasswordAgentSocket {
				e.agent.Set(agent1Password)
			}
			// Keep shared identities (including agents) in the UUID-backed
			// picker. A socket preset cannot identify a particular saved agent.
			switch {
			case red.IsPrivate && red.UsesAgent:
				e.privateAgent.Set(red.ID)
				e.agent.Set(agentPrivate)
				e.cred.Set(credAgent)
			case red.IsPrivate && red.HasPassword:
				e.cred.Set(credPassword)
				e.hasStoredPassword.Set(true)
				cp := red.ID
				e.existingPrivateID = &cp
			default:
				e.cred.Set(credIdentity)
				e.identityID.Set(red.ID.String())
			}
		} else {
			e.cred.Set(credIdentity)
		}
	} else {
		e.cred.Set(credIdentity)
	}

	e.initial = e.captureSnapshot()
}

func (e *editorController) requestClose() {
	e.cancelConnect()
	if e.isDirty() {
		e.confirmDiscard.Set(true)
		return
	}
	e.forceClose()
}

func (e *editorController) forceClose() {
	e.cancelConnect()
	e.passwordInput.Set("")
	e.showPassword.Set(false)
	e.confirmDiscard.Set(false)
	e.editorErr.Set("")
	e.allowClose = true
	e.credentialCurrent = nil
	e.app.CloseServerEditor()
}

func (e *editorController) text(en, zh string) string {
	if e.app.Locale.Peek() == i18n.LocaleZHCN {
		return zh
	}
	return en
}

func (e *editorController) cancelConnect() {
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
		e.connecting.Set(false)
	}
}

func (e *editorController) save(connectAfter bool) {
	if e.connecting.Peek() || e.allowClose {
		return
	}
	draft, err := e.app.NewServerDraft(e.editingID.Peek())
	if err != nil {
		e.editorErr.Set(err.Error())
		return
	}
	if e.credentialCurrent != nil && !e.credentialCurrent() {
		e.editorErr.Set(e.text("Stored credentials changed. Reopen the editor.", "保存的凭据已变更，请重新打开编辑器。"))
		return
	}
	m := &draft.Machine
	if e.editingID.Peek() != uuid.Nil && !reflect.DeepEqual(e.loadedMachine, m.SyncContent()) {
		e.editorErr.Set(e.text("This server changed. Reopen the editor.", "服务器配置已更改，请重新打开编辑器。"))
		return
	}

	addr := strings.TrimSpace(e.address.Peek())
	lbl := strings.TrimSpace(e.label.Peek())
	if lbl == "" {
		lbl = addr
	}
	m.Name = lbl
	m.RemoteAddress = addr
	port := strings.TrimSpace(e.port.Peek())
	if port == "" {
		port = "22"
	}
	m.RemotePort = port
	m.Group = strings.TrimSpace(e.group.Peek())
	m.Comment = strings.TrimSpace(e.comment.Peek())
	user := strings.TrimSpace(e.username.Peek())
	if user == "" {
		user = domain.DefaultSSHUsername
	}
	m.SetUsername(user)
	m.SetProxyCommand(e.proxyCommand.Peek())
	m.SetFileTransferLoginPath(strings.TrimSpace(e.sftpStartDir.Peek()))
	m.SetShellIntegration(e.shellIntegration.Peek())
	m.SetTags(strings.Split(e.tags.Peek(), ","))

	if rawSnip := strings.TrimSpace(e.snippetID.Peek()); rawSnip != "" {
		if snUUID, err := uuid.Parse(rawSnip); err == nil {
			m.SetStartupSnippet(&snUUID)
		} else {
			m.SetStartupSnippet(nil)
		}
	} else {
		m.SetStartupSnippet(nil)
	}

	previous, _, _ := m.AssociatedIdentityID()
	m.AssociatedIdentity = nil
	if err := m.Validate(); err != nil {
		e.editorErr.Set(err.Error())
		return
	}

	var selected uuid.UUID
	m.SetSignsInWithoutCredentials(e.cred.Peek() == credNone)
	switch e.cred.Peek() {
	case credAgent:
		if e.agent.Peek() == agentPrivate {
			selected = e.privateAgent.Peek()
			old, ok := e.app.IdentityByID(selected)
			if selected == uuid.Nil || selected != previous || !ok || !old.IsPrivate || !old.UsesAgent {
				e.editorErr.Set(e.text("Stored credentials changed. Reopen the editor.", "保存的凭据已变更，请重新打开编辑器。"))
				return
			}
			break
		}
		sock := ""
		if e.agent.Peek() == agent1Password {
			sock = domain.OnePasswordAgentSocket
		}
		selected, draft.PendingIdentity = e.agentIdentity(sock)
	case credPassword:
		if pw := e.passwordInput.Peek(); pw != "" {
			ident := domain.Identity{ID: uuid.New()}
			if e.existingPrivateID != nil {
				stored, err := e.app.Vault().Identity(*e.existingPrivateID)
				if err != nil || !stored.IsPrivate() {
					e.editorErr.Set(e.text("Stored credentials changed. Reopen the editor.", "保存的凭据已变更，请重新打开编辑器。"))
					return
				}
				ident = stored
			}
			ident.Password = pw
			ident.PrivateKey = ""
			ident.PublicKey = ""
			ident.SetAgentSocket(nil)
			ident.SetPrivate(true)
			ident.AuthenticAutomatically = false
			draft.PendingIdentity = &ident
			selected = ident.ID
		} else if e.existingPrivateID != nil {
			selected = *e.existingPrivateID
		} else {
			e.editorErr.Set(e.text("Enter a password or choose another sign-in method", "请输入密码或选择其他登录方式"))
			return
		}
	case credIdentity:
		selected, _ = uuid.Parse(strings.TrimSpace(e.identityID.Peek()))
		if connectAfter && selected == uuid.Nil {
			e.editorErr.Set(e.text("Choose an identity or another sign-in method", "请选择身份或其他登录方式"))
			return
		}
	}
	if selected != uuid.Nil {
		if draft.PendingIdentity == nil {
			stored, ok := e.app.IdentityByID(selected)
			if !ok || stored.IsPrivate && selected != previous {
				e.editorErr.Set(e.text("Stored credentials changed. Reopen the editor.", "保存的凭据已变更，请重新打开编辑器。"))
				return
			}
		}
		id := selected.String()
		m.AssociatedIdentity = &id
	}
	if !connectAfter {
		e.persist(draft, false)
		return
	}
	e.connect(draft)
}

func (e *editorController) connect(draft *state.ServerDraft) {
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	e.connecting.Set(true)
	e.confirmDiscard.Set(false)
	e.editorErr.Set("")
	snapshot, pw := e.captureSnapshot(), e.passwordInput.Peek()
	target := e.app.EditorTarget.Peek()
	post := e.post
	go func() {
		err := e.app.VerifyServerDraft(ctx, draft)
		if ctx.Err() != nil {
			return
		}
		post(func() {
			if ctx.Err() != nil {
				return
			}
			e.cancelConnect()
			if e.app.EditorTarget.Peek() != target {
				return
			}
			if e.captureSnapshot() != snapshot || e.passwordInput.Peek() != pw {
				e.editorErr.Set(e.text("Settings changed. Connect again to verify them.", "设置已更改，请重新连接以验证。"))
				return
			}
			if err != nil {
				// Transport and proxy errors may contain sensitive input.
				switch {
				case errors.Is(err, tssh.ErrHostKeyMismatch):
					e.editorErr.Set(e.text("Host key changed. Verify the server fingerprint before reconnecting.", "主机密钥已更改，请核对服务器指纹后再连接。"))
				case errors.Is(err, context.DeadlineExceeded):
					e.editorErr.Set(e.text("Connection timed out. Nothing was saved.", "连接超时，未保存更改。"))
				default:
					e.editorErr.Set(e.text("Connection failed. Check the address and credentials.", "连接失败，请检查地址和凭据。"))
				}
				return
			}
			e.persist(draft, true)
		})
	}()
}

func (e *editorController) persist(draft *state.ServerDraft, connectAfter bool) {
	if err := e.app.SaveServerDraft(draft); err != nil {
		if errors.Is(err, store.ErrVaultGenerationMismatch) {
			e.editorErr.Set(e.text("The vault changed. Review your settings and retry.", "保险库已更改，请检查设置后重试。"))
		} else {
			e.editorErr.Set(err.Error())
		}
		return
	}
	e.forceClose()
	e.app.ShowToast(e.text("Saved server ", "已保存服务器 ")+displayMachineName(draft.Machine), theme.ToneOK)
	if connectAfter {
		e.app.OpenTerminalSnapshot(draft.Machine, "", false)
	}
}

func (e *editorController) agentIdentity(socket string) (uuid.UUID, *domain.Identity) {
	// An explicit identity keeps its pin. A socket preset alone must
	// never implicitly select another server's private or pinned key.
	var first uuid.UUID
	for _, existing := range e.app.Identities.Peek() {
		if existing.IsPrivate || existing.AgentSocket == nil || *existing.AgentSocket != socket {
			continue
		}
		if existing.ID.String() == e.identityID.Peek() {
			return existing.ID, nil
		}
		if first == uuid.Nil && existing.PublicKey == "" {
			first = existing.ID
		}
	}
	if first != uuid.Nil {
		return first, nil
	}
	ident := domain.Identity{
		ID:       uuid.New(),
		Username: strings.TrimSpace(e.username.Peek()),
	}
	sockCopy := socket
	ident.SetAgentSocket(&sockCopy)
	if socket == domain.OnePasswordAgentSocket {
		ident.SetName("1Password SSH Agent")
	} else {
		ident.SetName("System SSH Agent")
	}
	return ident.ID, &ident
}

// EditorHost renders Tamigo's global ServerEditorDialog modal over a dimmed scrim
// whenever app.EditorTarget is non-nil. Mount once at the app shell root.
func EditorHost(app *state.AppState) ui.Element {
	if app == nil {
		return ui.Box().Style(s.Size(0, 0))
	}
	ec := newEditorController(app)
	ec.post = ui.Current().Post
	ui.OnCleanup(ec.cancelConnect)
	openSig := ui.NewSignal(false)
	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompactSize(winSize.Get())
	})

	// Sync AppState.EditorTarget -> DialogBase open signal.
	ui.Watch(app.EditorTarget.Get, func(req, _ *state.EditorRequest) {
		if req != nil {
			ec.loadRequest(req)
			openSig.Set(true)
		} else {
			ec.cancelConnect()
			ec.passwordInput.Set("")
			ec.showPassword.Set(false)
			openSig.Set(false)
		}
	})

	// Sync DialogBase dismiss (Esc / backdrop click) -> discard check or CloseServerEditor.
	ui.Watch(openSig.Get, func(open, _ bool) {
		if !open && app.EditorTarget.Peek() != nil {
			ec.cancelConnect()
			if ec.isDirty() && !ec.allowClose {
				ec.confirmDiscard.Set(true)
				openSig.Set(true)
				return
			}
			ec.allowClose = false
			ec.passwordInput.Set("")
			app.CloseServerEditor()
		}
	})

	return ui.Box().Style(s.Size(0, 0)).Children(func() {
		ui.DialogBase(openSig, func(backdrop, panel ui.Element) {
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
					return s.Px(theme.EditorWidth)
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
					return s.Px(740)
				}),
				s.MinHeight(func() float32 {
					if isCompact.Get() {
						return 0
					}
					return 520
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

			ec.dialogBody()
		})
	})
}

func (e *editorController) dialogBody() {
	existingGroups := ui.NewMemoFunc(func() []string {
		seen := make(map[string]struct{})
		for _, m := range e.app.Machines.Get() {
			if g := strings.TrimSpace(m.Group); g != "" {
				seen[g] = struct{}{}
			}
		}
		out := make([]string, 0, len(seen))
		for g := range seen {
			out = append(out, g)
		}
		slices.Sort(out)
		return out
	}, slices.Equal)

	// Header (52pt height, 18pt bold SheetTitle + circular close button)
	loc := e.app.Locale.Peek()
	ui.Row().Style(
		s.Width(s.Fill),
		s.Height(theme.ToolbarBand),
		s.PaddingX(theme.S5), s.When(theme.Compact, s.PaddingLeft(theme.S4), s.PaddingRight(theme.S1)),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Shrink(0),
	).Children(func() {
		ui.Text(func() string {
			if e.editingID.Get() == uuid.Nil {
				return e.app.T(i18n.KeyServersNewServer)
			}
			return e.app.T(i18n.KeyServersEditServer)
		}).Style(theme.FSheetTitle)
		theme.IconButton(theme.IconX, "", theme.ButtonGhost, theme.ButtonRegular, e.requestClose).
			Label(func() string { return e.app.T(i18n.KeyCommonClose) }).
			Tooltip(func() string { return e.app.T("servers.parity.closeEscTooltip") })
	})

	theme.Hairline(false)

	// Optional unsaved-changes discard confirmation strip
	ui.Show(e.confirmDiscard, func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.PaddingX(theme.S5),
			s.PaddingY(theme.S2),
			s.Background(theme.CDangerFill),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(theme.S2), s.Wrap(true),
		).Children(func() {
			ui.Text(func() string { return e.app.T(i18n.KeyServersDiscardPrompt) }).Style(theme.FBodyStrong, s.TextColor(theme.CDanger))
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
				theme.SmallButton(func() string { return e.app.T(i18n.KeyServersKeepEditing) }, theme.ButtonSecondary, func() {
					e.confirmDiscard.Set(false)
				})
				theme.SmallButton(func() string { return e.app.T(i18n.KeyServersDiscard) }, theme.ButtonDanger, e.forceClose)
			})
		})
		theme.Hairline(false)
	})

	// Scrollable form body
	ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(theme.S5), s.Gap(theme.S5), s.When(theme.Compact, s.Padding(theme.S4))).Children(func() {
			// Error banner
			ui.Show(func() bool { return e.editorErr.Get() != "" }, func() {
				ui.Row().Style(errorBannerStyle).Children(func() {
					theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
					ui.Text(e.editorErr).Style(theme.FHelp, s.TextColor(theme.CDanger))
				})
			})

			// Hero Address input (38pt height, 14pt monospace, sunken, radius 10)
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.TextInput(e.address).
					Placeholder(e.text("IP or hostname", "IP 或主机名")).
					Keyboard(ui.KeyboardURL).
					Capitalize(ui.CapitalizeNone).
					Autocorrect(false).
					OnSubmit(func() { e.save(true) }).
					Label("Address").
					Style(
						s.Width(s.Fill),
						s.Height(38),
						s.PaddingX(theme.S3),
						s.Radius(theme.RadiusLG),
						s.Background(theme.CSurfaceSunken),
						s.BorderWidth(0),
						s.Font("monospace"),
						s.FontSize(14),
						s.TextColor(s.Palette.Text),
						s.PlaceholderColor(s.Palette.TextMuted),
						s.When(theme.Compact, s.Height(48), s.FontSize(16)),
					)
			})

			// General Section
			editorSection(e.app.TLoc(loc, i18n.KeyServersSecGeneral), func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
					editorRow(e.app.TLoc(loc, i18n.KeyServersLabel), func() {
						theme.TextField(e.label, "prod-web-01", false).Label("Server label")
					})
					editorRow(e.app.TLoc(loc, i18n.KeyCommonGroup), func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
							theme.TextField(e.group, e.app.TLoc(loc, i18n.KeyCommonNone), false).Label("Server group").Style(s.Grow(1))
							ui.Show(func() bool { return len(existingGroups.Get()) > 0 }, func() {
								ui.ButtonBase().Style(
									s.Width(theme.ControlHeight),
									s.Height(theme.ControlHeight),
									s.Radius(theme.RadiusPill),
									s.Background(theme.CFill7),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Shrink(0),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(theme.CFill11)),
								).Tooltip("Choose an existing group").Label("Existing Groups").Menu(func(m *ui.Menu) {
									for _, g := range existingGroups.Peek() {
										grp := g
										m.Item(grp).OnClick(func() { e.group.Set(grp) })
									}
								}).Children(func() {
									theme.Icon(theme.IconChevronDown, 13, s.Palette.TextMuted)
								})
							})
						})
					})
					editorRow(e.app.TLoc(loc, i18n.KeyServersTags), func() {
						theme.TextField(e.tags, "prod, tokyo", false).Label("Server tags")
					})
				})
			})

			// SSH Section
			editorSection(e.app.TLoc(loc, i18n.KeyServersSecSSH), func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
					editorRow(e.app.TLoc(loc, i18n.KeyServersUsername), func() {
						theme.TextField(e.username, domain.DefaultSSHUsername, true).Label("SSH username")
					})
					editorRow(e.app.TLoc(loc, i18n.KeyServersPort), func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
							theme.TextField(e.port, "22", true).Keyboard(ui.KeyboardNumber).Label("SSH port").Style(s.Width(80), s.Shrink(0))
							ui.Show(func() bool { return !isValidPortString(e.port.Get()) }, func() {
								ui.Text("1–65535").Style(theme.FHelp, s.TextColor(theme.CDanger))
							})
						})
					})
				})
			})

			// Credentials Section
			editorSection(e.app.TLoc(loc, i18n.KeyServersSecCredentials), func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
					ui.DynamicOn(e.app.Locale.Get, func(segLoc i18n.Locale) {
						editorRow(e.app.TLoc(segLoc, i18n.KeyServersSignInWith), func() {
							theme.Segmented(e.cred, []theme.Option[credMode]{
								{Value: credIdentity, Label: e.app.TLoc(segLoc, "servers.parity.sshKey")},
								{Value: credPassword, Label: e.app.TLoc(segLoc, i18n.KeyServersCredPassword)},
								{Value: credAgent, Label: e.app.TLoc(segLoc, i18n.KeyServersCredAgent)},
								{Value: credNone, Label: e.app.TLoc(segLoc, i18n.KeyServersCredNone)},
							}, true)
						})
					})

					ui.DynamicOn(e.cred.Get, func(mode credMode) {
						switch mode {
						case credNone:
							editorNote(func() {
								ui.Text(func() string { return e.app.Tf("servers.parity.noneNote", e.trimmedUsername()) }).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
							})
						case credPassword:
							editorRow(e.app.TLoc(loc, i18n.KeyServersCredPassword), func() {
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
									theme.TextField(e.passwordInput, textFor(loc, "Required", "必填"), true).
										Password(func() bool { return !e.showPassword.Get() }).
										Label("Server password").
										Style(s.Grow(1))
									ui.DynamicOn(e.showPassword.Get, func(shown bool) {
										icon := theme.IconEye
										helpKey := i18n.Key("servers.parity.showPassword")
										if shown {
											icon = theme.IconEyeOff
											helpKey = "servers.parity.hidePassword"
										}
										theme.IconButton(icon, "", theme.ButtonGhost, theme.ButtonRegular, func() {
											e.showPassword.Set(!e.showPassword.Peek())
										}).Label(func() string { return e.app.T(helpKey) }).Tooltip(func() string { return e.app.T(helpKey) }).Style(s.Shrink(0))
									})
								})
							})
							editorNote(func() {
								ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S1)).Children(func() {
									ui.Show(e.hasStoredPassword, func() {
										ui.Text(func() string { return e.app.T("servers.parity.passwordStoredKeep") }).Style(theme.FHelp, s.TextColor(theme.CSuccess))
									})
									ui.Text(func() string { return e.app.T("servers.parity.passwordNote") }).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted))
								})
							})
						case credAgent:
							editorRow("SSH Agent", func() {
								ui.DynamicOn(e.privateAgent.Get, func(id uuid.UUID) {
									opts := []theme.Option[agentChoice]{
										{Value: agentSystem, Label: "System agent (SSH_AUTH_SOCK)", Icon: theme.IconShieldCheck},
										{Value: agent1Password, Label: "1Password SSH Agent", Icon: theme.IconKeyRound},
									}
									if id != uuid.Nil {
										opts = append(opts, theme.Option[agentChoice]{Value: agentPrivate, Label: e.text("Private agent for this server", "此服务器的专用 Agent"), Icon: theme.IconShieldCheck})
									}
									theme.Picker(e.agent, opts).Style(s.Width(s.Fill))
								})
							})
							editorNote(func() {
								ui.Text(func() string {
									return textFor(e.app.Locale.Get(), "Authenticates via your local SSH agent. Private keys never enter Tamigo.", "通过本机 SSH Agent 认证，私钥不会进入 Tamigo。")
								}).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
							})
						default: // credIdentity
							ui.DynamicOn(e.identitiesDigest, func(_ string) {
								editorRow(e.app.TLoc(loc, "servers.parity.keyLabel"), func() {
									theme.Picker(e.identityID, e.sharedIdentityOptions()).Style(s.Width(s.Fill))
								})
							})
							editorNote(func() {
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
									ui.Row().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
										ui.Text(func() string {
											raw := e.identityID.Get()
											for _, id := range e.app.Identities.Get() {
												if !id.IsPrivate && id.ID.String() == raw {
													if id.UsesAgent {
														return e.app.Tf("servers.parity.keyNoteAgent", e.trimmedUsername())
													}
													return e.app.Tf("servers.parity.keyNoteIdentity", e.trimmedUsername())
												}
											}
											return e.app.Tf("servers.parity.keyNoteIdentity", e.trimmedUsername())
										}).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted))
									})
									ui.Show(func() bool { return e.selectedPublicKey() != "" }, func() {
										theme.SmallButton(func() string { return e.app.T("servers.copy_public_key") }, theme.ButtonSecondary, func() {
											if pub := e.selectedPublicKeyPeek(); pub != "" {
												ui.Current().WriteClipboardThen(pub, func(err error) {
													if err != nil {
														e.app.ShowToast(e.text("Copy failed: ", "复制失败：")+err.Error(), theme.ToneDanger)
														return
													}
													e.app.ShowToast(e.text("Copied public key", "已复制公钥"), theme.ToneOK)
												})
											}
										})
									})
								})
							})
						}
					})
				})
			})

			// Advanced Disclosure Section
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
				ui.ButtonBase().Style(
					s.Width(s.Fill),
					s.Direction(s.Horizontal),
					s.Align(s.Center),
					s.Gap(6),
					s.PaddingY(2),
					s.Cursor(s.CursorPointer),
				).OnClick(func() {
					e.showsAdvanced.Set(!e.showsAdvanced.Peek())
				}).Children(func() {
					ui.Show(e.showsAdvanced, func() {
						theme.Icon(theme.IconChevronDown, 11, s.Palette.TextMuted)
					}, func() {
						theme.Icon(theme.IconChevronRight, 11, s.Palette.TextMuted)
					})
					ui.Text(func() string { return e.app.T(i18n.KeyServersSecAdvanced) }).Style(theme.FBody, s.TextColor(s.Palette.Text))
				})

				ui.Show(e.showsAdvanced, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
						editorRow(e.app.TLoc(loc, "servers.parity.sftpStartFolder"), func() {
							theme.TextField(e.sftpStartDir, "Home folder", true).Label("SFTP Start Directory")
						})
						ui.DynamicOn(e.snippetsDigest, func(_ string) {
							editorRow(e.app.TLoc(loc, i18n.KeyServersStartupSnippet), func() {
								theme.Picker(e.snippetID, e.snippetOptions()).Style(s.Width(s.Fill))
							})
						})
						editorRow(e.app.TLoc(loc, i18n.KeyCommonComment), func() {
							theme.TextField(e.comment, textFor(loc, "Optional", "可选"), false).Label("Server comment")
						})
						editorRow(e.app.TLoc(loc, i18n.KeyServersProxyCommand), func() {
							theme.TextField(e.proxyCommand, "cloudflared access ssh --hostname %h", true).Label("ProxyCommand")
						})
						editorNote(func() {
							ui.Text(func() string {
								return textFor(e.app.Locale.Get(),
									"The connection goes through this command instead of directly to the address. %h is the address and %p the port. Leave empty to connect directly.",
									"连接会经由此命令，而不是直接连到地址。%h 表示地址，%p 表示端口。留空则直接连接。")
							}).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
						})
						editorRow(e.app.TLoc(loc, i18n.KeyServersShellIntegration), func() {
							ui.Switch(e.shellIntegration, "").Style(s.Shrink(0))
						})
						editorNote(func() {
							ui.Text(func() string {
								return textFor(e.app.Locale.Get(),
									"Files follows the terminal's folder. Each new terminal types a line that has bash, zsh or fish tell Tamigo its folder at every prompt; nothing is changed on the server.",
									"“文件”会跟随终端所在的文件夹。每个新终端都会输入一行命令，让 bash、zsh 或 fish 在每次显示提示符时告诉 Tamigo 当前文件夹；服务器上不会有任何改动。")
							}).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
						})
						ui.Show(func() bool { return e.editingID.Get() != uuid.Nil }, func() {
							editorRow(e.app.TLoc(loc, i18n.KeyServersLastBanner), func() {
								ui.Row().Style(s.Width(s.Fill), s.Padding(theme.S3), s.Radius(theme.RadiusLG), s.Background(theme.CSurfaceSunken)).Children(func() {
									ui.Text(func() string {
										if b := e.lastBanner.Get(); b != "" {
											return b
										}
										return e.app.T(i18n.KeyCommonNone)
									}).Style(theme.FCode, s.TextColor(s.Palette.TextMuted), s.MaxLines(4))
								})
							})
						})
					})
				})
			})
		})
	})

	// Sideways with the keyboard up, a phone has no height left for both the
	// field being typed in and the footer; it returns with the keyboard gone.
	ui.Show(func() bool { return !theme.ShortWindow() || !theme.KeyboardShown() }, e.dialogFooter)
}

// dialogFooter renders status + Save (secondary) + Connect (primary): 56pt in
// one line, or on phones the two buttons sharing the width under the status.
func (e *editorController) dialogFooter() {
	fillButton := s.When(theme.Compact, s.Grow(1))
	theme.Hairline(false)
	ui.Row().Style(
		s.Width(s.Fill),
		s.Height(56),
		s.PaddingX(theme.S5),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(theme.S2),
		s.Shrink(0),
		s.When(theme.Compact, s.Height(s.Auto), s.PaddingX(theme.S4), s.PaddingY(10), s.Direction(s.Vertical), s.Align(s.Start)),
		s.When(theme.ShortWindow, s.Direction(s.Horizontal), s.Align(s.Center), s.PaddingY(6)),
	).Children(func() {
		ui.Show(e.connecting, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
				ui.Spinner()
				ui.Text(func() string { return textFor(e.app.Locale.Get(), "Connecting…", "正在连接…") }).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted))
			})
			theme.Button(func() string { return e.app.T(i18n.KeyCommonCancel) }, theme.ButtonSecondary, e.cancelConnect)
		}, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Show(func() bool {
					return strings.TrimSpace(e.address.Get()) != "" && isValidPortString(e.port.Get())
				}, func() {
					theme.Icon(theme.IconCheck, 13, theme.CSuccess)
					ui.Text(func() string { return e.app.T(i18n.KeyCommonReady) }).Style(theme.FHelp, s.TextColor(theme.CSuccess))
				}, func() {
					ui.Text(func() string { return e.app.T(i18n.KeyServersEnterAddrToSave) }).Style(theme.FHelp)
				})
			})

			ui.Row().Style(
				s.Align(s.Center),
				s.Gap(theme.S2),
				s.When(theme.Compact, s.Width(s.Fill)),
				s.When(theme.ShortWindow, s.Width(300), s.Shrink(0)),
			).Children(func() {
				theme.Button(func() string { return e.app.T(i18n.KeyCommonSave) }, theme.ButtonSecondary, func() {
					e.save(false)
				}).Tooltip(func() string { return e.app.T("servers.parity.saveTooltip") }).Style(fillButton)
				theme.Button(func() string { return e.app.T(i18n.KeyCommonConnect) }, theme.ButtonPrimary, func() {
					e.save(true)
				}).Tooltip(func() string { return e.app.T("servers.parity.connectTooltip") }).Style(fillButton)
			})
		})
	})
}

func (e *editorController) identitiesDigest() string {
	var b strings.Builder
	b.WriteString(string(e.app.Locale.Get()))
	for _, id := range e.app.Identities.Get() {
		if id.IsPrivate {
			continue
		}
		b.WriteString(id.ID.String())
		b.WriteByte(':')
		title, subtitle := e.app.IdentityLabels(e.app.Locale.Peek(), id)
		fmt.Fprintf(&b, "%q:%q", title, subtitle)
		b.WriteByte(';')
	}
	return b.String()
}

func (e *editorController) snippetsDigest() string {
	var b strings.Builder
	for _, sn := range e.app.Snippets.Get() {
		b.WriteString(sn.ID.String())
		b.WriteByte(':')
		b.WriteString(sn.Name)
		b.WriteByte(';')
	}
	return b.String()
}

func (e *editorController) sharedIdentityOptions() []theme.Option[string] {
	all := e.app.Identities.Peek()
	opts := make([]theme.Option[string], 0, len(all)+1)
	opts = append(opts, theme.Option[string]{Value: "", Label: e.app.TPeek(i18n.KeyServersSelectIdentity)})
	counts := map[string]int{opts[0].Label: 1}
	shortIDs := make(map[string]int)
	for _, id := range all {
		if id.IsPrivate {
			continue
		}
		label, subtitle := e.app.IdentityLabels(e.app.Locale.Peek(), id)
		if subtitle != "" {
			label += " · " + subtitle
		}
		icon := theme.IconKeyRound
		if id.UsesAgent {
			icon = theme.IconShieldCheck
		} else if id.AuthKind == domain.IdentityAuthPassword {
			icon = theme.IconLock
		}
		counts[label]++
		value := id.ID.String()
		shortIDs[value[:8]]++
		opts = append(opts, theme.Option[string]{Value: value, Label: label, Icon: icon})
	}

	// Put the distinguishing part first so narrow menus don't truncate it.
	// Use the UUID, not the list position, so reordering keeps labels stable.
	for i := 1; i < len(opts); i++ {
		o := &opts[i]
		if counts[o.Label] < 2 {
			continue
		}
		tag := o.Value[:8]
		if shortIDs[tag] > 1 {
			tag = o.Value
		}
		candidate := "[" + tag + "] " + o.Label
		for counts[candidate] != 0 {
			candidate = "#" + candidate
		}
		o.Label = candidate
	}
	return opts
}

func (e *editorController) snippetOptions() []theme.Option[string] {
	all := e.app.Snippets.Peek()
	opts := make([]theme.Option[string], 0, len(all)+1)
	opts = append(opts, theme.Option[string]{Value: "", Label: "None"})
	for _, sn := range all {
		opts = append(opts, theme.Option[string]{Value: sn.ID.String(), Label: sn.Name, Icon: theme.IconCodeXML})
	}
	return opts
}

func (e *editorController) selectedPublicKey() string {
	raw := strings.TrimSpace(e.identityID.Get())
	if raw == "" {
		return ""
	}
	for _, id := range e.app.Identities.Get() {
		if id.ID.String() == raw {
			return strings.TrimSpace(id.PublicKey)
		}
	}
	return ""
}

func (e *editorController) selectedPublicKeyPeek() string {
	raw := strings.TrimSpace(e.identityID.Peek())
	if raw == "" {
		return ""
	}
	for _, id := range e.app.Identities.Peek() {
		if id.ID.String() == raw {
			return strings.TrimSpace(id.PublicKey)
		}
	}
	return ""
}

func (e *editorController) trimmedUsername() string {
	if u := strings.TrimSpace(e.username.Peek()); u != "" {
		return u
	}
	return domain.DefaultSSHUsername
}

func editorSection(title string, content func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
		theme.CapsLabel(title, s.Color{})
		content()
	})
}

func editorRow(label string, control func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.MinHeight(theme.ControlHeight),
		s.Align(s.Center),
		s.Gap(theme.S3), s.When(theme.Compact, s.Direction(s.Vertical), s.Align(s.Start), s.Gap(6), s.PaddingY(8)),
	).Children(func() {
		ui.Text(label).Style(
			theme.FBody,
			s.TextColor(s.Palette.TextMuted),
			s.Width(110),
			s.Shrink(0), s.When(theme.Compact, s.Width(s.Fill)),
		)
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.When(theme.Compact, s.Grow(0), s.Width(s.Fill))).Children(control)
	})
}

func editorNote(content func()) {
	ui.Row().Style(s.Width(s.Fill), s.PaddingLeft(122), s.Align(s.Start), s.When(theme.Compact, s.PaddingLeft(0))).Children(content)
}

func isValidPortString(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true // defaults to 22 on save
	}
	p, err := strconv.Atoi(trimmed)
	return err == nil && p >= 1 && p <= 65535
}
