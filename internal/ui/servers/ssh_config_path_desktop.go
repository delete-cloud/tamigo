//go:build !ios && !android

package servers

import (
	"fmt"
	"io"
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
	if !filepath.IsAbs(resolved) || strings.HasPrefix(resolved, "\\\\") || strings.HasPrefix(resolved, "//") {
		return "", fmt.Errorf("unsupported SSH key path")
	}
	limit := int64(1 << 20)
	if strings.HasSuffix(resolved, ".pub") {
		limit = 64 << 10
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return "", fmt.Errorf("invalid SSH key file")
	}
	f, err := os.OpenFile(resolved, os.O_RDONLY|sshImportOpenFlags, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return "", fmt.Errorf("SSH key file changed")
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return "", fmt.Errorf("invalid SSH key file")
	}
	return string(raw), nil
}
