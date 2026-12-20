//go:build ios || android

package main

import (
	"context"
	"net"

	"github.com/delete-cloud/tamigo/internal/mcp"
)

func dialTarget(_ context.Context, _ config) (net.Conn, error) {
	return nil, mcp.ErrUnsupportedPlatform
}
