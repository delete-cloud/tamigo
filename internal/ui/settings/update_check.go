package settings

import (
	"context"
	"net/http"

	"github.com/delete-cloud/tamigo/internal/updater"
)

// CurrentAppVersion is the fallback Tamigo version string when AppState does not
// provide one from mygo.App.Version().
const CurrentAppVersion = "0.1.11"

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
