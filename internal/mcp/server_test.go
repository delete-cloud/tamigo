package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

func TestProtocolLifecycleAndErrors(t *testing.T) {
	h := newTestHarness(t)
	sess := NewSession()

	// 1. initialize sets session client name and advertises protocol 2025-06-18
	initResp := rpcCall(t, h.server, sess, "req-init", "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"clientInfo":      map[string]any{"name": "codex-cli", "version": "1.0"},
	})
	if initResp["id"] != "req-init" {
		t.Fatalf("expected string id req-init, got %v", initResp["id"])
	}
	if sess.ClientName() != "codex-cli" {
		t.Fatalf("expected session clientName codex-cli, got %q", sess.ClientName())
	}
	res := initResp["result"].(map[string]any)
	if res["protocolVersion"] != ProtocolVersion {
		t.Fatalf("expected protocolVersion %q, got %v", ProtocolVersion, res["protocolVersion"])
	}
	serverInfo := res["serverInfo"].(map[string]any)
	if serverInfo["name"] != "tamigo" || serverInfo["version"] != "1.2.3" {
		t.Fatalf("unexpected serverInfo: %v", serverInfo)
	}
	if !strings.Contains(res["instructions"].(string), "list_hosts") {
		t.Fatalf("instructions missing list_hosts guidance")
	}

	// 2. notifications return no reply
	for _, method := range []string{"notifications/initialized", "notifications/cancelled"} {
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
		if reply, ok := h.server.HandleLine(context.Background(), string(raw), sess); ok || reply != "" {
			t.Fatalf("notification %s must produce no reply, got %q", method, reply)
		}
	}

	// 3. ping returns empty object
	pingResp := rpcCall(t, h.server, sess, 42, "ping", nil)
	if pingResp["error"] != nil {
		t.Fatalf("ping error: %v", pingResp["error"])
	}
	if len(pingResp["result"].(map[string]any)) != 0 {
		t.Fatalf("ping result should be empty map, got %v", pingResp["result"])
	}

	// 4. tools/list returns all 23 Tamigo tools with proper annotations & task param
	toolsResp := rpcCall(t, h.server, sess, 2, "tools/list", nil)
	tools := toolsResp["result"].(map[string]any)["tools"].([]any)
	wantTools := []string{
		"list_hosts", "get_host", "get_metrics", "export_ssh_config",
		"run_command", "run_snippet",
		"add_host", "update_host", "remove_host",
		"list_identities", "add_identity", "remove_identity",
		"list_snippets", "add_snippet", "update_snippet", "remove_snippet",
		"list_port_forwards", "add_port_forward", "start_port_forward", "stop_port_forward", "remove_port_forward",
		"get_activity", "log_activity",
	}
	if len(tools) != len(wantTools) {
		t.Fatalf("expected %d tools, got %d", len(wantTools), len(tools))
	}
	seen := make(map[string]map[string]any, len(tools))
	for _, item := range tools {
		obj := item.(map[string]any)
		name := obj["name"].(string)
		seen[name] = obj
		ann := obj["annotations"].(map[string]any)
		readOnly := ann["readOnlyHint"].(bool)
		destructive := ann["destructiveHint"].(bool)
		if destructive != strings.HasPrefix(name, "remove_") {
			t.Fatalf("tool %s destructiveHint=%v mismatch", name, destructive)
		}
		props := obj["inputSchema"].(map[string]any)["properties"].(map[string]any)
		_, hasTask := props["task"]
		if !readOnly && !hasTask {
			t.Fatalf("write tool %s missing task property in inputSchema", name)
		}
		if readOnly && hasTask {
			t.Fatalf("readOnly tool %s should not have task property", name)
		}
	}
	for _, want := range wantTools {
		if _, ok := seen[want]; !ok {
			t.Fatalf("missing expected tool %q in tools/list", want)
		}
	}

	// 5. resources/list & resources/read
	resList := rpcCall(t, h.server, sess, 3, "resources/list", nil)
	resources := resList["result"].(map[string]any)["resources"].([]any)
	if len(resources) != 1 || resources[0].(map[string]any)["uri"] != HostsResourceURI {
		t.Fatalf("unexpected resources/list: %v", resources)
	}
	resRead := rpcCall(t, h.server, sess, 4, "resources/read", map[string]any{"uri": HostsResourceURI})
	contents := resRead["result"].(map[string]any)["contents"].([]any)
	if len(contents) != 1 || contents[0].(map[string]any)["uri"] != HostsResourceURI || contents[0].(map[string]any)["mimeType"] != "application/json" {
		t.Fatalf("unexpected resources/read: %v", contents)
	}
	legacyRead := rpcCall(t, h.server, sess, 41, "resources/read", map[string]any{"uri": LegacyHostsResourceURI})
	legacyContents := legacyRead["result"].(map[string]any)["contents"].([]any)
	if len(legacyContents) != 1 || legacyContents[0].(map[string]any)["uri"] != LegacyHostsResourceURI || legacyContents[0].(map[string]any)["mimeType"] != "application/json" {
		t.Fatalf("unexpected legacy resources/read: %v", legacyContents)
	}
	unknownRes := rpcCall(t, h.server, sess, 5, "resources/read", map[string]any{"uri": "tamigo://unknown"})
	if int(unknownRes["error"].(map[string]any)["code"].(float64)) != rpcCodeUnknownResource {
		t.Fatalf("expected -32002 for unknown resource, got %v", unknownRes["error"])
	}

	// 6. Parse error, invalid request, unknown method
	parseReply, ok := h.server.HandleLine(context.Background(), "{not-json", sess)
	if !ok || !strings.Contains(parseReply, "-32700") {
		t.Fatalf("expected parse error -32700, got %q", parseReply)
	}
	invalidReply, ok := h.server.HandleLine(context.Background(), `{"jsonrpc":"2.0","id":9}`, sess)
	if !ok || !strings.Contains(invalidReply, "-32600") {
		t.Fatalf("expected invalid request -32600, got %q", invalidReply)
	}
	unknownMethod := rpcCall(t, h.server, sess, 6, "no/such/method", nil)
	if int(unknownMethod["error"].(map[string]any)["code"].(float64)) != rpcCodeMethodNotFound {
		t.Fatalf("expected -32601 for unknown method, got %v", unknownMethod["error"])
	}
}

func TestAll23ToolsEndToEnd(t *testing.T) {
	h := newTestHarness(t)

	// 1. add_identity (generated Ed25519 key)
	idText, isErr := callTool(t, h.server, h.session, "add_identity", map[string]any{
		"name":     "Deploy Key",
		"group":    "Prod",
		"generate": true,
		"task":     "Bootstrap fleet",
	})
	if isErr {
		t.Fatalf("add_identity generate failed: %s", idText)
	}
	var addedID AgentIdentity
	if err := json.Unmarshal([]byte(idText), &addedID); err != nil {
		t.Fatalf("unmarshal add_identity: %v", err)
	}
	if addedID.Kind != "key" || addedID.KeyType == nil || *addedID.KeyType != "ed25519" {
		t.Fatalf("unexpected generated identity: %+v", addedID)
	}
	if addedID.PublicKey == nil || !strings.HasPrefix(*addedID.PublicKey, "ssh-ed25519 ") {
		t.Fatalf("expected ssh-ed25519 public key, got %v", addedID.PublicKey)
	}

	// 2. add_host (shared key, proxy_command, tags)
	host1Text, isErr := callTool(t, h.server, h.session, "add_host", map[string]any{
		"address":       "10.0.1.10",
		"port":          2222,
		"name":          "prod-web-01",
		"username":      "deploy",
		"group":         "Production",
		"tags":          []string{"web", "eu"},
		"comment":       "primary web",
		"identity":      "Deploy Key",
		"proxy_command": "cloudflared access ssh --hostname %h",
		"task":          "Bootstrap fleet",
	})
	if isErr {
		t.Fatalf("add_host failed: %s", host1Text)
	}
	var host1 domain.AgentHost
	if err := json.Unmarshal([]byte(host1Text), &host1); err != nil {
		t.Fatalf("unmarshal add_host: %v", err)
	}
	if host1.Auth != "key" || host1.Port != 2222 || host1.Username != "deploy" || host1.ProxyCommand != "cloudflared access ssh --hostname %h" {
		t.Fatalf("unexpected host1: %+v", host1)
	}
	if host1.Identity == nil || *host1.Identity != "Deploy Key" {
		t.Fatalf("expected identity Deploy Key, got %v", host1.Identity)
	}

	// 3. add_host with auth: none (Tailscale SSH) & password host
	host2Text, isErr := callTool(t, h.server, h.session, "add_host", map[string]any{
		"address": "100.64.0.2",
		"name":    "tailscale-box",
		"group":   "Internal",
		"tags":    []string{"tailscale"},
		"auth":    "none",
	})
	if isErr {
		t.Fatalf("add_host auth=none failed: %s", host2Text)
	}
	var host2 domain.AgentHost
	_ = json.Unmarshal([]byte(host2Text), &host2)
	if host2.Auth != "none" || host2.Username != "root" || host2.Port != 22 {
		t.Fatalf("unexpected host2: %+v", host2)
	}

	// Reject auth=none combined with password
	_, isErr = callTool(t, h.server, h.session, "add_host", map[string]any{
		"address":  "10.0.0.99",
		"auth":     "none",
		"password": "secret",
	})
	if !isErr {
		t.Fatalf("expected error when auth=none combined with password")
	}

	// 4. list_hosts filters (query, group, tag)
	listText, isErr := callTool(t, h.server, h.session, "list_hosts", map[string]any{"tag": "WEB"})
	if isErr {
		t.Fatalf("list_hosts failed: %s", listText)
	}
	var filtered []domain.AgentHost
	_ = json.Unmarshal([]byte(listText), &filtered)
	if len(filtered) != 1 || filtered[0].Name != "prod-web-01" {
		t.Fatalf("expected 1 host matching tag WEB, got %+v", filtered)
	}

	// 5. get_host & get_metrics
	host1ID := uuid.MustParse(host1.ID)
	h.metrics.data[host1ID] = &domain.ServerStatusInfo{
		CollectedAt: h.now,
		CPUCount:    4,
		Processor:   domain.ProcessorInfo{Summary: domain.CorePercentInfo{SumUsed: 23.45}},
		Memory:      domain.MemoryInfo{MemTotal: 8000, PhyUsed: 4000, SwapTotal: 1000, SwapFree: 800},
		System:      domain.SystemInfo{ReleaseName: "Ubuntu 24.04", Hostname: "prod-web-01", UptimeSec: 12345.6, Load1: 0.5, Load5: 0.4, Load15: 0.3},
		FileSystem:  domain.FileSystemInfo{Mounts: []domain.FileSystemMount{{MountPoint: "/", Size: "100G", Used: "40G", Percent: 40.0}}},
		Network: domain.NetworkInfo{Interfaces: []domain.NetworkInterface{
			{Device: "eth0", TxBytesPerSec: 1024, RxBytesPerSec: 2048, TxBytesTotal: 10000, RxBytesTotal: 20000},
			{Device: "docker0", TxBytesPerSec: 99999, RxBytesPerSec: 99999}, // virtual: excluded
		}},
	}
	getHostText, isErr := callTool(t, h.server, h.session, "get_host", map[string]any{"host": "prod-web-01"})
	if isErr {
		t.Fatalf("get_host failed: %s", getHostText)
	}
	var gotHost map[string]any
	_ = json.Unmarshal([]byte(getHostText), &gotHost)
	status := gotHost["status"].(map[string]any)
	if status["cpuPercent"].(float64) != 23.5 || status["networkUpBytesPerSecond"].(float64) != 1024 {
		t.Fatalf("unexpected host metrics: %v", status)
	}

	metricsText, isErr := callTool(t, h.server, h.session, "get_metrics", map[string]any{"hosts": []string{"prod-web-01", "tailscale-box"}})
	if isErr {
		t.Fatalf("get_metrics failed: %s", metricsText)
	}
	if len(h.metrics.prepared) != 1 || len(h.metrics.prepared[0]) != 2 {
		t.Fatalf("expected PrepareMetrics called with 2 hosts, got %v", h.metrics.prepared)
	}
	var metricsMap map[string]any
	_ = json.Unmarshal([]byte(metricsText), &metricsMap)
	if metricsMap["prod-web-01"] == nil || metricsMap["tailscale-box"] != nil {
		t.Fatalf("unexpected get_metrics map: %v", metricsMap)
	}

	// 6. export_ssh_config
	cfgText, isErr := callTool(t, h.server, h.session, "export_ssh_config", map[string]any{"hosts": []string{"prod-web-01", "tailscale-box"}})
	if isErr {
		t.Fatalf("export_ssh_config failed: %s", cfgText)
	}
	if !strings.Contains(cfgText, "Port 2222") || !strings.Contains(cfgText, "ProxyCommand cloudflared access ssh --hostname %h") || !strings.Contains(cfgText, "User root") {
		t.Fatalf("unexpected ssh_config:\n%s", cfgText)
	}

	// 7. update_host (change password -> creates private identity, then switch back to auth=none cleans it up)
	updText, isErr := callTool(t, h.server, h.session, "update_host", map[string]any{
		"host":     "tailscale-box",
		"password": "temp-password-xyz",
		"comment":  "updated comment",
	})
	if isErr {
		t.Fatalf("update_host failed: %s", updText)
	}
	var updatedHost domain.AgentHost
	_ = json.Unmarshal([]byte(updText), &updatedHost)
	if updatedHost.Auth != "password" || updatedHost.Comment != "updated comment" || updatedHost.Identity != nil {
		t.Fatalf("unexpected updatedHost: %+v", updatedHost)
	}
	// list_identities must NOT include private password identity, and must show usedBy for Deploy Key
	idsText, isErr := callTool(t, h.server, h.session, "list_identities", nil)
	if isErr {
		t.Fatalf("list_identities failed: %s", idsText)
	}
	var idList []AgentIdentity
	_ = json.Unmarshal([]byte(idsText), &idList)
	if len(idList) != 1 || idList[0].Name != "Deploy Key" || len(idList[0].UsedBy) != 1 || idList[0].UsedBy[0] != "prod-web-01" {
		t.Fatalf("unexpected list_identities: %+v", idList)
	}

	// 8. snippets CRUD + run_snippet + run_command
	snipText, isErr := callTool(t, h.server, h.session, "add_snippet", map[string]any{
		"name":    "check-disk",
		"code":    "df -h /",
		"group":   "Ops",
		"comment": "disk check",
	})
	if isErr {
		t.Fatalf("add_snippet failed: %s", snipText)
	}
	var sn AgentSnippet
	_ = json.Unmarshal([]byte(snipText), &sn)

	updSnipText, isErr := callTool(t, h.server, h.session, "update_snippet", map[string]any{
		"snippet": "check-disk",
		"code":    "df -Pk /",
	})
	if isErr {
		t.Fatalf("update_snippet failed: %s", updSnipText)
	}
	_ = json.Unmarshal([]byte(updSnipText), &sn)
	if sn.Code != "df -Pk /" {
		t.Fatalf("expected updated snippet code, got %q", sn.Code)
	}

	listSnipText, isErr := callTool(t, h.server, h.session, "list_snippets", map[string]any{"query": "disk"})
	if isErr || !strings.Contains(listSnipText, "df -Pk /") {
		t.Fatalf("list_snippets failed: %s", listSnipText)
	}

	runSnipText, isErr := callTool(t, h.server, h.session, "run_snippet", map[string]any{
		"targets": map[string]any{"all": true},
		"snippet": "check-disk",
		"task":    "Health check",
	})
	if isErr {
		t.Fatalf("run_snippet failed: %s", runSnipText)
	}
	var runResults []RunResult
	_ = json.Unmarshal([]byte(runSnipText), &runResults)
	if len(runResults) != 2 {
		t.Fatalf("expected 2 run results, got %d", len(runResults))
	}

	runCmdText, isErr := callTool(t, h.server, h.session, "run_command", map[string]any{
		"targets":     map[string]any{"group": "Production"},
		"command":     "systemctl status nginx",
		"sudo":        true,
		"timeout":     60,
		"concurrency": 4,
		"task":        "Health check",
	})
	if isErr {
		t.Fatalf("run_command failed: %s", runCmdText)
	}
	lastReq := h.runner.requests[len(h.runner.requests)-1]
	if !lastReq.Sudo || lastReq.Timeout != 60*time.Second || lastReq.Concurrency != 4 || lastReq.Command != "systemctl status nginx" {
		t.Fatalf("unexpected RunCommandRequest: %+v", lastReq)
	}

	// 9. port forwards CRUD + start/stop
	pfText, isErr := callTool(t, h.server, h.session, "add_port_forward", map[string]any{
		"host":        "prod-web-01",
		"direction":   "local",
		"bind_port":   5432,
		"target_host": "127.0.0.1",
		"target_port": 5432,
		"start":       true,
	})
	if isErr {
		t.Fatalf("add_port_forward failed: %s", pfText)
	}
	var pf AgentForward
	_ = json.Unmarshal([]byte(pfText), &pf)
	if !pf.Running || pf.Direction != "local" || pf.BindPort != 5432 {
		t.Fatalf("unexpected port forward: %+v", pf)
	}

	listPFText, isErr := callTool(t, h.server, h.session, "list_port_forwards", nil)
	if isErr || !strings.Contains(listPFText, pf.ID) {
		t.Fatalf("list_port_forwards failed: %s", listPFText)
	}

	stopPFText, isErr := callTool(t, h.server, h.session, "stop_port_forward", map[string]any{"forward": pf.ID})
	if isErr {
		t.Fatalf("stop_port_forward failed: %s", stopPFText)
	}
	_ = json.Unmarshal([]byte(stopPFText), &pf)
	if pf.Running {
		t.Fatalf("expected stopped port forward")
	}

	startPFText, isErr := callTool(t, h.server, h.session, "start_port_forward", map[string]any{"forward": pf.ID})
	if isErr {
		t.Fatalf("start_port_forward failed: %s", startPFText)
	}
	_ = json.Unmarshal([]byte(startPFText), &pf)
	if !pf.Running {
		t.Fatalf("expected running port forward")
	}

	// 10. log_activity & get_activity
	logText, isErr := callTool(t, h.server, h.session, "log_activity", map[string]any{
		"hosts":    []string{"prod-web-01"},
		"summary":  "Reloaded nginx manually",
		"details":  "Applied TLS cipher update",
		"commands": []string{"nginx -t", "systemctl reload nginx"},
		"task":     "Health check",
	})
	if isErr || !strings.Contains(logText, "recorded") {
		t.Fatalf("log_activity failed: %s", logText)
	}

	actText, isErr := callTool(t, h.server, h.session, "get_activity", map[string]any{
		"host":  "prod-web-01",
		"limit": 10,
	})
	if isErr {
		t.Fatalf("get_activity failed: %s", actText)
	}
	var acts []domain.AgentActivity
	if err := json.Unmarshal([]byte(actText), &acts); err != nil {
		t.Fatalf("unmarshal get_activity: %v", err)
	}
	// "Health check" grouped run_snippet + run_command + log_activity into 1 entry with 3 steps!
	foundHealth := false
	for _, a := range acts {
		if a.Task != nil && *a.Task == "Health check" {
			foundHealth = true
			if len(a.Steps) != 3 {
				t.Fatalf("expected 3 grouped steps in Health check task, got %d", len(a.Steps))
			}
		}
	}
	if !foundHealth {
		t.Fatalf("expected Health check grouped task in get_activity: %+v", acts)
	}

	// 11. removals: remove_port_forward, remove_snippet, remove_host, remove_identity
	if txt, errFlag := callTool(t, h.server, h.session, "remove_port_forward", map[string]any{"forward": pf.ID}); errFlag || !strings.Contains(txt, pf.ID) {
		t.Fatalf("remove_port_forward failed: %s", txt)
	}
	if txt, errFlag := callTool(t, h.server, h.session, "remove_snippet", map[string]any{"snippet": "check-disk"}); errFlag || !strings.Contains(txt, "check-disk") {
		t.Fatalf("remove_snippet failed: %s", txt)
	}
	if txt, errFlag := callTool(t, h.server, h.session, "remove_host", map[string]any{"host": "tailscale-box"}); errFlag || !strings.Contains(txt, "tailscale-box") {
		t.Fatalf("remove_host failed: %s", txt)
	}
	if txt, errFlag := callTool(t, h.server, h.session, "remove_identity", map[string]any{"identity": "Deploy Key"}); errFlag || !strings.Contains(txt, "Deploy Key") {
		t.Fatalf("remove_identity failed: %s", txt)
	}
}

func TestWrapCommandAndParseExitMarker(t *testing.T) {
	wrapped := WrapCommand("echo 'hi'; false", true)
	if !strings.HasPrefix(wrapped, `sudo -n sh -c 'echo '\''hi'\''; false'`) {
		t.Fatalf("unexpected wrapped command: %s", wrapped)
	}

	out, code := ParseExitMarker("hi\r\n\n__TAMIGO_EXIT__1\r\n")
	if code == nil || *code != 1 || out != "hi\n" {
		t.Fatalf("unexpected parse result: out=%q code=%v", out, code)
	}

	out2, code2 := ParseExitMarker("no marker here")
	if code2 != nil || out2 != "no marker here" {
		t.Fatalf("expected nil exit code without marker, got out=%q code=%v", out2, code2)
	}
}
