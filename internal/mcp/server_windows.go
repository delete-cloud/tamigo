//go:build windows

package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DefaultEndpointPath returns the default Windows loopback endpoint file path.
// Honors TAMIGO_MCP_ENDPOINT override (with legacy TAMIO_MCP_ENDPOINT fallback).
func DefaultEndpointPath() (string, error) {
	for _, key := range []string{"TAMIGO_MCP_ENDPOINT", "TAMIO_MCP_ENDPOINT"} {
		if p := strings.TrimSpace(os.Getenv(key)); p != "" {
			return p, nil
		}
	}
	if localAppData := strings.TrimSpace(os.Getenv("LocalAppData")); localAppData != "" {
		return filepath.Join(localAppData, "Tamigo", "agent.endpoint"), nil
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(cfgDir, "Tamigo", "agent.endpoint"), nil
}

// Transport serves Tamigo's MCP Server on Windows over localhost TCP with a per-session
// random bearer token persisted in a 0600 endpoint file.
type Transport struct {
	inner *LoopbackTransport
}

// StartTransport starts the Windows localhost TCP + bearer token MCP transport.
func StartTransport(server *Server, endpointPath string) (*Transport, error) {
	if strings.TrimSpace(endpointPath) == "" {
		var err error
		endpointPath, err = DefaultEndpointPath()
		if err != nil {
			return nil, err
		}
	}
	inner, err := StartLoopbackTransport(server, endpointPath)
	if err != nil {
		return nil, err
	}
	return &Transport{inner: inner}, nil
}

// Endpoint returns the path to the active endpoint JSON file.
func (t *Transport) Endpoint() string {
	return t.inner.Endpoint()
}

// IsRunning reports whether the transport is actively accepting connections.
func (t *Transport) IsRunning() bool {
	return t.inner.IsRunning()
}

// Close shuts down the transport and removes the endpoint file.
func (t *Transport) Close() error {
	return t.inner.Close()
}
