package ssh

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

const agentTimeout = 5 * time.Second

// ParseAgentPublicKey accepts one OpenSSH public key line. ParseAuthorizedKey
// alone can skip broken lines, accept options and ignore the algorithm label.
func ParseAgentPublicKey(line string) (ssh.PublicKey, string, error) {
	line = strings.TrimSpace(line)
	key, comment, options, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil || strings.ContainsAny(line, "\r\n") || len(options) != 0 || strings.Fields(line)[0] != key.Type() {
		return nil, "", errors.New("ssh: invalid agent public key")
	}
	return key, comment, nil
}

// ListAgentKeys requests only public material. Bound the editor's refresh
// separately from signing, which may need interactive approval.
func ListAgentKeys(socketPath string) ([]string, error) {
	conn, err := dialAgent(socketPath)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(agentTimeout)); err != nil {
		return nil, err
	}
	return listAgentKeys(agent.NewClient(conn))
}

func listAgentKeys(ag agent.Agent) ([]string, error) {
	keys, err := ag.List()
	if err != nil {
		return nil, fmt.Errorf("ssh: list agent keys: %w", err)
	}
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		line := k.String()
		if _, _, err := ParseAgentPublicKey(line); err == nil {
			lines = append(lines, line)
		}
	}
	return lines, nil
}

func connectAgent(socketPath, publicKey string) (ssh.AuthMethod, io.Closer, error) {
	var wanted ssh.PublicKey
	if publicKey != "" {
		key, _, err := ParseAgentPublicKey(publicKey)
		if err != nil {
			return nil, nil, err
		}
		wanted = key
	}
	conn, err := dialAgent(socketPath)
	if err != nil {
		return nil, nil, err
	}
	ag := agent.NewClient(conn)
	return ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
		return agentSigners(ag, wanted)
	}), conn, nil
}

func agentSigners(ag agent.Agent, wanted ssh.PublicKey) ([]ssh.Signer, error) {
	signers, err := ag.Signers()
	if err != nil {
		return nil, err
	}
	if wanted == nil {
		return signers, nil
	}
	blob := wanted.Marshal()
	for _, signer := range signers {
		if bytes.Equal(signer.PublicKey().Marshal(), blob) {
			return []ssh.Signer{signer}, nil
		}
	}
	return nil, errors.New("ssh: the selected public key is not available in the agent")
}
