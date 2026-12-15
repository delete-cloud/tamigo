//go:build !windows

package backup

func restrictTempKeyFile(_ string) error {
	return nil
}
