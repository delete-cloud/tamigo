//go:build !windows

package store

// restrictPathPermissions is a no-op on non-Windows platforms where POSIX
// 0700/0600 modes are enforced directly on directories and files.
func restrictPathPermissions(_ string) error {
	return nil
}
