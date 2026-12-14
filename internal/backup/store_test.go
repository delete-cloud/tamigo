package backup

import (
	"errors"
	"testing"
)

func TestSchemesRegistryAndParsing(t *testing.T) {
	all := SupportedSchemes()
	if len(all) != 10 {
		t.Fatalf("SupportedSchemes() count = %d, want 10", len(all))
	}

	tier1, tier2 := 0, 0
	for _, d := range all {
		parsed, err := ParseScheme(" " + string(d.Scheme) + " ")
		if err != nil || parsed != d.Scheme {
			t.Fatalf("ParseScheme(%q) = (%q, %v)", d.Scheme, parsed, err)
		}
		if d.Tier == 1 {
			tier1++
		} else if d.Tier == 2 {
			tier2++
		}
	}
	if tier1 != 7 || tier2 != 3 {
		t.Fatalf("scheme tiers = (%d tier1, %d tier2), want (7, 3)", tier1, tier2)
	}

	if _, err := ParseScheme("ftp"); !errors.Is(err, ErrUnsupportedScheme) {
		t.Fatalf("ParseScheme(ftp) = %v, want ErrUnsupportedScheme", err)
	}
}

func TestNormalizeObjectPath(t *testing.T) {
	validCases := map[string]string{
		"tamio-sync/v3/repo.json":          "tamio-sync/v3/repo.json",
		"tamio-sync//v3/./heads/dev1.json": "tamio-sync/v3/heads/dev1.json",
		"snapshots/1700000_dev_01.tbk":     "snapshots/1700000_dev_01.tbk",
	}
	for in, want := range validCases {
		got, err := NormalizeObjectPath(in)
		if err != nil {
			t.Errorf("NormalizeObjectPath(%q) unexpected error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("NormalizeObjectPath(%q) = %q, want %q", in, got, want)
		}
	}

	invalidCases := []string{
		"",
		"/",
		"/etc/passwd",
		"..",
		"../secret",
		"a/../../b",
		`a\b`,
		"a\x00b",
		".",
	}
	for _, in := range invalidCases {
		if got, err := NormalizeObjectPath(in); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("NormalizeObjectPath(%q) = (%q, %v), want ErrInvalidPath", in, got, err)
		}
	}
}
