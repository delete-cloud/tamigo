//go:build (darwin && !ios) || (linux && !android) || freebsd || openbsd || netbsd

package ssh

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// dialAgent dials the requested SSH agent Unix domain socket.
// An empty socketPath resolves SSH_AUTH_SOCK; leading "~/" expands to the user's home directory
// (supporting macOS 1Password agent sockets).
func dialAgent(socketPath string) (net.Conn, error) {
	resolved, err := resolveAgentSocketPath(socketPath)
	if err != nil {
		return nil, err
	}
	conn, err := net.DialTimeout("unix", resolved, agentTimeout)
	if err != nil {
		return nil, fmt.Errorf("ssh: connect agent socket %q: %w", resolved, err)
	}
	return conn, nil
}

func resolveAgentSocketPath(socketPath string) (string, error) {
	path := strings.TrimSpace(socketPath)
	if path == "" || strings.EqualFold(path, "SSH_AUTH_SOCK") || path == "$SSH_AUTH_SOCK" {
		path = strings.TrimSpace(os.Getenv("SSH_AUTH_SOCK"))
		if path == "" {
			return "", fmt.Errorf("ssh: SSH_AUTH_SOCK is not set")
		}
		return path, nil
	}
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("ssh: resolve home directory for agent socket: %w", err)
		}
		return filepath.Join(home, path[2:]), nil
	}
	return path, nil
}
