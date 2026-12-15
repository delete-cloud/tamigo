//go:build darwin && !ios

package mcp

import (
	"errors"
	"testing"

	"golang.org/x/sys/unix"
)

func TestL1DarwinXucredVersionAndUIDValidation(t *testing.T) {
	const myUID uint32 = 501

	if err := validateDarwinXucred(&unix.Xucred{Version: darwinXucredVersion, Uid: myUID}, myUID); err != nil {
		t.Fatalf("expected valid xucred to pass, got %v", err)
	}

	if err := validateDarwinXucred(nil, myUID); !errors.Is(err, ErrUnauthorizedPeer) {
		t.Fatalf("expected ErrUnauthorizedPeer for nil xucred, got %v", err)
	}

	if err := validateDarwinXucred(&unix.Xucred{Version: 1, Uid: myUID}, myUID); !errors.Is(err, ErrUnauthorizedPeer) {
		t.Fatalf("expected ErrUnauthorizedPeer for invalid XUCRED_VERSION=1, got %v", err)
	}

	if err := validateDarwinXucred(&unix.Xucred{Version: darwinXucredVersion, Uid: 0}, myUID); !errors.Is(err, ErrUnauthorizedPeer) {
		t.Fatalf("expected ErrUnauthorizedPeer for root UID mismatch, got %v", err)
	}
}
