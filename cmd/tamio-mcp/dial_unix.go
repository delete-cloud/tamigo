//go:build unix && !ios && !android

package main

import (
	"context"
	"net"
	"os"

	"github.com/delete-cloud/tamio-mygo/internal/mcp"
)

func dialTarget(ctx context.Context, cfg config) (net.Conn, error) {
	if ep := firstNonEmpty(cfg.endpointPath, os.Getenv("TAMIGO_MCP_ENDPOINT"), os.Getenv("TAMIO_MCP_ENDPOINT")); ep != "" {
		return mcp.DialLoopbackEndpoint(ctx, ep)
	}
	sock := firstNonEmpty(
		cfg.socketPath,
		os.Getenv("TAMIGO_MCP_SOCKET"),
		os.Getenv("TAMIGO_SOCKET"),
		os.Getenv("TAMIO_MCP_SOCKET"),
		os.Getenv("TAMIO_SOCKET"),
	)
	if sock == "" {
		var err error
		sock, err = mcp.DefaultEndpointPath()
		if err != nil {
			return nil, err
		}
	}
	var dialer net.Dialer
	return dialer.DialContext(ctx, "unix", sock)
}
