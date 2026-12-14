//go:build !((darwin && !ios) || (linux && !android) || windows || ios || android)

package opendalnative

import "errors"

func loadBackend() (nativeBackend, error) {
	return nil, errors.ErrUnsupported
}
