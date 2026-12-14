//go:build ios || android

package mcp

import (
	"errors"
	"testing"
)

func TestMobileTransportReturnsErrUnsupportedPlatform(t *testing.T) {
	if _, err := DefaultEndpointPath(); !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("expected ErrUnsupportedPlatform from DefaultEndpointPath, got %v", err)
	}
	srv, err := NewServer(Backend{})
	if err != nil {
		t.Fatalf("NewServer on mobile: %v", err)
	}
	if _, err := StartTransport(srv, ""); !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("expected ErrUnsupportedPlatform from StartTransport, got %v", err)
	}
}
