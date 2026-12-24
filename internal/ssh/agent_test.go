package ssh

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func addAgentTestKey(t *testing.T, ag agent.Agent) ssh.PublicKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := ag.Add(agent.AddedKey{PrivateKey: priv, Comment: "same comment"}); err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestAgentKeyListingAndSignerRestriction(t *testing.T) {
	ag := agent.NewKeyring()
	first := addAgentTestKey(t, ag)
	second := addAgentTestKey(t, ag)
	lines, err := listAgentKeys(ag)
	if err != nil || len(lines) != 2 {
		t.Fatalf("list: %d keys, %v", len(lines), err)
	}
	for i, key := range []ssh.PublicKey{first, second} {
		if lines[i] != strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))+" same comment" {
			t.Fatalf("wrong public key or comment at %d", i)
		}
	}
	all, err := agentSigners(ag, nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("unrestricted agent: %d signers, %v", len(all), err)
	}
	saved := strings.Replace(lines[1], "same comment", "old label", 1)
	wanted, _, err := ParseAgentPublicKey(" \t" + saved + "\n")
	if err != nil {
		t.Fatal(err)
	}
	signers, err := agentSigners(ag, wanted)
	if err != nil || len(signers) != 1 || !bytes.Equal(signers[0].PublicKey().Marshal(), second.Marshal()) {
		t.Fatalf("expected only the second signer: %v", err)
	}
	if err := ag.Remove(second); err != nil {
		t.Fatal(err)
	}
	if signers, err := agentSigners(ag, wanted); err == nil || len(signers) != 0 {
		t.Fatal("fell back to unrelated key with identical comment")
	}
	if err := ag.RemoveAll(); err != nil {
		t.Fatal(err)
	}
	if signers, err := agentSigners(ag, wanted); err == nil || len(signers) != 0 {
		t.Fatal("missing pin on empty agent must fail")
	}
}

func TestAgentInvalidPinFailsBeforeDial(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	key := addAgentTestKey(t, agent.NewKeyring())
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	for _, invalid := range []string{" ", "invalid", key.Type() + " bad", "wrong-type " + strings.Fields(line)[1],
		"broken\n" + line, line + "\n" + line, "restrict " + line} {
		id := domain.Identity{PublicKey: invalid}
		sock := ""
		id.SetAgentSocket(&sock)
		methods, closers, err := buildAuthMethods(domain.Machine{}, &id, "")
		if err == nil || !strings.Contains(err.Error(), "invalid agent public key") || len(methods)+len(closers) != 0 {
			t.Fatalf("invalid pin must fail before dialing: %v", err)
		}
	}
}
