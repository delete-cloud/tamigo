package mcp

import (
	"crypto/sha256"
	"encoding/json"
	"strings"
	"sync"

	"github.com/google/uuid"
)

const (
	// ProtocolVersion is the MCP protocol version implemented by Tamigo.
	ProtocolVersion = "2025-06-18"
	// ServerName is reported in initialize serverInfo.name.
	ServerName = "tamigo"
	// HostsResourceURI is the MCP resource URI exposing all secret-free servers.
	HostsResourceURI = "tamigo://hosts"
	// LegacyHostsResourceURI is accepted as a backwards-compatible alias for HostsResourceURI.
	LegacyHostsResourceURI = "tamio://hosts"
	// DefaultClientName is used when a client does not provide clientInfo.name in initialize.
	DefaultClientName = "Agent"
)

const serverInstructions = "Tamigo holds the user's SSH servers. Use list_hosts to see them, get_metrics for live load, " +
	"run_command to run a shell command on one or more servers (the user approves it, and Tamigo " +
	"signs in with its own saved credentials), and the add_/update_/remove_ tools to manage servers, " +
	"identities (SSH keys), snippets and port forwards. Passwords and private keys can be set but " +
	"are never returned. Prefer generate: true in add_identity and give the user the public key.\n" +
	"Before working on a server, call get_activity for it to see what earlier agents did, on any " +
	"of the user's devices. Give every call that changes something a task: a short name for the " +
	"goal it serves (\"Install nginx\"), the same for every step toward that goal, so the steps " +
	"are kept as one entry in the server's history. Whenever you change a server by any other " +
	"means (your own ssh, scp, a deploy tool), call log_activity for it with what you did and " +
	"the commands you ran, and the same task, so the next agent knows."

// Session tracks per-connection MCP client metadata safely across concurrent requests.
// Each connection gets a unique Session ID so temporary approvals (such as "hour")
// remain bound strictly to the connection that was approved.
type Session struct {
	id              uuid.UUID
	mu              sync.RWMutex
	initialized     bool
	clientName      string
	clientTokenHash [32]byte
	hasClientToken  bool
}

// NewSession creates a new uninitialized MCP client session with a unique ID and default client name.
func NewSession() *Session {
	return &Session{
		id:         uuid.New(),
		clientName: DefaultClientName,
	}
}

// ID returns the unique per-connection session identifier.
func (s *Session) ID() uuid.UUID {
	if s == nil {
		return uuid.Nil
	}
	return s.id
}

// IsInitialized reports whether the client has completed the MCP initialize handshake.
func (s *Session) IsInitialized() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.initialized
}

// TryInitialize marks the session initialized exactly once, setting clientName (when non-blank)
// and hashing any optional per-client verification token. Returns false if already initialized.
func (s *Session) TryInitialize(name, clientToken string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.initialized {
		return false
	}
	s.initialized = true
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		s.clientName = trimmed
	} else {
		s.clientName = DefaultClientName
	}
	if tok := strings.TrimSpace(clientToken); tok != "" {
		s.clientTokenHash = sha256.Sum256([]byte(tok))
		s.hasClientToken = true
	}
	return true
}

// ClientTokenHash returns the SHA-256 hash of the session's per-client verification token, if provided.
func (s *Session) ClientTokenHash() ([32]byte, bool) {
	if s == nil {
		return [32]byte{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.clientTokenHash, s.hasClientToken
}

// ClientName returns the client name advertised during initialize (or DefaultClientName).
func (s *Session) ClientName() string {
	if s == nil {
		return DefaultClientName
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.clientName == "" {
		return DefaultClientName
	}
	return s.clientName
}

// SetClientName updates the session's client name if name is non-blank.
func (s *Session) SetClientName(name string) {
	if s == nil {
		return
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return
	}
	s.mu.Lock()
	s.clientName = trimmed
	s.mu.Unlock()
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// ToolDefinition describes one MCP tool entry returned by tools/list.
type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema map[string]any  `json:"inputSchema"`
	Annotations ToolAnnotations `json:"annotations"`
}

// ToolAnnotations holds MCP tool hints.
type ToolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
}

type toolCallContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolCallResult struct {
	Content []toolCallContent `json:"content"`
	IsError bool              `json:"isError"`
}

type resourceDescriptor struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MimeType    string `json:"mimeType"`
}

type resourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text"`
}

func encodeRPCResult(id json.RawMessage, result any) (string, error) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	data, err := json.Marshal(rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	})
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func encodeRPCError(id json.RawMessage, code int, message string) string {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	data, err := json.Marshal(rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: message},
	})
	if err != nil {
		return `{"jsonrpc":"2.0","id":null,"error":{"code":-32603,"message":"Internal error"}}`
	}
	return string(data)
}

func encodePrettyJSON(v any) (string, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}
