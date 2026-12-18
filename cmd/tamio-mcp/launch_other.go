//go:build !darwin || ios

package main

import (
	"context"
	"errors"
)

func launchTamigoApp(_ context.Context) error {
	return errors.ErrUnsupported
}
