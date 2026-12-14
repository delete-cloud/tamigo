package vault

import (
	"fmt"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	tssh "github.com/delete-cloud/tamio-mygo/internal/ssh"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const (
	identKindKeyPair   = "SSH Key Pair"
	identKindPassword  = "Password"
	identKindSSHAgent  = "SSH Agent"
	identKind1Password = "1Password Agent"
)

var identKindOptions = []string{
	identKindKeyPair,
	identKindPassword,
	identKindSSHAgent,
	identKind1Password,
}

type identitiesController struct {
	app *state.AppState

	editorOpen *ui.Signal[bool]
	editingID  *ui.Signal[uuid.UUID]
	name       *ui.Signal[string]
	username   *ui.Signal[string]
	group      *ui.Signal[string]
	comment    *ui.Signal[string]
	authKind   *ui.Signal[string]

	// Write-only secret inputs — NEVER pre-populated from vault and cleared immediately after Save.
	passwordInput   *ui.Signal[string]
	privateKeyInput *ui.Signal[string]
	publicKeyView   *ui.Signal[string]
	hasGeneratedKey *ui.Signal[bool]
	// generatedPrivateKey stays completely outside the UI tree so rendered text NEVER contains PEM material.
	generatedPrivateKey string

	editorErr *ui.Signal[string]
}

func newIdentitiesController(app *state.AppState) *identitiesController {
	return &identitiesController{
		app:             app,
		editorOpen:      ui.NewSignal(false),
		editingID:       ui.NewSignal(uuid.Nil),
		name:            ui.NewSignal(""),
		username:        ui.NewSignal(domain.DefaultSSHUsername),
		group:           ui.NewSignal(""),
		comment:         ui.NewSignal(""),
		authKind:        ui.NewSignal(identKindKeyPair),
		passwordInput:   ui.NewSignal(""),
		privateKeyInput: ui.NewSignal(""),
		publicKeyView:   ui.NewSignal(""),
		hasGeneratedKey: ui.NewSignal(false),
		editorErr:       ui.NewSignal(""),
	}
}

func (c *identitiesController) openCreate() {
	c.editingID.Set(uuid.Nil)
	c.name.Set("")
	c.username.Set(domain.DefaultSSHUsername)
	c.group.Set("")
	c.comment.Set("")
	c.authKind.Set(identKindKeyPair)
	c.passwordInput.Set("")
	c.privateKeyInput.Set("")
	c.publicKeyView.Set("")
	c.hasGeneratedKey.Set(false)
	c.generatedPrivateKey = ""
	c.editorErr.Set("")
	c.editorOpen.Set(true)
}

func (c *identitiesController) openEdit(red domain.RedactedIdentity) {
	c.editingID.Set(red.ID)
	c.name.Set(red.Name)
	c.username.Set(red.Username)
	c.group.Set(red.Group)
	c.comment.Set(red.Comment)
	switch red.AuthKind {
	case domain.IdentityAuthAgent:
		if red.AgentName == "1Password" {
			c.authKind.Set(identKind1Password)
		} else {
			c.authKind.Set(identKindSSHAgent)
		}
	case domain.IdentityAuthPassword:
		c.authKind.Set(identKindPassword)
	default:
		c.authKind.Set(identKindKeyPair)
	}
	// STRICT WRITE-ONLY INVARIANT: never populate Password or PrivateKey into edit fields.
	c.passwordInput.Set("")
	c.privateKeyInput.Set("")
	c.publicKeyView.Set(red.PublicKey)
	c.hasGeneratedKey.Set(false)
	c.generatedPrivateKey = ""
	c.editorErr.Set("")
	c.editorOpen.Set(true)
}

func (c *identitiesController) generateEd25519() {
	comment := strings.TrimSpace(c.name.Peek())
	if comment == "" {
		comment = strings.TrimSpace(c.username.Peek())
	}
	if comment == "" {
		comment = "tamio"
	}
	privPEM, pubAuth, err := c.app.GenerateEd25519Key(comment)
	if err != nil {
		c.editorErr.Set("Ed25519 keygen failed: " + err.Error())
		return
	}
	// Keep generated private key strictly write-only outside rendered UI text.
	c.generatedPrivateKey = privPEM
	c.privateKeyInput.Set("")
	c.publicKeyView.Set(strings.TrimSpace(pubAuth))
	c.hasGeneratedKey.Set(true)
	c.authKind.Set(identKindKeyPair)
	c.editorErr.Set("")
	c.app.ShowToast("Generated new Ed25519 key pair (private key write-only)", theme.ToneOK)
}

func (c *identitiesController) save() {
	id := c.editingID.Peek()
	var ident domain.Identity
	if id != uuid.Nil {
		// Preserve existing write-only secrets from encrypted vault when user leaves inputs blank.
		if existing, err := c.app.Vault().Identity(id); err == nil {
			ident = existing
		} else {
			ident.ID = id
		}
	} else {
		ident.ID = uuid.New()
	}

	ident.Username = strings.TrimSpace(c.username.Peek())
	ident.Group = strings.TrimSpace(c.group.Peek())
	ident.Comment = strings.TrimSpace(c.comment.Peek())
	ident.SetName(strings.TrimSpace(c.name.Peek()))

	kind := c.authKind.Peek()
	switch kind {
	case identKindSSHAgent:
		sock := ""
		ident.SetAgentSocket(&sock)
		ident.Password = ""
		ident.PrivateKey = ""
		ident.PublicKey = strings.TrimSpace(c.publicKeyView.Peek())
	case identKind1Password:
		sock := domain.OnePasswordAgentSocket
		ident.SetAgentSocket(&sock)
		ident.Password = ""
		ident.PrivateKey = ""
		ident.PublicKey = strings.TrimSpace(c.publicKeyView.Peek())
	case identKindPassword:
		ident.SetAgentSocket(nil)
		ident.PrivateKey = ""
		ident.PublicKey = ""
		if pw := c.passwordInput.Peek(); pw != "" {
			ident.Password = pw
		}
	default: // Key Pair
		ident.SetAgentSocket(nil)
		if pw := c.passwordInput.Peek(); pw != "" {
			ident.Password = pw // optional key passphrase
		}
		rawPriv := strings.TrimSpace(c.privateKeyInput.Peek())
		if c.generatedPrivateKey != "" && rawPriv == "" {
			rawPriv = c.generatedPrivateKey
		}
		if rawPriv != "" {
			ident.PrivateKey = rawPriv
			if pub := strings.TrimSpace(c.publicKeyView.Peek()); pub != "" {
				ident.PublicKey = pub
			} else if derived, err := tssh.PublicKeyFromPrivate(rawPriv, ident.Password); err == nil {
				ident.PublicKey = strings.TrimSpace(derived)
			}
		} else if pub := strings.TrimSpace(c.publicKeyView.Peek()); pub != "" {
			ident.PublicKey = pub
		}
	}

	if err := ident.Validate(); err != nil {
		c.editorErr.Set(err.Error())
		return
	}
	if err := c.app.SaveIdentity(ident); err != nil {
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
	c.app.ShowToast("Saved identity "+ident.DisplayName(), theme.ToneOK)
}

func (c *identitiesController) view() {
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

	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Gap(theme.SpaceMD)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				return fmt.Sprintf("%d saved credentials (secrets are strictly write-only)", len(sharedMemo.Get()))
			}).Style(theme.MutedStyle)
			theme.Button("Add Identity", theme.ButtonPrimary, c.openCreate)
		})

		ui.Show(c.editorOpen, func() {
			c.editorPanel()
		})

		ui.ScrollView().Style(scrollFillStyle).Children(func() {
			ui.Show(func() bool { return len(sharedMemo.Get()) == 0 }, func() {
				theme.EmptyState(
					"No identities yet",
					"Add an SSH password, paste a private key, configure an SSH agent, or generate an Ed25519 key pair.",
					func() {
						theme.Button("Add Identity", theme.ButtonPrimary, c.openCreate)
					},
				)
			}, func() {
				ui.Column().Style(listColStyle).Children(func() {
					ui.For(sharedMemo, func(id domain.RedactedIdentity) uuid.UUID { return id.ID }, func(id domain.RedactedIdentity) {
						c.identityRow(id)
					})
				})
			})
		})
	})
}

func (c *identitiesController) identityRow(id domain.RedactedIdentity) {
	red := id
	theme.Card(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(theme.SpaceSM), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceSM), s.Wrap(true)).Children(func() {
					ui.Text(red.DisplayName).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
					if red.Username != "" {
						ui.Text("user: " + red.Username).Style(theme.MutedStyle)
					}
					if red.Group != "" {
						theme.Badge(red.Group, theme.ToneAccent)
					}
				})
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceXS), s.Wrap(true)).Children(func() {
					if red.UsesAgent {
						name := red.AgentName
						if name == "" {
							name = "SSH Agent"
						}
						theme.Badge(name, theme.ToneAccent)
					}
					if red.HasPrivateKey {
						label := "Private Key Stored"
						if red.KeyAlgorithm != "" {
							label = "Key · " + red.KeyAlgorithm
						}
						theme.Badge(label, theme.ToneOK)
					}
					if red.HasPassword {
						theme.Badge("Password Stored", theme.ToneOK)
					}
					if red.Comment != "" {
						ui.Text(red.Comment).Style(theme.MutedStyle)
					}
				})
			})
			ui.Row().Style(s.Gap(theme.SpaceXS), s.Align(s.Center)).Children(func() {
				if red.PublicKey != "" {
					pub := red.PublicKey
					theme.Button("Copy Public Key", theme.ButtonSecondary, func() {
						ui.Current().WriteClipboard(pub)
						c.app.ShowToast("Copied public key", theme.ToneOK)
					})
				}
				theme.Button("Edit", theme.ButtonGhost, func() { c.openEdit(red) })
				theme.Button("Delete", theme.ButtonDanger, func() {
					if err := c.app.DeleteIdentity(red.ID); err != nil {
						c.app.ShowToast("Delete failed: "+err.Error(), theme.ToneDanger)
						return
					}
					c.app.ShowToast("Deleted identity "+red.DisplayName, theme.ToneOK)
				})
			})
		})
	})
}

func (c *identitiesController) editorPanel() {
	theme.Card(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				if c.editingID.Get() == uuid.Nil {
					return "New Identity"
				}
				return "Edit Identity (Secrets Write-Only)"
			}).Style(theme.SectionTitleStyle)
			theme.Button("Close", theme.ButtonGhost, func() { c.editorOpen.Set(false) })
		})

		ui.Show(func() bool { return c.editorErr.Get() != "" }, func() {
			ui.Row().Style(errorBannerStyle).Children(func() {
				ui.Text(c.editorErr).Style(s.FontSize(theme.FontSM), s.TextColor(s.Palette.Danger))
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM), s.Wrap(true)).Children(func() {
			labeledField("Name", c.name, "Deploy Key", 180)
			labeledField("Default Username", c.username, "root", 140)
			labeledField("Group", c.group, "Ops", 140)
			ui.Field("Credential Type", func() {
				ui.Select(c.authKind, identKindOptions)
			}).Style(s.MinWidth(180))
		})

		ui.Show(func() bool {
			k := c.authKind.Get()
			return k == identKindPassword || k == identKindKeyPair
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceXS)).Children(func() {
				ui.Text(func() string {
					if c.authKind.Get() == identKindKeyPair {
						return "Key Passphrase (optional, write-only)"
					}
					return "Password (write-only)"
				}).Style(theme.MutedStyle).AccessHidden(true)
				ui.TextInput(c.passwordInput).
					Password(true).
					Placeholder("Enter new secret (never displayed after saving)").
					Label("Password").
					Style(s.Width(s.Fill))
			})
		})

		ui.Show(func() bool { return c.authKind.Get() == identKindKeyPair }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
					ui.Text("Private Key (write-only PEM)").Style(theme.MutedStyle).AccessHidden(true)
					theme.Button("Generate Ed25519 Key", theme.ButtonSecondary, c.generateEd25519)
				})

				ui.Show(c.hasGeneratedKey, func() {
					theme.Badge("Ed25519 private key generated (write-only, ready to save)", theme.ToneOK)
				})

				ui.TextArea(c.privateKeyInput).
					Placeholder("Paste OpenSSH private key here (leave blank to keep existing or generated key)").
					Lines(3, 6).
					Label("Private Key").
					Style(s.Width(s.Fill))

				ui.Show(func() bool { return c.publicKeyView.Get() != "" }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceXS)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
							ui.Text("Public Key (safe to share / add to authorized_keys)").Style(theme.MutedStyle)
							theme.Button("Copy Public Key", theme.ButtonGhost, func() {
								ui.Current().WriteClipboard(c.publicKeyView.Peek())
								c.app.ShowToast("Copied public key", theme.ToneOK)
							})
						})
						ui.Text(c.publicKeyView).Style(theme.MonoStyle)
					})
				})
			})
		})

		labeledField("Comment", c.comment, "Optional note", 200)

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.SpaceSM)).Children(func() {
			theme.Button(func() string { return c.app.T(i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
				c.editorOpen.Set(false)
			})
			theme.Button(func() string { return c.app.T(i18n.KeyCommonSave) }, theme.ButtonPrimary, c.save)
		})
	})
}
