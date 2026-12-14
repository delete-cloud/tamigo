package opendalnative

import (
	"errors"
	"strings"
	"testing"

	"github.com/delete-cloud/tamio-mygo/internal/backup"
)

func TestMapStatusErrorAllCodes(t *testing.T) {
	if err := mapStatusError("read", codeOK, ""); err != nil {
		t.Fatalf("expected nil for codeOK, got %v", err)
	}

	cases := []struct {
		code int32
		want error
	}{
		{codeNotFound, backup.ErrNotFound},
		{codeConflict, backup.ErrConflict},
		{codeUnsupportedScheme, backup.ErrUnsupportedScheme},
		{codeInvalidConfig, backup.ErrInvalidConfig},
		{codeInvalidPath, backup.ErrInvalidPath},
		{codeAuthFailed, backup.ErrAuthFailed},
	}
	for _, tc := range cases {
		err := mapStatusError("stat", tc.code, "boom")
		if !errors.Is(err, tc.want) {
			t.Errorf("code %d: got %v, want errors.Is(%v)", tc.code, err, tc.want)
		}
		if !strings.Contains(err.Error(), "boom") {
			t.Errorf("code %d: error %q missing detail", tc.code, err.Error())
		}
	}

	if err := mapStatusError("write", codeIO, "timeout"); err == nil || !strings.Contains(err.Error(), "io error") {
		t.Errorf("codeIO: got %v", err)
	}
	if err := mapStatusError("write", codeInternal, "panic"); err == nil || !strings.Contains(err.Error(), "internal error") {
		t.Errorf("codeInternal: got %v", err)
	}
	if err := mapStatusError("write", 99, ""); err == nil || !strings.Contains(err.Error(), "unknown error (99)") {
		t.Errorf("unknown code: got %v", err)
	}
}

func TestNormalizePrefix(t *testing.T) {
	good := map[string]string{
		"":                    "",
		"tamio-sync/v3/":      "tamio-sync/v3/",
		"tamio-sync/v3/heads": "tamio-sync/v3/heads",
		"a//b/":               "a/b/",
	}
	for in, want := range good {
		got, err := normalizePrefix(in)
		if err != nil {
			t.Errorf("normalizePrefix(%q) unexpected err: %v", in, err)
		}
		if got != want {
			t.Errorf("normalizePrefix(%q) = %q, want %q", in, got, want)
		}
	}

	bad := []string{"/", "/abs/", "../escape", "a/../b", `a\b`}
	for _, in := range bad {
		if got, err := normalizePrefix(in); !errors.Is(err, backup.ErrInvalidPath) {
			t.Errorf("normalizePrefix(%q) = (%q, %v), want ErrInvalidPath", in, got, err)
		}
	}
}
