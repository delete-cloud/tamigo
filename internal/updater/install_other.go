//go:build !darwin || ios

package updater

import (
	"context"
	"fmt"
	"net/http"
)

// CanSelfUpdateInPlace reports whether this platform supports automatic
// in-place bundle replacement and relaunch.
func CanSelfUpdateInPlace() bool {
	return false
}

// MaybeRunRelaunchHelper is a no-op on non-macOS platforms.
func MaybeRunRelaunchHelper(_ []string) (bool, int) {
	return false, 0
}

// PrepareStartupUpdate is a no-op on non-macOS platforms.
func PrepareStartupUpdate(_ string) bool {
	return false
}

// ConfirmStartupUpdate is a no-op on non-macOS platforms.
func ConfirmStartupUpdate(_ string) (string, bool) {
	return "", true
}

// StageAndScheduleInstall is currently implemented for macOS .app bundles;
// other platforms direct users to the official GitHub Release page.
func StageAndScheduleInstall(
	_ context.Context,
	_ *http.Client,
	_ ReleaseInfo,
	_ func(stage ProgressStage, downloaded, total int64),
) (bool, error) {
	return false, fmt.Errorf("updater: in-place install is only supported on macOS .app bundles")
}
