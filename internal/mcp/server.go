package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

// Server implements Tamigo's MCP JSON-RPC 2.0 protocol, tool dispatch, per-action approvals,
// task-grouped activity logging, and strict write-only secret guarantees.
type Server struct {
	backend            Backend
	approvals          *ApprovalManager
	activity           *ActivityLog
	serverVersion      string
	deviceName         string
	now                func() time.Time
	definitions        []ToolDefinition
	toolSem            chan struct{}
	maxConnections     int
	maxConnConcurrency int
	maxRunOutputBytes  int
}

// NewServer constructs a configured MCP Server from Backend.
func NewServer(backend Backend) (*Server, error) {
	now := backend.Now
	if now == nil {
		now = time.Now
	}
	approvals, err := NewApprovalManager(backend.Approver, backend.Approvals, backend.ApprovalTimeout, now)
	if err != nil {
		return nil, err
	}
	approvals.SetRequireClientTokenForAlways(backend.RequireClientTokenForAlways)
	activity, err := NewActivityLog(backend.Activities, backend.OnActivityRecorded, now)
	if err != nil {
		return nil, err
	}
	version := strings.TrimSpace(backend.ServerVersion)
	if version == "" {
		version = "0.1.8"
	}
	deviceName := strings.TrimSpace(backend.DeviceName)
	if deviceName == "" {
		if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
			deviceName = strings.TrimSuffix(h, ".local")
		} else {
			deviceName = "tamigo"
		}
	}
	maxConns := backend.MaxConnections
	if maxConns <= 0 {
		maxConns = MaxConnections
	}
	maxGlobalTools := backend.MaxConcurrentTools
	if maxGlobalTools <= 0 {
		maxGlobalTools = DefaultMaxGlobalConcurrentTools
	}
	maxConn := backend.MaxConnConcurrentRequests
	if maxConn <= 0 {
		maxConn = DefaultMaxConnConcurrentRequests
	}
	maxRunOut := backend.MaxRunOutputBytes
	if maxRunOut <= 0 {
		maxRunOut = DefaultMaxRunOutputBytes
	}
	return &Server{
		backend:            backend,
		approvals:          approvals,
		activity:           activity,
		serverVersion:      version,
		deviceName:         deviceName,
		now:                now,
		definitions:        ToolDefinitions(),
		toolSem:            make(chan struct{}, maxGlobalTools),
		maxConnections:     maxConns,
		maxConnConcurrency: maxConn,
		maxRunOutputBytes:  maxRunOut,
	}, nil
}

// Approvals returns the server's device-local ApprovalManager for UI management.
func (s *Server) Approvals() *ApprovalManager {
	return s.approvals
}

// Activity returns the server's ActivityLog for UI display and cross-device sync.
func (s *Server) Activity() *ActivityLog {
	return s.activity
}

// HandleLine processes a single JSON-RPC 2.0 request or notification line.
// It returns (replyJSON, hasReply); notifications return ("", false).
func (s *Server) HandleLine(ctx context.Context, line string, session *Session) (string, bool) {
	if session == nil {
		session = NewSession()
	}

	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal([]byte(line), &rawMap); err != nil {
		return encodeRPCError(json.RawMessage("null"), rpcCodeParseError, "Parse error"), true
	}

	idRaw, hasID := rawMap["id"]
	isNotification := !hasID

	var req rpcRequest
	if err := json.Unmarshal([]byte(line), &req); err != nil || strings.TrimSpace(req.Method) == "" {
		if isNotification || len(idRaw) == 0 || string(idRaw) == "null" {
			return "", false
		}
		return encodeRPCError(idRaw, rpcCodeInvalidRequest, "Invalid request"), true
	}

	var params map[string]any
	if len(req.Params) > 0 && string(req.Params) != "null" {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			if isNotification {
				return "", false
			}
			return encodeRPCError(idRaw, rpcCodeInvalidParams, "Invalid params"), true
		}
	}
	if params == nil {
		params = map[string]any{}
	}

	var (
		result any
		rpcErr *rpcError
	)

	switch req.Method {
	case "initialize":
		var clientName, clientToken string
		if clientInfo, ok := params["clientInfo"].(map[string]any); ok {
			if name, ok := argString(clientInfo, "name"); ok {
				clientName = name
			}
			if tok, ok := argString(clientInfo, "token"); ok && strings.TrimSpace(tok) != "" {
				clientToken = tok
			}
		}
		if clientToken == "" {
			if meta, ok := params["_meta"].(map[string]any); ok {
				if tok, ok := argString(meta, "clientToken"); ok && strings.TrimSpace(tok) != "" {
					clientToken = tok
				}
			}
		}
		if !session.TryInitialize(clientName, clientToken) {
			rpcErr = &rpcError{Code: rpcCodeInvalidRequest, Message: "Session is already initialized"}
			break
		}
		requestedVersion := ProtocolVersion
		if v, ok := argString(params, "protocolVersion"); ok && strings.TrimSpace(v) != "" {
			requestedVersion = v
		}
		result = map[string]any{
			"protocolVersion": requestedVersion,
			"capabilities": map[string]any{
				"tools":     map[string]any{"listChanged": false},
				"resources": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    ServerName,
				"version": s.serverVersion,
			},
			"instructions": serverInstructions,
		}

	case "notifications/initialized", "notifications/cancelled":
		return "", false

	case "ping":
		result = map[string]any{}

	case "tools/list":
		result = map[string]any{"tools": s.definitions}

	case "tools/call":
		if !session.IsInitialized() {
			rpcErr = &rpcError{Code: rpcCodeInvalidRequest, Message: "Session must be initialized before calling tools"}
			break
		}
		toolName, _ := argString(params, "name")
		var toolArgs map[string]any
		if rawArgs, ok := params["arguments"].(map[string]any); ok {
			toolArgs = rawArgs
		} else {
			toolArgs = map[string]any{}
		}
		result = s.callTool(ctx, toolName, toolArgs, session)

	case "resources/list":
		result = map[string]any{
			"resources": []resourceDescriptor{
				{
					URI:         HostsResourceURI,
					Name:        "Servers",
					Description: "Every server Tamigo can reach, without secrets",
					MimeType:    "application/json",
				},
			},
		}

	case "resources/read":
		uri, _ := argString(params, "uri")
		if uri != HostsResourceURI && uri != LegacyHostsResourceURI {
			rpcErr = &rpcError{Code: rpcCodeUnknownResource, Message: "Unknown resource"}
		} else {
			hosts, err := s.listAgentHosts(ctx, nil)
			if err != nil {
				rpcErr = &rpcError{Code: rpcCodeInternalError, Message: RedactText(err.Error(), nil)}
			} else {
				encoded, err := encodePrettyJSON(hosts)
				if err != nil {
					rpcErr = &rpcError{Code: rpcCodeInternalError, Message: "Failed to encode hosts resource"}
				} else {
					result = map[string]any{
						"contents": []resourceContent{
							{
								URI:      uri,
								MimeType: "application/json",
								Text:     encoded,
							},
						},
					}
				}
			}
		}

	default:
		rpcErr = &rpcError{Code: rpcCodeMethodNotFound, Message: "Method not found"}
	}

	if isNotification {
		return "", false
	}
	if rpcErr != nil {
		return encodeRPCError(idRaw, rpcErr.Code, rpcErr.Message), true
	}
	reply, err := encodeRPCResult(idRaw, result)
	if err != nil {
		return encodeRPCError(idRaw, rpcCodeInternalError, "Failed to encode response"), true
	}
	return reply, true
}

func (s *Server) callTool(ctx context.Context, name string, args map[string]any, session *Session) toolCallResult {
	if s.toolSem != nil {
		select {
		case s.toolSem <- struct{}{}:
			defer func() { <-s.toolSem }()
		case <-ctx.Done():
			return toolCallResult{
				Content: []toolCallContent{{Type: "text", Text: "Request cancelled."}},
				IsError: true,
			}
		}
	}

	task, _ := argString(args, "task")
	state := &callState{
		session: session,
		client:  session.ClientName(),
		task:    strings.TrimSpace(task),
	}

	output, err := s.dispatchTool(ctx, name, args, state)
	if err != nil {
		msg := formatToolErrorMessage(err)
		scopedSecrets := state.scopedSecrets()
		if !isConstructedMCPError(err) {
			// Scrub only downstream errors (SSH/command runner, storage, etc.) using
			// strictly scoped secrets (input secrets + targeted hosts' own identities),
			// never vault-wide secrets.
			msg = RedactText(msg, scopedSecrets)
		}
		s.recordPendingActivity(ctx, state, msg, nil, scopedSecrets)
		return toolCallResult{
			Content: []toolCallContent{{Type: "text", Text: msg}},
			IsError: true,
		}
	}

	var encoded string
	if str, ok := output.(string); ok {
		encoded = str
	} else {
		var encErr error
		encoded, encErr = encodePrettyJSON(output)
		if encErr != nil {
			const msg = "Failed to encode tool output"
			s.recordPendingActivity(ctx, state, msg, nil, state.scopedSecrets())
			return toolCallResult{
				Content: []toolCallContent{{Type: "text", Text: msg}},
				IsError: true,
			}
		}
	}

	// Structurally secret-free MCP responses (and pre-redacted RunResult outputs/errors)
	// are NEVER passed through vault-wide RedactText, preventing both secret extraction
	// oracles and JSON structural corruption from short passwords.
	s.recordPendingActivity(ctx, state, "ok", output, state.scopedSecrets())

	return toolCallResult{
		Content: []toolCallContent{{Type: "text", Text: encoded}},
		IsError: false,
	}
}

func isConstructedMCPError(err error) bool {
	var toolErr *ToolError
	return errors.As(err, &toolErr) ||
		errors.Is(err, ErrApprovalRequired) ||
		errors.Is(err, ErrApprovalDenied) ||
		errors.Is(err, ErrApprovalTimeout) ||
		errors.Is(err, ErrBackendUnavailable) ||
		errors.Is(err, ErrInvalidArguments)
}

func (s *Server) requireApproval(ctx context.Context, state *callState, req domain.MCPApprovalRequest) error {
	if req.ID == uuid.Nil {
		req.ID = uuid.New()
	}
	if req.CreatedAt.IsZero() {
		req.CreatedAt = s.now().UTC()
	}
	if len(req.Hosts) != len(req.HostNames) {
		// Guarantee domain.AgentActivity invariant len(Hosts) == len(HostNames).
		req.Hosts = nil
		req.HostNames = nil
	}
	cp := req
	cp.Hosts = append([]string(nil), req.Hosts...)
	cp.HostNames = append([]string(nil), req.HostNames...)
	state.pendingActivity = &cp

	return s.approvals.RequireForSession(ctx, state.session, req)
}

func (s *Server) recordPendingActivity(ctx context.Context, state *callState, outcome string, output any, secrets []string) {
	if state.pendingActivity == nil {
		return
	}
	req := state.pendingActivity
	state.pendingActivity = nil

	var actResults []domain.AgentActivityResult
	summaryOutcome := RedactText(outcome, secrets)
	if runs, ok := output.([]RunResult); ok && strings.HasPrefix(req.Tool, "run_") {
		actResults, summaryOutcome = summarizeRunOutcome(runs)
		for i := range actResults {
			actResults[i].Tail = RedactText(actResults[i].Tail, secrets)
		}
		if summaryOutcome == "" {
			summaryOutcome = RedactText(outcome, secrets)
		}
	}
	if actResults == nil {
		actResults = []domain.AgentActivityResult{}
	}

	hosts := append([]string(nil), req.Hosts...)
	hostNames := append([]string(nil), req.HostNames...)
	if hosts == nil {
		hosts = []string{}
	}
	if hostNames == nil {
		hostNames = []string{}
	}

	entry := domain.AgentActivity{
		ID:        uuid.New(),
		Date:      s.now().UTC(),
		Device:    s.deviceName,
		Client:    req.Client,
		Tool:      req.Tool,
		Hosts:     hosts,
		HostNames: hostNames,
		Summary:   RedactText(req.Summary, secrets),
		Detail:    RedactText(req.Detail, secrets),
		Outcome:   summaryOutcome,
		Results:   actResults,
	}
	if _, err := s.activity.Add(ctx, entry, state.task); err != nil && s.backend.OnActivityError != nil {
		s.backend.OnActivityError(err)
	}
}

// collectTargetSecrets collects ONLY write-only input secrets plus the associated
// identity secrets of the explicitly targeted machines. Unrelated vault identities
// are never included so redaction cannot act as a vault-wide password extraction oracle.
func (s *Server) collectTargetSecrets(ctx context.Context, machines []domain.Machine, inputPasswords, inputKeys []string) []string {
	var passwords, keys []string
	passwords = append(passwords, inputPasswords...)
	keys = append(keys, inputKeys...)

	if s.backend.Identities != nil && len(machines) > 0 {
		seen := make(map[uuid.UUID]struct{}, len(machines))
		for _, m := range machines {
			idUUID, hasID, err := m.AssociatedIdentityID()
			if err != nil || !hasID {
				continue
			}
			if _, dup := seen[idUUID]; dup {
				continue
			}
			seen[idUUID] = struct{}{}
			id, found, err := s.backend.Identities.GetIdentity(ctx, idUUID)
			if err != nil || !found {
				continue
			}
			if id.Password != "" {
				passwords = append(passwords, id.Password)
			}
			if id.PrivateKey != "" {
				keys = append(keys, id.PrivateKey)
			}
		}
	}
	return collectIdentitySecrets(passwords, keys)
}
