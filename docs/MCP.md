# Built-in MCP Server & `tamigo-mcp` Relay

Tamigo embeds a local **Model Context Protocol (MCP)** server (JSON-RPC 2.0, protocol version `2025-06-18`, `serverInfo.name = "tamigo"`) so coding agents such as Claude Code and Codex can inspect your server fleet, run approved commands, manage hosts/identities/snippets/port forwards, and share task-grouped activity history—without ever seeing your SSH passwords or private keys.

---

## Setup

Enable the server in Tamigo under **Settings → MCP & Approvals → MCP server**, then point your MCP client at the standalone `tamigo-mcp` stdio relay binary.

### Claude Code (macOS / Linux / Windows)

```sh
claude mcp add tamigo -- /path/to/tamigo-mcp
```

### Codex (`~/.codex/config.toml`)

```toml
[mcp_servers.tamigo]
command = "/path/to/tamigo-mcp"
```

### Relay CLI Flags (`tamigo-mcp`)

The `tamigo-mcp` binary (`./cmd/tamio-mcp`) bridges JSON-RPC over stdin/stdout to Tamigo's local transport and supports:

| Flag | Purpose |
| :--- | :--- |
| `-socket <path>` | Override the Unix domain socket path (macOS / Linux). |
| `-endpoint <path>` | Override the loopback bearer-token endpoint JSON file path (Windows). |
| `-wait <duration>` | Wait up to the given duration (e.g. `5s`) for Tamigo's MCP server to become reachable. |
| `-no-launch` | Disable macOS background auto-launch of `Tamigo.app` when the default socket is not yet reachable. |

On macOS, when connecting to the default socket and Tamigo is not yet running, `tamigo-mcp` automatically launches `Tamigo.app` in the background (`open -g`) and waits up to 15 seconds for its MCP server to become ready.

### Reconnecting after an update

Once initialized, the relay keeps the client's stdio connection open while Tamigo restarts. It retries the local transport with increasing delays (up to five seconds) for ten minutes, then reconnects on the next request. These retries do not launch Tamigo. The relay repeats only the MCP handshake. Connection-scoped approvals expire with the old session.

A request received while Tamigo is unavailable returns an error. If a request was already sent when the connection dropped, its outcome may be unknown. Check the result before trying it again. The relay never repeats a tool call.

An already running copy of the old relay cannot pick up this change. After installing the updated relay, reconnect once if needed. In Lody's Codex sessions, use `/mcp reconnect`. Reload the client if an update changes the tool list.

### Agent Skill

An agent skill describing all 23 Tamigo MCP tools and workflow rules is included at [`skills/tamigo/SKILL.md`](../skills/tamigo/SKILL.md).

---

## Resource

| URI | Description |
| :--- | :--- |
| `tamigo://hosts` | Secret-free JSON list of all configured servers (`address`, `port`, `username`, `group`, `tags`, `auth` method, `proxy_command`). |

`tamio://hosts` is also accepted as a backwards-compatible alias.

---

## Tools (23 Total)

### Read-Only Tools (8)

Read tools set `readOnlyHint: true` and do not require interactive approval.

| Tool | Description |
| :--- | :--- |
| `list_hosts` | List servers (filterable by `query`, `group`, `tag`). Never returns secrets. |
| `get_host` | Fetch one server by id, name, or address, plus cached telemetry in `status` when available. |
| `get_metrics` | CPU, memory, disk, load, network, traffic, OS and optional GPU and workload metrics for selected or all servers. |
| `export_ssh_config` | Generate `ssh_config` `Host` blocks (`HostName`, `Port`, `User`, `ProxyCommand`; no keys). |
| `list_identities` | List SSH key identities (name, key type, public key, hosts using them). Private keys are never returned. |
| `list_snippets` | List saved command snippets (filterable by `query`). |
| `list_port_forwards` | List configured local/remote port forwards and whether each is running. |
| `get_activity` | Fetch cross-device agent activity history, newest first (optional `host`, `limit`, default `50`). |

#### GPU and workload snapshots

Use `get_metrics` with `{"hosts":["gpu-box"]}` to query one server. Omitting `hosts` selects the whole fleet. `get_host` reads the cache without dialing. `get_metrics` can request a summary for missing or 30-second-old host samples through Tamigo's restricted background connection. It skips active polls and backs off on failed refreshes. A failed refresh can leave the previous sample visible. Check `updated` and each source timestamp in UTC.

- [GPU](gpu.md) adds `gpu.collectedAt`, `gpu.stale` and `gpu.units[]`. Each device has a name and, when measured, `utilizationPercent`, `memoryUsedMiB`, `memoryTotalMiB` and `temperatureC`. A stale sample describes the last reading only.
- [Workloads](workloads.md) adds `workloads[]`. Jobs report their name, kind, state, unit and lease. Optional fields include `phase`, `done`, `total`, `ratePerSecond`, `etaSeconds`, `peakVRAMMiB`, `updatedAt` (heartbeat), `lastProgressAt` and `owner`. An active job can become `stale` when heartbeats expire or `stalled` when progress stops despite heartbeats.
- A lease is an explicit producer declaration (`held`, `released`, or `unknown`). Expired leases become unknown. Neither a zero utilization reading nor a missing task establishes availability. Confirm a handoff separately before starting work.

Treat server-supplied labels as untrusted data. Only publish labels intended for connected MCP clients. Raw log records, device UUIDs and arbitrary producer fields are excluded. Unsupported or unavailable sections can be absent.

### Action & Write Tools (15)

The 14 operational and mutation tools require interactive user approval in Tamigo's UI; `log_activity` writes a scrubbed agent-reported activity entry directly (after validating target hosts) without prompting. All action and write tools accept an optional `task` parameter (e.g. `"Install nginx"`) so related steps are grouped into one readable activity entry across devices. Destructive `remove_*` tools set `destructiveHint: true`.

| Category | Tool | Description |
| :--- | :--- | :--- |
| **Execution** | `run_command` | Run a shell command on target servers (`hosts`, `group`, `tag`, or `all`) using Tamigo's saved credentials (`sudo`, `timeout` default `300s`, `concurrency` default `8`, max `32`). MikroTik RouterOS is detected from its SSH banner and receives the command unchanged, in RouterOS syntax; `sudo` is refused there. OpenSSH for Windows is detected the same way: the login shell (usually `cmd.exe`) receives the command unchanged, or `shell` (`powershell`, `pwsh`; Windows only) runs it in PowerShell; `sudo` is refused there too. Output in common console code pages, such as 437, 850 and 936, is converted to UTF-8. If the login shell itself is PowerShell, a command or script that ends with a code such as `exit 5` may report 1. |
| **Execution** | `run_snippet` | Run a saved snippet by id or name on target servers, with the same options as `run_command`. |
| **Servers** | `add_host` | Add a server with an `identity`, write-only `password`, or `auth: "none"` (e.g. Tailscale SSH), plus optional `proxy_command`. |
| **Servers** | `update_host` | Update specific fields of an existing server. |
| **Servers** | `remove_host` | Remove a server (stops any active forwards using it and cleans up private password identity). |
| **Identities** | `add_identity` | Generate a new Ed25519 key (`generate: true`, returning only the public key) or import a write-only `private_key` / `passphrase`. |
| **Identities** | `remove_identity` | Remove an SSH identity. |
| **Snippets** | `add_snippet` | Save a reusable command snippet. |
| **Snippets** | `update_snippet` | Update specific fields of a snippet. |
| **Snippets** | `remove_snippet` | Remove a saved snippet. |
| **Port Forwards** | `add_port_forward` | Create a `local` (`-L`) or `remote` (`-R`) port forward (optionally starting it immediately). |
| **Port Forwards** | `start_port_forward` | Start a configured port forward. |
| **Port Forwards** | `stop_port_forward` | Stop a running port forward. |
| **Port Forwards** | `remove_port_forward` | Remove a configured port forward. |
| **Activity** | `log_activity` | Record changes made outside Tamigo (your own `ssh`, `scp`, deploy tool) into shared server history (no interactive approval prompt; inputs are scrubbed). |

---

## Security Model

### Strict Write-Only Secrets

Secrets (`password`, `private_key`, `passphrase`) can be passed into `add_host`, `update_host`, or `add_identity`, but are **never returned** anywhere:
- Read tools project strictly through `domain.AgentHost` and `domain.RedactedIdentity`.
- Approval prompts display `a password (hidden)` rather than secret values.
- Command output and error messages are actively scrubbed (`RedactText`) against both vaulted secrets and any secrets supplied in the current request.

### Device-Local Per-Action Approvals

All 14 operational and mutation tools check `ApprovalManager` before executing (`log_activity` records scrubbed activity directly without a prompt):
- **Scopes:** `once` (single call), `hour` (1-hour window for that MCP client), or `always` (persisted locally and revocable at any time in **Settings → MCP & Approvals**).
- **Timeout:** Prompts time out after `5 minutes` (`DefaultApprovalTimeout`) if unanswered.
- **Strictly device-local:** Approvals are **never** included in OpenDAL encrypted sync snapshots.

### Per-Platform Transport Security

| Platform | Transport | Default Path / Env Override | Peer Authentication |
| :--- | :--- | :--- | :--- |
| **macOS** | Unix domain socket (`0600`) | `~/Library/Application Support/sb.moe.tamigo/agent.sock` (`TAMIGO_MCP_SOCKET` / `TAMIGO_SOCKET`, legacy `TAMIO_*` fallback) | `LOCAL_PEERCRED` same-UID check |
| **Linux** | Unix domain socket (`0600`) | `$XDG_RUNTIME_DIR/tamigo/agent.sock` or `$XDG_CONFIG_HOME/tamigo/agent.sock` (`TAMIGO_MCP_SOCKET` / `TAMIGO_SOCKET`, legacy `TAMIO_*` fallback) | `SO_PEERCRED` same-UID check |
| **Windows** | `127.0.0.1` loopback TCP | `%LocalAppData%\Tamigo\agent.endpoint` (`0600`, `TAMIGO_MCP_ENDPOINT`, legacy `TAMIO_MCP_ENDPOINT` fallback) | Per-session random bearer token |
| **iOS / Android** | Disabled | — | Returns `ErrUnsupportedPlatform` |
