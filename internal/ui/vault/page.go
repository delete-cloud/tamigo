package vault

import (
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	tabIdentities = "identities"
	tabSnippets   = "snippets"
	tabForwards   = "forwards"
)

var (
	errorBannerStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(theme.SpaceSM),
		s.Radius(theme.RadiusSM),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Danger),
		s.Background(s.Palette.Surface),
	)
	listColStyle = s.Of(
		s.Width(s.Fill),
		s.Gap(theme.SpaceSM),
	)
	scrollFillStyle = s.Of(
		s.Width(s.Fill),
		s.Grow(1),
	)
)

// Page renders the 3-tab Vault & Automation workspace (Identities, Snippets, Port Forwards).
func Page(app *state.AppState) ui.Element {
	if app == nil {
		panic("vault.Page: AppState must not be nil")
	}

	activeTab := ui.NewSignal(tabIdentities)
	identCtrl := newIdentitiesController(app)
	snipCtrl := newSnippetsController(app)
	fwdCtrl := newForwardsController(app)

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
			"Vault & Automation",
			"SSH identities (write-only secrets), reusable snippets, and port forwarding tunnels",
			nil,
		)

		theme.TabStrip([]theme.TabItem{
			{ID: tabIdentities, LabelFn: func() string { return app.T(i18n.KeyNavIdentities) }},
			{ID: tabSnippets, LabelFn: func() string { return app.T(i18n.KeyNavSnippets) }},
			{ID: tabForwards, LabelFn: func() string { return app.T(i18n.KeyNavPortForwards) }},
		}, activeTab, nil)

		ui.DynamicOn(activeTab.Get, func(tab string) {
			switch tab {
			case tabSnippets:
				snipCtrl.view()
			case tabForwards:
				fwdCtrl.view()
			default:
				identCtrl.view()
			}
		})
	})
}

func labeledField(label string, sig *ui.Signal[string], placeholder string, width float32) {
	ui.Field(label, func() {
		ui.TextInput(sig).Placeholder(placeholder).Style(s.Width(s.Fill))
	}).Style(s.MinWidth(width), s.Grow(1))
}

// IdentitiesPage renders the standalone Identities Manage view (Phase A contract stub).
func IdentitiesPage(app *state.AppState) ui.Element {
	if app == nil {
		panic("vault.IdentitiesPage: AppState must not be nil")
	}
	ctrl := newIdentitiesController(app)
	return ui.Column().Style(theme.PageStyle).Children(func() {
		ctrl.view()
	})
}

// SnippetsPage renders the standalone Snippets Manage view (Phase A contract stub).
func SnippetsPage(app *state.AppState) ui.Element {
	if app == nil {
		panic("vault.SnippetsPage: AppState must not be nil")
	}
	ctrl := newSnippetsController(app)
	return ui.Column().Style(theme.PageStyle).Children(func() {
		ctrl.view()
	})
}

// ForwardsPage renders the standalone Port Forward Manage view (Phase A contract stub).
func ForwardsPage(app *state.AppState) ui.Element {
	if app == nil {
		panic("vault.ForwardsPage: AppState must not be nil")
	}
	ctrl := newForwardsController(app)
	return ui.Column().Style(theme.PageStyle).Children(func() {
		ctrl.view()
	})
}
