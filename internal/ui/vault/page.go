package vault

import (
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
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
		s.PaddingX(theme.S3),
		s.PaddingY(theme.S2),
		s.Radius(theme.RadiusLG),
		s.Background(theme.CDangerFill),
		s.Align(s.Center),
		s.Gap(theme.S2),
	)
)

func modalTransitionStyle() s.Attr {
	return s.Of(
		s.Background(theme.CSurfaceSolid),
		s.Overflow(s.Clip),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Opacity: true, Pose: true}),
		s.Enter(s.Opacity(0), s.Scale(0.96)),
		s.Exit(s.Opacity(0), s.Scale(0.96)),
	)
}

func isCompactWindowMemo() *ui.Memo[bool] {
	winSize := ui.Current().Size()
	return ui.NewMemo(func() bool {
		return theme.IsCompactSize(winSize.Get())
	})
}

func errorBannerRow(errSig *ui.Signal[string]) {
	ui.Row().Style(errorBannerStyle).Children(func() {
		theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
		ui.Text(errSig).Style(theme.FHelp, s.TextColor(theme.CDanger))
	})
}

func renderErrorBanner(errSig *ui.Signal[string]) {
	ui.Show(func() bool { return errSig.Get() != "" }, func() {
		errorBannerRow(errSig)
	})
}

func renderDesktopEmptyCard(icon theme.IconName, title string, titleStyle s.Attr, actionLabel string, onAction func()) {
	theme.CardChrome(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.S3)).Children(func() {
			theme.Icon(icon, 32, theme.CInkTertiary)
			ui.Text(title).Style(titleStyle, s.TextColor(theme.CInk))
			if onAction != nil {
				theme.Button(actionLabel, theme.ButtonPrimary, onAction)
			}
		})
	}, s.Width(s.Fill), s.Height(200), s.MarginTop(theme.S5), s.Shrink(0))
}

// IdentitiesPage renders Tamigo's standalone Identities Manage page with a master-detail
// identity list, write-only secret badges, inline editor, Add/Edit sheet, and Ed25519 keygen sheet.
func IdentitiesPage(app *state.AppState) ui.Element {
	if app == nil {
		panic("vault.IdentitiesPage: AppState must not be nil")
	}
	ctrl := newIdentitiesController(app)
	return ctrl.page()
}

// SnippetsPage renders Tamigo's standalone Snippets Manage page with group filter tabs,
// adaptive command tile cards, editor sheet, and multi-host Batch Run sheet.
func SnippetsPage(app *state.AppState) ui.Element {
	if app == nil {
		panic("vault.SnippetsPage: AppState must not be nil")
	}
	ctrl := newSnippetsController(app)
	return ctrl.page()
}

// ForwardsPage renders Tamigo's standalone Port Forward Manage page with Local (-L) / Remote (-R)
// tunnel rows, StatusDotHalo, live tabular connection/byte stats, Start/Stop toggles, and editor sheet.
func ForwardsPage(app *state.AppState) ui.Element {
	if app == nil {
		panic("vault.ForwardsPage: AppState must not be nil")
	}
	ctrl := newForwardsController(app)
	return ctrl.page()
}

// Page renders the backward-compatible 3-tab Vault & Automation workspace
// (Identities, Snippets, Port Forwards) powered by the Tamio-fidelity Manage pages.
func Page(app *state.AppState) ui.Element {
	if app == nil {
		panic("vault.Page: AppState must not be nil")
	}

	activeTab := ui.NewSignal(tabIdentities)
	identCtrl := newIdentitiesController(app)
	snipCtrl := newSnippetsController(app)
	fwdCtrl := newForwardsController(app)

	return ui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.MinHeight(0),
	).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.PaddingX(theme.S6),
			s.PaddingTop(theme.S3),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(theme.S3),
			s.Shrink(0),
		).Children(func() {
			theme.TabStrip([]theme.TabItem{
				{ID: tabIdentities, LabelFn: func() string { return app.T(i18n.KeyNavIdentities) }},
				{ID: tabSnippets, LabelFn: func() string { return app.T(i18n.KeyNavSnippets) }},
				{ID: tabForwards, LabelFn: func() string { return app.T(i18n.KeyNavPortForwards) }},
			}, activeTab, nil)
		})

		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.DynamicOn(activeTab.Get, func(tab string) {
				switch tab {
				case tabSnippets:
					snipCtrl.page()
				case tabForwards:
					fwdCtrl.page()
				default:
					identCtrl.page()
				}
			})
		})
	})
}

func fieldBlock(label string, control func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S1)).Children(func() {
		ui.Text(label).Style(theme.FHelp, s.FontWeight(s.Medium))
		control()
	})
}
