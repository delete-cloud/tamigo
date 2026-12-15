//go:build ios || android

package app

import (
	"context"

	"github.com/egoist/mygo/plugins/biometrics"
)

// BuildLockSupport reports whether native biometric app lock (Face ID / Touch ID /
// Android BiometricPrompt) is compiled into this target platform.
func BuildLockSupport() bool {
	return true
}

// BiometricsAvailable reports whether native biometric/device-passcode authentication
// is currently available and enrolled on this device at runtime.
// Confirmed unavailability returns (false, nil) or (false, errors.ErrUnsupported);
// any other non-nil error indicates a transient probe failure.
func BiometricsAvailable(ctx context.Context) (bool, error) {
	kind, err := biometrics.Available(ctx)
	if err != nil {
		return false, err
	}
	return kind != biometrics.None, nil
}

// AuthenticateLock prompts the user for native biometric or device-passcode verification.
func AuthenticateLock(ctx context.Context, reason string) error {
	return biometrics.Authenticate(ctx, reason)
}
