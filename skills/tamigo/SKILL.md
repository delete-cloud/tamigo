---
name: tamigo
description: Work on the user's SSH servers through Tamigo's MCP server — list hosts and their live load, run commands on one or many servers (the user approves, Tamigo signs in with its own saved keys), add or change servers, SSH keys, snippets and port forwards, and keep each server's agent activity log. Use whenever a task touches the user's servers, fleets, deploys, updates, or "my hosts".
---

# Tamigo

Tamigo is the user's cross-platform SSH workspace. Its MCP server (`tamigo`) knows every
server the user saved: address, port, user, group, tags, how it signs in, any
proxy command it connects through, and its live CPU, memory, disk, load and
traffic.

## Set up (once)

Tamigo must have **Settings › MCP & Approvals › MCP server** on (it is by default).
On macOS, `tamigo-mcp` automatically launches `Tamigo.app` in the background if it is not already running.

- Claude Code: `claude mcp add tamigo -- ~/.local/bin/tamigo-mcp`
- Codex (`~/.codex/config.toml`):
  ```toml
  [mcp_servers.tamigo]
  command = "/Users/<you>/.local/bin/tamigo-mcp"
  ```
- Any other MCP client: a stdio server whose command is `tamigo-mcp` (e.g. `~/.local/bin/tamigo-mcp`).

## Rules

1. **Read the server's history first.** Before working on a server, call
   `get_activity` with its name: earlier agents, on any of the user's devices, may
   have changed it.
2. **Run through Tamigo.** Prefer `run_command` (or `run_snippet`) over your own
   `ssh`: Tamigo signs in with its saved key or password, checks the host key,
   asks the user, records the run in the server's activity, and returns each
   server's exit code and output. Target many servers at once with
   `{"targets": {"group": "Production"}}`, `{"tag": "web"}` or `{"all": true}`.
3. **Name the task.** Give every call that changes something a `task`: a short
   name for the goal it serves, such as `"Install nginx"`. Use the same `task`
   for every step toward that goal (adding the repository, `apt update`, the
   install, its config): Tamigo keeps them as one entry in the server's history,
   titled with the task, with each step and its result under it. The next agent
   then sees what was done, not a list of commands.
4. **Report what you do by other means.** If you change a server with your own
   ssh, scp, rsync or a deploy tool, call `log_activity` for it right after,
   with a one-line `summary`, what changed in `details`, and the `commands` you
   ran, and the same `task`. Never put secrets in it.
5. **Secrets only go in.** Tamigo never returns passwords, private keys or
   passphrases. To give a server a key, call `add_identity` with
   `generate: true`; it returns the public key — install it in the server's
   `~/.ssh/authorized_keys` (for example with `run_command` on a server you can
   already reach), then `update_host` with `identity`. A server that trusts
   the connection itself, as Tailscale SSH does, needs neither: `update_host`
   with `"auth": "none"`.
6. **Every change is approved by the user.** `run_*`, `add_*`, `update_*`,
   `remove_*`, `start_*`/`stop_*` wait for them. Say what you are about to do
   and why before calling one; if they decline, ask rather than retry.
7. Use `sudo: true` for root commands: it runs `sudo -n`, which fails instead of
   waiting for a password; say so if a server needs one.
8. MikroTik RouterOS has no shell: write its commands in RouterOS syntax
   (`/ip/address/print`), without `sudo` or shell pipes, and run it separately
   from Linux servers. Read the output too: a bare `get` of a missing item
   prints an error but exits 0.
9. Windows servers run the command in their login shell, usually `cmd.exe`: use
   its syntax (`dir`, `&&`, `%VAR%`). For PowerShell set `"shell": "powershell"`
   (or `"pwsh"`, if installed) and write the script plainly, without wrapping
   or escaping it; about 5500 bytes fit. No `sudo`. Run these separately from
   Linux servers.

## Tools

| Tool | What it does |
|---|---|
| `list_hosts` | Servers (filter by `query`, `group`, `tag`); `auth` is `key`, `agent` (a key the user's SSH agent holds, such as 1Password; it may ask the user to approve), `password`, `none` (signs in with neither) or `missing` (Tamigo has nothing to sign in with) |
| `get_host` | One server, with live status |
| `get_metrics` | Live CPU, memory, disk, load, network, traffic, OS |
| `export_ssh_config` | `Host` blocks, no keys |
| `run_command` / `run_snippet` | Run on servers; exit code and output per server |
| `add_host` / `update_host` / `remove_host` | Manage servers (`password` is write-only; `"auth": "none"` signs in with no password or key; `proxy_command` sets an `ssh_config` `ProxyCommand`) |
| `list_identities` / `add_identity` / `remove_identity` | SSH keys; public keys only |
| `list_snippets` / `add_snippet` / `update_snippet` / `remove_snippet` | Saved commands |
| `list_port_forwards` / `add_port_forward` / `start_port_forward` / `stop_port_forward` / `remove_port_forward` | Tunnels through a server |
| `get_activity` | What agents did on a server, newest first, across synced devices; a task's steps are under it |
| `log_activity` | Record what you did on servers by other means |

## Resource

- `tamigo://hosts` — secret-free JSON list of all configured servers (`tamio://hosts` is also accepted as an alias).

## Example: update every production server

1. `get_activity {"host": "…"}` for a few of them, to see recent changes.
2. `run_command {"targets": {"group": "Production"}, "command": "apt-get update && apt-get -y upgrade", "sudo": true, "timeout": 900, "task": "Upgrade packages"}`
3. For servers where `/var/run/reboot-required` exists:
   `run_command {"targets": {"hosts": [...]}, "command": "test -f /var/run/reboot-required && echo REBOOT", "task": "Upgrade packages"}`,
   then ask the user before rebooting.

## Example: add a server behind Cloudflare Access or another ProxyCommand

Give `add_host` or `update_host` a `proxy_command` with `%h` for the server's
`address` and `%p` for its `port`, the same as `ProxyCommand` in `~/.ssh/config`:

- Cloudflare Access tunnel:
  `add_host {"name": "edge-01", "address": "ssh.example.com", "username": "root", "group": "Cloudflare", "identity": "<key id or name>", "proxy_command": "cloudflared access ssh --hostname %h"}`
- Connect directly again:
  `update_host {"host": "edge-01", "proxy_command": ""}`
