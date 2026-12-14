package crypto

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	// PassphraseAlphabet matches Tamio's unambiguous 31-character alphabet (omits i, l, o, 0, 1).
	PassphraseAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	// PassphraseGroups is the number of dash-separated groups in an auto-generated passphrase.
	PassphraseGroups = 6
	// PassphraseGroupLength is the number of characters in each group (~119 bits total entropy).
	PassphraseGroupLength = 4
	// MinPassphraseLength is the minimum rune length accepted for user-chosen passphrases.
	MinPassphraseLength = 8
)

// GeneratePassphrase generates a cryptographically random Tamio passphrase in
// 6x4 format ("xxxx-xxxx-xxxx-xxxx-xxxx-xxxx") using unbiased uniform sampling
// from PassphraseAlphabet (~119 bits of entropy).
func GeneratePassphrase() (string, error) {
	alphabetLen := big.NewInt(int64(len(PassphraseAlphabet)))
	var b strings.Builder
	b.Grow(PassphraseGroups*PassphraseGroupLength + (PassphraseGroups - 1))

	for g := range PassphraseGroups {
		if g > 0 {
			b.WriteByte('-')
		}
		for range PassphraseGroupLength {
			idx, err := rand.Int(rand.Reader, alphabetLen)
			if err != nil {
				return "", fmt.Errorf("crypto: generate passphrase: %w", err)
			}
			b.WriteByte(PassphraseAlphabet[idx.Int64()])
		}
	}
	return b.String(), nil
}

// NormalizePassphrase applies Unicode NFC normalization, matching Swift's
// String.precomposedStringWithCanonicalMapping used by Tamio.
func NormalizePassphrase(passphrase string) string {
	return norm.NFC.String(passphrase)
}

// ValidatePassphrase checks that a passphrase meets Tamio's minimum length
// requirement after NFC normalization and is not all whitespace.
func ValidatePassphrase(passphrase string) error {
	normalized := NormalizePassphrase(passphrase)
	if strings.TrimSpace(normalized) == "" {
		return fmt.Errorf("%w: passphrase must not be empty", ErrInvalidPassphrase)
	}
	if n := utf8.RuneCountInString(normalized); n < MinPassphraseLength {
		return fmt.Errorf("%w: passphrase length %d is below minimum %d", ErrInvalidPassphrase, n, MinPassphraseLength)
	}
	return nil
}

// ZeroBytes overwrites every byte in b with zero to reduce secret residency in memory.
func ZeroBytes(b []byte) {
	clear(b)
}
