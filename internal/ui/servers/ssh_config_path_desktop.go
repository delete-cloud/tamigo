//go:build !ios && !android

package servers

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func canLoadLocalSSHConfig() bool { return true }

func expandHomePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", fmt.Errorf("empty path")
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		if p == "~" {
			return home, nil
		}
		return filepath.Join(home, p[2:]), nil
	}
	return p, nil
}

func defaultLocalSSHConfigPath() (string, error) {
	return expandHomePath("~/.ssh/config")
}

func readLocalSSHConfig() (string, error) {
	path, err := defaultLocalSSHConfigPath()
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return string(raw), nil
}

func readLocalSSHKeyFile(keyPath string) (string, error) {
	resolved, err := expandHomePath(keyPath)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(resolved)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", resolved, err)
	}
	return string(raw), nil
}
