# Architecture

Tamigo is built as a single **Go + [MyGo](https://mygo.run)** codebase targeting macOS, Windows, Linux, iOS, and Android, paired with a thin Rust bridge over **Apache OpenDAL 0.60** for multi-backend encrypted storage.

---

## Repository Layout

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
│   └── ui/                     # MyGo native views & signal-backed AppState (home, servers, files, terminal, settings, vault)
└── scripts/
    ├── build-opendal.sh        # Build & stage Desktop cdylib into .mygo/native/<goos>-<goarch>/
    ├── build-opendal-ios.sh    # Build iOS device + simulator staticlibs into TamioOpenDAL.xcframework
    └── build-opendal-android.sh# Build 16 KB page-aligned Android jniLibs via cargo-ndk
```

---

## OpenDAL Native Bridge (`internal/opendalnative`)

All cloud and self-hosted storage backends share a single minimal Rust crate ([`internal/opendalnative/desktopffi/rust/`](../internal/opendalnative/desktopffi/rust/)) compiled with `opendal 0.60` + `rustls` (`aws-lc-rs` provider shared with `russh` + `webpki-roots`), keeping zero OpenSSL runtime dependencies.

| Target | Artifact | Go ↔ Native Binding |
| :--- | :--- | :--- |
| **macOS** (`arm64` / `amd64`) | `libtamio_opendal.dylib` | `mygo/ffi` (`purego`, `CGO_ENABLED=0`) |
| **Windows** (`amd64`) | `tamio_opendal.dll` | `mygo/ffi` (`purego`, `CGO_ENABLED=0`) |
| **Linux** (`amd64`, glibc >= 2.28) | `libtamio_opendal.so` | `mygo/ffi` (`purego`, `CGO_ENABLED=0`) |
| **iOS** (`17+`, device + Simulator) | `TamioOpenDAL.xcframework` | Rust `staticlib` + Swift native bridge |
| **Android** (`API 26+`, `arm64-v8a` / `armeabi-v7a` / `x86_64`) | `libtamio_opendal.so` (16 KB ELF page-aligned) | Kotlin / JNI bridge (`cargo-ndk`) |

---

## Terminal Abstraction (`internal/ui/terminal`)

- **Desktop (macOS, Windows, Linux):** Embeds **Ghostty** (`libghostty-vt`) via `github.com/egoist/mygo/plugins/terminal` for hardware-accelerated terminal rendering, full VT fidelity, and native copy/paste.
- **Mobile (iOS, Android):** Uses a touch-optimized offline mobile terminal view with quick-action accessory keys (Ctrl, Esc, Tab, arrows) tailored for phones and tablets.

---

## SSH, SFTP, Tunnels & Agentless Monitoring

- **SSH (`internal/ssh`):** Supports passwords, Ed25519/ECDSA/RSA keys, SSH Agent / 1Password Agent, `none` auth (Tailscale SSH), OpenSSH `ProxyCommand`, `~/.ssh/config` import, and strict Trust-On-First-Use (TOFU) host-key verification.
- **SFTP (`internal/sftp`):** Dual-pane remote/local file browser backed by a 2-concurrent `TransferQueue` supporting recursive uploads, downloads, and server-to-server relay transfers.
- **Tunnels (`internal/tunnel`):** Manages local (`-L`) and remote (`-R`) SSH port forwards with live start/stop state.
- **Monitoring (`internal/monitor`):** Collects Linux and macOS telemetry over existing SSH connections with no remote agent to install—parsing CPU breakdown, RAM/swap, disk usage, network throughput, TCP state, NVIDIA GPU utilization, process lists, and Docker/Podman containers.

---

## Local Vault & Security Boundaries

1. **Encrypted-at-rest vault (`internal/store` & `internal/crypto/vault.go`):**
   - Persisted to `vault.enc` with `0600` permissions, atomic write-and-rename, and a 1.5-second write debounce.
   - Encrypted with **AES-256-GCM** framed as `"TMV1" || 12B nonce || ciphertext || 16B tag` using explicit AAD `"tamio.vault.v1"`.
2. **OS Keystore protection:**
   - The 32-byte vault master key is generated randomly and stored in platform secure storage via `mygo.Secrets`: macOS Keychain, Windows Credential Manager, Linux Secret Service (`libsecret`), iOS Keychain (with Face ID / Touch ID), and Android Keystore.
3. **Secret isolation for MCP & Sync:**
   - MCP read surfaces only ever construct `domain.AgentHost` and `domain.RedactedIdentity`, making secret leakage structurally impossible on read paths.
   - OpenDAL sync encrypts the full payload client-side before upload; backend credentials remain local and are never serialized into snapshots or logs.
