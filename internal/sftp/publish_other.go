//go:build !darwin && !linux && !windows

package sftp

import "errors"

func publishLocalCopy(src, dst string) error {
	return errors.New("safe local copy unsupported on this platform")
}
