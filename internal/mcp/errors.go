package mcp

import (
	"errors"
	"fmt"
)

var (
	// ErrUnsupportedPlatform is returned when starting an MCP server on mobile platforms (iOS/Android).
	ErrUnsupportedPlatform = errors.New("mcp: local MCP server is not supported on this platform")
	// ErrApprovalRequired is returned when a guarded tool is invoked without a configured Approver.
	ErrApprovalRequired = errors.New("mcp: Tamigo is not ready to ask the user")
	// ErrApprovalDenied is returned when the user declines a guarded tool action.
	ErrApprovalDenied = errors.New("mcp: declined by the user")
	// ErrApprovalTimeout is returned when an approval prompt expires before the user responds.
	ErrApprovalTimeout = errors.New("mcp: approval timed out")
	// ErrUnauthorizedPeer is returned when a connecting local process fails peer authentication.
	ErrUnauthorizedPeer = errors.New("mcp: unauthorized peer")
	// ErrNotFound is returned when a referenced host, identity, snippet, or port forward does not exist.
	ErrNotFound = errors.New("mcp: not found")
	// ErrBackendUnavailable is returned when a required backend sub-interface was not wired.
	ErrBackendUnavailable = errors.New("mcp: backend capability is not configured")
	// ErrInvalidArguments is returned when tool arguments violate schema or domain constraints.
	ErrInvalidArguments = errors.New("mcp: invalid arguments")
)

// ToolError is an English, agent-readable error returned inside a tools/call result (isError: true).
type ToolError struct {
	Message string
	Cause   error
}

// NewToolError constructs an agent-readable tool error.
func NewToolError(message string) *ToolError {
	return &ToolError{Message: message}
}

// WrapToolError constructs an agent-readable tool error wrapping an underlying cause.
func WrapToolError(message string, cause error) *ToolError {
	return &ToolError{Message: message, Cause: cause}
}

func (e *ToolError) Error() string {
	return e.Message
}

func (e *ToolError) Unwrap() error {
	return e.Cause
}

// rpcError represents a JSON-RPC 2.0 protocol error object.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message)
}

const (
	rpcCodeParseError      = -32700
	rpcCodeInvalidRequest  = -32600
	rpcCodeMethodNotFound  = -32601
	rpcCodeInvalidParams   = -32602
	rpcCodeInternalError   = -32603
	rpcCodeUnknownResource = -32002
)
