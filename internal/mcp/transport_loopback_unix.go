//go:build !windows && !ios && !android

package mcp

import "os"

// restrictEndpointFile restricts path to owner read/write (0600) on Unix platforms.
func restrictEndpointFile(path string) error {
	return os.Chmod(path, 0o600)
}
