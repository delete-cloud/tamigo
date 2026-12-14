package servers

import (
	"fmt"
	"slices"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const groupAll = "All"

const (
	authModeIdentity  = "Identity"
	authModeSSHAgent  = "SSH Agent"
	authMode1Password = "1Password Agent"
	authModeNone      = "None (Tailscale SSH)"
)

type importCandidate struct {
	Machine  domain.Machine
	Selected *ui.Signal[bool]
}

type controller struct {
	app           *state.AppState
	query         *ui.Signal[string]
	selectedGroup *ui.Signal[string]

	// Server editor panel signals.
	editorOpen       *ui.Signal[bool]
	editingID        *ui.Signal[uuid.UUID]
	name             *ui.Signal[string]
	address          *ui.Signal[string]
	port             *ui.Signal[string]
	username         *ui.Signal[string]
	group            *ui.Signal[string]
	tags             *ui.Signal[string]
	authMode         *ui.Signal[string]
	identityChoice   *ui.Signal[string]
	proxyCommand     *ui.Signal[string]
	sftpStartDir     *ui.Signal[string]
	snippetChoice    *ui.Signal[string]
	shellIntegration *ui.Signal[bool]
	comment          *ui.Signal[string]
	editorErr        *ui.Signal[string]

	// ~/.ssh/config import panel signals.
	importOpen       *ui.Signal[bool]
	importText       *ui.Signal[string]
	importErr        *ui.Signal[string]
	importCandidates *ui.Signal[[]importCandidate]
}

func newController(app *state.AppState) *controller {
	return &controller{
		app:              app,
		query:            ui.NewSignal(""),
		selectedGroup:    ui.NewSignal(groupAll),
		editorOpen:       ui.NewSignal(false),
		editingID:        ui.NewSignal(uuid.Nil),
		name:             ui.NewSignal(""),
		address:          ui.NewSignal(""),
		port:             ui.NewSignal("22"),
		username:         ui.NewSignal(domain.DefaultSSHUsername),
		group:            ui.NewSignal(""),
		tags:             ui.NewSignal(""),
		authMode:         ui.NewSignal(authModeIdentity),
		identityChoice:   ui.NewSignal(""),
		proxyCommand:     ui.NewSignal(""),
		sftpStartDir:     ui.NewSignal(""),
		snippetChoice:    ui.NewSignal(""),
		shellIntegration: ui.NewSignal(false),
		comment:          ui.NewSignal(""),
		editorErr:        ui.NewSignal(""),
		importOpen:       ui.NewSignal(false),
		importText:       ui.NewSignal(""),
		importErr:        ui.NewSignal(""),
		importCandidates: ui.NewSignalFunc([]importCandidate{}, nil),
	}
}

var (
	toolbarRowStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(theme.SpaceSM),
	)
	pillsRowStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(theme.SpaceXS),
		s.Wrap(true),
	)
	listColStyle = s.Of(
		s.Width(s.Fill),
		s.Gap(theme.SpaceSM),
	)
	rowCardStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(theme.SpaceMD),
		s.Gap(theme.SpaceSM),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(theme.RadiusMD),
	)
	tableHeaderStyle = s.Of(
		s.Width(s.Fill),
		s.PaddingX(theme.SpaceMD),
		s.PaddingY(theme.SpaceXS),
		s.Gap(theme.SpaceMD),
		s.Align(s.Center),
	)
	actionBtnsRowStyle = s.Of(
		s.Align(s.Center),
		s.Gap(theme.SpaceXS),
		s.Wrap(true),
	)
	errorBannerStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(theme.SpaceSM),
		s.Radius(theme.RadiusSM),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Danger),
		s.Background(s.Palette.Surface),
	)
	scrollFillStyle = s.Of(
		s.Width(s.Fill),
		s.Grow(1),
	)
)

// OpenEditor opens the global Server Editor modal for machineID (nil = New Server).
func OpenEditor(app *state.AppState, machineID *uuid.UUID) {
	if app == nil {
		return
	}
	app.OpenServerEditor(machineID)
}

// EditorHost renders the global Server Editor scrim dialog whenever app.EditorTarget is non-nil
// (Phase A contract stub; Phase B ui-manage replaces with Tamio's 540pt ServerEditorDialog).
func EditorHost(app *state.AppState) ui.Element {
	if app == nil {
		return ui.Box().Style(s.Size(0, 0))
	}
	return ui.Box().Style(s.Width(0), s.Height(0)).Children(func() {
		ui.Show(func() bool { return app.EditorTarget.Get() != nil }, func() {
			ui.ZStack().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Right(0),
				s.Bottom(0),
				s.Left(0),
				s.ZIndex(80),
				s.Background(theme.CScrim),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
				ui.Box().Style(s.Width(theme.EditorWidth)).Children(func() {
					theme.Sheet("Server Editor", "", func() {
						ui.Text("Server editor loading…").Style(theme.FBody)
					}, func() {
						theme.Button("Close", theme.ButtonSecondary, func() {
							app.CloseServerEditor()
						})
					})
				})
			})
		}, nil)
	})
}

// Page renders the Servers directory, editor, and ~/.ssh/config importer.
func Page(app *state.AppState) ui.Element {
	if app == nil {
		panic("servers.Page: AppState must not be nil")
	}
	ctrl := newController(app)

	groupsMemo := ui.NewMemoFunc(func() []string {
		seen := make(map[string]struct{})
		for _, m := range app.Machines.Get() {
			if g := strings.TrimSpace(m.Group); g != "" {
				seen[g] = struct{}{}
			}
		}
		groups := make([]string, 0, len(seen)+1)
		groups = append(groups, groupAll)
		extra := make([]string, 0, len(seen))
		for g := range seen {
			extra = append(extra, g)
		}
		slices.Sort(extra)
		return append(groups, extra...)
	}, slices.Equal)

	filteredMemo := ui.NewMemoFunc(func() []domain.Machine {
		q := strings.TrimSpace(ctrl.query.Get())
		grp := ctrl.selectedGroup.Get()
		all := app.Machines.Get()
		out := make([]domain.Machine, 0, len(all))
		for _, m := range all {
			if grp != groupAll && strings.TrimSpace(m.Group) != grp {
				continue
			}
			if q != "" && !m.MatchesSearch(q) {
				continue
			}
			out = append(out, m)
		}
		slices.SortFunc(out, func(a, b domain.Machine) int {
			if c := strings.Compare(strings.ToLower(a.Group), strings.ToLower(b.Group)); c != 0 {
				return c
			}
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
		return out
	}, nil)

	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompact(winSize.Get().Width)
	})

	return ui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
		s.Padding(func() float32 {
			if isCompact.Get() {
				return theme.SpaceMD
			}
			return theme.SpaceXL
		}),
		s.Gap(theme.SpaceMD),
	).Children(func() {
		theme.SectionHeader(
			func() string { return app.T(i18n.KeyNavServers) },
			func() string {
				n := len(app.Machines.Get())
				return fmt.Sprintf("%d saved SSH hosts", n)
			},
			func() {
				theme.Button(func() string { return app.T(i18n.KeyServersImportSSHConfig) }, theme.ButtonSecondary, ctrl.openImport)
				theme.Button(func() string { return app.T(i18n.KeyServersAdd) }, theme.ButtonPrimary, ctrl.openCreate)
			},
		)

		ui.Show(ctrl.editorOpen, func() {
			ctrl.editorPanel()
		})

		ui.Show(ctrl.importOpen, func() {
			ctrl.importPanel()
		})

		// Search & group filter bar.
		ui.Row().Style(toolbarRowStyle).Children(func() {
			ui.SearchField(ctrl.query).Placeholder("Search host, address, group, tag…").Label("Search servers").Style(s.Grow(1))
		})

		ui.Row().Style(pillsRowStyle).Children(func() {
			ui.For(groupsMemo, func(g string) string { return g }, func(g string) {
				groupName := g
				ui.Button(groupName).Style(
					s.PaddingX(theme.SpaceMD),
					s.PaddingY(theme.SpaceXS),
					s.Radius(theme.RadiusPill),
					s.FontSize(theme.FontSM),
					s.BorderWidth(1),
					s.BorderColor(func() s.Color {
						if ctrl.selectedGroup.Get() == groupName {
							return s.Palette.Accent
						}
						return s.Palette.Border
					}),
					s.Background(func() s.Color {
						if ctrl.selectedGroup.Get() == groupName {
							return s.Palette.Accent
						}
						return s.Palette.Surface
					}),
					s.TextColor(func() s.Color {
						if ctrl.selectedGroup.Get() == groupName {
							return s.Palette.AccentText
						}
						return s.Palette.TextMuted
					}),
				).OnClick(func() {
					ctrl.selectedGroup.Set(groupName)
				})
			})
		})

		ui.ScrollView().Style(scrollFillStyle).Children(func() {
			ui.Show(func() bool { return len(filteredMemo.Get()) == 0 }, func() {
				theme.EmptyState(
					func() string { return app.T(i18n.KeyNavServers) },
					func() string { return app.T(i18n.KeyHomeEmpty) },
					func() {
						theme.Button(func() string { return app.T(i18n.KeyServersAdd) }, theme.ButtonPrimary, ctrl.openCreate)
					},
				)
			}, func() {
				ui.Column().Style(listColStyle).Children(func() {
					ui.Show(func() bool { return !isCompact.Get() }, func() {
						ui.Row().Style(tableHeaderStyle).Children(func() {
							ui.Text("SERVER").Style(theme.MutedStyle, s.Width(200), s.FontWeight(s.Semibold))
							ui.Text("ENDPOINT").Style(theme.MutedStyle, s.Grow(1), s.FontWeight(s.Semibold))
							ui.Text("AUTH").Style(theme.MutedStyle, s.Width(130), s.FontWeight(s.Semibold))
							ui.Text("ACTIONS").Style(theme.MutedStyle, s.Width(250), s.FontWeight(s.Semibold))
						})
					})

					ui.For(filteredMemo, func(m domain.Machine) uuid.UUID { return m.ID }, func(m domain.Machine) {
						ctrl.machineItem(m, isCompact)
					})
				})
			})
		})
	})
}

func (c *controller) machineItem(m domain.Machine, isCompact *ui.Memo[bool]) {
	machine := m
	authLabel, authTone := c.resolveAuthBadge(machine)
	endpoint := formatEndpoint(machine, c.lookupRedactedIdentity(machine))
	title := strings.TrimSpace(machine.Name)
	if title == "" {
		title = machine.RemoteAddress
	}

	ui.Column().Style(rowCardStyle).Children(func() {
		ui.Show(isCompact, func() {
			// Compact mobile card layout.
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					ui.Text(title).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
					ui.Text(endpoint).Style(theme.MutedStyle)
				})
				theme.Badge(authLabel, authTone)
			})
			c.tagsAndGroupRow(machine)
			c.actionButtons(machine)
		}, func() {
			// Desktop table row layout.
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.SpaceMD)).Children(func() {
				ui.Column().Style(s.Width(200), s.Gap(2)).Children(func() {
					ui.Text(title).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
					c.tagsAndGroupRow(machine)
				})
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					ui.Text(endpoint).Style(theme.MonoStyle)
					if pc := machine.ProxyCommand(); pc != "" {
						ui.Text("Proxy: " + pc).Style(theme.MutedStyle)
					}
				})
				ui.Row().Style(s.Width(130), s.Align(s.Center)).Children(func() {
					theme.Badge(authLabel, authTone)
				})
				ui.Row().Style(s.Width(250), s.Justify(s.End)).Children(func() {
					c.actionButtons(machine)
				})
			})
		})
	})
}

func (c *controller) tagsAndGroupRow(m domain.Machine) {
	tags := m.Tags()
	if strings.TrimSpace(m.Group) == "" && len(tags) == 0 {
		return
	}
	ui.Row().Style(s.Gap(theme.SpaceXS), s.Wrap(true), s.Align(s.Center)).Children(func() {
		if g := strings.TrimSpace(m.Group); g != "" {
			theme.Badge(g, theme.ToneAccent)
		}
		for _, tag := range tags {
			theme.Badge("#"+tag, theme.ToneNeutral)
		}
	})
}

func (c *controller) actionButtons(m domain.Machine) {
	machine := m
	ui.Row().Style(actionBtnsRowStyle).Children(func() {
		theme.Button("Terminal", theme.ButtonPrimary, func() {
			c.app.OpenTerminalForMachine(machine.ID)
		})
		theme.Button("SFTP", theme.ButtonSecondary, func() {
			if startDir := strings.TrimSpace(machine.FileTransferLoginPath()); startDir != "" {
				c.app.OpenSFTPAtPath(machine.ID, startDir)
				return
			}
			c.app.OpenSFTPForMachine(machine.ID)
		})
		theme.Button("Edit", theme.ButtonGhost, func() {
			c.openEdit(machine)
		})
		theme.Button("Delete", theme.ButtonDanger, func() {
			if err := c.app.DeleteMachine(machine.ID); err != nil {
				c.app.ShowToast("Delete failed: "+err.Error(), theme.ToneDanger)
				return
			}
			c.app.ShowToast("Deleted server "+machine.Name, theme.ToneOK)
		})
	})
}

func (c *controller) lookupRedactedIdentity(m domain.Machine) *domain.RedactedIdentity {
	id, ok, err := m.AssociatedIdentityID()
	if err != nil || !ok {
		return nil
	}
	ident, found := c.app.IdentityByID(id)
	if !found {
		return nil
	}
	return &ident
}

func (c *controller) resolveAuthBadge(m domain.Machine) (string, theme.Tone) {
	if m.SignsInWithoutCredentials() {
		return "None (Tailscale)", theme.ToneAccent
	}
	ident := c.lookupRedactedIdentity(m)
	if ident == nil {
		return "Missing Auth", theme.ToneWarn
	}
	switch ident.AuthKind {
	case domain.IdentityAuthAgent:
		if ident.AgentName != "" {
			return ident.AgentName, theme.ToneAccent
		}
		return "SSH Agent", theme.ToneAccent
	case domain.IdentityAuthKey:
		if ident.KeyAlgorithm != "" {
			return "Key · " + ident.KeyAlgorithm, theme.ToneOK
		}
		return "SSH Key", theme.ToneOK
	case domain.IdentityAuthPassword:
		return "Password", theme.ToneOK
	default:
		return "Missing Auth", theme.ToneWarn
	}
}

func formatEndpoint(m domain.Machine, ident *domain.RedactedIdentity) string {
	user := strings.TrimSpace(m.Username())
	if user == "" && ident != nil {
		user = strings.TrimSpace(ident.Username)
	}
	if user == "" {
		user = domain.DefaultSSHUsername
	}
	port := strings.TrimSpace(m.RemotePort)
	if port == "" || port == "22" {
		return fmt.Sprintf("%s@%s", user, m.RemoteAddress)
	}
	return fmt.Sprintf("%s@%s:%s", user, m.RemoteAddress, port)
}
