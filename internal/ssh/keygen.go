package ssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"
)

// GenerateEd25519Key generates a new Ed25519 SSH key pair formatted as an
// OpenSSH private key PEM ("-----BEGIN OPENSSH PRIVATE KEY-----") and an
// OpenSSH authorized_keys public key line.
func GenerateEd25519Key(comment string) (privatePEM, publicAuthorized string, err error) {
	return GenerateEd25519KeyWithPassphrase(comment, "")
}

// GenerateEd25519KeyWithPassphrase generates a new Ed25519 SSH key pair formatted
// as an OpenSSH private key PEM (encrypted when passphrase is non-empty) and an
// OpenSSH authorized_keys public key line.
func GenerateEd25519KeyWithPassphrase(comment, passphrase string) (privatePEM, publicAuthorized string, err error) {
	if strings.ContainsAny(comment, "\r\n\x00") {
		return "", "", fmt.Errorf("ssh: key comment must not contain control or newline characters")
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("ssh: generate ed25519 key: %w", err)
	}

	comment = strings.TrimSpace(comment)
	var block *pem.Block
	if passphrase != "" {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(priv, comment, []byte(passphrase))
	} else {
		block, err = ssh.MarshalPrivateKey(priv, comment)
	}
	if err != nil {
		return "", "", fmt.Errorf("ssh: marshal openssh private key: %w", err)
	}
	pemBytes := pem.EncodeToMemory(block)
	if len(pemBytes) == 0 {
		return "", "", fmt.Errorf("ssh: encode openssh private key PEM: empty output")
	}

	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", "", fmt.Errorf("ssh: convert ed25519 public key: %w", err)
	}
	pubLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
	if comment != "" {
		pubLine += " " + comment
	}
	return string(pemBytes), pubLine, nil
}

// PublicKeyFromPrivate derives the OpenSSH authorized_keys public key string
// from an existing PEM private key (optionally encrypted with passphrase).
func PublicKeyFromPrivate(privatePEM, passphrase string) (string, error) {
	if strings.TrimSpace(privatePEM) == "" {
		return "", fmt.Errorf("ssh: private key is empty")
	}
	signer, err := parsePrivateKeyWithOptionalPassphrase([]byte(privatePEM), passphrase)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))), nil
}
