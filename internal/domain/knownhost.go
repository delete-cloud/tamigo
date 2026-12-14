package domain

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// KnownHost represents one saved SSH server host key (compatible with Tamio's KnownHostEntry).
type KnownHost struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"` // "[host]:port"
	Line string    `json:"line"` // "<type> <base64-key>"
}

// NewKnownHost constructs a KnownHost with the deterministic ID matching Tamio.
func NewKnownHost(name, line string) KnownHost {
	return KnownHost{
		ID:   KnownHostID(name),
		Name: name,
		Line: line,
	}
}

// KnownHostName formats "[host]:port" consistently across devices (matches KnownHosts.name).
func KnownHostName(host string, port int) string {
	return fmt.Sprintf("[%s]:%d", strings.ToLower(strings.TrimSpace(host)), port)
}

// KnownHostID computes the deterministic UUID for a known host name, matching
// Tamio's KnownHostEntry.id(for:) SHA-256 bit-masking algorithm.
func KnownHostID(name string) uuid.UUID {
	sum := sha256.Sum256([]byte("known-host:" + name))
	var b [16]byte
	copy(b[:], sum[:16])
	b[6] = (b[6] & 0x0F) | 0x50
	b[8] = (b[8] & 0x3F) | 0x80
	return uuid.UUID(b)
}

// Validate checks KnownHost invariants fail-fast.
func (k KnownHost) Validate() error {
	if k.ID == uuid.Nil {
		return fmt.Errorf("%w: knownHost id must not be nil", ErrValidation)
	}
	if strings.TrimSpace(k.Name) == "" {
		return fmt.Errorf("%w: knownHost %s name must not be empty", ErrValidation, k.ID)
	}
	if _, err := k.ParseHostKey(); err != nil {
		return fmt.Errorf("%w: knownHost %s: %w", ErrValidation, k.Name, err)
	}
	return nil
}

// ParseHostKey decodes Line ("<type> <base64-key>") into a HostKey.
func (k KnownHost) ParseHostKey() (HostKey, error) {
	parts := strings.SplitN(strings.TrimSpace(k.Line), " ", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return HostKey{}, fmt.Errorf("invalid known host line format")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(parts[1]))
	if err != nil || len(raw) == 0 {
		return HostKey{}, fmt.Errorf("invalid base64 host key")
	}
	return HostKey{Type: parts[0], Key: raw}, nil
}

// SyncID implements SyncItem[KnownHost].
func (k KnownHost) SyncID() uuid.UUID { return k.ID }

// SyncContent returns a copy for sync hashing.
func (k KnownHost) SyncContent() KnownHost { return k }

// ArrivingOver adopts a remote KnownHost verbatim.
func (k KnownHost) ArrivingOver(_ *KnownHost) KnownHost { return k }

// HostKey holds a decoded SSH host public key blob.
type HostKey struct {
	Type string
	Key  []byte
}

// Line encodes the HostKey into KnownHost.Line format.
func (h HostKey) Line() string {
	return h.Type + " " + base64.StdEncoding.EncodeToString(h.Key)
}

// Fingerprint returns the OpenSSH SHA256 fingerprint ("SHA256:...").
func (h HostKey) Fingerprint() string {
	sum := sha256.Sum256(h.Key)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// Algorithms returns the preferred SSH host-key algorithms for negotiating this key.
func (h HostKey) Algorithms() []string {
	name := h.Type
	if opened := keyBlobAlgorithm(h.Key); opened != "" {
		name = opened
	}
	switch name {
	case "ssh-rsa":
		return []string{"rsa-sha2-512", "rsa-sha2-256", "ssh-rsa"}
	case "ssh-rsa-cert-v01@openssh.com":
		return []string{"rsa-sha2-512-cert-v01@openssh.com", "rsa-sha2-256-cert-v01@openssh.com", "ssh-rsa-cert-v01@openssh.com"}
	default:
		if name == "" {
			return nil
		}
		return []string{name}
	}
}

func keyBlobAlgorithm(blob []byte) string {
	if len(blob) < 4 {
		return ""
	}
	n := binary.BigEndian.Uint32(blob[:4])
	if n == 0 || n > 64 || int(4+n) > len(blob) {
		return ""
	}
	return string(blob[4 : 4+n])
}
