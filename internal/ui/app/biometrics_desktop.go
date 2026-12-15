//go:build !ios && !android

package app

import (
	"context"
	"errors"
)

// BuildLockSupport reports whether native biometric app lock (Face ID / Touch ID /
// Android BiometricPrompt) is compiled into this target platform.
// On desktop, plugins/biometrics is unsupported, so App Lock uses a clean passcode/unlock gate.
func BuildLockSupport() bool {
	return false
}

// BiometricsAvailable reports confirmed unavailability on desktop targets where
// plugins/biometrics is unsupported.
func BiometricsAvailable(_ context.Context) (bool, error) {
	return false, errors.ErrUnsupported
}

// AuthenticateLock returns errors.ErrUnsupported on desktop targets where
// native biometric prompts are not provided by plugins/biometrics.
func AuthenticateLock(_ context.Context, _ string) error {
	return errors.ErrUnsupported
}
