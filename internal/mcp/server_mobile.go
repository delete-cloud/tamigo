//go:build ios || android

package mcp

// DefaultEndpointPath returns ErrUnsupportedPlatform on mobile platforms (iOS/Android).
func DefaultEndpointPath() (string, error) {
	return "", ErrUnsupportedPlatform
}

// Transport is a mobile stub whose operations report ErrUnsupportedPlatform.
type Transport struct{}

// StartTransport always returns ErrUnsupportedPlatform on iOS and Android.
func StartTransport(_ *Server, _ string) (*Transport, error) {
	return nil, ErrUnsupportedPlatform
}

// Endpoint returns an empty string on mobile platforms.
func (*Transport) Endpoint() string { return "" }

// IsRunning always returns false on mobile platforms.
func (*Transport) IsRunning() bool { return false }

// Close is a no-op on mobile platforms.
func (*Transport) Close() error { return nil }
