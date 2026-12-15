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

// BiometricsAvailable reports whether native biometric authentication currently
// probes as available on this device (used as a pre-check when enabling lock in Settings).
// Note: upstream MyGo v1.0.0-beta.13's iOS BiometricsPlugin.swift discards native
// LAContext policy errors (e.g. Face ID temporarily locked out) and returns
// (biometrics.None, nil) -> (false, nil). Callers MUST NOT treat (false, nil) as
// confirmed device incompatibility or use it to auto-disable/bypass an active lock.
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
