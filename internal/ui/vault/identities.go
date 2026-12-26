package vault

import (
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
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
	detailAgent        *identityAgentEditor
	detailPassword     *ui.Signal[string] // STRICT WRITE-ONLY
	detailPrivKey      *ui.Signal[string] // STRICT WRITE-ONLY
	detailPublicKey    *ui.Signal[string]
	detailReplacingKey *ui.Signal[bool]
	detailHasGenKey    *ui.Signal[bool]
	detailLoadedKey    *ui.Signal[bool]
	detailErr          *ui.Signal[string]
	// detailGenPrivKey stays completely outside the UI tree so PEM material is NEVER rendered.
	detailGenPrivKey     string
	detailGenAppliedPass string

	// Add / Edit Identity Sheet signals.
	editorOpen  *ui.Signal[bool]
	editingID   *ui.Signal[uuid.UUID]
	name        *ui.Signal[string]
	username    *ui.Signal[string]
	group       *ui.Signal[string]
	comment     *ui.Signal[string]
	authMode    *ui.Signal[identAuthMode]
	editorAgent *identityAgentEditor
	// Write-only secret inputs — NEVER pre-populated from vault and cleared immediately after Save.
	passwordInput        *ui.Signal[string]
	privateKeyInput      *ui.Signal[string]
	publicKeyView        *ui.Signal[string]
	hasGeneratedKey      *ui.Signal[bool]
	editorLoadedKey      *ui.Signal[bool]
	generatedPrivateKey  string
	generatedAppliedPass string
	editorErr            *ui.Signal[string]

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

	confirm *ui.Signal[*theme.Confirm]

	openKeyFileDialog    func() ([]string, error)
	editorReplacingKey   *ui.Signal[bool]
	editorAllowsPassword bool
	detailAgentSource    *ui.Signal[string]
	editorAgentSource    *ui.Signal[string]
	detailBaselinePub    string

	keyFileGenMu sync.Mutex
	keyFileGen   map[*ui.Signal[string]]uint64
}

func (c *identitiesController) bumpKeyFileGen(privSig *ui.Signal[string]) uint64 {
	c.keyFileGenMu.Lock()
	defer c.keyFileGenMu.Unlock()
	if c.keyFileGen == nil {
		c.keyFileGen = make(map[*ui.Signal[string]]uint64)
	}
	c.keyFileGen[privSig]++
	return c.keyFileGen[privSig]
}

func (c *identitiesController) keyFileGenCurrent(privSig *ui.Signal[string], gen uint64) bool {
	c.keyFileGenMu.Lock()
	defer c.keyFileGenMu.Unlock()
	return c.keyFileGen[privSig] == gen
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
		detailAgent:        newIdentityAgentEditor(),
		detailPassword:     ui.NewSignal(""),
		detailPrivKey:      ui.NewSignal(""),
		detailPublicKey:    ui.NewSignal(""),
		detailReplacingKey: ui.NewSignal(false),
		detailHasGenKey:    ui.NewSignal(false),
		detailLoadedKey:    ui.NewSignal(false),
		detailErr:          ui.NewSignal(""),
		editorOpen:         ui.NewSignal(false),
		editingID:          ui.NewSignal(uuid.Nil),
		name:               ui.NewSignal(""),
		username:           ui.NewSignal(domain.DefaultSSHUsername),
		group:              ui.NewSignal(""),
		comment:            ui.NewSignal(""),
		authMode:           ui.NewSignal(identModeKey),
		editorAgent:        newIdentityAgentEditor(),
		passwordInput:      ui.NewSignal(""),
		privateKeyInput:    ui.NewSignal(""),
		publicKeyView:      ui.NewSignal(""),
		hasGeneratedKey:    ui.NewSignal(false),
		editorLoadedKey:    ui.NewSignal(false),
		editorErr:          ui.NewSignal(""),
		keygenOpen:         ui.NewSignal(false),
		keygenName:         ui.NewSignal("Ed25519 Key"),
		keygenComment:      ui.NewSignal("ops@tamigo"),
		keygenGroup:        ui.NewSignal(""),
		keygenPassphrase:   ui.NewSignal(""),
		keygenPublicKey:    ui.NewSignal(""),
		keygenHasKey:       ui.NewSignal(false),
		keygenErr:          ui.NewSignal(""),
		confirm:            ui.NewSignal[*theme.Confirm](nil),
		editorReplacingKey: ui.NewSignal(true),
		detailAgentSource:  ui.NewSignal("system"),
		editorAgentSource:  ui.NewSignal("system"),
	}
}

func authModeFromRedacted(red domain.RedactedIdentity) identAuthMode {
	switch red.AuthKind {
	case domain.IdentityAuthAgent:
		if red.AgentSocket != nil && *red.AgentSocket == domain.OnePasswordAgentSocket {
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
	c.bumpKeyFileGen(c.detailPrivKey)
	c.bumpKeyFileGen(c.detailPublicKey)
	c.detailID.Set(red.ID)
	c.detailName.Set(red.Name)
	c.detailUsername.Set(red.Username)
	c.detailGroup.Set(red.Group)
	c.detailComment.Set(red.Comment)
	c.detailMode.Set(authModeFromRedacted(red))
	// STRICT WRITE-ONLY INVARIANT: never populate Password or PrivateKey into UI signals.
	c.detailPassword.Set("")
	c.detailPrivKey.Set("")
	c.detailAgent.load(red, c.detailPublicKey)
	c.detailReplacingKey.Set(!red.HasPrivateKey)
	c.detailHasGenKey.Set(false)
	c.detailLoadedKey.Set(false)
	c.detailGenPrivKey = ""
	c.detailGenAppliedPass = ""
	c.detailErr.Set("")
	c.detailBaselinePub = c.detailPublicKey.Peek()
	src := "system"
	if authModeFromRedacted(red) == identMode1Password {
		src = "1password"
	} else if c.detailAgent.custom.Peek() {
		src = "custom"
	}
	if c.detailAgentSource.Peek() != src {
		c.detailAgentSource.Set(src)
	}
}

func (c *identitiesController) saveDetail() {
	id := c.detailID.Peek()
	if id == uuid.Nil {
		return
	}
	passphrase := c.detailPassword.Peek()
	genPriv := c.detailGenPrivKey
	if genPriv != "" && strings.TrimSpace(c.detailPrivKey.Peek()) == "" && passphrase != c.detailGenAppliedPass {
		comment := strings.TrimSpace(c.detailName.Peek())
		if comment == "" {
			comment = "tamigo"
		}
		reEncrypted, err := reEncryptPEMWithPassphrase(genPriv, c.detailGenAppliedPass, comment, passphrase)
		if err != nil {
			c.detailErr.Set(err.Error())
			return
		}
		genPriv = reEncrypted
	}
	err := c.persistIdentity(
		id,
		c.detailName.Peek(),
		c.detailUsername.Peek(),
		c.detailGroup.Peek(),
		c.detailComment.Peek(),
		c.detailMode.Peek(),
		passphrase,
		c.detailPrivKey.Peek(),
		genPriv,
		c.detailPublicKey.Peek(),
		c.detailAgent,
	)
	if err != nil {
		c.detailErr.Set(err.Error())
		return
	}
	// Scrub write-only buffers immediately after persisting to encrypted vault.
	c.detailPassword.Set("")
	c.detailPrivKey.Set("")
	c.detailGenPrivKey = ""
	c.detailGenAppliedPass = ""
	c.detailHasGenKey.Set(false)
	c.detailLoadedKey.Set(false)
	c.bumpKeyFileGen(c.detailPrivKey)
	c.bumpKeyFileGen(c.detailPublicKey)
	c.detailReplacingKey.Set(false)
	c.detailErr.Set("")
	if updated, ok := c.app.IdentityByID(id); ok {
		c.detailAgent.load(updated, c.detailPublicKey)
		c.detailReplacingKey.Set(!updated.HasPrivateKey)
		c.detailBaselinePub = updated.PublicKey
		src := "system"
		if authModeFromRedacted(updated) == identMode1Password {
			src = "1password"
		} else if c.detailAgent.custom.Peek() {
			src = "custom"
		}
		if c.detailAgentSource.Peek() != src {
			c.detailAgentSource.Set(src)
		}
	}
}

func (c *identitiesController) generateDetailEd25519() {
	c.bumpKeyFileGen(c.detailPrivKey)
	comment := strings.TrimSpace(c.detailName.Peek())
	if comment == "" {
		comment = "tamigo"
	}
	passphrase := c.detailPassword.Peek()
	privPEM, pubAuth, err := c.app.GenerateEd25519KeyWithPassphrase(comment, passphrase)
	if err != nil {
		c.detailErr.Set("Ed25519 keygen failed: " + err.Error())
		return
	}
	c.bumpKeyFileGen(c.detailPublicKey)
	c.detailGenPrivKey = privPEM
	c.detailGenAppliedPass = passphrase
	c.detailPrivKey.Set("")
	c.detailPublicKey.Set(strings.TrimSpace(pubAuth))
	c.detailHasGenKey.Set(true)
	c.detailLoadedKey.Set(false)
	c.detailMode.Set(identModeKey)
	c.detailErr.Set("")
	c.app.ShowToast(c.app.TPeek(i18n.KeyIdentitiesKeygenToast), theme.ToneOK)
}

func (c *identitiesController) openCreate() {
	c.bumpKeyFileGen(c.privateKeyInput)
	c.bumpKeyFileGen(c.publicKeyView)
	c.keygenOpen.Set(false)
	c.editingID.Set(uuid.Nil)
	c.name.Set("")
	c.username.Set(domain.DefaultSSHUsername)
	c.group.Set("")
	c.comment.Set("")
	c.authMode.Set(identModeKey)
	c.passwordInput.Set("")
	c.privateKeyInput.Set("")
	c.editorAgent.load(domain.RedactedIdentity{}, c.publicKeyView)
	c.hasGeneratedKey.Set(false)
	c.editorLoadedKey.Set(false)
	c.generatedPrivateKey = ""
	c.generatedAppliedPass = ""
	c.editorErr.Set("")
	c.editorReplacingKey.Set(true)
	c.editorAllowsPassword = false
	if c.editorAgentSource.Peek() != "system" {
		c.editorAgentSource.Set("system")
	}
	c.editorOpen.Set(true)
}

func (c *identitiesController) openEdit(red domain.RedactedIdentity) {
	c.bumpKeyFileGen(c.privateKeyInput)
	c.bumpKeyFileGen(c.publicKeyView)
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
	c.editorAgent.load(red, c.publicKeyView)
	c.hasGeneratedKey.Set(false)
	c.editorLoadedKey.Set(false)
	c.generatedPrivateKey = ""
	c.generatedAppliedPass = ""
	c.editorErr.Set("")
	c.editorReplacingKey.Set(!red.HasPrivateKey)
	c.editorAllowsPassword = red.AuthKind == domain.IdentityAuthPassword
	src := "system"
	if authModeFromRedacted(red) == identMode1Password {
		src = "1password"
	} else if c.editorAgent.custom.Peek() {
		src = "custom"
	}
	if c.editorAgentSource.Peek() != src {
		c.editorAgentSource.Set(src)
	}
	c.editorOpen.Set(true)
}

func (c *identitiesController) generateEd25519InEditor() {
	c.bumpKeyFileGen(c.privateKeyInput)
	comment := strings.TrimSpace(c.name.Peek())
	if comment == "" {
		comment = strings.TrimSpace(c.username.Peek())
	}
	if comment == "" {
		comment = "tamigo"
	}
	passphrase := c.passwordInput.Peek()
	privPEM, pubAuth, err := c.app.GenerateEd25519KeyWithPassphrase(comment, passphrase)
	if err != nil {
		c.editorErr.Set("Ed25519 keygen failed: " + err.Error())
		return
	}
	c.bumpKeyFileGen(c.publicKeyView)
	c.generatedPrivateKey = privPEM
	c.generatedAppliedPass = passphrase
	c.privateKeyInput.Set("")
	c.publicKeyView.Set(strings.TrimSpace(pubAuth))
	c.hasGeneratedKey.Set(true)
	c.editorLoadedKey.Set(false)
	c.authMode.Set(identModeKey)
	c.editorErr.Set("")
	c.app.ShowToast(c.app.TPeek(i18n.KeyIdentitiesKeygenToast), theme.ToneOK)
}

func (c *identitiesController) saveEditor() {
	id := c.editingID.Peek()
	if id == uuid.Nil {
		id = uuid.New()
	}
	passphrase := c.passwordInput.Peek()
	genPriv := c.generatedPrivateKey
	if genPriv != "" && strings.TrimSpace(c.privateKeyInput.Peek()) == "" && passphrase != c.generatedAppliedPass {
		comment := strings.TrimSpace(c.name.Peek())
		if comment == "" {
			comment = strings.TrimSpace(c.username.Peek())
		}
		if comment == "" {
			comment = "tamigo"
		}
		reEncrypted, err := reEncryptPEMWithPassphrase(genPriv, c.generatedAppliedPass, comment, passphrase)
		if err != nil {
			c.editorErr.Set(err.Error())
			return
		}
		genPriv = reEncrypted
	}
	err := c.persistIdentity(
		id,
		c.name.Peek(),
		c.username.Peek(),
		c.group.Peek(),
		c.comment.Peek(),
		c.authMode.Peek(),
		passphrase,
		c.privateKeyInput.Peek(),
		genPriv,
		c.publicKeyView.Peek(),
		c.editorAgent,
	)
	if err != nil {
		c.editorErr.Set(err.Error())
		return
	}

	// Scrub write-only buffers immediately after persisting to encrypted vault.
	c.passwordInput.Set("")
	c.privateKeyInput.Set("")
	c.generatedPrivateKey = ""
	c.generatedAppliedPass = ""
	c.hasGeneratedKey.Set(false)
	c.editorLoadedKey.Set(false)
	c.bumpKeyFileGen(c.privateKeyInput)
	c.bumpKeyFileGen(c.publicKeyView)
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
	onLoaded func(),
) {
	// Each import is bound to the draft generation it started in so a late
	// picker/read completion cannot write into another identity or a closed sheet.
	gen := c.bumpKeyFileGen(privSig)
	uiCtx := ui.Current()
	openDialog := c.openKeyFileDialog
	go func() {
		var paths []string
		var err error
		if openDialog != nil {
			paths, err = openDialog()
		} else {
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title: "Select SSH Private Key File",
			})
		}
		if err != nil {
			msg := "Key file picker failed: " + err.Error()
			uiCtx.Post(func() {
				if c.keyFileGenCurrent(privSig, gen) {
					errSig.Set(msg)
				}
			})
			return
		}
		if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		raw, err := os.ReadFile(paths[0])
		if err != nil {
			msg := "Read key file failed: " + err.Error()
			uiCtx.Post(func() {
				if c.keyFileGenCurrent(privSig, gen) {
					errSig.Set(msg)
				}
			})
			return
		}
		pemText := strings.TrimSpace(string(raw))
		if pemText == "" {
			uiCtx.Post(func() {
				if c.keyFileGenCurrent(privSig, gen) {
					errSig.Set("Selected key file is empty")
				}
			})
			return
		}
		uiCtx.Post(func() {
			if !c.keyFileGenCurrent(privSig, gen) {
				return
			}
			c.applyLoadedKeyFile(pemText, privSig, pubSig, passSig, errSig, clearGen, onLoaded)
		})
	}()
}

func (c *identitiesController) applyLoadedKeyFile(
	pemText string,
	privSig, pubSig, passSig, errSig *ui.Signal[string],
	clearGen func(),
	onLoaded func(),
) {
	if clearGen != nil {
		clearGen()
	}
	privSig.Set(pemText)
	if pub, pErr := tssh.PublicKeyFromPrivate(pemText, passSig.Peek()); pErr == nil {
		// Installing a public half derived from the imported private key also
		// supersedes any standalone public-key import still in flight.
		c.bumpKeyFileGen(pubSig)
		pubSig.Set(strings.TrimSpace(pub))
	}
	if onLoaded != nil {
		onLoaded()
	}
	errSig.Set("")
	c.app.ShowToast(c.app.TPeek(i18n.KeyIdentitiesLoadedKeyToast), theme.ToneOK)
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

func verifyGeneratedPEMEncryption(rawPEM, passphrase string) error {
	_, err := xssh.ParseRawPrivateKey([]byte(rawPEM))
	if passphrase == "" {
		if err != nil {
			return fmt.Errorf("generated private key PEM is unexpectedly encrypted or invalid: %w", err)
		}
		return nil
	}
	if err == nil {
		return fmt.Errorf("generated private key PEM must be encrypted when a passphrase is provided")
	}
	var missing *xssh.PassphraseMissingError
	if !errors.As(err, &missing) {
		return fmt.Errorf("verify generated private key encryption: %w", err)
	}
	if _, err := xssh.ParseRawPrivateKeyWithPassphrase([]byte(rawPEM), []byte(passphrase)); err != nil {
		return fmt.Errorf("generated private key passphrase verification failed: %w", err)
	}
	return nil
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
	agentDraft ...*identityAgentEditor,
) error {
	var ident domain.Identity
	if existing, err := c.app.Vault().Identity(id); err == nil {
		ident = existing
	} else {
		ident.ID = id
	}

	ident.Username = strings.TrimSpace(username)
	ident.Group = group
	ident.Comment = comment
	ident.SetName(strings.TrimSpace(name))

	switch mode {
	case identModeSSHAgent, identMode1Password:
		if len(agentDraft) != 1 {
			return errors.New("missing agent editor")
		}
		sock, err := agentDraft[0].socket(mode, c.app.Locale.Peek())
		if err != nil {
			return err
		}
		ident.SetAgentSocket(&sock)
		ident.Password = ""
		ident.PrivateKey = ""
		ident.PublicKey = agentDraft[0].selected.Peek()
	case identModePassword:
		ident.SetAgentSocket(nil)
		ident.PrivateKey = ""
		ident.PublicKey = ""
		if passwordInput != "" {
			ident.Password = passwordInput
		}
	default: // identModeKey
		ident.SetAgentSocket(nil)
		rawPriv := strings.TrimSpace(privKeyInput)
		usingGenerated := generatedPrivKey != "" && rawPriv == ""
		if usingGenerated {
			rawPriv = generatedPrivKey
			ident.Password = passwordInput
			if err := verifyGeneratedPEMEncryption(rawPriv, passwordInput); err != nil {
				return err
			}
		} else if passwordInput != "" {
			ident.Password = passwordInput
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
	c.app.ShowToast(c.app.TfPeek(i18n.KeyIdentitiesSavedToast, ident.DisplayName()), theme.ToneOK)
	return nil
}

func (c *identitiesController) duplicateIdentity(id uuid.UUID) {
	existing, err := c.app.Vault().Identity(id)
	if err != nil {
		c.app.ShowToast(text(c.app, "Duplicate failed: ", "复制副本失败：")+err.Error(), theme.ToneDanger)
		return
	}
	copyIdent := existing.SyncContent()
	copyIdent.ID = uuid.New()
	copyIdent.SetName(existing.DisplayName() + " copy")
	if err := c.app.SaveIdentity(copyIdent); err != nil {
		c.app.ShowToast(text(c.app, "Duplicate failed: ", "复制副本失败：")+err.Error(), theme.ToneDanger)
		return
	}
	c.selectedID.Set(copyIdent.ID)
	c.app.ShowToast(c.app.TfPeek(i18n.KeyIdentitiesDuplicatedToast, copyIdent.DisplayName()), theme.ToneOK)
}

func (c *identitiesController) deleteIdentity(red domain.RedactedIdentity) {
	if err := c.app.DeleteIdentity(red.ID); err != nil {
		c.app.ShowToast(text(c.app, "Delete failed: ", "删除失败：")+err.Error(), theme.ToneDanger)
		return
	}
	c.app.ShowToast(c.app.TfPeek(i18n.KeyIdentitiesDeletedToast, red.DisplayName), theme.ToneOK)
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

func (c *identitiesController) machinesUsingIdentityPeek(id uuid.UUID) []string {
	idStr := id.String()
	var names []string
	for _, m := range c.app.Machines.Peek() {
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

func (c *identitiesController) commitDetailIfValid() {
	id := c.detailID.Peek()
	if id == uuid.Nil {
		return
	}
	red, ok := c.app.IdentityByID(id)
	if !ok || !identParityDetailDirty(c, red, true) {
		return
	}
	m := c.detailMode.Peek()
	priv := c.detailPrivKey.Peek()
	kept := (red.HasPrivateKey && !c.detailReplacingKey.Peek() && strings.TrimSpace(priv) == "") || c.detailHasGenKey.Peek()
	_, _, valid := identParityEvalProblem(c.app.Locale.Peek(), c.app, m, priv, kept, c.detailPassword.Peek(), red.HasPassword)
	if !valid {
		return
	}
	if m == identModeSSHAgent && c.detailAgent.custom.Peek() && strings.TrimSpace(c.detailAgent.path.Peek()) == "" {
		return
	}
	c.saveDetail()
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
		q := strings.ToLower(c.query.Get())
		all := sharedMemo.Get()
		out := make([]domain.RedactedIdentity, 0, len(all))
		for _, id := range all {
			if q != "" {
				if !strings.Contains(strings.ToLower(id.Name), q) &&
					!strings.Contains(strings.ToLower(id.Group), q) &&
					!strings.Contains(strings.ToLower(id.Comment), q) {
					continue
				}
			}
			out = append(out, id)
		}
		slices.SortFunc(out, func(a, b domain.RedactedIdentity) int {
			if c := strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName)); c != 0 {
				return c
			}
			return strings.Compare(a.DisplayName, b.DisplayName)
		})
		return out
	}, nil)

	groupedMemo := ui.NewMemoFunc(func() []identityGroupBucket {
		items := filteredMemo.Get()
		byGroup := make(map[string][]domain.RedactedIdentity)
		for _, id := range items {
			byGroup[id.Group] = append(byGroup[id.Group], id)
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
			if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
				return c
			}
			return strings.Compare(a, b)
		})
		buckets := make([]identityGroupBucket, 0, len(names))
		for _, name := range names {
			items := byGroup[name]
			slices.SortFunc(items, func(a, b domain.RedactedIdentity) int {
				if c := strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName)); c != 0 {
					return c
				}
				return strings.Compare(a.DisplayName, b.DisplayName)
			})
			buckets = append(buckets, identityGroupBucket{
				Name:       name,
				Identities: items,
			})
		}
		return buckets
	}, nil)

	effectiveSelectedID := ui.NewMemo(func() uuid.UUID {
		cur := c.selectedID.Get()
		for _, id := range sharedMemo.Get() {
			if id.ID == cur {
				return cur
			}
		}
		for _, b := range groupedMemo.Get() {
			if len(b.Identities) > 0 {
				return b.Identities[0].ID
			}
		}
		return uuid.Nil
	})

	// Hydrate detail editor whenever selection changes (write-only safe).
	ui.Watch(effectiveSelectedID.Get, func(id, _ uuid.UUID) {
		if c.selectedID.Peek() != id {
			c.selectedID.Set(id)
		}
		if id == uuid.Nil {
			c.bumpKeyFileGen(c.detailPrivKey)
			c.bumpKeyFileGen(c.detailPublicKey)
			if c.detailID.Peek() != uuid.Nil {
				c.detailID.Set(uuid.Nil)
			}
			c.detailErr.Set("")
			return
		}
		if c.detailID.Peek() != id {
			if red, ok := c.app.IdentityByID(id); ok {
				c.loadDetail(red)
			}
		}
	})

	// Scrub write-only secret buffers whenever modal dialogs close (including Esc / backdrop click).
	ui.Watch(c.editorOpen.Get, func(open, _ bool) {
		if !open {
			c.passwordInput.Set("")
			c.privateKeyInput.Set("")
			c.generatedPrivateKey = ""
			c.generatedAppliedPass = ""
			c.hasGeneratedKey.Set(false)
			c.editorLoadedKey.Set(false)
			c.bumpKeyFileGen(c.privateKeyInput)
			c.bumpKeyFileGen(c.publicKeyView)
		}
	})
	ui.Watch(c.keygenOpen.Get, func(open, _ bool) {
		if !open {
			c.keygenPrivatePEM = ""
			c.keygenAppliedPassphrase = ""
			c.keygenPassphrase.Set("")
			c.keygenHasKey.Set(false)
		}
	})
	identParityBindAgentSource(c.detailAgentSource, c.detailMode, c.detailAgent)
	identParityBindAgentSource(c.editorAgentSource, c.authMode, c.editorAgent)

	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompactSize(winSize.Get())
	})

	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		type toolbarKey struct {
			loc     i18n.Locale
			compact bool
		}
		tbKey := ui.NewMemo(func() toolbarKey {
			return toolbarKey{loc: c.app.Locale.Get(), compact: isCompact.Get()}
		})
		ui.DynamicOn(tbKey.Get, func(tk toolbarKey) {
			loc := tk.loc
			var primary *theme.ToolbarAction
			if tk.compact {
				primary = &theme.ToolbarAction{
					Title:   c.app.TLoc(loc, i18n.KeyIdentitiesNewKey),
					Icon:    theme.IconPlus,
					Primary: true,
					OnClick: c.openCreate,
				}
			}
			tb := theme.ToolbarSpec{
				Primary:      primary,
				Search:       c.query,
				SearchPrompt: c.app.TLoc(loc, i18n.KeyIdentitiesSearch),
				Trailing: func() {
					theme.ToolbarPrimary(c.app.TLoc(loc, "common.new"), theme.IconPlus, c.openCreate).
						Label(c.app.TLoc(loc, i18n.KeyIdentitiesNewKey)).
						Tooltip(c.app.TLoc(loc, i18n.KeyIdentitiesNewKey))
				},
				Compact: &theme.CompactBar{
					Title: func() string { return c.app.TLoc(loc, i18n.KeyNavIdentities) },
					Trailing: func() {
						theme.MoreButton(c.app.TLoc(loc, i18n.KeyHomeMoreActions), func(m *ui.Menu) {
							m.Item(c.app.TPeek(i18n.KeyIdentitiesGenEd25519)).Icon(theme.MenuIcon(theme.IconSparkles)).OnClick(c.openKeygen)
						})
					},
				},
			}

			theme.Toolbar(tb)
			ui.Column().Style(
				s.Width(s.Fill), s.Grow(1), s.MinHeight(0),
				s.PaddingLeft(theme.S6), s.PaddingRight(theme.S6),
				s.PaddingTop(theme.S3), s.PaddingBottom(theme.S6),
			).Children(func() {
				ui.Show(func() bool { return !isCompact.Get() }, func() {
					ui.Text(c.app.TLoc(loc, "identities.parity.title")).Style(theme.FPageTitle, s.Height(30), s.SingleLine(true))
				})
				ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MarginTop(func() float32 {
					if isCompact.Get() {
						return theme.S2
					}
					return theme.S5
				})).Children(func() {
					ui.Show(func() bool { return len(sharedMemo.Get()) == 0 }, func() {
						ui.Show(isCompact, func() {
							theme.EmptyStateIcon(
								theme.IconUser,
								c.app.TLoc(loc, "identities.parity.empty_title"),
								c.app.TLoc(loc, "identities.parity.empty_desc"),
								c.app.TLoc(loc, i18n.KeyIdentitiesNewKey),
								c.openCreate,
							)
						}, func() {
							theme.CardChrome(func() {
								ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.S2)).Children(func() {
									theme.Icon(theme.IconUser, 28, theme.CInkTertiary)
									ui.Text(c.app.TLoc(loc, "identities.parity.empty_title")).Style(theme.FBodyStrong)
									ui.Text(c.app.TLoc(loc, "identities.parity.empty_desc")).Style(theme.FHelp, s.TextAlign(s.Center))
									theme.Button(c.app.TLoc(loc, i18n.KeyIdentitiesNewKey), theme.ButtonPrimary, c.openCreate)
								})
							}, s.Width(s.Fill), s.Height(240))
						})
					}, func() {
						ui.Show(isCompact, func() {
							ui.Show(func() bool { return len(filteredMemo.Get()) == 0 }, func() {
								theme.EmptyStateIcon(
									theme.IconSearch,
									c.app.TLoc(loc, i18n.KeyCommonNoMatches),
									c.app.TLoc(loc, i18n.KeyCommonTryAnotherSearch),
									"",
									nil,
								)
							}, func() {
								c.compactList(loc, filteredMemo)
							})
						}, func() {
							c.desktopSplit(loc, groupedMemo, effectiveSelectedID)
						})
					})
				})
			})
		})

		c.editorDialog()
		c.keygenDialog()
		theme.ConfirmDialog(c.confirm)
	})
}

func (c *identitiesController) desktopSplit(loc i18n.Locale, groupedMemo *ui.Memo[[]identityGroupBucket], selectedMemo *ui.Memo[uuid.UUID]) {
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(theme.S4)).Children(func() {
		ui.Box().Style(s.Width(320), s.Shrink(0), s.Height(s.Fill)).Children(func() {
			theme.CardChrome(func() {
				ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
					ui.Column().Style(s.Width(s.Fill)).Children(func() {
						ui.Show(func() bool {
							n := 0
							for _, b := range groupedMemo.Get() {
								n += len(b.Identities)
							}
							return n == 0
						}, func() {
							ui.Row().Style(s.Width(s.Fill), s.PaddingX(theme.S2), s.PaddingY(theme.S2)).Children(func() {
								theme.HelpText(c.app.TLoc(loc, i18n.KeyCommonNoMatches), false)
							})
						})
						ui.For(groupedMemo, func(b identityGroupBucket) string { return b.Name }, func(b identityGroupBucket) {
							if b.Name != "" {
								ui.Row().Style(s.Width(s.Fill), s.Height(24), s.PaddingLeft(theme.S2), s.Align(s.Center)).Children(func() {
									theme.CapsLabel(b.Name, theme.CInkTertiary)
								})
							}
							for _, item := range b.Identities {
								c.listRow(loc, item, selectedMemo)
							}
						})
					})
				})
			}, s.Padding(theme.S2), s.Grow(1), s.Height(s.Fill))
		})

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
			ui.DynamicOn(func() identParityMetaKey {
				selID := selectedMemo.Get()
				k := identParityMetaKey{id: selID}
				if selID == uuid.Nil {
					return k
				}
				for _, r := range c.app.Identities.Get() {
					if r.ID == selID {
						k.hasKey, k.hasPass, k.usesAgent = r.HasPrivateKey, r.HasPassword, r.UsesAgent
						k.kind, k.alg, k.pub = r.AuthKind, r.KeyAlgorithm, r.PublicKey
						break
					}
				}
				return k
			}, func(k identParityMetaKey) {
				if k.id != uuid.Nil {
					if red, ok := c.app.IdentityByID(k.id); ok {
						c.detailCard(loc, red)
						return
					}
				}
				theme.CardChrome(func() {
					theme.EmptyStateIcon(theme.IconKeyRound, c.app.TLoc(loc, i18n.KeyIdentitiesSelectTitle), c.app.TLoc(loc, i18n.KeyIdentitiesSelectDesc), "", nil)
				}, s.Grow(1), s.Height(s.Fill))
			})
		})
	})
}

func (c *identitiesController) listRow(loc i18n.Locale, red domain.RedactedIdentity, selectedMemo *ui.Memo[uuid.UUID]) {
	title, subtitle := identParityRowLabels(loc, c.app, red)
	icon := identParityRowIcon(red)

	ui.Row().Style(s.Width(s.Fill), s.Height(44), s.Shrink(0), s.PaddingX(theme.S1), s.PaddingY(1)).OnClick(func() {
		if c.selectedID.Peek() == red.ID {
			return
		}
		c.commitDetailIfValid()
		c.selectedID.Set(red.ID)
	}).ContextMenu(func(m *ui.Menu) {
		app := c.app
		m.Item(app.TPeek("identities.parity.duplicate")).Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() {
			c.duplicateIdentity(red.ID)
		})
		m.Item(app.TPeek("identities.parity.copy_public_key")).Icon(theme.MenuIcon(theme.IconCopy)).Disabled(red.PublicKey == "").OnClick(func() {
			c.copyPublicKey(red.PublicKey)
		})
		m.Separator()
		m.Item(app.TPeek("identities.parity.delete_menu")).Icon(theme.MenuIcon(theme.IconTrash)).Danger().OnClick(func() {
			c.askDeleteIdentity(red)
		})
	}).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Radius(7),
			s.PaddingLeft(theme.S2), s.PaddingRight(theme.S2), s.Align(s.Center), s.Gap(theme.S2), s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				if selectedMemo.Get() == red.ID {
					return theme.CRowSelected
				}
				return s.Transparent
			}),
			s.Hover(s.Background(theme.CRowHover)),
		).Children(func() {
			theme.SymbolTile(icon, 26, true)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(title).Style(theme.FBodyStrong, s.SingleLine(true))
				if subtitle != "" {
					ui.Text(subtitle).Style(theme.FHelp, s.SingleLine(true))
				}
			})
		})
	})
}

func (c *identitiesController) detailCard(loc i18n.Locale, red domain.RedactedIdentity) {
	revertOpacity := func() float32 {
		if identParityDetailDirty(c, red, false) {
			return 1
		}
		return 0.45
	}
	onRevert := func() {
		if !identParityDetailDirty(c, red, true) {
			return
		}
		if latest, ok := c.app.IdentityByID(red.ID); ok {
			c.loadDetail(latest)
		}
	}
	saveOpacity := func() float32 {
		if identParityDetailDirty(c, red, false) && identParityDetailValid(c, red, false) {
			return 1
		}
		return 0.45
	}
	onSave := func() {
		if !identParityDetailDirty(c, red, true) {
			return
		}
		c.saveDetail()
	}
	theme.CardChrome(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S4), s.Padding(theme.S4)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
					ui.Text(func() string {
						return identParityUsageText(loc, c.app, c.machinesUsingIdentity(red.ID))
					}).Style(theme.FHelp, s.MaxLines(2), s.Grow(1), s.MinWidth(0))
					theme.MoreButton(c.app.TLoc(loc, "identities.parity.more"), func(m *ui.Menu) {
						app := c.app
						m.Item(app.TPeek("identities.parity.duplicate")).Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() {
							c.duplicateIdentity(red.ID)
						})
						m.Separator()
						m.Item(app.TPeek("identities.parity.delete_menu")).Icon(theme.MenuIcon(theme.IconTrash)).Danger().OnClick(func() {
							target := red
							if l, ok := app.IdentityByID(red.ID); ok {
								target = l
							}
							c.askDeleteIdentity(target)
						})
						m.Separator()
						m.Item(app.TPeek(i18n.KeyIdentitiesEditInSheet)).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
							if l, ok := app.IdentityByID(red.ID); ok {
								c.openEdit(l)
							}
						})
						m.Item(app.TPeek(i18n.KeyIdentitiesGenEd25519)).Icon(theme.MenuIcon(theme.IconSparkles)).OnClick(func() {
							c.openKeygen()
						})
					})
				})

				refs := identParityFormRefs{name: c.detailName, username: c.detailUsername, group: c.detailGroup, comment: c.detailComment, mode: c.detailMode, password: c.detailPassword, privKey: c.detailPrivKey, pubKey: c.detailPublicKey, replacingKey: c.detailReplacingKey, hasGenKey: c.detailHasGenKey, fileLoaded: c.detailLoadedKey, agent: c.detailAgent, agentSource: c.detailAgentSource, err: c.detailErr}
				opts := identParityFormOpts{nameLabel: "Identity Name", groupLabel: "Identity Group", privAreaLabel: "Detail Private Key", passLabel: "Detail Passphrase", commentLabel: "Identity Comment", storedAlg: red.KeyAlgorithm, allowsPassword: red.AuthKind == domain.IdentityAuthPassword, storedKey: red.HasPrivateKey, storedPass: red.HasPassword, isCompact: false, authOptions: identParityAuthOptions(loc, c.app, red.AuthKind == domain.IdentityAuthPassword), generateFn: c.generateDetailEd25519, clearGenExtra: func() { c.detailGenPrivKey = "" }}
				c.identParityFormFields(loc, opts, refs)

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(theme.S2)).Children(func() {
					theme.Button(c.app.TLoc(loc, i18n.KeyCommonRevert), theme.ButtonSecondary, onRevert).Style(s.Opacity(revertOpacity))
					theme.Button(c.app.TLoc(loc, i18n.KeyCommonSave), theme.ButtonPrimary, onSave).Style(s.Opacity(saveOpacity))
				})
			})
		})
	}, s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
}

func (c *identitiesController) editorDialog() {
	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompactSize(winSize.Get())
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
				return s.Px(540)
			}),
			s.Height(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(600)
			}),
			s.MaxHeight(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(600)
			}),
			s.Radius(theme.RadiusLG),
			s.Background(theme.CSurfaceSolid),
			s.Overflow(s.Clip),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Opacity: true, Pose: true}),
			s.Enter(s.Opacity(0), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Scale(0.96)),
		)

		ui.DynamicOn(c.app.Locale.Get, func(loc i18n.Locale) {
			title := c.app.TLoc(loc, i18n.KeyIdentitiesNewSSHKey)
			if c.editingID.Peek() != uuid.Nil {
				title = c.app.TLoc(loc, i18n.KeyIdentitiesEditIdentity)
			}
			identParitySheetFrame(title, isCompact.Get, func() {
				ui.DynamicOn(isCompact.Get, func(comp bool) {
					storedAlg := ""
					storedKey, storedPass := false, false
					if ed, ok := c.app.IdentityByID(c.editingID.Peek()); ok {
						storedAlg, storedKey, storedPass = ed.KeyAlgorithm, ed.HasPrivateKey, ed.HasPassword
					}
					refs := identParityFormRefs{name: c.name, username: c.username, group: c.group, comment: c.comment, mode: c.authMode, password: c.passwordInput, privKey: c.privateKeyInput, pubKey: c.publicKeyView, replacingKey: c.editorReplacingKey, hasGenKey: c.hasGeneratedKey, fileLoaded: c.editorLoadedKey, agent: c.editorAgent, agentSource: c.editorAgentSource, err: c.editorErr}
					authOpts := identParityAuthOptions(loc, c.app, c.editorAllowsPassword)
					if comp {
						authOpts = identParityCompactAuthOptions(loc, c.app)
					}
					opts := identParityFormOpts{nameLabel: "Sheet Identity Name", groupLabel: "Sheet Identity Group", privAreaLabel: "Private Key", passLabel: "Sheet Password", commentLabel: "Comment", storedAlg: storedAlg, allowsPassword: c.editorAllowsPassword, storedKey: storedKey, storedPass: storedPass, isCompact: comp, authOptions: authOpts, generateFn: c.generateEd25519InEditor, clearGenExtra: func() { c.generatedPrivateKey = "" }}
					c.identParityFormFields(loc, opts, refs)
				})
			}, func() {
				theme.Button(c.app.TLoc(loc, i18n.KeyCommonCancel), theme.ButtonSecondary, func() {
					c.passwordInput.Set("")
					c.privateKeyInput.Set("")
					c.editorOpen.Set(false)
				})
				theme.Button(c.app.TLoc(loc, i18n.KeyCommonSave), theme.ButtonPrimary, c.saveEditor)
			})
		})
	})
}

func (c *identitiesController) keygenDialog() {
	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompactSize(winSize.Get())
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
				return s.Px(540)
			}),
			s.Height(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(600)
			}),
			s.MaxHeight(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(600)
			}),
			s.Radius(theme.RadiusCard),
			s.Background(theme.CSurfaceSolid),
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

						fieldPair(0, 140, func() {
							fieldBlock(c.app.TLoc(loc, i18n.KeyIdentitiesKeyName), func() {
								theme.TextField(c.keygenName, "Ed25519 Key", false).Label("Key Name")
							})
						}, func() {
							fieldBlock(c.app.TLoc(loc, i18n.KeyCommonGroup), func() {
								theme.TextField(c.keygenGroup, "Ops", false).Label("Key Group")
							})
						})

						fieldBlock(c.app.TLoc(loc, i18n.KeyIdentitiesKeyComment), func() {
							theme.TextField(c.keygenComment, "ops@tamigo", true).Label("Key Comment")
						})

						fieldBlock(c.app.TLoc(loc, i18n.KeyIdentitiesPassphraseOpt), func() {
							theme.TextField(c.keygenPassphrase, c.app.TLoc(loc, i18n.KeyIdentitiesPassphrasePlaceholder), true).
								Password(true).
								Label("Key Passphrase")
						})

						ui.Show(c.keygenHasKey, func() {
							theme.Box(func() {
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
									theme.Tag(c.app.TLoc(loc, i18n.KeyIdentitiesPrivKeySealed), theme.IconLock, theme.TagSuccess)
									ui.Row().Style(s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
										theme.ButtonWith(c.app.TLoc(loc, i18n.KeyIdentitiesRegenerate), theme.IconRefreshCW, theme.ButtonGhost, theme.ButtonSmall, c.runKeygen)
										theme.ButtonWith(c.app.TLoc(loc, i18n.KeyServersCopyPublicKey), theme.IconCopy, theme.ButtonSecondary, theme.ButtonSmall, func() {
											ui.Current().WriteClipboard(c.keygenPublicKey.Peek())
											c.app.ShowToast(c.app.TPeek(i18n.KeyIdentitiesCopiedPubKey), theme.ToneOK)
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
		).Style(s.Height(s.Fill))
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
