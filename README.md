<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/logo-light.svg">
    <img src="docs/assets/logo-light.svg" width="420" alt="Tamigo">
  </picture>
</p>

<p align="center">A native SSH workspace for macOS, Windows, Linux, iOS, and Android—with live server monitoring, SFTP, encrypted OpenDAL sync, and a built-in MCP server.</p>

<p align="center">
  <a href="https://github.com/delete-cloud/tamigo/actions/workflows/ci.yml"><img alt="CI on main" src="https://github.com/delete-cloud/tamigo/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  <a href="#platforms"><img alt="macOS | Windows | Linux | iOS | Android" src="https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20iOS%20%7C%20Android-52617a"></a>
  <a href="#encrypted-sync-with-apache-opendal"><img alt="Apache OpenDAL" src="https://img.shields.io/badge/storage-Apache%20OpenDAL-5b58e6"></a>
  <a href="LICENSE"><img alt="License: MITNC-1.0" src="https://img.shields.io/badge/license-MITNC--1.0-c93c37"></a>
</p>

<p align="center"><a href="#quick-start">Quick Start</a> · <a href="#platforms">Platforms</a> · <a href="#encrypted-sync-with-apache-opendal">OpenDAL Sync</a> · <a href="#built-in-mcp-server">MCP Server</a> · <a href="#docs">Docs</a> · <a href="README.zh-CN.md">简体中文</a></p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/preview-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/preview-light.png">
    <img src="docs/assets/preview-light.png" width="860" alt="Tamigo desktop workspace showing live fleet cards (CPU, memory, disk, traffic) and a detailed server inspector in light and dark mode.">
  </picture><br>
  <em>Fleet overview and live agentless inspector across desktop dark and light themes.</em>
</p>

## Why Tamigo?

- **One native app across every device.** Built in Go + [MyGo](https://mygo.run) with a GPU-accelerated Ghostty terminal on desktop and a touch-first mobile workspace on iOS and Android.
- **Full SSH operations without extra agents.** Connect with keys, passwords, SSH/1Password Agent, Tailscale SSH (`none` auth), or `ProxyCommand`; inspect live CPU, RAM, disk, network, NVIDIA GPU, processes, and Docker/Podman containers over plain SSH; transfer files in a dual-pane SFTP queue or open `-L`/`-R` tunnels.
- **Follow training and evaluation.** View [NVIDIA GPU telemetry](docs/gpu.md) and opt in to [read-only Workloads](docs/workloads.md) for progress, speed and ETA. WSL uses cached GPU data unless live queries are explicitly enabled.
- **Bring your own cloud, encrypted end to end.** Powered by [Apache OpenDAL](https://opendal.apache.org/), Tamigo syncs encrypted snapshots across 10 storage backends—S3/R2, WebDAV, SFTP, OSS, COS, B2, local/iCloud Drive folders, and OAuth2 drives—and imports legacy macOS Tamio `v2` backups.
- **Let coding agents help without handing over your keys.** The built-in MCP server exposes 23 tools with device-local approval prompts and strict write-only credentials: agents never see your passwords or private keys.

## Quick Start

### 1. Get Tamigo

Download the latest release for your platform from [GitHub Releases](https://github.com/delete-cloud/tamigo/releases) (`tamigo-*-macos-arm64.dmg`, `tamigo-*-macos-x64.dmg`, `tamigo-*-windows-amd64.zip`, `tamigo-*-linux-amd64.tar.gz`, `tamigo_*_amd64.deb`, `tamigo-*-1.x86_64.rpm`, `tamigo-*-ios-unsigned.ipa`, `tamigo-*-android-arm64.apk`, or `tamigo-*-android.aab`) or [GitHub Actions artifacts](https://github.com/delete-cloud/tamigo/actions/workflows/ci.yml) (`tamigo-macos-arm64`, `tamigo-macos-x64`, `tamigo-windows-amd64`, `tamigo-linux-amd64`, `tamigo-ios`, or `tamigo-android-arm64`), or build locally from source.

> **macOS note:** Release DMGs are currently ad-hoc signed and unnotarized. If macOS Gatekeeper blocks first launch, run `xattr -cr /Applications/Tamigo.app` after dragging Tamigo to `/Applications`.

<details><summary>Build from source (macOS, Linux, Windows, iOS, Android)</summary>

Requires **Go 1.27.3+** (runs MyGo automatically via `go tool mygo`) and **Rust stable**. Desktop `mygo build` compiles `libtamio_opendal` automatically via `mygo-plugin.json`.

```sh
# macOS Apple Silicon (.app + .dmg)
go tool mygo build -platform darwin/arm64

# macOS Intel (.app + .dmg)
go tool mygo build -platform darwin/amd64

# Linux x86_64 (.tar.gz + .deb + .rpm + PKGBUILD; install zig + cargo-zigbuild for glibc >= 2.28)
go tool mygo build -platform linux/amd64

# Windows x86_64 (portable .zip)
go tool mygo build -platform windows/amd64 -skip-installer

# iOS (unsigned .ipa + Simulator .app)
./scripts/build-opendal-ios.sh
go tool mygo build -platform ios
go tool mygo build -platform ios/simulator

# Android (16 KB ELF-aligned arm64 .apk, or omit /arm64 for multi-ABI .aab)
ANDROID_ABIS=arm64-v8a ./scripts/build-opendal-android.sh
go tool mygo build -platform android/arm64

# Standalone MCP stdio relay binary
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o build/tamigo-mcp ./cmd/tamio-mcp
```

See the **[development guide](docs/DEVELOPMENT.md)** for iOS Xcode and Android NDK prerequisites.

</details>

### 2. Add servers & turn on OpenDAL sync

Import existing entries from `~/.ssh/config` or click **+ New Server** to connect with SSH keys, passwords, SSH Agent, or Tailscale SSH. To sync across devices, open **Settings → OpenDAL Backup**, pick any of the 10 backends, and set a sync passphrase.

### 3. Connect a coding agent *(optional)*

Enable **Settings → MCP & Approvals → MCP server** on desktop, then register the `tamigo-mcp` relay with Claude Code or Codex (see [Built-in MCP Server](#built-in-mcp-server)).

## Platforms

| Platform | Artifact | Terminal | Secret Storage |
| :--- | :--- | :--- | :--- |
| **macOS** `13+` (`arm64` / `x64`) | Ad-hoc signed `tamigo-*-macos-arm64.dmg`, `tamigo-*-macos-x64.dmg`, `tamigo-mcp` | Ghostty (`plugins/terminal`) | macOS Keychain |
| **Windows** (`amd64`) | Portable `.zip` (`Tamigo.exe`, static CRT), `tamigo-mcp.exe` | Ghostty (`plugins/terminal`) | Windows Credential Manager |
| **Linux** (`amd64`, glibc `>= 2.28`) | `.tar.gz`, `.deb`, `.rpm`, `tamigo-mcp` (`PKGBUILD` via local build) | Ghostty (`plugins/terminal`) | Secret Service (`libsecret`) |
| **iOS** `17+` (`arm64` + Simulator) | Unsigned `tamigo-*-ios-unsigned.ipa`, Simulator `.app` | Mobile terminal view | iOS Keychain + Face ID / Touch ID |
| **Android** `API 26+` (`arm64-v8a` / `armeabi-v7a` / `x86_64`) | `tamigo-*-android-arm64.apk`, multi-ABI `tamigo-*-android.aab` (16 KB aligned) | Mobile terminal view | Android Keystore |

<details><summary>More screenshots: Mobile workspace & OpenDAL Backup settings</summary>

<p align="center">
  <img src="docs/assets/settings-backup-dark.png" width="760" alt="Tamigo OpenDAL Backup settings showing per-kind sync toggles and Cloudflare R2 S3 and Nextcloud WebDAV storage profiles."><br>
  <em>Per-kind sync toggles and multi-backend OpenDAL profiles (Cloudflare R2 S3 + Nextcloud WebDAV).</em>
</p>

<p align="center">
  <img src="docs/assets/mobile-home-dark.png" width="320" alt="Tamigo mobile home view displaying live server cards with CPU, memory, disk, and network telemetry."><br>
  <em>Native mobile fleet view on iOS and Android.</em>
</p>

</details>

## Encrypted Sync with Apache OpenDAL

```mermaid
flowchart LR
    A["Local vault.enc"] -->|"Argon2id + zstd + AES-256-GCM"| B["Immutable snapshot (.tbk)"]
    B -->|"Write once"| C["OpenDAL Backend (10 drivers)"]
    B -->|"HMAC-signed pointer"| D["heads/{device_id}.json"]
    C -->|"LWW + 180d tombstones"| E["Other devices"]
    D --> E
    linkStyle default stroke:#8189a4,stroke-width:1.5px
```

- **10 storage backends out of the box.** Tier 1 ready: `s3` (AWS S3, Cloudflare R2, B2 S3, MinIO, Wasabi, Spaces, RustFS), `webdav` (Nextcloud, ownCloud, Jianguoyun, Synology, OpenList), `fs` (local, NAS/SMB, Syncthing, iCloud Drive), `sftp` (pure-Rust `russh`), `oss`, `cos`, and `b2`. Tier 2 OAuth2: `gdrive`, `dropbox`, and `onedrive`.
- **Zero-race `v3` repository layout.** Each device writes immutable snapshots to `snapshots/` and updates only its own `heads/<device_id>.json`, avoiding races even on backends without atomic rename or reliable ETags.
- **Legacy Tamio `v2` import.** Decrypts macOS Tamio `v0.2.21` iCloud KVS backups (`PBKDF2-HMAC-SHA256`, raw DEFLATE, AES-256-GCM) and merges them cleanly into your `v3` vault.

**[Read the Backup & Sync guide →](docs/BACKUP.md)** for KDF parameters, snapshot framing, LWW conflict resolution, and safe GC rules.

## Built-in MCP Server

Tamigo implements **MCP JSON-RPC 2.0 (`2025-06-18`)** with **23 tools** (8 read-only + 15 approved action/write tools) and the `tamigo://hosts` resource (`tamio://hosts` alias supported). Agents inspect fleets, run commands or snippets, manage servers/keys/forwards, and share task-grouped history across your devices.

```sh
# Claude Code (macOS / Linux / Windows)
claude mcp add tamigo -- /path/to/tamigo-mcp
```

```toml
# Codex (~/.codex/config.toml)
[mcp_servers.tamigo]
command = "/path/to/tamigo-mcp"
```

**[Read the MCP reference →](docs/MCP.md)** for the full 23-tool catalog, approval scopes (`once` / `1 hour` / `always`), and OS transport security.

## Privacy & Security

- **Encrypted local vault.** Data rests in `vault.enc` (`0600`, atomic write, AES-256-GCM) with a 32-byte master key stored in your OS Keystore (`mygo.Secrets`).
- **Client-side E2EE sync.** Snapshots are encrypted with Argon2id + HKDF per-snapshot AES-256-GCM before upload; storage credentials never leave your device's vault.
- **Strict write-only MCP secrets.** Passwords, private keys, and passphrases can be written through MCP tools, but are never returned in responses, resources, approval prompts, activity logs, or error output.
- **Strict TOFU SSH verification.** Host keys are verified on every connection and synced alongside your encrypted vault when enabled.

## Docs

| Guide | Use it to |
| :--- | :--- |
| [Backup & Sync](docs/BACKUP.md) | Configure OpenDAL backends, review `v3` crypto/GC, or import legacy Tamio `v2` backups. |
| [MCP Server](docs/MCP.md) | Browse all 23 MCP tools, `tamigo-mcp` flags, approvals, and transport security. |
| [Development](docs/DEVELOPMENT.md) | Set up toolchains, run Rust + Go race tests, and package all 5 platforms. |
| [Architecture](docs/ARCHITECTURE.md) | Explore the package layout, OpenDAL native bridges (FFI/XCFramework/JNI), and vault design. |
| [简体中文 README](README.zh-CN.md) | Read this overview in Simplified Chinese. |

## Development

```sh
cargo test --manifest-path internal/opendalnative/desktopffi/rust/Cargo.toml
./scripts/build-opendal.sh
go test -race -count=1 ./... && go vet ./... && go tool mygo vet
```

## License & Acknowledgments

Licensed under the [MIT + NO CLAUDE License (MITNC-1.0)](LICENSE). Inspired by **Tamio / catussh / Rayon**, built with **[MyGo](https://mygo.run)**, **[Apache OpenDAL](https://opendal.apache.org/)**, and **Ghostty (`libghostty-vt`)**. See [NOTICE](NOTICE) for full third-party attributions.
