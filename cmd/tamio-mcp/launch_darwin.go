//go:build darwin && !ios

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func launchTamigoApp(ctx context.Context) error {
	// If tamigo-mcp lives inside a Tamigo.app bundle, open that exact bundle first.
	if appPath := enclosingAppBundle(); appPath != "" {
		if err := exec.CommandContext(ctx, "/usr/bin/open", "-g", "-a", appPath).Run(); err == nil {
			return nil
		}
	}

	bundleID := firstNonEmpty(os.Getenv("TAMIGO_BUNDLE_ID"), os.Getenv("TAMIO_BUNDLE_ID"), "sb.moe.tamigo")
	if err := exec.CommandContext(ctx, "/usr/bin/open", "-g", "-b", bundleID).Run(); err == nil {
		return nil
	}
	if err := exec.CommandContext(ctx, "/usr/bin/open", "-g", "-a", "Tamigo").Run(); err == nil {
		return nil
	}
	return fmt.Errorf("failed to launch Tamigo (%s)", bundleID)
}

func enclosingAppBundle() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	dir := filepath.Clean(filepath.Dir(exe))
	for {
		if strings.HasSuffix(dir, ".app") {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
