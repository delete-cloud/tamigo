# Tamigo

Cross-platform native SSH client, live server monitor, dual-pane SFTP workspace, AI-agent MCP server, and end-to-end encrypted multi-backend backup workspace — built in **Go + [MyGo](https://mygo.run)** and powered by **[Apache OpenDAL](https://opendal.apache.org/)**.

Hosted in [`delete-cloud/tamio-mygo`](https://github.com/delete-cloud/tamio-mygo) (Go module `github.com/delete-cloud/tamio-mygo`), **Tamigo** is a cross-platform MyGo + Apache OpenDAL rewrite inspired by Tamio, with full compatibility for importing legacy macOS Tamio `v2` encrypted backups.

[中文说明 (Chinese Summary)](#中文简介与快速开始)

---

## Highlights

- **5 Native Platforms from One Go Codebase**: macOS (`Tamigo.app` / `tamigo-*.dmg`, Universal `arm64`/`amd64`), Windows (`Tamigo.exe` portable `.zip`, `amd64`), Linux (`.tar.gz`, `.deb`, `.rpm`, `amd64`), iOS (unsigned `tamigo-*.ipa` & Simulator `.app`), and Android (16 KB page-aligned `tamigo-*.apk` & `tamigo-*.aab`).
- **Apache OpenDAL E2EE Backup & Sync (`v3`)**: Replaces Apple-only 1 MB iCloud KVS with zero-race, client-side encrypted snapshots across **10 cloud/self-hosted storage backends** — plus one-click import from legacy macOS Tamio `v2` backups.
- **Built-in MCP Server (23 Tools + `tamigo-mcp` Relay)**: Lets Claude Code, Codex, and other MCP clients inspect fleets, run commands, manage hosts/identities/snippets/port forwards, and share task-grouped activity history — with **strict write-only secrets** and device-local per-action approvals (`once` / `1 hour` / `always`).
- **Full SSH Operations Stack**: Password, Ed25519/ECDSA/RSA keys, SSH Agent / 1Password Agent, `none` auth (Tailscale SSH), OpenSSH `ProxyCommand` & `~/.ssh/config` import, strict TOFU host-key verification, recursive dual-pane SFTP `TransferQueue`, local (`-L`) & remote (`-R`) SSH tunnels, and agentless Linux/macOS live metrics (`CPU`, `RAM`, `Disk`, `Network`, `TCP`, `NVIDIA GPU`, `Processes`, `Docker/Podman`).

---

## 5-Platform Support Matrix

| Platform | Packaging | Terminal | Local Vault Key Storage | OpenDAL Native Bridge | Built-in MCP Server |
|---|---|---|---|---|---|
| **macOS** (`13+`, Universal `arm64`/`amd64`) | `Tamigo.app` + `tamigo-*.dmg` + `tamigo-mcp` | Ghostty (`plugins/terminal`) | macOS Keychain (`mygo.Secrets`) | `libtamio_opendal.dylib` (`mygo/ffi`, `CGO=0`) | Unix domain socket (`0600`, `LOCAL_PEERCRED` UID check) |
| **Windows** (`amd64`) | Portable `.zip` (`Tamigo.exe`) + `tamigo-mcp.exe` | Ghostty (`plugins/terminal`) | Windows Credential Manager (`mygo.Secrets`) | `tamio_opendal.dll` (`mygo/ffi`, `CGO=0`) | `127.0.0.1` TCP + per-session `0600` bearer token |
| **Linux** (`amd64`, glibc >= 2.28) | `.tar.gz`, `.deb`, `.rpm`, `PKGBUILD` + `tamigo-mcp` | Ghostty (`plugins/terminal`) | Secret Service / `libsecret` (`mygo.Secrets`) | `libtamio_opendal.so` (`mygo/ffi`, `CGO=0`) | Unix domain socket (`0600`, `SO_PEERCRED` UID check) |
| **iOS** (`17+`, `arm64` + Simulator) | Unsigned `tamigo-*.ipa` + Simulator `.app` | Mobile terminal view | iOS Keychain + Face ID / Touch ID | `TamioOpenDAL.xcframework` (staticlib + Swift bridge) | Disabled (`ErrUnsupportedPlatform`) |
| **Android** (`API 26+`, `arm64-v8a`/`armeabi-v7a`/`x86_64`) | `tamigo-*.apk` + `tamigo-*.aab` (16 KB ELF aligned) | Mobile terminal view | Android Keystore (`mygo.Secrets`) | 16 KB aligned `libtamio_opendal.so` + Kotlin/JNI | Disabled (`ErrUnsupportedPlatform`) |

---

## Architecture Overview

```text
tamio-mygo/
├── cmd/
│   ├── tamio/                  # MyGo native cross-platform GUI entrypoint (packaged as Tamigo)
│   └── tamio-mcp/              # Cross-platform stdio <-> Tamigo MCP socket/token relay (built as tamigo-mcp)
├── internal/
│   ├── domain/                 # Canonical data models, secret-free AgentHost & RedactedIdentity
│   ├── crypto/                 # Local AES-256-GCM vault cipher, Sync v3 E2EE, legacy Tamio v2 decoder
│   ├── store/                  # Encrypted vault.enc (0600, atomic write, 1.5s debounce) + KeyStore
│   ├── backup/                 # ObjectStore contract, MemStore, LocalFSStore, 10-backend OpenDAL config builder
│   ├── syncengine/             # Deterministic per-item LWW + 180-day tombstones + v3 snapshot/head GC
│   ├── opendalnative/          # MyGo native bridge (Desktop purego FFI + Rust crate + iOS Swift XCFramework + Android JNI)
│   ├── ssh/                    # SSH client, strict TOFU known_hosts, Ed25519 keygen, ~/.ssh/config parser
│   ├── sftp/                   # Dual-pane SFTP client & 2-concurrent TransferQueue (upload/download/relay)
│   ├── tunnel/                 # Local (-L) & Remote (-R) SSH port forwarding manager
│   ├── monitor/                # Agentless compound SSH telemetry parsers (Linux, macOS, GPU, ps, Docker/Podman)
│   ├── mcp/                    # JSON-RPC 2.0 (2025-06-18) MCP server, 23 tools, approvals, task-grouped activity
│   ├── i18n/                   # English & Simplified Chinese (zh-CN) catalogs
│   └── ui/                     # MyGo native views & signal-backed AppState
└── scripts/
    ├── build-opendal.sh        # Build & stage Desktop cdylib into .mygo/native/<goos>-<goarch>/
    ├── build-opendal-ios.sh    # Build iOS device + simulator staticlibs into TamioOpenDAL.xcframework
    └── build-opendal-android.sh# Build 16 KB page-aligned Android jniLibs via cargo-ndk
```

---

## Apache OpenDAL E2EE Backup & Sync (`v3`)

### Supported Backends (10 Total)

| Tier | Scheme | Compatible Providers |
|---|---|---|
| **Tier 1 (Ready)** | `s3` | AWS S3, Cloudflare R2, Backblaze B2 S3, MinIO, Wasabi, DigitalOcean Spaces, RustFS |
| **Tier 1 (Ready)** | `webdav` | Nextcloud, ownCloud, 坚果云 (Jianguoyun), Synology DSM, OpenList / Alist |
| **Tier 1 (Ready)** | `fs` | Local folder, NAS/SMB mount, Syncthing folder, iCloud Drive folder |
| **Tier 1 (Ready)** | `sftp` | Any SSH/SFTP server (pure-Rust `russh`, no `/usr/bin/ssh` required) |
| **Tier 1 (Ready)** | `oss` | Alibaba Cloud OSS |
| **Tier 1 (Ready)** | `cos` | Tencent Cloud COS |
| **Tier 1 (Ready)** | `b2` | Backblaze B2 Native API |
| **Tier 2 (OAuth2)** | `gdrive`, `dropbox`, `onedrive` | Google Drive, Dropbox, OneDrive Personal (token/OAuth2 flow) |

### Encryption & Zero-Race Layout

All backup data is encrypted **client-side** before leaving the device; backend credentials are stored strictly in OS secure storage / encrypted `vault.enc` and never written into plaintext configs or logs.

```text
<root>/tamio-sync/v3/
├── repo.json                                  # KDF parameters (Argon2id t=3, m=32 MiB, p=2) + HKDF key-check verifier
├── snapshots/<unixms>_<device_id>_<ulid>.tbk  # Immutable write-once snapshot (zstd + HKDF per-snapshot AES-256-GCM)
└── heads/<device_id>.json                     # Single-writer device head pointer signed with HKDF HMAC-SHA256
```

- **Zero multi-writer races**: Snapshots are immutable write-once blobs, and each device updates only its own `heads/<device_id>.json`. This works reliably even on backends without atomic `rename` (S3/OSS/COS/B2) or with unreliable `If-Match` preconditions (WebDAV) or conflict-copy semantics (iCloud Drive / Google Drive).
- **Deterministic merge**: Per-item Last-Write-Wins (LWW) across `machines`, `identities`, `snippets`, `portForwards`, `knownHosts`, and `preferences` with monotonic timestamps, SHA-256 digest tie-breaking, **180-day tombstones**, 7 per-kind sync toggles, and 200-entry / 600-rune-tail `AgentActivity` reconciliation.
- **Safe Garbage Collection**: Retains the latest `N` snapshots per device (default `10`), enforces a 24-hour grace window, and **never deletes** any snapshot referenced by any active device head.
- **Legacy macOS Tamio `v2` Import**: Decodes Tamio v0.2.21 `SyncEnvelope v2` blobs (`PBKDF2-HMAC-SHA256` 600,000 rounds on NFC-normalized passphrases, raw DEFLATE RFC 1951, Apple 2001 epoch timestamps, AES-256-GCM AAD `sb.moe.tamio.sync.v1`) and merges them cleanly into your local vault and `v3` repository.

---

## Built-in MCP Server & `tamigo-mcp` Relay

Tamigo implements MCP JSON-RPC 2.0 (`2025-06-18`) with all **23 tools** and the `tamigo://hosts` resource (`tamio://hosts` is also accepted as a legacy alias):

- **Read tools**: `list_hosts`, `get_host`, `get_metrics`, `export_ssh_config`, `list_identities`, `list_snippets`, `list_port_forwards`, `get_activity`
- **Action & write tools (user-approved)**: `run_command`, `run_snippet`, `add_host`, `update_host`, `remove_host`, `add_identity`, `remove_identity`, `add_snippet`, `update_snippet`, `remove_snippet`, `add_port_forward`, `start_port_forward`, `stop_port_forward`, `remove_port_forward`, `log_activity`
- **Strict write-only secrets**: Passwords, private keys, and passphrases can be written via `add_host`/`update_host`/`add_identity`, but are **never returned** in tool responses, `tamigo://hosts`, approval prompts, activity logs, or error messages.

### Connecting Claude Code / Codex

```bash
# Claude Code (macOS / Linux / Windows)
claude mcp add tamigo -- /path/to/tamigo-mcp
```

```toml
# Codex (~/.codex/config.toml)
[mcp_servers.tamigo]
command = "/path/to/tamigo-mcp"
```

---

## Local Development, Build & Test

### Prerequisites

- **Go** `1.27.3+` (MyGo CLI runs automatically via `go tool mygo`)
- **Rust** (`stable` via `rustup`, with platform targets as needed)
- **iOS builds**: macOS + Xcode + `rustup target add aarch64-apple-ios aarch64-apple-ios-sim`
- **Android builds**: JDK 17 + Android SDK/NDK (`ndk;27.1.12297006`) + `cargo-ndk` + `rustup target add aarch64-linux-android armv7-linux-androideabi x86_64-linux-android`

### Build & Run Tests

```bash
# 1. Run Rust OpenDAL FFI crate tests
cargo test --manifest-path internal/opendalnative/desktopffi/rust/Cargo.toml

# 2. Build & stage host OpenDAL cdylib into .mygo/native/<goos>-<goarch>/
RUST_TOOLCHAIN=stable ./scripts/build-opendal.sh

# 3. Run full Go test suite with race detector & real OpenDAL FFI
TAMIO_OPENDAL_LIB="$PWD/.mygo/native/$(go env GOOS)-$(go env GOARCH)/$([ "$(go env GOOS)" = "darwin" ] && echo libtamio_opendal.dylib || echo libtamio_opendal.so)" \
  go test -race -count=1 ./...

# 4. Run static checks
go vet ./...
go tool mygo vet
```

### Package for Each Platform

```bash
# macOS Universal (.app + .dmg)
RUST_TOOLCHAIN=stable GOOS_TARGET=darwin GOARCH_TARGET=arm64 ./scripts/build-opendal.sh
RUST_TOOLCHAIN=stable GOOS_TARGET=darwin GOARCH_TARGET=amd64 ./scripts/build-opendal.sh
go tool mygo build -platform darwin/universal

# Linux x86_64 (.tar.gz + .deb + .rpm + PKGBUILD)
RUST_TOOLCHAIN=stable GOOS_TARGET=linux GOARCH_TARGET=amd64 ./scripts/build-opendal.sh
go tool mygo build -platform linux/amd64

# Windows x86_64 (MinGW-w64)
RUST_TOOLCHAIN=stable GOOS_TARGET=windows GOARCH_TARGET=amd64 RUST_TARGET=x86_64-pc-windows-gnu ./scripts/build-opendal.sh
go tool mygo build -platform windows/amd64 -skip-installer

# iOS (unsigned .ipa + Simulator .app)
RUST_TOOLCHAIN=stable ./scripts/build-opendal-ios.sh
go tool mygo build -platform ios
go tool mygo build -platform ios/simulator

# Android (16 KB aligned .apk + .aab)
RUST_TOOLCHAIN=stable ./scripts/build-opendal-android.sh
go tool mygo build -platform android/arm64

# Standalone MCP stdio relay binary
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o build/tamigo-mcp ./cmd/tamio-mcp
```

---

## 中文简介与快速开始

**Tamigo**（仓库 `delete-cloud/tamio-mygo`）是受 Tamio 启发、使用 **Go + MyGo** 原生跨平台框架重写的 SSH 客户端与 AI Agent 运维工作台，通过精简的 Rust **Apache OpenDAL 0.60** 桥接层提供端到端加密（E2EE）多后端备份与多端同步能力，原生支持 **macOS、Windows、Linux、iOS、Android** 五大平台。

### 核心特性

1. **五端原生体验**：桌面端内置 Ghostty GPU 终端（`plugins/terminal`）与本地 MCP 服务；移动端适配触控导航、生物识别锁与安全密钥库。
2. **Apache OpenDAL 端到端加密备份（v3）**：
   - 彻底突破 Apple iCloud KVS 的 1 MB 容量与生态限制。
   - 原生支持 **S3 / R2 / MinIO / WebDAV（坚果云、Nextcloud、群晖）/ 本地或 iCloud Drive 目录（`fs`）/ SFTP / 阿里云 OSS / 腾讯云 COS / Backblaze B2**，以及 OAuth2 云盘（Google Drive / Dropbox / OneDrive）。
   - 采用 **Argon2id + HKDF-SHA256 + zstd + AES-256-GCM** 客户端加密，写入不可变快照（`snapshots/`）+ 单设备独立头指针（`heads/<device_id>.json`），避免多设备并发写入冲突，并支持一键导入旧版 macOS Tamio `v2` 加密备份。
3. **内置 MCP 服务与 `tamigo-mcp` 跨平台中继**：完整提供 23 个运维工具，严格执行**凭据只写不读**安全不变量（密码、私钥、口令永不通过 MCP 返回或写入日志），每次写操作与命令执行均需设备本地用户授权（单次 / 1 小时 / 始终允许）。

### 本地快速验证

```bash
# 运行 Rust OpenDAL 测试并构建本机动态库
cargo test --manifest-path internal/opendalnative/desktopffi/rust/Cargo.toml
RUST_TOOLCHAIN=stable ./scripts/build-opendal.sh

# 运行完整 Go 竞态测试与 MyGo 静态检查
go test -race -count=1 ./...
go tool mygo vet

# 打包当前平台桌面应用
go tool mygo build
```

---

## License & Acknowledgments

Licensed under the [MIT License](LICENSE). See [NOTICE](NOTICE) for full third-party attributions, including:

- **Tamio / catussh / Rayon** (MIT License) — original macOS SSH workspace design and MCP specification
- **MyGo** (MIT License) — cross-platform native Go UI and mobile/desktop build toolchain
- **Apache OpenDAL** (Apache License 2.0) — unified multi-cloud storage access layer
- **Ghostty (`libghostty-vt`)** (MIT License) — desktop GPU terminal emulation
