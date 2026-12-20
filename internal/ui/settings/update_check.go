package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// CurrentAppVersion is the running Tamigo application version shown in Settings -> About
// and compared against GitHub Releases during in-app update checks.
const CurrentAppVersion = "0.1.8"

// LatestReleaseAPIURL is the GitHub Releases endpoint checked by "Check for Updates".
const LatestReleaseAPIURL = "https://api.github.com/repos/delete-cloud/tamigo/releases/latest"

// UpdateCheckResult summarizes the outcome of a GitHub release update check.
type UpdateCheckResult struct {
	CurrentVersion  string
	LatestVersion   string
	ReleaseURL      string
	UpdateAvailable bool
}

type githubReleasePayload struct {
	TagName    string `json:"tag_name"`
	HTMLURL    string `json:"html_url"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

// CheckLatestRelease queries apiURL (GitHub Releases JSON schema) and compares the
// latest stable release tag against currentVersion.
func CheckLatestRelease(ctx context.Context, client *http.Client, apiURL, currentVersion string) (UpdateCheckResult, error) {
	if strings.TrimSpace(apiURL) == "" {
		apiURL = LatestReleaseAPIURL
	}
	parsedURL, err := url.Parse(apiURL)
	if err != nil || (parsedURL.Scheme != "https" && parsedURL.Scheme != "http") {
		return UpdateCheckResult{}, fmt.Errorf("settings: invalid update check URL %q", apiURL)
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return UpdateCheckResult{}, fmt.Errorf("settings: build update request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Tamigo/"+strings.TrimPrefix(strings.TrimSpace(currentVersion), "v"))

	resp, err := client.Do(req)
	if err != nil {
		return UpdateCheckResult{}, fmt.Errorf("settings: fetch latest release: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return UpdateCheckResult{}, fmt.Errorf("settings: update check returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return UpdateCheckResult{}, fmt.Errorf("settings: read update response: %w", err)
	}
	var payload githubReleasePayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return UpdateCheckResult{}, fmt.Errorf("settings: decode update response: %w", err)
	}
	latest := strings.TrimPrefix(strings.TrimSpace(payload.TagName), "v")
	if latest == "" {
		return UpdateCheckResult{}, fmt.Errorf("settings: release response missing tag_name")
	}
	cur := strings.TrimPrefix(strings.TrimSpace(currentVersion), "v")

	relURL := strings.TrimSpace(payload.HTMLURL)
	if !isAllowedReleaseURL(relURL) {
		relURL = ""
	}

	return UpdateCheckResult{
		CurrentVersion:  cur,
		LatestVersion:   latest,
		ReleaseURL:      relURL,
		UpdateAvailable: CompareSemver(latest, cur) > 0,
	}, nil
}

// CompareSemver compares two semantic version strings (with optional leading "v"
// and optional "-prerelease" suffix). Returns -1 if a < b, 0 if a == b, +1 if a > b.
func CompareSemver(a, b string) int {
	aCore, aPre := splitSemver(a)
	bCore, bPre := splitSemver(b)
	for i := 0; i < 3; i++ {
		if aCore[i] < bCore[i] {
			return -1
		}
		if aCore[i] > bCore[i] {
			return 1
		}
	}
	switch {
	case aPre == "" && bPre == "":
		return 0
	case aPre == "" && bPre != "":
		return 1 // stable > prerelease
	case aPre != "" && bPre == "":
		return -1
	default:
		return comparePrerelease(aPre, bPre)
	}
}

func isAllowedReleaseURL(raw string) bool {
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	if !strings.EqualFold(u.Hostname(), "github.com") {
		return false
	}
	return strings.HasPrefix(u.Path, "/delete-cloud/tamigo/releases/") ||
		strings.HasPrefix(u.Path, "/delete-cloud/tamio-mygo/releases/")
}

// comparePrerelease implements SemVer 2.0.0 §11.4 dot-separated prerelease ordering.
func comparePrerelease(a, b string) int {
	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")
	limit := min(len(aParts), len(bParts))
	for i := 0; i < limit; i++ {
		if aParts[i] == bParts[i] {
			continue
		}
		aNum, aErr := strconv.Atoi(aParts[i])
		bNum, bErr := strconv.Atoi(bParts[i])
		switch {
		case aErr == nil && bErr == nil:
			if aNum < bNum {
				return -1
			}
			return 1
		case aErr == nil && bErr != nil:
			return -1 // numeric identifiers always have lower precedence than non-numeric
		case aErr != nil && bErr == nil:
			return 1
		default:
			return strings.Compare(aParts[i], bParts[i])
		}
	}
	if len(aParts) < len(bParts) {
		return -1
	}
	if len(aParts) > len(bParts) {
		return 1
	}
	return 0
}

func splitSemver(raw string) ([3]int, string) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if plus := strings.IndexByte(s, '+'); plus >= 0 {
		s = s[:plus]
	}
	pre := ""
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		pre = s[dash+1:]
		s = s[:dash]
	}
	var parts [3]int
	fields := strings.Split(s, ".")
	for i := 0; i < 3 && i < len(fields); i++ {
		if n, err := strconv.Atoi(fields[i]); err == nil && n >= 0 {
			parts[i] = n
		}
	}
	return parts, pre
}
