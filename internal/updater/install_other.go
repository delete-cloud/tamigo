//go:build !darwin || ios

package updater

import (
	"context"
	"fmt"
	"net/http"
)

// ProgressStage identifies the current step of an in-app update.
type ProgressStage string

const (
	StageChecksums   ProgressStage = "checksums"
	StageDownloading ProgressStage = "downloading"
	StageVerifying   ProgressStage = "verifying"
	StageInstalling  ProgressStage = "installing"
)

// CanSelfUpdateInPlace reports whether this platform supports automatic
// in-place bundle replacement and relaunch.
func CanSelfUpdateInPlace() bool {
	return false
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
