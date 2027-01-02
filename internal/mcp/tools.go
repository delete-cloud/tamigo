package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/google/uuid"
)

// AgentIdentity is the strictly secret-free identity representation returned by MCP tools.
// Constructed exclusively from domain.RedactedIdentity so secrets can never enter.
type AgentIdentity struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Group     string   `json:"group"`
	Kind      string   `json:"kind"` // "key", "agent", or "password"
	KeyType   *string  `json:"keyType,omitempty"`
	PublicKey *string  `json:"publicKey,omitempty"`
	UsedBy    []string `json:"usedBy"`
}

// NewAgentIdentity builds an AgentIdentity strictly from a RedactedIdentity.
func NewAgentIdentity(redacted domain.RedactedIdentity, usedBy []string) AgentIdentity {
	if usedBy == nil {
		usedBy = []string{}
	}
	out := AgentIdentity{
		ID:     redacted.ID.String(),
		Name:   redacted.DisplayName,
		Group:  redacted.Group,
		Kind:   string(redacted.AuthKind),
		UsedBy: usedBy,
	}
	if redacted.KeyAlgorithm != "" {
		kt := redacted.KeyAlgorithm
		out.KeyType = &kt
	}
	if redacted.PublicKey != "" {
		pk := redacted.PublicKey
		out.PublicKey = &pk
	}
	return out
}

// AgentSnippet is the MCP projection of domain.Snippet.
type AgentSnippet struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Group   string `json:"group"`
	Code    string `json:"code"`
	Comment string `json:"comment"`
}

func newAgentSnippet(s domain.Snippet) AgentSnippet {
	return AgentSnippet{
		ID:      s.ID.String(),
		Name:    s.Name,
		Group:   s.Group,
		Code:    s.Code,
		Comment: s.Comment,
	}
}

// AgentForward is the MCP projection of domain.PortForward with runtime state.
type AgentForward struct {
	ID         string  `json:"id"`
	Host       *string `json:"host,omitempty"`
	Direction  string  `json:"direction"` // "local" or "remote"
	BindPort   int     `json:"bindPort"`
	TargetHost string  `json:"targetHost"`
	TargetPort int     `json:"targetPort"`
	Running    bool    `json:"running"`
}

// AgentHostWithStatus extends domain.AgentHost with live telemetry status for get_host.
type AgentHostWithStatus struct {
	domain.AgentHost
	Status map[string]any `json:"status"`
}

// ToolDefinitions returns all 23 Tamigo MCP tool definitions with schemas and annotations.
func ToolDefinitions() []ToolDefinition {
	strType := func() map[string]any { return map[string]any{"type": "string"} }
	intType := func() map[string]any { return map[string]any{"type": "integer"} }
	boolType := func() map[string]any { return map[string]any{"type": "boolean"} }
	strsType := func() map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	}

	desc := func(schema map[string]any, text string) map[string]any {
		cp := maps.Clone(schema)
		cp["description"] = text
		return cp
	}
	obj := func(props map[string]any, required ...string) map[string]any {
		req := required
		if req == nil {
			req = []string{}
		}
		return map[string]any{
			"type":       "object",
			"properties": props,
			"required":   req,
		}
	}

	targetsSchema := desc(obj(map[string]any{
		"hosts": desc(strsType(), "Server ids, names or addresses"),
		"group": desc(strType(), "Every server in this group"),
		"tag":   desc(strType(), "Every server with this tag"),
		"all":   desc(boolType(), "Every server"),
	}), "Which servers")

	hostFields := func() map[string]any {
		return map[string]any{
			"address":       desc(strType(), "IP or hostname"),
			"port":          desc(intType(), "SSH port, 22 when left out"),
			"name":          desc(strType(), "Label; the address when left out"),
			"username":      desc(strType(), "User to sign in as; root when left out"),
			"group":         strType(),
			"tags":          strsType(),
			"comment":       strType(),
			"identity":      desc(strType(), "Id or name of an SSH key identity to sign in with"),
			"password":      desc(strType(), "Password to sign in with, kept with this server. Write-only: never returned"),
			"auth":          desc(strType(), "\"none\": sign in with no password or key, for a server that trusts the connection itself, such as Tailscale SSH. Otherwise give identity or password"),
			"proxy_command": desc(strType(), "A command the connection goes through instead of a direct TCP connection, as in ssh_config ProxyCommand. %h is the address and %p the port, e.g. \"cloudflared access ssh --hostname %h\". Empty connects directly"),
		}
	}

	updateHostFields := hostFields()
	updateHostFields["host"] = desc(strType(), "Id, name or address of the server")

	taskProp := desc(strType(), "Short name of the goal this step serves, e.g. \"Install nginx\". Use the same task for every step toward one goal (adding a repository, apt update, the install, its config): they are kept as one entry in the servers' history, so the next agent sees what was done")

	shellProp := desc(strType(), "Windows servers only: run the command in Windows PowerShell 5 (powershell) or PowerShell 7 (pwsh, if installed). Left out, the login shell runs it, usually cmd.exe")
	shellProp["enum"] = []string{ShellPowerShell, ShellPwsh}

	tool := func(name, description string, input map[string]any, readOnly bool) ToolDefinition {
		if !readOnly {
			if props, ok := input["properties"].(map[string]any); ok {
				props["task"] = taskProp
			}
		}
		return ToolDefinition{
			Name:        name,
			Description: description,
			InputSchema: input,
			Annotations: ToolAnnotations{
				ReadOnlyHint:    readOnly,
				DestructiveHint: strings.HasPrefix(name, "remove_"),
			},
		}
	}

	return []ToolDefinition{
		tool("list_hosts", "Servers Tamigo knows: address, port, user, group, tags, how they sign in. No secrets.",
			obj(map[string]any{"query": strType(), "group": strType(), "tag": strType()}), true),
		tool("get_host", "One server with cached metrics, including GPU and workload snapshots when available.",
			obj(map[string]any{"host": desc(strType(), "Id, name or address")}, "host"), true),
		tool("get_metrics", "CPU, memory, disk, load, network, traffic, OS and optional GPU and workload metrics. Check timestamps, stale flags and explicit leases. Low utilization never implies permission to use a GPU.",
			obj(map[string]any{"hosts": strsType()}), true),
		tool("export_ssh_config", "ssh_config Host blocks for servers (HostName, Port, User, ProxyCommand; no keys).",
			obj(map[string]any{"hosts": strsType()}), true),
		tool("run_command", "Run a shell command on servers, signed in with Tamigo's saved credentials. The user approves first. Returns each server's exit code and output. MikroTik RouterOS is detected and gets the command as is: write it in RouterOS syntax, without sudo. So is Windows: its login shell, usually cmd.exe, gets the command as is, or set shell to use PowerShell.",
			obj(map[string]any{
				"targets":     targetsSchema,
				"command":     strType(),
				"shell":       shellProp,
				"sudo":        desc(boolType(), "Run with sudo -n"),
				"timeout":     desc(intType(), "Seconds per server, 300 by default (1-3600)"),
				"concurrency": desc(intType(), "Servers at once, 8 by default"),
			}, "targets", "command"), false),
		tool("run_snippet", "Run a saved snippet on servers, like run_command.",
			obj(map[string]any{
				"targets":     targetsSchema,
				"snippet":     desc(strType(), "Snippet id or name"),
				"shell":       shellProp,
				"sudo":        boolType(),
				"timeout":     desc(intType(), "Seconds per server, 300 by default (1-3600)"),
				"concurrency": intType(),
			}, "targets", "snippet"), false),
		tool("add_host", "Add a server. Sign-in is a key identity, a password kept with the server, or none (auth: \"none\") for a server that trusts the connection itself.",
			obj(hostFields(), "address"), false),
		tool("update_host", "Change a server; only the fields given change.",
			obj(updateHostFields, "host"), false),
		tool("remove_host", "Remove a server from Tamigo.",
			obj(map[string]any{"host": strType()}, "host"), false),
		tool("list_identities", "SSH key identities: name, key type, public key, the servers using them. Private keys are never returned.",
			obj(map[string]any{}), true),
		tool("add_identity", "Add an SSH key identity. generate: true makes a new Ed25519 key and returns its public key, to put in authorized_keys. Or give private_key (write-only, never returned).",
			obj(map[string]any{
				"name":        strType(),
				"group":       strType(),
				"generate":    boolType(),
				"private_key": desc(strType(), "Write-only"),
				"public_key":  strType(),
				"passphrase":  desc(strType(), "Write-only"),
			}, "name"), false),
		tool("remove_identity", "Remove an identity; servers using it lose their sign-in.",
			obj(map[string]any{"identity": strType()}, "identity"), false),
		tool("list_snippets", "Saved snippets with their code.",
			obj(map[string]any{"query": strType()}), true),
		tool("add_snippet", "Save a snippet.",
			obj(map[string]any{"name": strType(), "code": strType(), "group": strType(), "comment": strType()}, "name", "code"), false),
		tool("update_snippet", "Change a snippet; only the fields given change.",
			obj(map[string]any{"snippet": strType(), "name": strType(), "code": strType(), "group": strType(), "comment": strType()}, "snippet"), false),
		tool("remove_snippet", "Remove a snippet.",
			obj(map[string]any{"snippet": strType()}, "snippet"), false),
		tool("list_port_forwards", "Port forwards and whether they run.",
			obj(map[string]any{}), true),
		tool("add_port_forward", "Add a port forward through a server. direction local: a port on this device reaches target_host:target_port from the server; remote: a port on the server reaches it from this device.",
			obj(map[string]any{
				"host":        strType(),
				"direction":   map[string]any{"type": "string", "enum": []string{"local", "remote"}},
				"bind_port":   intType(),
				"target_host": strType(),
				"target_port": intType(),
				"start":       boolType(),
			}, "host", "bind_port", "target_host", "target_port"), false),
		tool("start_port_forward", "Start a port forward.",
			obj(map[string]any{"forward": desc(strType(), "Port forward id")}, "forward"), false),
		tool("stop_port_forward", "Stop a port forward.",
			obj(map[string]any{"forward": strType()}, "forward"), false),
		tool("remove_port_forward", "Remove a port forward.",
			obj(map[string]any{"forward": strType()}, "forward"), false),
		tool("get_activity", "What agents did on servers, newest first, from every device of the user: runs and changes through Tamigo, and what agents reported with log_activity. Read it before working on a server.",
			obj(map[string]any{
				"host":  desc(strType(), "Id, name or address; every server when left out"),
				"limit": desc(intType(), "50 by default"),
			}), true),
		tool("log_activity", "Record what you did on servers by other means than Tamigo (your own ssh, scp, a deploy), so the user and later agents see it. Never include secrets.",
			obj(map[string]any{
				"hosts":    desc(strsType(), "Server ids, names or addresses"),
				"summary":  desc(strType(), "One line: what you did"),
				"details":  desc(strType(), "What changed and why"),
				"commands": desc(strsType(), "The commands you ran"),
			}, "hosts", "summary"), false),
	}
}

// callState tracks per-invocation approval/activity state so concurrent calls never race.
type callState struct {
	session         *Session
	client          string
	task            string
	pendingActivity *domain.MCPApprovalRequest
	inputPasswords  []string
	inputKeys       []string
	targetSecrets   []string
}

func (c *callState) scopedSecrets() []string {
	out := collectIdentitySecrets(c.inputPasswords, c.inputKeys)
	if len(c.targetSecrets) > 0 {
		out = append(out, c.targetSecrets...)
	}
	return out
}

func (s *Server) dispatchTool(ctx context.Context, name string, args map[string]any, state *callState) (any, error) {
	// Capture any write-only secret inputs so downstream error sanitization can never echo them back.
	for _, key := range []string{"password", "passphrase"} {
		if v, ok := argString(args, key); ok && v != "" {
			state.inputPasswords = append(state.inputPasswords, v)
		}
	}
	if v, ok := argString(args, "private_key"); ok && v != "" {
		state.inputKeys = append(state.inputKeys, v)
	}

	switch name {
	case "list_hosts":
		return s.toolListHosts(ctx, args)
	case "get_host":
		return s.toolGetHost(ctx, args)
	case "get_metrics":
		return s.toolGetMetrics(ctx, args)
	case "export_ssh_config":
		return s.toolExportSSHConfig(ctx, args)
	case "run_command", "run_snippet":
		return s.toolRun(ctx, name, args, state)
	case "add_host", "update_host":
		return s.toolUpsertHost(ctx, name, args, state)
	case "remove_host":
		return s.toolRemoveHost(ctx, args, state)
	case "list_identities":
		return s.toolListIdentities(ctx)
	case "add_identity":
		return s.toolAddIdentity(ctx, args, state)
	case "remove_identity":
		return s.toolRemoveIdentity(ctx, args, state)
	case "list_snippets":
		return s.toolListSnippets(ctx, args)
	case "add_snippet", "update_snippet":
		return s.toolUpsertSnippet(ctx, name, args, state)
	case "remove_snippet":
		return s.toolRemoveSnippet(ctx, args, state)
	case "list_port_forwards":
		return s.toolListPortForwards(ctx)
	case "add_port_forward":
		return s.toolAddPortForward(ctx, args, state)
	case "start_port_forward", "stop_port_forward", "remove_port_forward":
		return s.toolControlPortForward(ctx, name, args, state)
	case "get_activity":
		return s.toolGetActivity(ctx, args)
	case "log_activity":
		return s.toolLogActivity(ctx, args, state)
	default:
		return nil, NewToolError("Unknown tool.")
	}
}

func (s *Server) toolListHosts(ctx context.Context, args map[string]any) ([]domain.AgentHost, error) {
	return s.listAgentHosts(ctx, args)
}

func (s *Server) toolGetHost(ctx context.Context, args map[string]any) (AgentHostWithStatus, error) {
	ref, _ := argString(args, "host")
	machine, err := s.resolveMachine(ctx, ref)
	if err != nil {
		return AgentHostWithStatus{}, err
	}
	host, err := s.buildAgentHost(ctx, machine)
	if err != nil {
		return AgentHostWithStatus{}, err
	}
	status, err := s.machineMetrics(ctx, machine)
	if err != nil {
		return AgentHostWithStatus{}, err
	}
	return AgentHostWithStatus{AgentHost: host, Status: status}, nil
}

func (s *Server) machineMetrics(ctx context.Context, m domain.Machine) (map[string]any, error) {
	if s.backend.Metrics == nil {
		return nil, nil
	}
	info, err := s.backend.Metrics.GetMetrics(ctx, m.ID)
	if err != nil || info == nil {
		return nil, err
	}
	if info.MachineID != "" && info.MachineID != m.ID.String() {
		return nil, nil
	}
	// A request may race an edit while preparing samples. Never attribute the
	// replacement destination's jobs to the originally resolved server.
	current, found, err := s.backend.Hosts.GetMachine(ctx, m.ID)
	if err != nil || !found || !reflect.DeepEqual(m.SyncContent(), current.SyncContent()) {
		return nil, err
	}
	var secrets []string
	if info.Graphics != nil || len(info.Workloads) > 0 {
		secrets = s.collectTargetSecrets(ctx, []domain.Machine{m}, nil, nil)
	}
	return formatAgentMetrics(info, s.now(), secrets), nil
}

func (s *Server) toolGetMetrics(ctx context.Context, args map[string]any) (map[string]any, error) {
	machines, err := s.resolveMachineListOrAll(ctx, argStrings(args, "hosts"))
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(machines))
	for i, m := range machines {
		ids[i] = m.ID
	}
	if s.backend.Metrics != nil {
		if err := s.backend.Metrics.PrepareMetrics(ctx, ids); err != nil {
			return nil, err
		}
	}
	out := make(map[string]any, len(machines))
	for _, m := range machines {
		if _, exists := out[m.Name]; exists {
			continue
		}
		formatted, err := s.machineMetrics(ctx, m)
		if err != nil {
			return nil, err
		}
		if formatted == nil {
			out[m.Name] = nil
		} else {
			out[m.Name] = formatted
		}
	}
	return out, nil
}

func (s *Server) toolExportSSHConfig(ctx context.Context, args map[string]any) (string, error) {
	machines, err := s.resolveMachineListOrAll(ctx, argStrings(args, "hosts"))
	if err != nil {
		return "", err
	}
	blocks := make([]string, 0, len(machines))
	for _, m := range machines {
		h, err := s.buildAgentHost(ctx, m)
		if err != nil {
			return "", err
		}
		blocks = append(blocks, h.SSHConfigBlock())
	}
	return strings.Join(blocks, "\n\n"), nil
}

func (s *Server) toolRun(ctx context.Context, name string, args map[string]any, state *callState) ([]RunResult, error) {
	if s.backend.Runner == nil {
		return nil, fmt.Errorf("%w: command runner", ErrBackendUnavailable)
	}
	machines, err := s.resolveTargets(ctx, args)
	if err != nil {
		return nil, err
	}
	command, _ := argString(args, "command")
	if name == "run_snippet" {
		ref, _ := argString(args, "snippet")
		sn, err := s.resolveSnippet(ctx, ref)
		if err != nil {
			return nil, err
		}
		command = sn.Code
	}
	if strings.TrimSpace(command) == "" {
		return nil, NewToolError("The command is empty.")
	}
	sudo, _ := argBool(args, "sudo")
	shell, _ := argString(args, "shell")
	if shell != "" && shell != ShellPowerShell && shell != ShellPwsh {
		return nil, NewToolError("shell must be powershell or pwsh, or left out.")
	}
	timeoutSec, err := parseRunTimeoutSeconds(args)
	if err != nil {
		return nil, err
	}
	concurrency := 8
	if c, ok := argInt(args, "concurrency"); ok {
		if c <= 0 {
			return nil, NewToolError("concurrency must be a positive integer.")
		}
		concurrency = min(c, 32)
	}

	hostNames := make([]string, len(machines))
	hostIDs := make([]string, len(machines))
	for i, m := range machines {
		hostNames[i] = m.Name
		hostIDs[i] = m.ID.String()
	}

	title := formatRunTitle(len(machines), sudo)
	if shell != "" {
		title += " in " + shell
	}
	if err := s.requireApproval(ctx, state, domain.MCPApprovalRequest{
		ID:        uuid.New(),
		Client:    state.client,
		Tool:      name,
		Summary:   title,
		Detail:    command,
		Hosts:     hostIDs,
		HostNames: hostNames,
	}); err != nil {
		return nil, err
	}

	// Scope redaction strictly to input secrets + the approved target hosts' own identities
	// so downstream SSH/command outputs and errors cannot act as a vault-wide secret oracle.
	state.targetSecrets = s.collectTargetSecrets(ctx, machines, nil, nil)

	results, err := s.backend.Runner.RunCommand(ctx, RunCommandRequest{
		Machines:    machines,
		Command:     command,
		Shell:       shell,
		Sudo:        sudo,
		Timeout:     time.Duration(timeoutSec) * time.Second,
		Concurrency: concurrency,
	})
	if err != nil {
		return nil, err
	}
	if results == nil {
		results = []RunResult{}
	}

	scopedSecrets := state.scopedSecrets()
	perHostCap := s.maxRunOutputBytes
	if perHostCap <= 0 {
		perHostCap = DefaultMaxRunOutputBytes
	}
	totalBudget := DefaultMaxTotalRunOutputBytes
	const maxRunErrorBytes = 4 * 1024

	for i := range results {
		// Redact BEFORE truncating so partial secrets cannot survive across a cut boundary.
		redactedOut := RedactText(results[i].Output, scopedSecrets)
		limit := min(perHostCap, totalBudget)
		if len(redactedOut) > limit {
			redactedOut = truncateUTF8Bytes(redactedOut, limit)
			results[i].Truncated = true
		}
		results[i].Output = redactedOut
		totalBudget -= len(redactedOut)
		if totalBudget < 0 {
			totalBudget = 0
		}

		if results[i].Error != nil {
			cleaned := RedactText(*results[i].Error, scopedSecrets)
			if len(cleaned) > maxRunErrorBytes {
				cleaned = truncateUTF8Bytes(cleaned, maxRunErrorBytes)
			}
			results[i].Error = &cleaned
		}
	}
	return results, nil
}

func formatRunTitle(count int, sudo bool) string {
	if count == 1 {
		if sudo {
			return "Run on 1 server with sudo"
		}
		return "Run on 1 server"
	}
	if sudo {
		return fmt.Sprintf("Run on %d servers with sudo", count)
	}
	return fmt.Sprintf("Run on %d servers", count)
}

func (s *Server) toolUpsertHost(ctx context.Context, name string, args map[string]any, state *callState) (domain.AgentHost, error) {
	if s.backend.Hosts == nil {
		return domain.AgentHost{}, fmt.Errorf("%w: host store", ErrBackendUnavailable)
	}

	var existing *domain.Machine
	var machine domain.Machine
	if name == "update_host" {
		ref, _ := argString(args, "host")
		m, err := s.resolveMachine(ctx, ref)
		if err != nil {
			return domain.AgentHost{}, err
		}
		existing = &m
		machine = m
		if machine.Attachment != nil {
			machine.Attachment = maps.Clone(machine.Attachment)
		}
	} else {
		address, ok := argString(args, "address")
		if !ok || strings.TrimSpace(address) == "" {
			return domain.AgentHost{}, NewToolError("address is needed.")
		}
		machine = domain.Machine{
			ID:            uuid.New(),
			RemoteAddress: strings.TrimSpace(address),
			RemotePort:    strconv.Itoa(domain.DefaultSSHPort),
			Attachment:    map[string]string{},
		}
	}

	if address, ok := argString(args, "address"); ok && strings.TrimSpace(address) != "" {
		machine.RemoteAddress = strings.TrimSpace(address)
	}
	if port, ok := argInt(args, "port"); ok {
		if port < 1 || port > 65535 {
			return domain.AgentHost{}, NewToolError("port must be between 1 and 65535.")
		}
		machine.RemotePort = strconv.Itoa(port)
	}
	if v, ok := argString(args, "name"); ok {
		machine.Name = v
	}
	if strings.TrimSpace(machine.Name) == "" {
		machine.Name = machine.RemoteAddress
	}
	if v, ok := argString(args, "username"); ok {
		machine.SetUsername(v)
	}
	if strings.TrimSpace(machine.Username()) == "" {
		machine.SetUsername(domain.DefaultSSHUsername)
	}
	if v, ok := argString(args, "group"); ok {
		machine.Group = v
	}
	if _, hasTags := args["tags"]; hasTags {
		machine.SetTags(argStrings(args, "tags"))
	}
	if v, ok := argString(args, "comment"); ok {
		machine.Comment = v
	}
	if v, ok := argString(args, "proxy_command"); ok {
		machine.SetProxyCommand(v)
	}

	authVal, _ := argString(args, "auth")
	withoutCredentials := false
	switch authVal {
	case "":
	case "none":
		withoutCredentials = true
	default:
		return domain.AgentHost{}, NewToolError(`auth can only be "none"; give identity or password to sign in with one.`)
	}
	_, hasIdentityArg := args["identity"]
	_, hasPasswordArg := args["password"]
	if withoutCredentials && (hasIdentityArg || hasPasswordArg) {
		return domain.AgentHost{}, NewToolError("auth: none takes no identity or password.")
	}

	var prevIdentity *domain.Identity
	if existing != nil {
		var err error
		prevIdentity, err = s.associatedIdentity(ctx, *existing)
		if err != nil {
			return domain.AgentHost{}, err
		}
	}

	var newIdentity *domain.Identity
	if ref, ok := argString(args, "identity"); ok && ref != "" {
		id, err := s.resolveSharedIdentity(ctx, ref)
		if err != nil {
			return domain.AgentHost{}, err
		}
		newIdentity = &id
	} else if pw, ok := argString(args, "password"); ok && pw != "" {
		if s.backend.Identities == nil {
			return domain.AgentHost{}, fmt.Errorf("%w: identity store", ErrBackendUnavailable)
		}
		var own domain.Identity
		if prevIdentity != nil && prevIdentity.IsPrivate() {
			own = *prevIdentity
			if own.Attachment != nil {
				own.Attachment = maps.Clone(own.Attachment)
			}
		} else {
			own = domain.Identity{
				ID:         uuid.New(),
				Attachment: map[string]string{},
			}
		}
		own.Username = ""
		own.Password = pw
		own.PrivateKey = ""
		own.PublicKey = ""
		own.SetPrivate(true)
		newIdentity = &own
	}

	var changeLines []string
	changeLines = append(changeLines, fmt.Sprintf("%s@%s:%s", machine.Username(), machine.RemoteAddress, machine.RemotePort))
	if machine.Group != "" {
		changeLines = append(changeLines, "group "+machine.Group)
	}
	if tags := machine.Tags(); len(tags) > 0 {
		changeLines = append(changeLines, "tags "+strings.Join(tags, ", "))
	}
	if ref, ok := argString(args, "identity"); ok && ref != "" {
		changeLines = append(changeLines, "key "+ref)
	}
	if hasPasswordArg {
		// NEVER include the password value in approval detail or activity log.
		changeLines = append(changeLines, "a password (hidden)")
	}
	if withoutCredentials {
		changeLines = append(changeLines, "no password or key")
	}
	if pc := machine.ProxyCommand(); pc != "" {
		changeLines = append(changeLines, "proxy command "+pc)
	}

	title := fmt.Sprintf("Add server %s", machine.Name)
	if existing != nil {
		title = fmt.Sprintf("Change server %s", existing.Name)
	}
	if err := s.requireApproval(ctx, state, domain.MCPApprovalRequest{
		ID:        uuid.New(),
		Client:    state.client,
		Tool:      name,
		Summary:   title,
		Detail:    strings.Join(changeLines, "\n"),
		Hosts:     []string{machine.ID.String()},
		HostNames: []string{machine.Name},
	}); err != nil {
		return domain.AgentHost{}, err
	}

	if withoutCredentials {
		if prevIdentity != nil && prevIdentity.IsPrivate() && s.backend.Identities != nil {
			if err := s.backend.Identities.DeleteIdentity(ctx, prevIdentity.ID); err != nil {
				return domain.AgentHost{}, err
			}
		}
		machine.AssociatedIdentity = nil
		machine.SetSignsInWithoutCredentials(true)
	} else if newIdentity != nil {
		if newIdentity.IsPrivate() {
			if err := newIdentity.Validate(); err != nil {
				return domain.AgentHost{}, err
			}
			if err := s.backend.Identities.SaveIdentity(ctx, *newIdentity); err != nil {
				return domain.AgentHost{}, err
			}
		}
		if prevIdentity != nil && prevIdentity.IsPrivate() && prevIdentity.ID != newIdentity.ID && s.backend.Identities != nil {
			if err := s.backend.Identities.DeleteIdentity(ctx, prevIdentity.ID); err != nil {
				return domain.AgentHost{}, err
			}
		}
		idStr := newIdentity.ID.String()
		machine.AssociatedIdentity = &idStr
		machine.SetSignsInWithoutCredentials(false)
	}

	if err := machine.Validate(); err != nil {
		return domain.AgentHost{}, err
	}
	if err := s.backend.Hosts.SaveMachine(ctx, machine); err != nil {
		return domain.AgentHost{}, err
	}
	return s.buildAgentHost(ctx, machine)
}

func (s *Server) toolRemoveHost(ctx context.Context, args map[string]any, state *callState) (map[string]string, error) {
	if s.backend.Hosts == nil {
		return nil, fmt.Errorf("%w: host store", ErrBackendUnavailable)
	}
	ref, _ := argString(args, "host")
	machine, err := s.resolveMachine(ctx, ref)
	if err != nil {
		return nil, err
	}
	if err := s.requireApproval(ctx, state, domain.MCPApprovalRequest{
		ID:        uuid.New(),
		Client:    state.client,
		Tool:      "remove_host",
		Summary:   fmt.Sprintf("Remove server %s", machine.Name),
		Detail:    fmt.Sprintf("%s:%s", machine.RemoteAddress, machine.RemotePort),
		Hosts:     []string{machine.ID.String()},
		HostNames: []string{machine.Name},
	}); err != nil {
		return nil, err
	}

	if id, err := s.associatedIdentity(ctx, machine); err == nil && id != nil && id.IsPrivate() && s.backend.Identities != nil {
		if err := s.backend.Identities.DeleteIdentity(ctx, id.ID); err != nil {
			return nil, err
		}
	}
	if s.backend.PortForwards != nil && s.backend.PortForwardControl != nil {
		forwards, err := s.backend.PortForwards.ListPortForwards(ctx)
		if err != nil {
			return nil, err
		}
		for _, pf := range forwards {
			if pf.UsingMachine != nil && *pf.UsingMachine == machine.ID {
				if err := s.backend.PortForwardControl.StopForward(ctx, pf.ID); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := s.backend.Hosts.DeleteMachine(ctx, machine.ID); err != nil {
		return nil, err
	}
	return map[string]string{"removed": machine.Name}, nil
}

func (s *Server) toolListIdentities(ctx context.Context) ([]AgentIdentity, error) {
	if s.backend.Identities == nil {
		return nil, fmt.Errorf("%w: identity store", ErrBackendUnavailable)
	}
	identities, err := s.backend.Identities.ListIdentities(ctx)
	if err != nil {
		return nil, err
	}
	var machines []domain.Machine
	if s.backend.Hosts != nil {
		machines, err = s.backend.Hosts.ListMachines(ctx)
		if err != nil {
			return nil, err
		}
	}
	out := make([]AgentIdentity, 0, len(identities))
	for _, id := range identities {
		if id.IsPrivate() {
			continue
		}
		// STRICT INVARIANT: convert through id.Redacted() before creating MCP response.
		out = append(out, NewAgentIdentity(id.Redacted(), hostsUsingIdentity(machines, id.ID)))
	}
	return out, nil
}

func (s *Server) toolAddIdentity(ctx context.Context, args map[string]any, state *callState) (AgentIdentity, error) {
	if s.backend.Identities == nil {
		return AgentIdentity{}, fmt.Errorf("%w: identity store", ErrBackendUnavailable)
	}
	label, ok := argString(args, "name")
	if !ok || strings.TrimSpace(label) == "" {
		return AgentIdentity{}, NewToolError("name is needed.")
	}
	label = strings.TrimSpace(label)
	group, _ := argString(args, "group")
	generate, _ := argBool(args, "generate")

	identity := domain.Identity{
		ID:         uuid.New(),
		Group:      group,
		Attachment: map[string]string{},
	}
	identity.SetName(label)

	var detail string
	if generate {
		detail = "A new Ed25519 key, made by Tamigo"
	} else {
		rawKey, _ := argString(args, "private_key")
		trimmedKey := strings.TrimSpace(rawKey)
		if !strings.Contains(trimmedKey, "PRIVATE KEY") {
			return AgentIdentity{}, NewToolError("Give private_key (-----BEGIN … PRIVATE KEY-----) or generate: true.")
		}
		identity.PrivateKey = trimmedKey + "\n"
		if pub, ok := argString(args, "public_key"); ok {
			identity.PublicKey = pub
		}
		if pass, ok := argString(args, "passphrase"); ok {
			identity.Password = pass
		}
		if algo := identity.KeyAlgorithm(); algo != "" {
			detail = fmt.Sprintf("A %s key the agent provided", algo)
		} else {
			detail = "A private key the agent provided"
		}
		if err := identity.Validate(); err != nil {
			return AgentIdentity{}, err
		}
	}

	if err := s.requireApproval(ctx, state, domain.MCPApprovalRequest{
		ID:      uuid.New(),
		Client:  state.client,
		Tool:    "add_identity",
		Summary: fmt.Sprintf("Add SSH key %s", label),
		Detail:  detail,
	}); err != nil {
		return AgentIdentity{}, err
	}

	if generate {
		gen := s.backend.KeyGen
		if gen == nil {
			gen = DefaultKeyGenerator{}
		}
		comment := strings.NewReplacer(" ", "-", "\r", "", "\n", "").Replace(label)
		privPEM, pubAuth, err := gen.GenerateEd25519(comment)
		if err != nil {
			// Never expose raw internal keygen errors or key bytes to MCP clients.
			return AgentIdentity{}, WrapToolError("Failed to generate SSH key.", err)
		}
		state.inputKeys = append(state.inputKeys, privPEM)
		identity.PrivateKey = privPEM
		identity.PublicKey = pubAuth
		if err := identity.Validate(); err != nil {
			return AgentIdentity{}, err
		}
	}

	if err := s.backend.Identities.SaveIdentity(ctx, identity); err != nil {
		return AgentIdentity{}, err
	}
	return NewAgentIdentity(identity.Redacted(), []string{}), nil
}

func (s *Server) toolRemoveIdentity(ctx context.Context, args map[string]any, state *callState) (map[string]string, error) {
	if s.backend.Identities == nil {
		return nil, fmt.Errorf("%w: identity store", ErrBackendUnavailable)
	}
	ref, _ := argString(args, "identity")
	identity, err := s.resolveSharedIdentity(ctx, ref)
	if err != nil {
		return nil, err
	}
	var hostNames, hostIDs []string
	if s.backend.Hosts != nil {
		machines, err := s.backend.Hosts.ListMachines(ctx)
		if err != nil {
			return nil, err
		}
		for _, m := range machines {
			if m.AssociatedIdentity != nil && *m.AssociatedIdentity == identity.ID.String() {
				hostNames = append(hostNames, m.Name)
				hostIDs = append(hostIDs, m.ID.String())
			}
		}
	}
	detail := "Not used by any server"
	if len(hostNames) > 0 {
		detail = "Used by " + strings.Join(hostNames, ", ")
	}
	if err := s.requireApproval(ctx, state, domain.MCPApprovalRequest{
		ID:        uuid.New(),
		Client:    state.client,
		Tool:      "remove_identity",
		Summary:   fmt.Sprintf("Remove SSH key %s", identity.DisplayName()),
		Detail:    detail,
		Hosts:     hostIDs,
		HostNames: hostNames,
	}); err != nil {
		return nil, err
	}
	if err := s.backend.Identities.DeleteIdentity(ctx, identity.ID); err != nil {
		return nil, err
	}
	return map[string]string{"removed": identity.DisplayName()}, nil
}

func (s *Server) toolListSnippets(ctx context.Context, args map[string]any) ([]AgentSnippet, error) {
	if s.backend.Snippets == nil {
		return nil, fmt.Errorf("%w: snippet store", ErrBackendUnavailable)
	}
	snippets, err := s.backend.Snippets.ListSnippets(ctx)
	if err != nil {
		return nil, err
	}
	query, _ := argString(args, "query")
	out := make([]AgentSnippet, 0, len(snippets))
	for _, sn := range snippets {
		if query == "" || sn.MatchesSearch(query) {
			out = append(out, newAgentSnippet(sn))
		}
	}
	return out, nil
}

func (s *Server) toolUpsertSnippet(ctx context.Context, name string, args map[string]any, state *callState) (AgentSnippet, error) {
	if s.backend.Snippets == nil {
		return AgentSnippet{}, fmt.Errorf("%w: snippet store", ErrBackendUnavailable)
	}
	var sn domain.Snippet
	if name == "update_snippet" {
		ref, _ := argString(args, "snippet")
		found, err := s.resolveSnippet(ctx, ref)
		if err != nil {
			return AgentSnippet{}, err
		}
		sn = found
	} else {
		sn = domain.Snippet{ID: uuid.New(), Attachment: map[string]string{}}
	}
	if v, ok := argString(args, "name"); ok {
		sn.Name = v
	}
	if v, ok := argString(args, "code"); ok {
		sn.Code = v
	}
	if v, ok := argString(args, "group"); ok {
		sn.Group = v
	}
	if v, ok := argString(args, "comment"); ok {
		sn.Comment = v
	}
	if strings.TrimSpace(sn.Name) == "" {
		return AgentSnippet{}, NewToolError("name is needed.")
	}
	if strings.TrimSpace(sn.Code) == "" {
		return AgentSnippet{}, NewToolError("code is needed.")
	}
	if err := sn.Validate(); err != nil {
		return AgentSnippet{}, err
	}

	title := fmt.Sprintf("Save snippet %s", sn.Name)
	if name == "update_snippet" {
		title = fmt.Sprintf("Change snippet %s", sn.Name)
	}
	if err := s.requireApproval(ctx, state, domain.MCPApprovalRequest{
		ID:      uuid.New(),
		Client:  state.client,
		Tool:    name,
		Summary: title,
		Detail:  sn.Code,
	}); err != nil {
		return AgentSnippet{}, err
	}
	if err := s.backend.Snippets.SaveSnippet(ctx, sn); err != nil {
		return AgentSnippet{}, err
	}
	return newAgentSnippet(sn), nil
}

func (s *Server) toolRemoveSnippet(ctx context.Context, args map[string]any, state *callState) (map[string]string, error) {
	if s.backend.Snippets == nil {
		return nil, fmt.Errorf("%w: snippet store", ErrBackendUnavailable)
	}
	ref, _ := argString(args, "snippet")
	sn, err := s.resolveSnippet(ctx, ref)
	if err != nil {
		return nil, err
	}
	if err := s.requireApproval(ctx, state, domain.MCPApprovalRequest{
		ID:      uuid.New(),
		Client:  state.client,
		Tool:    "remove_snippet",
		Summary: fmt.Sprintf("Remove snippet %s", sn.Name),
		Detail:  sn.Code,
	}); err != nil {
		return nil, err
	}
	if err := s.backend.Snippets.DeleteSnippet(ctx, sn.ID); err != nil {
		return nil, err
	}
	return map[string]string{"removed": sn.Name}, nil
}

func (s *Server) toolListPortForwards(ctx context.Context) ([]AgentForward, error) {
	if s.backend.PortForwards == nil {
		return nil, fmt.Errorf("%w: port forward store", ErrBackendUnavailable)
	}
	forwards, err := s.backend.PortForwards.ListPortForwards(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AgentForward, 0, len(forwards))
	for _, pf := range forwards {
		out = append(out, s.buildAgentForward(ctx, pf))
	}
	return out, nil
}

func (s *Server) toolAddPortForward(ctx context.Context, args map[string]any, state *callState) (AgentForward, error) {
	if s.backend.PortForwards == nil {
		return AgentForward{}, fmt.Errorf("%w: port forward store", ErrBackendUnavailable)
	}
	hostRef, _ := argString(args, "host")
	machine, err := s.resolveMachine(ctx, hostRef)
	if err != nil {
		return AgentForward{}, err
	}
	bindPort, hasBind := argInt(args, "bind_port")
	targetHost, hasTarget := argString(args, "target_host")
	targetPort, hasTargetPort := argInt(args, "target_port")
	if !hasBind || !hasTarget || strings.TrimSpace(targetHost) == "" || !hasTargetPort {
		return AgentForward{}, NewToolError("bind_port, target_host and target_port are needed.")
	}

	orientation := domain.ForwardLocal
	if dir, ok := argString(args, "direction"); ok && dir != "" {
		switch dir {
		case "local":
			orientation = domain.ForwardLocal
		case "remote":
			orientation = domain.ForwardRemote
		default:
			return AgentForward{}, NewToolError(`direction must be "local" or "remote".`)
		}
	}

	machineID := machine.ID
	pf := domain.PortForward{
		ID:                 uuid.New(),
		ForwardOrientation: orientation,
		BindPort:           bindPort,
		TargetHost:         strings.TrimSpace(targetHost),
		TargetPort:         targetPort,
		UsingMachine:       &machineID,
		Attachment:         map[string]string{},
	}
	if err := pf.Validate(); err != nil {
		return AgentForward{}, NewToolError(err.Error())
	}

	detail := fmt.Sprintf("localhost:%d → %s:%d (from the server)", pf.BindPort, pf.TargetHost, pf.TargetPort)
	if pf.ForwardOrientation == domain.ForwardRemote {
		detail = fmt.Sprintf("server port %d → %s:%d (from this device)", pf.BindPort, pf.TargetHost, pf.TargetPort)
	}
	if err := s.requireApproval(ctx, state, domain.MCPApprovalRequest{
		ID:        uuid.New(),
		Client:    state.client,
		Tool:      "add_port_forward",
		Summary:   fmt.Sprintf("Add port forward through %s", machine.Name),
		Detail:    detail,
		Hosts:     []string{machine.ID.String()},
		HostNames: []string{machine.Name},
	}); err != nil {
		return AgentForward{}, err
	}

	if err := s.backend.PortForwards.SavePortForward(ctx, pf); err != nil {
		return AgentForward{}, err
	}
	if start, _ := argBool(args, "start"); start {
		if s.backend.PortForwardControl == nil {
			return AgentForward{}, fmt.Errorf("%w: port forward controller", ErrBackendUnavailable)
		}
		if err := s.backend.PortForwardControl.StartForward(ctx, pf.ID); err != nil {
			return AgentForward{}, err
		}
	}
	return s.buildAgentForward(ctx, pf), nil
}

func (s *Server) toolControlPortForward(ctx context.Context, name string, args map[string]any, state *callState) (any, error) {
	if s.backend.PortForwards == nil {
		return nil, fmt.Errorf("%w: port forward store", ErrBackendUnavailable)
	}
	ref, _ := argString(args, "forward")
	pf, err := s.resolvePortForward(ctx, ref)
	if err != nil {
		return nil, err
	}

	hostName := "?"
	var hostIDs, hostNames []string
	if pf.UsingMachine != nil && s.backend.Hosts != nil {
		if m, ok, err := s.backend.Hosts.GetMachine(ctx, *pf.UsingMachine); err == nil && ok {
			hostName = m.Name
			hostIDs = []string{m.ID.String()}
			hostNames = []string{m.Name}
		}
	}

	var title string
	switch name {
	case "start_port_forward":
		title = fmt.Sprintf("Start port forward through %s", hostName)
	case "stop_port_forward":
		title = fmt.Sprintf("Stop port forward through %s", hostName)
	default:
		title = fmt.Sprintf("Remove port forward through %s", hostName)
	}
	if err := s.requireApproval(ctx, state, domain.MCPApprovalRequest{
		ID:        uuid.New(),
		Client:    state.client,
		Tool:      name,
		Summary:   title,
		Detail:    fmt.Sprintf("%d → %s:%d", pf.BindPort, pf.TargetHost, pf.TargetPort),
		Hosts:     hostIDs,
		HostNames: hostNames,
	}); err != nil {
		return nil, err
	}

	switch name {
	case "start_port_forward":
		if s.backend.PortForwardControl == nil {
			return nil, fmt.Errorf("%w: port forward controller", ErrBackendUnavailable)
		}
		if err := s.backend.PortForwardControl.StartForward(ctx, pf.ID); err != nil {
			return nil, err
		}
		return s.buildAgentForward(ctx, pf), nil
	case "stop_port_forward":
		if s.backend.PortForwardControl == nil {
			return nil, fmt.Errorf("%w: port forward controller", ErrBackendUnavailable)
		}
		if err := s.backend.PortForwardControl.StopForward(ctx, pf.ID); err != nil {
			return nil, err
		}
		return s.buildAgentForward(ctx, pf), nil
	default:
		if s.backend.PortForwardControl != nil {
			if err := s.backend.PortForwardControl.StopForward(ctx, pf.ID); err != nil {
				return nil, err
			}
		}
		if err := s.backend.PortForwards.DeletePortForward(ctx, pf.ID); err != nil {
			return nil, err
		}
		return map[string]string{"removed": pf.ID.String()}, nil
	}
}

func (s *Server) toolGetActivity(ctx context.Context, args map[string]any) ([]domain.AgentActivity, error) {
	var hostID *uuid.UUID
	if ref, ok := argString(args, "host"); ok && strings.TrimSpace(ref) != "" {
		machine, err := s.resolveMachine(ctx, ref)
		if err != nil {
			return nil, err
		}
		id := machine.ID
		hostID = &id
	}
	limit := 50
	if l, ok := argInt(args, "limit"); ok && l > 0 {
		limit = l
	}
	entries := s.activity.Entries(hostID, limit)
	if entries == nil {
		entries = []domain.AgentActivity{}
	}
	return entries, nil
}

func (s *Server) toolLogActivity(ctx context.Context, args map[string]any, state *callState) (map[string]string, error) {
	hostRefs := argStrings(args, "hosts")
	summary, _ := argString(args, "summary")
	if len(hostRefs) == 0 || strings.TrimSpace(summary) == "" {
		return nil, NewToolError("hosts and summary are needed.")
	}
	machines := make([]domain.Machine, 0, len(hostRefs))
	for _, ref := range hostRefs {
		m, err := s.resolveMachine(ctx, ref)
		if err != nil {
			return nil, err
		}
		machines = append(machines, m)
	}

	details, _ := argString(args, "details")
	commands := argStrings(args, "commands")
	var parts []string
	if strings.TrimSpace(details) != "" {
		parts = append(parts, details)
	}
	if len(commands) > 0 {
		prefixed := make([]string, len(commands))
		for i, c := range commands {
			prefixed[i] = "$ " + c
		}
		parts = append(parts, strings.Join(prefixed, "\n"))
	}

	hostIDs := make([]string, len(machines))
	hostNames := make([]string, len(machines))
	for i, m := range machines {
		hostIDs[i] = m.ID.String()
		hostNames[i] = m.Name
	}

	rawDetail := strings.Join(parts, "\n\n")
	promptDetail := RedactText(summary, state.scopedSecrets())
	if rawDetail != "" {
		promptDetail += "\n\n" + RedactText(rawDetail, state.scopedSecrets())
	}

	// Require user approval before writing to cross-device synced activity history.
	// Use a static approval summary so denied/timeout errors never reflect caller input
	// or act as a secret redaction oracle.
	approvalErr := s.requireApproval(ctx, state, domain.MCPApprovalRequest{
		ID:        uuid.New(),
		Client:    state.client,
		Tool:      "log_activity",
		Summary:   formatLogActivityTitle(len(machines)),
		Detail:    promptDetail,
		Hosts:     hostIDs,
		HostNames: hostNames,
	})
	// Clear pendingActivity so denied calls write zero entries and approved calls
	// do not duplicate the explicit report entry recorded below.
	state.pendingActivity = nil
	if approvalErr != nil {
		return nil, approvalErr
	}

	secrets := s.collectTargetSecrets(ctx, machines, state.inputPasswords, state.inputKeys)
	state.targetSecrets = secrets

	entry := domain.AgentActivity{
		ID:        uuid.New(),
		Date:      s.now().UTC(),
		Device:    s.deviceName,
		Client:    state.client,
		Tool:      "report",
		Hosts:     hostIDs,
		HostNames: hostNames,
		Summary:   RedactText(summary, secrets),
		Detail:    RedactText(rawDetail, secrets),
		Outcome:   "reported",
		Results:   []domain.AgentActivityResult{},
	}
	recorded, err := s.activity.Add(ctx, entry, state.task)
	if err != nil {
		return nil, err
	}
	return map[string]string{"recorded": recorded.ID.String()}, nil
}

func formatLogActivityTitle(count int) string {
	if count == 1 {
		return "Log activity on 1 server"
	}
	return fmt.Sprintf("Log activity on %d servers", count)
}

// --- Resolution & projection helpers ---

func (s *Server) listAgentHosts(ctx context.Context, args map[string]any) ([]domain.AgentHost, error) {
	if s.backend.Hosts == nil {
		return nil, fmt.Errorf("%w: host store", ErrBackendUnavailable)
	}
	machines, err := s.backend.Hosts.ListMachines(ctx)
	if err != nil {
		return nil, err
	}
	query, _ := argString(args, "query")
	group, _ := argString(args, "group")
	tag, _ := argString(args, "tag")

	out := make([]domain.AgentHost, 0, len(machines))
	for _, m := range machines {
		if query != "" && !m.MatchesSearch(query) {
			continue
		}
		if group != "" && !strings.EqualFold(m.Group, group) {
			continue
		}
		if tag != "" && !hasTagCaseInsensitive(m.Tags(), tag) {
			continue
		}
		h, err := s.buildAgentHost(ctx, m)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

func (s *Server) buildAgentHost(ctx context.Context, m domain.Machine) (domain.AgentHost, error) {
	id, err := s.associatedIdentity(ctx, m)
	if err != nil {
		return domain.AgentHost{}, err
	}
	return domain.NewAgentHost(m, id)
}

func (s *Server) associatedIdentity(ctx context.Context, m domain.Machine) (*domain.Identity, error) {
	if s.backend.Identities == nil {
		return nil, nil
	}
	idUUID, hasID, err := m.AssociatedIdentityID()
	if err != nil || !hasID {
		return nil, err
	}
	id, found, err := s.backend.Identities.GetIdentity(ctx, idUUID)
	if err != nil || !found {
		return nil, err
	}
	return &id, nil
}

func (s *Server) buildAgentForward(ctx context.Context, pf domain.PortForward) AgentForward {
	var hostName *string
	if pf.UsingMachine != nil && s.backend.Hosts != nil {
		if m, ok, err := s.backend.Hosts.GetMachine(ctx, *pf.UsingMachine); err == nil && ok {
			n := m.Name
			hostName = &n
		}
	}
	dir := "local"
	if pf.ForwardOrientation == domain.ForwardRemote {
		dir = "remote"
	}
	running := false
	if s.backend.PortForwardControl != nil {
		running = s.backend.PortForwardControl.IsForwarding(pf.ID)
	}
	return AgentForward{
		ID:         pf.ID.String(),
		Host:       hostName,
		Direction:  dir,
		BindPort:   pf.BindPort,
		TargetHost: pf.TargetHost,
		TargetPort: pf.TargetPort,
		Running:    running,
	}
}

func (s *Server) resolveMachine(ctx context.Context, reference string) (domain.Machine, error) {
	if s.backend.Hosts == nil {
		return domain.Machine{}, fmt.Errorf("%w: host store", ErrBackendUnavailable)
	}
	machines, err := s.backend.Hosts.ListMachines(ctx)
	if err != nil {
		return domain.Machine{}, err
	}
	if id, err := uuid.Parse(reference); err == nil {
		for _, m := range machines {
			if m.ID == id {
				return m, nil
			}
		}
	}
	var matches []domain.Machine
	for _, m := range machines {
		if strings.EqualFold(m.Name, reference) || m.RemoteAddress == reference {
			matches = append(matches, m)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return domain.Machine{}, NewToolError(fmt.Sprintf("%d servers match; use an id.", len(matches)))
	}
	return domain.Machine{}, WrapToolError("host not found. list_hosts shows them.", ErrNotFound)
}

func (s *Server) resolveMachineListOrAll(ctx context.Context, refs []string) ([]domain.Machine, error) {
	if s.backend.Hosts == nil {
		return nil, fmt.Errorf("%w: host store", ErrBackendUnavailable)
	}
	if len(refs) == 0 {
		return s.backend.Hosts.ListMachines(ctx)
	}
	out := make([]domain.Machine, 0, len(refs))
	for _, ref := range refs {
		m, err := s.resolveMachine(ctx, ref)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

func (s *Server) resolveTargets(ctx context.Context, args map[string]any) ([]domain.Machine, error) {
	if s.backend.Hosts == nil {
		return nil, fmt.Errorf("%w: host store", ErrBackendUnavailable)
	}
	spec := args
	if nested, ok := args["targets"].(map[string]any); ok {
		spec = nested
	}
	allMachines, err := s.backend.Hosts.ListMachines(ctx)
	if err != nil {
		return nil, err
	}

	var result []domain.Machine
	if allFlag, _ := argBool(spec, "all"); allFlag {
		result = append(result, allMachines...)
	}
	refs := append(argStrings(spec, "hosts"), argStrings(spec, "host")...)
	for _, ref := range refs {
		m, err := s.resolveMachine(ctx, ref)
		if err != nil {
			return nil, err
		}
		result = append(result, m)
	}
	if group, ok := argString(spec, "group"); ok && group != "" {
		for _, m := range allMachines {
			if strings.EqualFold(m.Group, group) {
				result = append(result, m)
			}
		}
	}
	if tag, ok := argString(spec, "tag"); ok && tag != "" {
		for _, m := range allMachines {
			if hasTagCaseInsensitive(m.Tags(), tag) {
				result = append(result, m)
			}
		}
	}

	seen := make(map[uuid.UUID]struct{}, len(result))
	dedup := make([]domain.Machine, 0, len(result))
	for _, m := range result {
		if _, ok := seen[m.ID]; ok {
			continue
		}
		seen[m.ID] = struct{}{}
		dedup = append(dedup, m)
	}
	if len(dedup) == 0 {
		return nil, NewToolError("Name the servers: targets {hosts: [...]} or {group}, {tag} or {all: true}.")
	}
	return dedup, nil
}

func (s *Server) resolveSharedIdentity(ctx context.Context, reference string) (domain.Identity, error) {
	if s.backend.Identities == nil {
		return domain.Identity{}, fmt.Errorf("%w: identity store", ErrBackendUnavailable)
	}
	all, err := s.backend.Identities.ListIdentities(ctx)
	if err != nil {
		return domain.Identity{}, err
	}
	shared := make([]domain.Identity, 0, len(all))
	for _, id := range all {
		if !id.IsPrivate() {
			shared = append(shared, id)
		}
	}
	if parsed, err := uuid.Parse(reference); err == nil {
		for _, id := range shared {
			if id.ID == parsed {
				return id, nil
			}
		}
	}
	var matches []domain.Identity
	for _, id := range shared {
		if strings.EqualFold(id.DisplayName(), reference) {
			matches = append(matches, id)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return domain.Identity{}, NewToolError(fmt.Sprintf("%d identities match; use an id.", len(matches)))
	}
	return domain.Identity{}, WrapToolError("identity not found. list_identities shows them.", ErrNotFound)
}

func (s *Server) resolveSnippet(ctx context.Context, reference string) (domain.Snippet, error) {
	if s.backend.Snippets == nil {
		return domain.Snippet{}, fmt.Errorf("%w: snippet store", ErrBackendUnavailable)
	}
	all, err := s.backend.Snippets.ListSnippets(ctx)
	if err != nil {
		return domain.Snippet{}, err
	}
	if parsed, err := uuid.Parse(reference); err == nil {
		for _, sn := range all {
			if sn.ID == parsed {
				return sn, nil
			}
		}
	}
	var matches []domain.Snippet
	for _, sn := range all {
		if strings.EqualFold(sn.Name, reference) {
			matches = append(matches, sn)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return domain.Snippet{}, NewToolError(fmt.Sprintf("%d snippets match; use an id.", len(matches)))
	}
	return domain.Snippet{}, WrapToolError("snippet not found.", ErrNotFound)
}

func (s *Server) resolvePortForward(ctx context.Context, reference string) (domain.PortForward, error) {
	if s.backend.PortForwards == nil {
		return domain.PortForward{}, fmt.Errorf("%w: port forward store", ErrBackendUnavailable)
	}
	id, err := uuid.Parse(reference)
	if err != nil {
		return domain.PortForward{}, WrapToolError("port forward not found. list_port_forwards shows them.", ErrNotFound)
	}
	pf, found, err := s.backend.PortForwards.GetPortForward(ctx, id)
	if err != nil {
		return domain.PortForward{}, err
	}
	if !found {
		return domain.PortForward{}, WrapToolError("port forward not found. list_port_forwards shows them.", ErrNotFound)
	}
	return pf, nil
}

func hostsUsingIdentity(machines []domain.Machine, identityID uuid.UUID) []string {
	target := identityID.String()
	out := []string{}
	for _, m := range machines {
		if m.AssociatedIdentity != nil && *m.AssociatedIdentity == target {
			out = append(out, m.Name)
		}
	}
	return out
}

func hasTagCaseInsensitive(tags []string, want string) bool {
	return slices.ContainsFunc(tags, func(t string) bool {
		return strings.EqualFold(t, want)
	})
}

func summarizeRunOutcome(results []RunResult) ([]domain.AgentActivityResult, string) {
	actResults := make([]domain.AgentActivityResult, len(results))
	counts := make(map[string]int)
	for i, r := range results {
		var codePtr *int
		label := "failed"
		if r.ExitCode != nil {
			c := *r.ExitCode
			codePtr = &c
			label = fmt.Sprintf("exit %d", c)
		}
		counts[label]++
		actResults[i] = domain.AgentActivityResult{
			Host:     r.Host,
			ExitCode: codePtr,
			Tail:     r.Output, // Trimmed to ActivityTailLimit (600 runes) by ActivityLog.Add
		}
	}
	parts := make([]string, 0, len(counts))
	for k, v := range counts {
		parts = append(parts, fmt.Sprintf("%s on %d", k, v))
	}
	sort.Strings(parts)
	return actResults, strings.Join(parts, ", ")
}

func parseRunTimeoutSeconds(args map[string]any) (int, error) {
	if args == nil {
		return DefaultRunTimeoutSeconds, nil
	}
	raw, exists := args["timeout"]
	if !exists || raw == nil {
		return DefaultRunTimeoutSeconds, nil
	}
	const invalidMsg = "timeout must be a positive integer (1-3600 seconds)."
	switch n := raw.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n {
			return 0, NewToolError(invalidMsg)
		}
		if n < float64(MinRunTimeoutSeconds) {
			return 0, NewToolError(invalidMsg)
		}
		if n > float64(MaxRunTimeoutSeconds) {
			return MaxRunTimeoutSeconds, nil
		}
		return int(n), nil
	case int:
		if n < MinRunTimeoutSeconds {
			return 0, NewToolError(invalidMsg)
		}
		return min(n, MaxRunTimeoutSeconds), nil
	case int64:
		if n < int64(MinRunTimeoutSeconds) {
			return 0, NewToolError(invalidMsg)
		}
		if n > int64(MaxRunTimeoutSeconds) {
			return MaxRunTimeoutSeconds, nil
		}
		return int(n), nil
	case json.Number:
		if i, err := n.Int64(); err == nil {
			if i < int64(MinRunTimeoutSeconds) {
				return 0, NewToolError(invalidMsg)
			}
			if i > int64(MaxRunTimeoutSeconds) {
				return MaxRunTimeoutSeconds, nil
			}
			return int(i), nil
		}
		f, err := n.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f {
			return 0, NewToolError(invalidMsg)
		}
		if f < float64(MinRunTimeoutSeconds) {
			return 0, NewToolError(invalidMsg)
		}
		return MaxRunTimeoutSeconds, nil
	default:
		return 0, NewToolError(invalidMsg)
	}
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// --- JSON argument extraction helpers ---

func argString(args map[string]any, key string) (string, bool) {
	if args == nil {
		return "", false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func argBool(args map[string]any, key string) (bool, bool) {
	if args == nil {
		return false, false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

func argInt(args map[string]any, key string) (int, bool) {
	if args == nil {
		return 0, false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		if n != float64(int(n)) {
			return 0, false
		}
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	default:
		return 0, false
	}
}

func argStrings(args map[string]any, key string) []string {
	if args == nil {
		return nil
	}
	v, ok := args[key]
	if !ok || v == nil {
		return nil
	}
	switch typed := v.(type) {
	case string:
		if typed == "" {
			return nil
		}
		return []string{typed}
	case []string:
		return append([]string(nil), typed...)
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func formatToolErrorMessage(err error) string {
	var toolErr *ToolError
	if errors.As(err, &toolErr) {
		return toolErr.Message
	}
	if errors.Is(err, ErrApprovalRequired) {
		return "Tamigo is not ready to ask the user."
	}
	if errors.Is(err, ErrApprovalDenied) {
		return strings.TrimPrefix(err.Error(), "mcp: ")
	}
	if errors.Is(err, ErrApprovalTimeout) {
		return strings.TrimPrefix(err.Error(), "mcp: ")
	}
	return err.Error()
}
