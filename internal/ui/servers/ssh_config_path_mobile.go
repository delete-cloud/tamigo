//go:build ios || android

package servers

import "errors"

func canLoadLocalSSHConfig() bool { return false }

func defaultLocalSSHConfigPath() (string, error) {
	return "", errors.ErrUnsupported
}

func readLocalSSHKeyFile(_ string) (string, error) {
	return "", errors.ErrUnsupported
}
