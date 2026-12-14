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

// AuthenticateLock prompts the user for native biometric or device-passcode verification.
func AuthenticateLock(ctx context.Context, reason string) error {
	return biometrics.Authenticate(ctx, reason)
}
