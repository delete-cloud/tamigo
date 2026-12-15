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
// is actually available and enrolled on this device at runtime (returns false on
// Android API 26/27 or when screen lock / biometrics have been removed).
func BiometricsAvailable(ctx context.Context) bool {
	kind, err := biometrics.Available(ctx)
	return err == nil && kind != biometrics.None
}

// AuthenticateLock prompts the user for native biometric or device-passcode verification.
func AuthenticateLock(ctx context.Context, reason string) error {
	return biometrics.Authenticate(ctx, reason)
}
