//go:build windows

package main

import (
	"context"
	"net"
	"os"

	"github.com/delete-cloud/tamio-mygo/internal/mcp"
)

func dialTarget(ctx context.Context, cfg config) (net.Conn, error) {
	if sock := firstNonEmpty(cfg.socketPath, os.Getenv("TAMIO_MCP_SOCKET"), os.Getenv("TAMIO_SOCKET")); sock != "" {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "unix", sock)
	}
	ep := firstNonEmpty(cfg.endpointPath, os.Getenv("TAMIO_MCP_ENDPOINT"))
	if ep == "" {
		var err error
		ep, err = mcp.DefaultEndpointPath()
		if err != nil {
			return nil, err
		}
	}
	return mcp.DialLoopbackEndpoint(ctx, ep)
}
