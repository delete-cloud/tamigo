//go:build ios || android

package servers

import "errors"

func canLoadLocalSSHConfig() bool { return false }

func defaultLocalSSHConfigPath() (string, error) {
	return "", errors.ErrUnsupported
}

func readLocalSSHConfig() (string, error) {
	return "", errors.New("loading ~/.ssh/config is only supported on desktop; paste config text instead")
}

func readLocalSSHKeyFile(_ string) (string, error) {
	return "", errors.ErrUnsupported
}
