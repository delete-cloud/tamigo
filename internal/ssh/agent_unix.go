//go:build (darwin && !ios) || (linux && !android) || freebsd || openbsd || netbsd

package ssh

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// connectAgent dials the requested SSH agent Unix domain socket.
// An empty socketPath resolves SSH_AUTH_SOCK; leading "~/" expands to the user's home directory
// (supporting macOS 1Password agent sockets).
func connectAgent(socketPath string) (ssh.AuthMethod, io.Closer, error) {
	resolved, err := resolveAgentSocketPath(socketPath)
	if err != nil {
		return nil, nil, err
	}
	conn, err := net.Dial("unix", resolved)
	if err != nil {
		return nil, nil, fmt.Errorf("ssh: connect agent socket %q: %w", resolved, err)
	}
	ag := agent.NewClient(conn)
	return ssh.PublicKeysCallback(ag.Signers), conn, nil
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
