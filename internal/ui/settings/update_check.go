package settings

import (
	"context"
	"net/http"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/delete-cloud/tamigo/internal/updater"
	"github.com/egoist/mygo/ui"
)

// CurrentAppVersion is the fallback Tamigo version string when AppState does not
// provide one from mygo.App.Version().
const CurrentAppVersion = "0.1.17"

// LatestReleaseAPIURL is the GitHub Releases endpoint checked by "Check for Updates".
const LatestReleaseAPIURL = updater.LatestReleaseAPIURL

// UpdateCheckResult aliases updater.ReleaseInfo for callers in package settings.
type UpdateCheckResult = updater.ReleaseInfo

// CheckLatestRelease queries apiURL (GitHub Releases JSON schema) and compares the
// latest stable release tag against currentVersion.
func CheckLatestRelease(ctx context.Context, client *http.Client, apiURL, currentVersion string) (UpdateCheckResult, error) {
	return updater.CheckLatestRelease(ctx, client, apiURL, currentVersion)
}

// CompareSemver compares two semantic version strings per SemVer 2.0.0 §11.
func CompareSemver(a, b string) int {
	return updater.CompareSemver(a, b)
}

// Keep raw request diagnostics available on touch screens without making
// them the title of the last known release. A new error starts collapsed.
func renderUpdateCheckError(app *state.AppState, loc i18n.Locale) {
	ui.DynamicOn(func() string {
		us := app.UpdateState.Get()
		if us.ErrorAction == state.UpdateActionCheck {
			return us.Error
		}
		return ""
	}, func(detail string) {
		if detail == "" {
			return
		}
		expanded := ui.NewSignal(false)
		ui.Row().Style(rowWrapStyle).Children(func() {
			theme.HelpText(func() string {
				if app.UpdateState.Get().CheckNetworkError {
					return trLoc(loc, "Unable to connect to GitHub", "无法连接 GitHub")
				}
				return trLoc(loc, "Unable to check GitHub Releases", "无法检查 GitHub 更新")
			}, true)
			theme.SmallButton(func() string {
				if expanded.Get() {
					return trLoc(loc, "Hide details", "收起详情")
				}
				return trLoc(loc, "Show details", "查看详情")
			}, theme.ButtonSecondary, func() { expanded.Set(!expanded.Peek()) })
		})
		ui.Show(expanded, func() { theme.HelpText(detail, false) })
	})
}
