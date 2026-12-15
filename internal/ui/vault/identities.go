package vault

import (
	"encoding/pem"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	tssh "github.com/delete-cloud/tamio-mygo/internal/ssh"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	xssh "golang.org/x/crypto/ssh"
)

type identAuthMode string

const (
	identModeKey       identAuthMode = "key"
	identModeSSHAgent  identAuthMode = "agent"
	identMode1Password identAuthMode = "1password"
	identModePassword  identAuthMode = "password"
)

type identityGroupBucket struct {
	Name       string
	Identities []domain.RedactedIdentity
}

type identitiesController struct {
	app        *state.AppState
	query      *ui.Signal[string]
	selectedID *ui.Signal[uuid.UUID]

	// Inline detail editor signals (desktop right pane).
	detailID           *ui.Signal[uuid.UUID]
	detailName         *ui.Signal[string]
	detailUsername     *ui.Signal[string]
	detailGroup        *ui.Signal[string]
	detailComment      *ui.Signal[string]
	detailMode         *ui.Signal[identAuthMode]
	detailPassword     *ui.Signal[string] // STRICT WRITE-ONLY
	detailPrivKey      *ui.Signal[string] // STRICT WRITE-ONLY
	detailPublicKey    *ui.Signal[string]
	detailReplacingKey *ui.Signal[bool]
	detailHasGenKey    *ui.Signal[bool]
	detailErr          *ui.Signal[string]
	// detailGenPrivKey stays completely outside the UI tree so PEM material is NEVER rendered.
	detailGenPrivKey string

	// Add / Edit Identity Sheet signals.
	editorOpen *ui.Signal[bool]
	editingID  *ui.Signal[uuid.UUID]
	name       *ui.Signal[string]
	username   *ui.Signal[string]
	group      *ui.Signal[string]
	comment    *ui.Signal[string]
	authMode   *ui.Signal[identAuthMode]
	// Write-only secret inputs — NEVER pre-populated from vault and cleared immediately after Save.
	passwordInput       *ui.Signal[string]
	privateKeyInput     *ui.Signal[string]
	publicKeyView       *ui.Signal[string]
	hasGeneratedKey     *ui.Signal[bool]
	generatedPrivateKey string
	editorErr           *ui.Signal[string]

	// Dedicated Generate Ed25519 Key Sheet signals.
	keygenOpen       *ui.Signal[bool]
	keygenName       *ui.Signal[string]
	keygenComment    *ui.Signal[string]
	keygenGroup      *ui.Signal[string]
	keygenPassphrase *ui.Signal[string] // STRICT WRITE-ONLY
	keygenPublicKey  *ui.Signal[string]
	keygenHasKey     *ui.Signal[bool]
	keygenErr        *ui.Signal[string]
	// keygenPrivatePEM stays completely outside the UI tree so PEM material is NEVER rendered.
	keygenPrivatePEM        string
	keygenAppliedPassphrase string
}

func newIdentitiesController(app *state.AppState) *identitiesController {
	return &identitiesController{
		app:                app,
		query:              ui.NewSignal(""),
		selectedID:         ui.NewSignal(uuid.Nil),
		detailID:           ui.NewSignal(uuid.Nil),
		detailName:         ui.NewSignal(""),
		detailUsername:     ui.NewSignal(domain.DefaultSSHUsername),
		detailGroup:        ui.NewSignal(""),
		detailComment:      ui.NewSignal(""),
		detailMode:         ui.NewSignal(identModeKey),
		detailPassword:     ui.NewSignal(""),
		detailPrivKey:      ui.NewSignal(""),
		detailPublicKey:    ui.NewSignal(""),
		detailReplacingKey: ui.NewSignal(false),
		detailHasGenKey:    ui.NewSignal(false),
		detailErr:          ui.NewSignal(""),
		editorOpen:         ui.NewSignal(false),
		editingID:          ui.NewSignal(uuid.Nil),
		name:               ui.NewSignal(""),
		username:           ui.NewSignal(domain.DefaultSSHUsername),
		group:              ui.NewSignal(""),
		comment:            ui.NewSignal(""),
		authMode:           ui.NewSignal(identModeKey),
		passwordInput:      ui.NewSignal(""),
		privateKeyInput:    ui.NewSignal(""),
		publicKeyView:      ui.NewSignal(""),
		hasGeneratedKey:    ui.NewSignal(false),
		editorErr:          ui.NewSignal(""),
		keygenOpen:         ui.NewSignal(false),
		keygenName:         ui.NewSignal("Ed25519 Key"),
		keygenComment:      ui.NewSignal("ops@tamigo"),
		keygenGroup:        ui.NewSignal(""),
		keygenPassphrase:   ui.NewSignal(""),
		keygenPublicKey:    ui.NewSignal(""),
		keygenHasKey:       ui.NewSignal(false),
		keygenErr:          ui.NewSignal(""),
	}
}

func authModeFromRedacted(red domain.RedactedIdentity) identAuthMode {
	switch red.AuthKind {
	case domain.IdentityAuthAgent:
		if red.AgentName == "1Password" {
			return identMode1Password
		}
		return identModeSSHAgent
	case domain.IdentityAuthPassword:
		return identModePassword
	default:
		return identModeKey
	}
}

func (c *identitiesController) loadDetail(red domain.RedactedIdentity) {
	c.detailID.Set(red.ID)
	c.detailName.Set(red.Name)
	c.detailUsername.Set(red.Username)
	c.detailGroup.Set(red.Group)
	c.detailComment.Set(red.Comment)
	c.detailMode.Set(authModeFromRedacted(red))
	// STRICT WRITE-ONLY INVARIANT: never populate Password or PrivateKey into UI signals.
	c.detailPassword.Set("")
	c.detailPrivKey.Set("")
	c.detailPublicKey.Set(red.PublicKey)
	c.detailReplacingKey.Set(!red.HasPrivateKey)
	c.detailHasGenKey.Set(false)
	c.detailGenPrivKey = ""
	c.detailErr.Set("")
}

func (c *identitiesController) saveDetail() {
	id := c.detailID.Peek()
	if id == uuid.Nil {
		return
	}
	err := c.persistIdentity(
		id,
		c.detailName.Peek(),
		c.detailUsername.Peek(),
		c.detailGroup.Peek(),
		c.detailComment.Peek(),
		c.detailMode.Peek(),
		c.detailPassword.Peek(),
		c.detailPrivKey.Peek(),
		c.detailGenPrivKey,
		c.detailPublicKey.Peek(),
	)
	if err != nil {
		c.detailErr.Set(err.Error())
		return
	}
	// Scrub write-only buffers immediately after persisting to encrypted vault.
	c.detailPassword.Set("")
	c.detailPrivKey.Set("")
	c.detailGenPrivKey = ""
	c.detailHasGenKey.Set(false)
	c.detailReplacingKey.Set(false)
	c.detailErr.Set("")
	if updated, ok := c.app.IdentityByID(id); ok {
		c.detailPublicKey.Set(updated.PublicKey)
	}
}

func (c *identitiesController) generateDetailEd25519() {
	comment := strings.TrimSpace(c.detailName.Peek())
	if comment == "" {
		comment = "tamigo"
	}
	privPEM, pubAuth, err := c.app.GenerateEd25519Key(comment)
	if err != nil {
		c.detailErr.Set("Ed25519 keygen failed: " + err.Error())
		return
	}
	c.detailGenPrivKey = privPEM
	c.detailPrivKey.Set("")
	c.detailPublicKey.Set(strings.TrimSpace(pubAuth))
	c.detailHasGenKey.Set(true)
	c.detailMode.Set(identModeKey)
	c.detailErr.Set("")
	c.app.ShowToast("Generated new Ed25519 key pair (private key write-only)", theme.ToneOK)
}

func (c *identitiesController) openCreate() {
	c.keygenOpen.Set(false)
	c.editingID.Set(uuid.Nil)
	c.name.Set("")
	c.username.Set(domain.DefaultSSHUsername)
	c.group.Set("")
	c.comment.Set("")
	c.authMode.Set(identModeKey)
	c.passwordInput.Set("")
	c.privateKeyInput.Set("")
	c.publicKeyView.Set("")
	c.hasGeneratedKey.Set(false)
	c.generatedPrivateKey = ""
	c.editorErr.Set("")
	c.editorOpen.Set(true)
}

func (c *identitiesController) openEdit(red domain.RedactedIdentity) {
	c.keygenOpen.Set(false)
	c.editingID.Set(red.ID)
	c.name.Set(red.Name)
	c.username.Set(red.Username)
	c.group.Set(red.Group)
	c.comment.Set(red.Comment)
	c.authMode.Set(authModeFromRedacted(red))
	// STRICT WRITE-ONLY INVARIANT: never populate Password or PrivateKey into edit fields.
	c.passwordInput.Set("")
	c.privateKeyInput.Set("")
	c.publicKeyView.Set(red.PublicKey)
	c.hasGeneratedKey.Set(false)
	c.generatedPrivateKey = ""
	c.editorErr.Set("")
	c.editorOpen.Set(true)
}

func (c *identitiesController) generateEd25519InEditor() {
	comment := strings.TrimSpace(c.name.Peek())
	if comment == "" {
		comment = strings.TrimSpace(c.username.Peek())
	}
	if comment == "" {
		comment = "tamigo"
	}
	privPEM, pubAuth, err := c.app.GenerateEd25519Key(comment)
	if err != nil {
		c.editorErr.Set("Ed25519 keygen failed: " + err.Error())
		return
	}
	c.generatedPrivateKey = privPEM
	c.privateKeyInput.Set("")
	c.publicKeyView.Set(strings.TrimSpace(pubAuth))
	c.hasGeneratedKey.Set(true)
	c.authMode.Set(identModeKey)
	c.editorErr.Set("")
	c.app.ShowToast("Generated new Ed25519 key pair (private key write-only)", theme.ToneOK)
}

func (c *identitiesController) saveEditor() {
	id := c.editingID.Peek()
	if id == uuid.Nil {
		id = uuid.New()
	}
	err := c.persistIdentity(
		id,
		c.name.Peek(),
		c.username.Peek(),
		c.group.Peek(),
		c.comment.Peek(),
		c.authMode.Peek(),
		c.passwordInput.Peek(),
		c.privateKeyInput.Peek(),
		c.generatedPrivateKey,
		c.publicKeyView.Peek(),
	)
	if err != nil {
		c.editorErr.Set(err.Error())
		return
	}

	// Scrub write-only buffers immediately after persisting to encrypted vault.
	c.passwordInput.Set("")
	c.privateKeyInput.Set("")
	c.generatedPrivateKey = ""
	c.hasGeneratedKey.Set(false)
	c.editorErr.Set("")
	c.editorOpen.Set(false)
	c.selectedID.Set(id)
	if updated, ok := c.app.IdentityByID(id); ok {
		c.loadDetail(updated)
	}
}

func (c *identitiesController) openKeygen() {
	c.editorOpen.Set(false)
	c.keygenName.Set("Ed25519 Key")
	c.keygenComment.Set("ops@tamigo")
	c.keygenGroup.Set("")
	c.keygenPassphrase.Set("")
	c.keygenPublicKey.Set("")
	c.keygenHasKey.Set(false)
	c.keygenPrivatePEM = ""
	c.keygenAppliedPassphrase = ""
	c.keygenErr.Set("")
	c.keygenOpen.Set(true)
	c.runKeygen()
}

func (c *identitiesController) runKeygen() {
	comment := strings.TrimSpace(c.keygenComment.Peek())
	if comment == "" {
		comment = strings.TrimSpace(c.keygenName.Peek())
	}
	if comment == "" {
		comment = "tamigo"
	}
	passphrase := c.keygenPassphrase.Peek()
	privPEM, pubAuth, err := c.app.GenerateEd25519KeyWithPassphrase(comment, passphrase)
	if err != nil {
		c.keygenErr.Set("Ed25519 keygen failed: " + err.Error())
		return
	}
	// Private key stays strictly outside the UI tree.
	c.keygenPrivatePEM = privPEM
	c.keygenAppliedPassphrase = passphrase
	c.keygenPublicKey.Set(strings.TrimSpace(pubAuth))
	c.keygenHasKey.Set(true)
	c.keygenErr.Set("")
}

func (c *identitiesController) loadKeyFileInto(
	privSig *ui.Signal[string],
	pubSig *ui.Signal[string],
	passSig *ui.Signal[string],
	errSig *ui.Signal[string],
	clearGen func(),
) {
	uiCtx := ui.Current()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title: "Select SSH Private Key File",
		})
		if err != nil {
			msg := "Key file picker failed: " + err.Error()
			uiCtx.Post(func() { errSig.Set(msg) })
			return
		}
		if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		raw, err := os.ReadFile(paths[0])
		if err != nil {
			msg := "Read key file failed: " + err.Error()
			uiCtx.Post(func() { errSig.Set(msg) })
			return
		}
		pemText := strings.TrimSpace(string(raw))
		if pemText == "" {
			uiCtx.Post(func() { errSig.Set("Selected key file is empty") })
			return
		}
		uiCtx.Post(func() {
			if clearGen != nil {
				clearGen()
			}
			privSig.Set(pemText)
			if pub, pErr := tssh.PublicKeyFromPrivate(pemText, passSig.Peek()); pErr == nil {
				pubSig.Set(strings.TrimSpace(pub))
			}
			errSig.Set("")
			c.app.ShowToast("Loaded SSH key file (write-only)", theme.ToneOK)
		})
	}()
}

func reEncryptPEMWithPassphrase(rawPEM, oldPassphrase, comment, newPassphrase string) (string, error) {
	if oldPassphrase == newPassphrase && newPassphrase != "" {
		return rawPEM, nil
	}
	var (
		rawKey any
		err    error
	)
	if oldPassphrase != "" {
		rawKey, err = xssh.ParseRawPrivateKeyWithPassphrase([]byte(rawPEM), []byte(oldPassphrase))
	} else {
		rawKey, err = xssh.ParseRawPrivateKey([]byte(rawPEM))
	}
	if err != nil {
		return "", fmt.Errorf("parse generated key: %w", err)
	}
	var block *pem.Block
	if newPassphrase != "" {
		block, err = xssh.MarshalPrivateKeyWithPassphrase(rawKey, comment, []byte(newPassphrase))
	} else {
		block, err = xssh.MarshalPrivateKey(rawKey, comment)
	}
	if err != nil {
		return "", fmt.Errorf("marshal generated key: %w", err)
	}
	return string(pem.EncodeToMemory(block)), nil
}

func encryptPEMWithPassphrase(rawPEM, comment, passphrase string) (string, error) {
	if passphrase == "" {
		return rawPEM, nil
	}
	return reEncryptPEMWithPassphrase(rawPEM, "", comment, passphrase)
}

func formatPublicKeyWithComment(pubAuthorized, comment string) string {
	fields := strings.Fields(strings.TrimSpace(pubAuthorized))
	if len(fields) < 2 {
		return strings.TrimSpace(pubAuthorized)
	}
	base := fields[0] + " " + fields[1]
	if c := strings.TrimSpace(comment); c != "" {
		return base + " " + c
	}
	return base
}

func (c *identitiesController) saveKeygen() {
	if c.keygenPrivatePEM == "" {
		c.keygenErr.Set("Generate a key pair first")
		return
	}
	name := strings.TrimSpace(c.keygenName.Peek())
	if name == "" {
		name = "Ed25519 Key"
	}
	comment := strings.TrimSpace(c.keygenComment.Peek())
	passphrase := c.keygenPassphrase.Peek()

	privPEM := c.keygenPrivatePEM
	if passphrase != c.keygenAppliedPassphrase {
		encrypted, err := reEncryptPEMWithPassphrase(privPEM, c.keygenAppliedPassphrase, comment, passphrase)
		if err != nil {
			c.keygenErr.Set(err.Error())
			return
		}
		privPEM = encrypted
	}
	pubKey := formatPublicKeyWithComment(c.keygenPublicKey.Peek(), comment)

	id := uuid.New()
	err := c.persistIdentity(
		id,
		name,
		domain.DefaultSSHUsername,
		c.keygenGroup.Peek(),
		comment,
		identModeKey,
		passphrase,
		"",
		privPEM,
		pubKey,
	)
	if err != nil {
		c.keygenErr.Set(err.Error())
		return
	}
	// Scrub private key and passphrase immediately.
	c.keygenPrivatePEM = ""
	c.keygenAppliedPassphrase = ""
	c.keygenPassphrase.Set("")
	c.keygenHasKey.Set(false)
	c.keygenErr.Set("")
	c.keygenOpen.Set(false)
	c.selectedID.Set(id)
}

func (c *identitiesController) persistIdentity(
	id uuid.UUID,
	name, username, group, comment string,
	mode identAuthMode,
	passwordInput, privKeyInput, generatedPrivKey, publicKeyView string,
) error {
	var ident domain.Identity
	if existing, err := c.app.Vault().Identity(id); err == nil {
		ident = existing
	} else {
		ident.ID = id
	}

	ident.Username = strings.TrimSpace(username)
	ident.Group = strings.TrimSpace(group)
	ident.Comment = strings.TrimSpace(comment)
	ident.SetName(strings.TrimSpace(name))

	switch mode {
	case identModeSSHAgent:
		sock := ""
		ident.SetAgentSocket(&sock)
		ident.Password = ""
		ident.PrivateKey = ""
		ident.PublicKey = strings.TrimSpace(publicKeyView)
	case identMode1Password:
		sock := domain.OnePasswordAgentSocket
		ident.SetAgentSocket(&sock)
		ident.Password = ""
		ident.PrivateKey = ""
		ident.PublicKey = strings.TrimSpace(publicKeyView)
	case identModePassword:
		ident.SetAgentSocket(nil)
		ident.PrivateKey = ""
		ident.PublicKey = ""
		if passwordInput != "" {
			ident.Password = passwordInput
		}
	default: // identModeKey
		ident.SetAgentSocket(nil)
		if passwordInput != "" {
			ident.Password = passwordInput
		}
		rawPriv := strings.TrimSpace(privKeyInput)
		if generatedPrivKey != "" && rawPriv == "" {
			rawPriv = generatedPrivKey
		}
		if rawPriv != "" {
			derived, err := tssh.PublicKeyFromPrivate(rawPriv, ident.Password)
			if err != nil {
				return fmt.Errorf("invalid SSH private key or passphrase: %w", err)
			}
			ident.PrivateKey = rawPriv
			if pub := strings.TrimSpace(publicKeyView); pub != "" {
				ident.PublicKey = pub
			} else {
				ident.PublicKey = strings.TrimSpace(derived)
			}
		} else if pub := strings.TrimSpace(publicKeyView); pub != "" {
			ident.PublicKey = pub
		}
	}

	if err := ident.Validate(); err != nil {
		return err
	}
	if err := c.app.SaveIdentity(ident); err != nil {
		return err
	}
	c.app.ShowToast("Saved identity "+ident.DisplayName(), theme.ToneOK)
	return nil
}

func (c *identitiesController) duplicateIdentity(id uuid.UUID) {
	existing, err := c.app.Vault().Identity(id)
	if err != nil {
		c.app.ShowToast("Duplicate failed: "+err.Error(), theme.ToneDanger)
		return
	}
	copyIdent := existing.SyncContent()
	copyIdent.ID = uuid.New()
	copyIdent.SetName(existing.DisplayName() + " copy")
	if err := c.app.SaveIdentity(copyIdent); err != nil {
		c.app.ShowToast("Duplicate failed: "+err.Error(), theme.ToneDanger)
		return
	}
	c.selectedID.Set(copyIdent.ID)
	c.app.ShowToast("Duplicated identity "+copyIdent.DisplayName(), theme.ToneOK)
}

func (c *identitiesController) deleteIdentity(red domain.RedactedIdentity) {
	if err := c.app.DeleteIdentity(red.ID); err != nil {
		c.app.ShowToast("Delete failed: "+err.Error(), theme.ToneDanger)
		return
	}
	c.app.ShowToast("Deleted identity "+red.DisplayName, theme.ToneOK)
}

func (c *identitiesController) machinesUsingIdentity(id uuid.UUID) []string {
	idStr := id.String()
	var names []string
	for _, m := range c.app.Machines.Get() {
		if m.AssociatedIdentity != nil && *m.AssociatedIdentity == idStr {
			name := strings.TrimSpace(m.Name)
			if name == "" {
				name = m.RemoteAddress
			}
			names = append(names, name)
		}
	}
	return names
}

func (c *identitiesController) page() ui.Element {
	sharedMemo := ui.NewMemoFunc(func() []domain.RedactedIdentity {
		all := c.app.Identities.Get()
		out := make([]domain.RedactedIdentity, 0, len(all))
		for _, id := range all {
			if !id.IsPrivate {
				out = append(out, id)
			}
		}
		return out
	}, nil)

	filteredMemo := ui.NewMemoFunc(func() []domain.RedactedIdentity {
		q := strings.ToLower(strings.TrimSpace(c.query.Get()))
		all := sharedMemo.Get()
		out := make([]domain.RedactedIdentity, 0, len(all))
		for _, id := range all {
			if q != "" {
				hay := strings.ToLower(id.DisplayName + " " + id.Group + " " + id.Comment + " " + id.Username + " " + id.KeyAlgorithm)
				if !strings.Contains(hay, q) {
					continue
				}
			}
			out = append(out, id)
		}
		slices.SortFunc(out, func(a, b domain.RedactedIdentity) int {
			return strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName))
		})
		return out
	}, nil)

	groupedMemo := ui.NewMemoFunc(func() []identityGroupBucket {
		items := filteredMemo.Get()
		byGroup := make(map[string][]domain.RedactedIdentity)
		for _, id := range items {
			g := strings.TrimSpace(id.Group)
			byGroup[g] = append(byGroup[g], id)
		}
		names := make([]string, 0, len(byGroup))
		for g := range byGroup {
			names = append(names, g)
		}
		slices.SortFunc(names, func(a, b string) int {
			if a == "" && b != "" {
				return 1
			}
			if b == "" && a != "" {
				return -1
			}
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		})
		buckets := make([]identityGroupBucket, 0, len(names))
		for _, name := range names {
			buckets = append(buckets, identityGroupBucket{
				Name:       name,
				Identities: byGroup[name],
			})
		}
		return buckets
	}, nil)

	effectiveSelectedID := ui.NewMemo(func() uuid.UUID {
		cur := c.selectedID.Get()
		items := filteredMemo.Get()
		for _, id := range items {
			if id.ID == cur {
				return cur
			}
		}
		if len(items) > 0 {
			return items[0].ID
		}
		return uuid.Nil
	})

	// Hydrate detail editor whenever selection changes (write-only safe).
	ui.Watch(effectiveSelectedID.Get, func(id, _ uuid.UUID) {
		if id == uuid.Nil {
			c.detailID.Set(uuid.Nil)
			return
		}
		if red, ok := c.app.IdentityByID(id); ok {
			c.loadDetail(red)
		}
	})

	// Scrub write-only secret buffers whenever modal dialogs close (including Esc / backdrop click).
	ui.Watch(c.editorOpen.Get, func(open, _ bool) {
		if !open {
			c.passwordInput.Set("")
			c.privateKeyInput.Set("")
			c.generatedPrivateKey = ""
			c.hasGeneratedKey.Set(false)
		}
	})
	ui.Watch(c.keygenOpen.Get, func(open, _ bool) {
		if !open {
			c.keygenPrivatePEM = ""
			c.keygenPassphrase.Set("")
			c.keygenHasKey.Set(false)
		}
	})

	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompact(winSize.Get().Width)
	})

	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.DynamicOn(c.app.Locale.Get, func(loc i18n.Locale) {
			tb := theme.ToolbarSpec{
				Trailing: func() {
					theme.ButtonWith(c.app.TLoc(loc, i18n.KeyIdentitiesGenEd25519), theme.IconSparkles, theme.ButtonSecondary, theme.ButtonRegular, c.openKeygen)
				},
				Primary: &theme.ToolbarAction{
					Title:   c.app.TLoc(loc, i18n.KeyIdentitiesNewKey),
					Icon:    theme.IconPlus,
					Primary: true,
					OnClick: c.openCreate,
				},
				Search:       c.query,
				SearchPrompt: c.app.TLoc(loc, i18n.KeyIdentitiesSearch),
			}

			theme.PageScaffold("", tb, true, func() {
				theme.PageTitle(c.app.TLoc(loc, i18n.KeyNavIdentities), "")
			}, func() {
				ui.Show(func() bool { return len(sharedMemo.Get()) == 0 }, func() {
					theme.EmptyStateIcon(
						theme.IconKeyRound,
						c.app.TLoc(loc, i18n.KeyIdentitiesEmptyTitle),
						c.app.TLoc(loc, i18n.KeyIdentitiesEmptyDesc),
						c.app.TLoc(loc, i18n.KeyIdentitiesNewKey),
						c.openCreate,
					)
				}, func() {
					ui.Show(func() bool { return len(filteredMemo.Get()) == 0 }, func() {
						theme.EmptyStateIcon(
							theme.IconSearch,
							c.app.TLoc(loc, i18n.KeyCommonNoMatches),
							c.app.TLoc(loc, i18n.KeyCommonTryAnotherSearch),
							"",
							nil,
						)
					}, func() {
						ui.Show(isCompact, func() {
							c.compactList(filteredMemo)
						}, func() {
							c.desktopSplit(groupedMemo, effectiveSelectedID)
						})
					})
				})
			})
		})

		c.editorDialog()
		c.keygenDialog()
	})
}

func (c *identitiesController) desktopSplit(groupedMemo *ui.Memo[[]identityGroupBucket], selectedMemo *ui.Memo[uuid.UUID]) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.S4)).Children(func() {
		// Left 320pt Identity List Card
		ui.Box().Style(s.Width(320), s.Shrink(0)).Children(func() {
			theme.CardChrome(func() {
				ui.For(groupedMemo, func(b identityGroupBucket) string { return b.Name }, func(b identityGroupBucket) {
					bucket := b
					groupTitle := bucket.Name
					if groupTitle == "" {
						groupTitle = "Default"
					}
					ui.Row().Style(s.Width(s.Fill), s.PaddingX(theme.S3), s.PaddingTop(theme.S2), s.PaddingBottom(theme.S1)).Children(func() {
						theme.CapsLabel(groupTitle, s.Color{})
					})
					for _, item := range bucket.Identities {
						c.listRow(item, selectedMemo)
					}
				})
			}, s.Padding(theme.S2))
		})

		// Right Detail Card
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.DynamicOn(selectedMemo.Get, func(selID uuid.UUID) {
				if selID == uuid.Nil {
					theme.EmptyStateIcon(theme.IconKeyRound, "Select an identity", "Choose a credential on the left to inspect or edit.", "", nil)
					return
				}
				red, ok := c.app.IdentityByID(selID)
				if !ok {
					theme.EmptyStateIcon(theme.IconKeyRound, "Select an identity", "Choose a credential on the left to inspect or edit.", "", nil)
					return
				}
				c.detailCard(red)
			})
		})
	})
}

func (c *identitiesController) listRow(red domain.RedactedIdentity, selectedMemo *ui.Memo[uuid.UUID]) {
	item := red
	icon := identityIcon(item)
	subtitle := identityAuthSummary(item)

	ui.Row().Style(
		s.Width(s.Fill),
		s.MinHeight(46),
		s.PaddingX(theme.S3),
		s.PaddingY(theme.S1),
		s.Radius(theme.RadiusLG),
		s.Align(s.Center),
		s.Gap(theme.S2),
		s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if selectedMemo.Get() == item.ID {
				return theme.CRowSelected
			}
			return s.Transparent
		}),
		s.Hover(s.Background(theme.CRowHover)),
	).OnClick(func() {
		c.selectedID.Set(item.ID)
	}).ContextMenu(func(m *ui.Menu) {
		m.Item("Duplicate").Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() {
			c.duplicateIdentity(item.ID)
		})
		if item.PublicKey != "" {
			pub := item.PublicKey
			m.Item("Copy Public Key").Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
				ui.Current().WriteClipboard(pub)
				c.app.ShowToast("Copied public key", theme.ToneOK)
			})
		}
		m.Separator()
		m.Item("Delete").Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() {
			c.deleteIdentity(item)
		})
	}).Children(func() {
		theme.SymbolTile(icon, 28, item.AuthKind == domain.IdentityAuthKey)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(item.DisplayName).Style(theme.FBodyStrong, s.SingleLine(true))
			ui.Text(subtitle).Style(theme.FHelp, s.SingleLine(true))
		})
		ui.Text(func() string {
			n := len(c.machinesUsingIdentity(item.ID))
			if n == 1 {
				return "1 server"
			}
			return fmt.Sprintf("%d servers", n)
		}).Style(theme.FHelp, theme.FTabular, s.Shrink(0))
	})
}

func (c *identitiesController) detailCard(red domain.RedactedIdentity) {
	item := red
	theme.Card(func() {
		// Top usage line + quick actions
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
			ui.Text(func() string {
				users := c.machinesUsingIdentity(item.ID)
				if len(users) == 0 {
					return "Not used by any server"
				}
				if len(users) <= 3 {
					return "Used by " + strings.Join(users, ", ")
				}
				return fmt.Sprintf("Used by %s and %d more", strings.Join(users[:3], ", "), len(users)-3)
			}).Style(theme.FHelp)

			ui.Row().Style(s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
				theme.IconButton(theme.IconPencil, "Edit in Sheet", theme.ButtonGhost, theme.ButtonSmall, func() {
					c.openEdit(item)
				})
				theme.IconButton(theme.IconCopyPlus, "Duplicate", theme.ButtonGhost, theme.ButtonSmall, func() {
					c.duplicateIdentity(item.ID)
				})
				theme.IconButton(theme.IconTrash, "Delete", theme.ButtonGhost, theme.ButtonSmall, func() {
					c.deleteIdentity(item)
				})
			})
		})

		// Write-only secret status badges (reactive to vault saves)
		ui.DynamicOn(func() string {
			for _, cur := range c.app.Identities.Get() {
				if cur.ID == item.ID {
					return fmt.Sprintf("%s|%s|%s|%t|%t|%t|%s", cur.Username, cur.Group, cur.AgentName, cur.UsesAgent, cur.HasPrivateKey, cur.HasPassword, cur.KeyAlgorithm)
				}
			}
			return ""
		}, func(_ string) {
			if latest, ok := c.app.IdentityByID(item.ID); ok {
				c.writeOnlyBadgesRow(latest)
			}
		})

		ui.Show(func() bool { return c.detailErr.Get() != "" }, func() {
			ui.Row().Style(errorBannerStyle).Children(func() {
				theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
				ui.Text(c.detailErr).Style(theme.FHelp, s.TextColor(theme.CDanger))
			})
		})

		theme.Hairline(false)

		// Inline form fields
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				fieldBlock("Name", func() {
					theme.TextField(c.detailName, "Deploy Key", false).Label("Identity Name")
				})
			})
			ui.Column().Style(s.Width(160), s.Shrink(0)).Children(func() {
				fieldBlock("Default Username", func() {
					theme.TextField(c.detailUsername, domain.DefaultSSHUsername, true).Label("Default Username")
				})
			})
			ui.Column().Style(s.Width(140), s.Shrink(0)).Children(func() {
				fieldBlock("Group", func() {
					theme.TextField(c.detailGroup, "Default", false).Label("Identity Group")
				})
			})
		})

		fieldBlock("Authentication", func() {
			theme.Segmented(c.detailMode, []theme.Option[identAuthMode]{
				{Value: identModeKey, Label: "SSH Key"},
				{Value: identModeSSHAgent, Label: "SSH Agent"},
				{Value: identMode1Password, Label: "1Password"},
				{Value: identModePassword, Label: "Password"},
			}, true)
		})

		ui.DynamicOn(c.detailMode.Get, func(mode identAuthMode) {
			switch mode {
			case identModeSSHAgent, identMode1Password:
				theme.HelpText("Authenticates through your local SSH agent. Private key material never enters Tamigo.", false)
			case identModePassword:
				fieldBlock("Password (write-only)", func() {
					theme.TextField(c.detailPassword, "Enter new password (leave blank to keep stored)", true).
						Password(true).
						Label("Detail Password")
				})
			default: // identModeKey
				// Sealed private key row vs write-only replacement box
				ui.Show(func() bool { return item.HasPrivateKey && !c.detailReplacingKey.Get() }, func() {
					fieldBlock("Private Key", func() {
						ui.Row().Style(
							s.Width(s.Fill),
							s.Height(40),
							s.PaddingX(theme.S3),
							s.Radius(theme.RadiusLG),
							s.Background(theme.CSurfaceSunken),
							s.Align(s.Center),
							s.Justify(s.SpaceBetween),
							s.Gap(theme.S2),
						).Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
								theme.Icon(theme.IconLock, 13, s.Palette.TextMuted)
								ui.Text("••••••").Style(theme.FCode, s.TextColor(s.Palette.TextMuted))
								algoLabel := "Private key (write-only)"
								if item.KeyAlgorithm != "" {
									algoLabel = strings.ToUpper(item.KeyAlgorithm) + " private key (write-only)"
								}
								ui.Text(algoLabel).Style(theme.FBody)
							})
							theme.SmallButton("Replace…", theme.ButtonSecondary, func() {
								c.detailReplacingKey.Set(true)
							})
						})
					})
				}, func() {
					fieldBlock("Private Key (write-only PEM)", func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
							ui.Show(c.detailHasGenKey, func() {
								theme.Tag("New Ed25519 private key sealed (write-only)", theme.IconLock, theme.TagSuccess)
							})
							ui.TextArea(c.detailPrivKey).
								Placeholder("Paste OpenSSH private key (leave blank to keep existing or generated key)").
								Lines(3, 5).
								Label("Detail Private Key").
								Style(
									s.Width(s.Fill),
									s.Font("monospace"),
									s.FontSize(theme.FontCode),
									s.Radius(theme.RadiusLG),
									s.Background(theme.CFill6),
									s.BorderWidth(0.5),
									s.BorderColor(theme.CFill8),
								)
							ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
								theme.ButtonWith("Generate Ed25519 Key", theme.IconSparkles, theme.ButtonSecondary, theme.ButtonSmall, c.generateDetailEd25519)
								theme.ButtonWith("Load Key File…", theme.IconFolderOpen, theme.ButtonSecondary, theme.ButtonSmall, func() {
									c.loadKeyFileInto(c.detailPrivKey, c.detailPublicKey, c.detailPassword, c.detailErr, func() {
										c.detailGenPrivKey = ""
										c.detailHasGenKey.Set(false)
									})
								})
								if item.HasPrivateKey {
									theme.SmallButton("Keep Existing", theme.ButtonGhost, func() {
										c.detailPrivKey.Set("")
										c.detailGenPrivKey = ""
										c.detailHasGenKey.Set(false)
										c.detailReplacingKey.Set(false)
									})
								}
							})
						})
					})
				})

				ui.Show(func() bool { return strings.TrimSpace(c.detailPublicKey.Get()) != "" }, func() {
					fieldBlock("Public Key (authorized_keys)", func() {
						theme.Box(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
								ui.Text(c.detailPublicKey).Style(theme.FCode, s.Grow(1), s.MinWidth(0))
								theme.ButtonWith("Copy Public Key", theme.IconCopy, theme.ButtonSecondary, theme.ButtonSmall, func() {
									ui.Current().WriteClipboard(c.detailPublicKey.Peek())
									c.app.ShowToast("Copied public key", theme.ToneOK)
								})
							})
						})
					})
				})

				fieldBlock("Passphrase (optional, write-only)", func() {
					theme.TextField(c.detailPassword, "Leave blank to keep existing passphrase", true).
						Password(true).
						Label("Detail Passphrase")
				})
			}
		})

		fieldBlock("Comment", func() {
			theme.TextField(c.detailComment, "Optional notes", false).Label("Identity Comment")
		})

		// Footer: Revert + Save
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(theme.S2), s.PaddingTop(theme.S2)).Children(func() {
			theme.Button("Revert", theme.ButtonSecondary, func() {
				if latest, ok := c.app.IdentityByID(item.ID); ok {
					c.loadDetail(latest)
				}
			})
			theme.Button(func() string { return c.app.T(i18n.KeyCommonSave) }, theme.ButtonPrimary, c.saveDetail)
		})
	})
}

func (c *identitiesController) compactList(filteredMemo *ui.Memo[[]domain.RedactedIdentity]) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
		ui.For(filteredMemo, func(id domain.RedactedIdentity) uuid.UUID { return id.ID }, func(id domain.RedactedIdentity) {
			red := id
			theme.Card(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.Grow(1), s.MinWidth(0)).Children(func() {
						theme.SymbolTile(identityIcon(red), 28, red.AuthKind == domain.IdentityAuthKey)
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text(red.DisplayName).Style(theme.FBodyStrong, s.SingleLine(true))
							if red.Username != "" {
								ui.Text("user: "+red.Username).Style(theme.FHelp)
							}
						})
					})
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
						if red.PublicKey != "" {
							pub := red.PublicKey
							theme.IconButton(theme.IconCopy, "Copy Public Key", theme.ButtonGhost, theme.ButtonSmall, func() {
								ui.Current().WriteClipboard(pub)
								c.app.ShowToast("Copied public key", theme.ToneOK)
							})
						}
						theme.IconButton(theme.IconPencil, "Edit", theme.ButtonGhost, theme.ButtonSmall, func() {
							c.openEdit(red)
						})
						theme.IconButton(theme.IconTrash, "Delete", theme.ButtonGhost, theme.ButtonSmall, func() {
							c.deleteIdentity(red)
						})
					})
				})
				c.writeOnlyBadgesRow(red)
				if red.Comment != "" {
					ui.Text(red.Comment).Style(theme.FHelp)
				}
			})
		})
	})
}

func (c *identitiesController) writeOnlyBadgesRow(red domain.RedactedIdentity) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S1), s.Wrap(true)).Children(func() {
		if red.Username != "" {
			theme.Tag("user: "+red.Username, theme.IconUser, theme.TagNeutral)
		}
		if red.Group != "" {
			theme.Tag(red.Group, "", theme.TagAccent)
		}
		if red.UsesAgent {
			name := red.AgentName
			if name == "" {
				name = "SSH Agent"
			}
			theme.Tag(name, theme.IconShieldCheck, theme.TagAccent)
		}
		if red.HasPrivateKey {
			label := "Private Key Stored"
			if red.KeyAlgorithm != "" {
				label = "Key · " + strings.ToUpper(red.KeyAlgorithm)
			}
			theme.Tag(label, theme.IconKeyRound, theme.TagSuccess)
		}
		if red.HasPassword {
			theme.Tag("Password Stored", theme.IconLock, theme.TagSuccess)
		}
	})
}

func (c *identitiesController) editorDialog() {
	// Scrub write-only secret buffers whenever modal dialogs close (including Esc / backdrop click).
	ui.Watch(c.editorOpen.Get, func(open, _ bool) {
		if !open {
			c.passwordInput.Set("")
			c.privateKeyInput.Set("")
			c.generatedPrivateKey = ""
			c.hasGeneratedKey.Set(false)
		}
	})
	ui.Watch(c.keygenOpen.Get, func(open, _ bool) {
		if !open {
			c.keygenPrivatePEM = ""
			c.keygenPassphrase.Set("")
			c.keygenHasKey.Set(false)
		}
	})

	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompact(winSize.Get().Width)
	})

	ui.DialogBase(c.editorOpen, func(backdrop, panel ui.Element) {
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
				return s.Px(520)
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
			s.Overflow(s.Clip),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Opacity: true, Pose: true}),
			s.Enter(s.Opacity(0), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Scale(0.96)),
		)

		loc := c.app.Locale.Peek()
		title := c.app.TLoc(loc, i18n.KeyIdentitiesNewSSHKey)
		if c.editingID.Peek() != uuid.Nil {
			title = c.app.TLoc(loc, i18n.KeyIdentitiesEditIdentity)
		}
		theme.Sheet(
			title,
			c.app.TLoc(loc, i18n.KeyIdentitiesSecretsLead),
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
						ui.Show(func() bool { return c.editorErr.Get() != "" }, func() {
							ui.Row().Style(errorBannerStyle).Children(func() {
								theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
								ui.Text(c.editorErr).Style(theme.FHelp, s.TextColor(theme.CDanger))
							})
						})

						ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
								fieldBlock("Name", func() {
									theme.TextField(c.name, "Deploy Key", false).Label("Sheet Identity Name")
								})
							})
							ui.Column().Style(s.Width(130), s.Shrink(0)).Children(func() {
								fieldBlock("Group", func() {
									theme.TextField(c.group, "Ops", false).Label("Sheet Identity Group")
								})
							})
						})

						fieldBlock("Default Username", func() {
							theme.TextField(c.username, domain.DefaultSSHUsername, true).Label("Sheet Username")
						})

						fieldBlock("Credential Type", func() {
							theme.Segmented(c.authMode, []theme.Option[identAuthMode]{
								{Value: identModeKey, Label: "SSH Key"},
								{Value: identModeSSHAgent, Label: "SSH Agent"},
								{Value: identMode1Password, Label: "1Password"},
								{Value: identModePassword, Label: "Password"},
							}, true)
						})

						ui.Show(func() bool {
							m := c.authMode.Get()
							return m == identModePassword || m == identModeKey
						}, func() {
							fieldBlock("Password / Passphrase (write-only)", func() {
								theme.TextField(c.passwordInput, "Enter secret (never displayed after saving)", true).
									Password(true).
									Label("Sheet Password")
							})
						})

						ui.Show(func() bool { return c.authMode.Get() == identModeKey }, func() {
							ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
									ui.Text("Private Key (write-only PEM)").Style(theme.FHelp, s.FontWeight(s.Medium)).AccessHidden(true)
									ui.Row().Style(s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
										theme.ButtonWith("Load Key File…", theme.IconFolderOpen, theme.ButtonSecondary, theme.ButtonSmall, func() {
											c.loadKeyFileInto(c.privateKeyInput, c.publicKeyView, c.passwordInput, c.editorErr, func() {
												c.generatedPrivateKey = ""
												c.hasGeneratedKey.Set(false)
											})
										})
										theme.ButtonWith("Generate Ed25519 Key", theme.IconSparkles, theme.ButtonSecondary, theme.ButtonSmall, c.generateEd25519InEditor)
									})
								})

								ui.Show(c.hasGeneratedKey, func() {
									theme.Tag("Ed25519 private key sealed (write-only, ready to save)", theme.IconLock, theme.TagSuccess)
								})

								ui.TextArea(c.privateKeyInput).
									Placeholder("Paste OpenSSH private key here (leave blank to keep existing or generated key)").
									Lines(3, 5).
									Label("Private Key").
									Style(
										s.Width(s.Fill),
										s.Font("monospace"),
										s.FontSize(theme.FontCode),
										s.Radius(theme.RadiusLG),
										s.Background(theme.CFill6),
										s.BorderWidth(0.5),
										s.BorderColor(theme.CFill8),
									)

								ui.Show(func() bool { return strings.TrimSpace(c.publicKeyView.Get()) != "" }, func() {
									theme.Box(func() {
										ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
											theme.CapsLabel("Public Key", s.Color{})
											theme.ButtonWith("Copy Public Key", theme.IconCopy, theme.ButtonGhost, theme.ButtonSmall, func() {
												ui.Current().WriteClipboard(c.publicKeyView.Peek())
												c.app.ShowToast("Copied public key", theme.ToneOK)
											})
										})
										ui.Text(c.publicKeyView).Style(theme.FCode)
									})
								})
							})
						})

						fieldBlock("Comment", func() {
							theme.TextField(c.comment, "Optional note", false).Label("Comment")
						})
					})
				})
			},
			func() {
				theme.Button(func() string { return c.app.T(i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
					c.passwordInput.Set("")
					c.privateKeyInput.Set("")
					c.generatedPrivateKey = ""
					c.editorOpen.Set(false)
				})
				theme.Button(func() string { return c.app.T(i18n.KeyCommonSave) }, theme.ButtonPrimary, c.saveEditor)
			},
		)
	})
}

func (c *identitiesController) keygenDialog() {
	// Scrub write-only secret buffers whenever modal dialogs close (including Esc / backdrop click).
	ui.Watch(c.editorOpen.Get, func(open, _ bool) {
		if !open {
			c.passwordInput.Set("")
			c.privateKeyInput.Set("")
			c.generatedPrivateKey = ""
			c.hasGeneratedKey.Set(false)
		}
	})
	ui.Watch(c.keygenOpen.Get, func(open, _ bool) {
		if !open {
			c.keygenPrivatePEM = ""
			c.keygenPassphrase.Set("")
			c.keygenHasKey.Set(false)
		}
	})

	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompact(winSize.Get().Width)
	})

	ui.DialogBase(c.keygenOpen, func(backdrop, panel ui.Element) {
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
				return s.Px(520)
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
			s.Overflow(s.Clip),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Opacity: true, Pose: true}),
			s.Enter(s.Opacity(0), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Scale(0.96)),
		)

		loc := c.app.Locale.Peek()
		theme.Sheet(
			c.app.TLoc(loc, i18n.KeyIdentitiesKeygenTitle),
			c.app.TLoc(loc, i18n.KeyIdentitiesKeygenLead),
			func() {
				ui.ScrollView().Style(
					s.Width(s.Fill),
					s.Grow(1),
					s.MinHeight(0),
					s.MaxHeight(func() s.Length {
						if isCompact.Get() {
							return s.Fill
						}
						return s.Px(520)
					}),
				).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
					ui.Show(func() bool { return c.keygenErr.Get() != "" }, func() {
						ui.Row().Style(errorBannerStyle).Children(func() {
							theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
							ui.Text(c.keygenErr).Style(theme.FHelp, s.TextColor(theme.CDanger))
						})
					})

					ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
							fieldBlock("Key Name", func() {
								theme.TextField(c.keygenName, "Ed25519 Key", false).Label("Key Name")
							})
						})
						ui.Column().Style(s.Width(140), s.Shrink(0)).Children(func() {
							fieldBlock("Group", func() {
								theme.TextField(c.keygenGroup, "Ops", false).Label("Key Group")
							})
						})
					})

					fieldBlock("Key Comment", func() {
						theme.TextField(c.keygenComment, "ops@tamigo", true).Label("Key Comment")
					})

					fieldBlock("Passphrase (optional, write-only)", func() {
						theme.TextField(c.keygenPassphrase, "Optional key passphrase", true).
							Password(true).
							Label("Key Passphrase")
					})

					ui.Show(c.keygenHasKey, func() {
						theme.Box(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
								theme.Tag("Private key sealed (write-only)", theme.IconLock, theme.TagSuccess)
								ui.Row().Style(s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
									theme.ButtonWith("Regenerate", theme.IconRefreshCW, theme.ButtonGhost, theme.ButtonSmall, c.runKeygen)
									theme.ButtonWith("Copy Public Key", theme.IconCopy, theme.ButtonSecondary, theme.ButtonSmall, func() {
										ui.Current().WriteClipboard(c.keygenPublicKey.Peek())
										c.app.ShowToast("Copied public key", theme.ToneOK)
									})
								})
							})
							ui.Text(c.keygenPublicKey).Style(theme.FCode)
						})
					})
					})
				})
			},
			func() {
				theme.Button(func() string { return c.app.T(i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
					c.keygenPrivatePEM = ""
					c.keygenPassphrase.Set("")
					c.keygenOpen.Set(false)
				})
				theme.Button(func() string { return c.app.T(i18n.KeyIdentitiesSaveToIdent) }, theme.ButtonPrimary, c.saveKeygen)
			},
		)
	})
}

func identityIcon(red domain.RedactedIdentity) theme.IconName {
	switch red.AuthKind {
	case domain.IdentityAuthAgent:
		return theme.IconShieldCheck
	case domain.IdentityAuthPassword:
		return theme.IconLock
	default:
		return theme.IconKeyRound
	}
}

func identityAuthSummary(red domain.RedactedIdentity) string {
	switch red.AuthKind {
	case domain.IdentityAuthAgent:
		if red.AgentName != "" {
			return red.AgentName
		}
		return "SSH Agent"
	case domain.IdentityAuthKey:
		if red.KeyAlgorithm != "" {
			return "SSH Key · " + strings.ToUpper(red.KeyAlgorithm)
		}
		return "SSH Key"
	case domain.IdentityAuthPassword:
		return "Password"
	default:
		return "No credentials"
	}
}
