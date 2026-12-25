<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/logo-light.svg">
    <img src="docs/assets/logo-light.svg" width="420" alt="Tamigo">
  </picture>
</p>

<p align="center">面向 macOS、Windows、Linux、iOS 与 Android 的原生跨平台 SSH 工作台——集成实时监控、双栏 SFTP、Apache OpenDAL 端到端加密同步与内置 MCP 服务。</p>

<p align="center">
  <a href="https://github.com/delete-cloud/tamigo/actions/workflows/ci.yml"><img alt="CI on main" src="https://github.com/delete-cloud/tamigo/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  <a href="#支持平台"><img alt="macOS | Windows | Linux | iOS | Android" src="https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20iOS%20%7C%20Android-52617a"></a>
  <a href="#opendal-加密同步"><img alt="Apache OpenDAL" src="https://img.shields.io/badge/storage-Apache%20OpenDAL-5b58e6"></a>
  <a href="LICENSE"><img alt="License: MITNC-1.0" src="https://img.shields.io/badge/license-MITNC--1.0-c93c37"></a>
</p>

<p align="center"><a href="README.md">English</a> · <strong>简体中文</strong> ｜ <a href="#快速开始">快速开始</a> · <a href="#支持平台">支持平台</a> · <a href="#opendal-加密同步">OpenDAL 同步</a> · <a href="#内置-mcp-服务">MCP 服务</a> · <a href="#文档">文档</a></p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/preview-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/preview-light.png">
    <img src="docs/assets/preview-light.png" width="860" alt="Tamigo 桌面端主界面，展示多台服务器的实时 CPU、内存、磁盘、网络状态与详细监控面板。">
  </picture><br>
  <em>桌面端服务器集群总览与无代理实时监控面板（支持深色与浅色主题）。</em>
</p>

## 为什么选择 Tamigo？

- **一套 Go 代码，五端原生体验。** 基于 Go 与 [MyGo](https://mygo.run) 原生框架构建：桌面端内置 GPU 加速的 Ghostty 终端，移动端适配 iOS 与 Android 触控交互与生物识别解锁。
- **开箱即用的完整 SSH 运维栈。** 支持密码、Ed25519/ECDSA/RSA 密钥、SSH Agent / 1Password Agent、Tailscale SSH（`none` 认证）及 `ProxyCommand`；无需安装远端探针即可采集 CPU、内存、磁盘、流量、NVIDIA GPU、进程与 Docker/Podman 容器指标，并内置双栏 SFTP 传输队列与 `-L`/`-R` 端口转发。
- **跟踪训练与评测。** 查看 [NVIDIA GPU 监控](docs/gpu.md)，可选开启只读 [Workloads 任务监控](docs/workloads.md) 查看进度、速度和预计剩余时间。WSL 默认仅读取 GPU 缓存，实时查询需显式开启。
- **自带云存储，端到端加密同步。** 通过 [Apache OpenDAL](https://opendal.apache.org/) 原生接入 10 种对象存储与网盘（S3/R2、WebDAV/坚果云/Nextcloud、SFTP、阿里云 OSS、腾讯云 COS、Backblaze B2、本地/iCloud Drive 目录及 OAuth2 云盘），彻底突破 iCloud KVS 1 MB 限制，并支持一键导入旧版 macOS Tamio `v2` 加密备份。
- **让 AI Agent 安全协同，绝不交出密钥。** 内置 MCP 服务提供 23 个工具与设备本地弹窗审批（单次 / 1 小时 / 始终允许），严格执行**凭据只写不读**不变量——Agent 永远无法读出你的密码或私钥。

## 快速开始

### 1. 获取 Tamigo

前往 [GitHub Releases](https://github.com/delete-cloud/tamigo/releases) 下载正式版安装包（`tamigo-*-macos-arm64.dmg`、`tamigo-*-macos-x64.dmg`、`tamigo-*-windows-amd64.zip`、`tamigo-*-linux-amd64.tar.gz`、`tamigo_*_amd64.deb`、`tamigo-*-1.x86_64.rpm`、`tamigo-*-ios-unsigned.ipa`、`tamigo-*-android-arm64.apk`、`tamigo-*-android.aab`）或 [GitHub Actions 构建产物](https://github.com/delete-cloud/tamigo/actions/workflows/ci.yml)（`tamigo-macos-arm64`、`tamigo-macos-x64`、`tamigo-windows-amd64`、`tamigo-linux-amd64`、`tamigo-ios`、`tamigo-android-arm64`），也可按下方步骤从源码构建。

> **macOS 提示：** 当前发布的 DMG 为 ad-hoc 自签名且未经过 Apple 公证；若首次打开被 Gatekeeper 拦截，将应用拖入 `/Applications` 后执行 `xattr -cr /Applications/Tamigo.app` 即可。

<details><summary>从源码构建（macOS / Linux / Windows / iOS / Android）</summary>

环境要求：**Go 1.27.3+**（通过 `go tool mygo` 自动调用 MyGo CLI）与 **Rust stable**。桌面端 `mygo build` 会自动通过 `mygo-plugin.json` 编译 `libtamio_opendal`。

```sh
# macOS Apple Silicon（.app + .dmg）
go tool mygo build -platform darwin/arm64

# macOS Intel（.app + .dmg）
go tool mygo build -platform darwin/amd64

# Linux x86_64（.tar.gz + .deb + .rpm + PKGBUILD；安装 zig 与 cargo-zigbuild 可兼容 glibc >= 2.28）
go tool mygo build -platform linux/amd64

# Windows x86_64（便携 .zip）
go tool mygo build -platform windows/amd64 -skip-installer

# iOS（未签名 .ipa + 模拟器 .app）
./scripts/build-opendal-ios.sh
go tool mygo build -platform ios
go tool mygo build -platform ios/simulator

# Android（16 KB 页对齐 arm64 .apk；去掉 /arm64 可构建全三 ABI 的 .aab）
ANDROID_ABIS=arm64-v8a ./scripts/build-opendal-android.sh
go tool mygo build -platform android/arm64

# 独立 MCP stdio 中继程序
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o build/tamigo-mcp ./cmd/tamio-mcp
```

完整工具链与移动端 SDK 配置请见 **[开发与打包指南](docs/DEVELOPMENT.md)**。

</details>

### 2. 添加服务器并开启 OpenDAL 同步

可直接导入 `~/.ssh/config`，或点击 **+ New Server** 添加主机。进入 **Settings → OpenDAL Backup** 选择任意存储后端并设置同步口令，即可在多设备间自动端到端加密同步。

### 3. 接入 AI 编程助手*（可选）*

在桌面端开启 **Settings → MCP & Approvals → MCP server**，再将 `tamigo-mcp` 注册到 Claude Code 或 Codex（详见 [内置 MCP 服务](#内置-mcp-服务)）。

## 支持平台

| 平台 | 分发产物 | 终端引擎 | 本地密钥库 |
| :--- | :--- | :--- | :--- |
| **macOS** `13+`（`arm64` / `x64`） | 自签名 `tamigo-*-macos-arm64.dmg`、`tamigo-*-macos-x64.dmg`、`tamigo-mcp` | Ghostty（`plugins/terminal`） | macOS 钥匙串 |
| **Windows**（`amd64`） | 便携 `.zip`（`Tamigo.exe`，静态链接 CRT）、`tamigo-mcp.exe` | Ghostty（`plugins/terminal`） | Windows 凭据管理器 |
| **Linux**（`amd64`，glibc `>= 2.28`） | `.tar.gz`、`.deb`、`.rpm`、`tamigo-mcp`（本地构建另生成 `PKGBUILD`） | Ghostty（`plugins/terminal`） | Secret Service（`libsecret`） |
| **iOS** `17+`（`arm64` + 模拟器） | 未签名 `tamigo-*-ios-unsigned.ipa`、模拟器 `.app` | 移动端原生终端视图 | iOS 钥匙串 + Face ID / Touch ID |
| **Android** `API 26+`（`arm64-v8a` / `armeabi-v7a` / `x86_64`） | `tamigo-*-android-arm64.apk`、多 ABI `tamigo-*-android.aab`（16 KB 对齐） | 移动端原生终端视图 | Android Keystore |

<details><summary>更多截图：移动端界面与 OpenDAL 备份设置</summary>

<p align="center">
  <img src="docs/assets/settings-backup-dark.png" width="760" alt="Tamigo OpenDAL 备份设置界面，展示 7 类独立同步开关与 Cloudflare R2 S3、Nextcloud WebDAV 存储配置。"><br>
  <em>按类别精细控制的同步开关与多后端 OpenDAL 存储配置（Cloudflare R2 S3 + Nextcloud WebDAV）。</em>
</p>

<p align="center">
  <img src="docs/assets/mobile-home-dark.png" width="320" alt="Tamigo 移动端首页，展示服务器集群的实时 CPU、内存、磁盘与流量卡片。"><br>
  <em>iOS 与 Android 原生移动端集群首页。</em>
</p>

</details>

## OpenDAL 加密同步

```mermaid
flowchart LR
    A["本地 vault.enc"] -->|"Argon2id + zstd + AES-256-GCM"| B["不可变快照 (.tbk)"]
    B -->|"单次写入"| C["OpenDAL 后端（10 种驱动）"]
    B -->|"HMAC 签名指针"| D["heads/{device_id}.json"]
    C -->|"LWW + 180 天墓碑"| E["其他设备"]
    D --> E
    linkStyle default stroke:#8189a4,stroke-width:1.5px
```

- **原生支持 10 种后端。** Tier 1 就绪：`s3`（AWS S3、Cloudflare R2、B2 S3、MinIO、Wasabi、Spaces、RustFS）、`webdav`（Nextcloud、ownCloud、坚果云、群晖 DSM、OpenList/Alist）、`fs`（本地目录、NAS/SMB、Syncthing、iCloud Drive）、`sftp`（纯 Rust `russh`）、阿里云 `oss`、腾讯云 `cos`、Backblaze `b2`；Tier 2 OAuth2：`gdrive`、`dropbox`、`onedrive`。
- **零并发冲突的 `v3` 目录结构。** 快照写入不可变目录 `snapshots/`，每台设备仅更新自己的 `heads/<device_id>.json` 指针，即使在不支持原子重命名的对象存储或易产生冲突副本的网盘上也能安全同步。
- **兼容旧版 macOS Tamio `v2` 备份导入。** 内置完整解码器（`PBKDF2-HMAC-SHA256`、raw DEFLATE、AES-256-GCM），可将旧版 iCloud KVS 备份无损迁移至 `v3` 仓库。

**[阅读备份与同步完整文档 →](docs/BACKUP.md)**（英文），了解 KDF 参数、快照帧格式、LWW 合并策略与安全垃圾回收机制。

## 内置 MCP 服务

Tamigo 内置 **MCP JSON-RPC 2.0（`2025-06-18`）** 服务端，提供全部 **23 个工具**（8 个只读查询工具 + 15 个需审批的运维与写入工具）及 `tamigo://hosts` 资源（兼容旧别名 `tamio://hosts`），支持跨设备共享按任务聚合的 Agent 操作历史。

```sh
# Claude Code（macOS / Linux / Windows）
claude mcp add tamigo -- /path/to/tamigo-mcp
```

```toml
# Codex（~/.codex/config.toml）
[mcp_servers.tamigo]
command = "/path/to/tamigo-mcp"
```

**[阅读 MCP 完整参考 →](docs/MCP.md)**（英文），查看 23 个工具明细、审批范围（单次 / 1 小时 / 始终允许）及各系统本地传输安全机制。

## 隐私与安全

- **本地加密保险库。** 数据经 AES-256-GCM 加密并原子写入 `vault.enc`（`0600` 权限），32 字节主密钥托管于系统安全密钥库（`mygo.Secrets`）。
- **客户端端到端加密备份。** 所有同步快照在离开设备前完成 Argon2id + HKDF 派生密钥 + AES-256-GCM 加密，存储后端凭据永不写入明文配置或日志。
- **MCP 凭据只写不读。** 密码、私钥和口令仅允许写入，永远不会出现在工具返回值、资源列表、审批弹窗、活动日志或错误信息中。
- **严格 TOFU 主机密钥校验。** 每次 SSH 连接均校验远端主机指纹，防止中间人攻击，并可随加密库多端同步。

## 文档

| 文档 | 内容 |
| :--- | :--- |
| [备份与同步 (BACKUP.md)](docs/BACKUP.md) | 10 种 OpenDAL 后端配置、`v3` 加密与 GC 细节、旧版 Tamio `v2` 导入。 |
| [MCP 服务 (MCP.md)](docs/MCP.md) | 23 个工具清单、`tamigo-mcp` 参数、本地审批模型与传输安全。 |
| [开发与打包 (DEVELOPMENT.md)](docs/DEVELOPMENT.md) | 环境依赖、Rust + Go 竞态测试与五平台完整打包命令。 |
| [架构设计 (ARCHITECTURE.md)](docs/ARCHITECTURE.md) | 目录结构、OpenDAL 原生桥接（FFI/XCFramework/JNI）与安全边界。 |
| [English README](README.md) | 英文主页文档。 |

## 本地验证

```sh
cargo test --manifest-path internal/opendalnative/desktopffi/rust/Cargo.toml
./scripts/build-opendal.sh
go test -race -count=1 ./... && go vet ./... && go tool mygo vet
```

## 许可协议与致谢

本项目采用 [MIT + NO CLAUDE License (MITNC-1.0)](LICENSE) 许可协议，受 **Tamio / catussh / Rayon** 启发，基于 **[MyGo](https://mygo.run)**、**[Apache OpenDAL](https://opendal.apache.org/)** 与 **Ghostty（`libghostty-vt`）** 构建。完整第三方归属声明请参阅 [NOTICE](NOTICE)。
