//go:build !ios && !android

package servers

import (
	"fmt"
	"os"
	"path/filepath"
)

func canLoadLocalSSHConfig() bool { return true }

func readLocalSSHConfig() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	path := filepath.Join(home, ".ssh", "config")
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return string(raw), nil
}
