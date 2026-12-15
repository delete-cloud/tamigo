# Encrypted Backup & Sync (Apache OpenDAL v3)

Tamigo encrypts your workspace **client-side** before a single byte leaves your device, then stores immutable snapshots on any of **10 storage backends** via [Apache OpenDAL](https://opendal.apache.org/) `0.60`.

This replaces the 1 MB Apple-only iCloud Key-Value Store limitation with a multi-platform, zero-race sync protocol—while remaining able to import legacy macOS Tamio `v2` encrypted backups in one step.

---

## Supported Backends (10 Total)

| Tier | Scheme | Compatible Providers | Required Credentials / Config |
| :--- | :--- | :--- | :--- |
| **Tier 1 (Ready)** | `s3` | AWS S3, Cloudflare R2, Backblaze B2 S3, MinIO, Wasabi, DigitalOcean Spaces, RustFS | `bucket`, `region`/`endpoint`, `accessKeyId` + `secretAccessKey` (or `allow_anonymous=true`) |
| **Tier 1 (Ready)** | `webdav` | Nextcloud, ownCloud, 坚果云 (Jianguoyun), Synology DSM, OpenList / Alist | `endpoint`, optional `username` + `password` |
| **Tier 1 (Ready)** | `fs` | Local folder, NAS/SMB mount, Syncthing folder, iCloud Drive folder | `root` directory path |
| **Tier 1 (Ready)** | `sftp` | Any SSH/SFTP server (pure-Rust `russh`, no `/usr/bin/ssh` required) | `endpoint` (or `host` + `port`), `username`, and either `privateKey` (PEM materialized to a `0600` temp key file or key path) or `password` (mutually exclusive) |
| **Tier 1 (Ready)** | `oss` | Alibaba Cloud OSS | `bucket`, `endpoint`, `accessKeyId` + `secretAccessKey` |
| **Tier 1 (Ready)** | `cos` | Tencent Cloud COS | `bucket`, `endpoint`, `accessKeyId` (`SecretId`) + `secretAccessKey` (`SecretKey`) |
| **Tier 1 (Ready)** | `b2` | Backblaze B2 Native API | `bucket`, `options["bucket_id"]` (`bucket_id`), `accessKeyId` (`application_key_id`), and `secretAccessKey` (`application_key`) |
| **Tier 2 (OAuth2)** | `gdrive` | Google Drive | OAuth2 `clientId`, `clientSecret`, and `refreshToken` (all three required when authenticating via `refresh_token`) |
| **Tier 2 (OAuth2)** | `dropbox` | Dropbox | OAuth2 `clientId`, `clientSecret`, and `refreshToken` |
| **Tier 2 (OAuth2)** | `onedrive` | OneDrive Personal | OAuth2 `clientId` and `refreshToken` (optional `clientSecret` for confidential clients) |

All backend secrets (`secret_access_key`, `access_key_secret`, `secret_key`, `application_key`, `password`, `private_key`, `passphrase`, `refresh_token`, `access_token`, etc.) are stored exclusively in OS secure storage / encrypted `vault.enc` and are scrubbed from logs and UI diagnostics.

---

## Repository Layout (`v3`)

Under any configured `<root>` directory or bucket prefix, Tamigo maintains a self-contained `v3` tree:

```text
<root>/tamio-sync/v3/
├── repo.json                                  # KDF parameters + HKDF key-check verifier (no secrets)
├── snapshots/<unixms>_<device_id>_<ulid>.tbk  # Immutable write-once encrypted snapshot
└── heads/<device_id>.json                     # Single-writer device head pointer (HMAC-signed)
```

### Why Zero-Race Matters

Snapshots in `snapshots/` are **immutable, write-once blobs**, and each device writes **only** to its own `heads/<device_id>.json` pointer—always publishing the snapshot first and updating its head second.

Because two devices never overwrite the same object, sync remains safe even on backends that:
- Lack atomic `rename` (S3, OSS, COS, B2),
- Have unreliable `If-Match` / ETag preconditions (WebDAV), or
- Produce conflict copies under concurrent edits (iCloud Drive, Syncthing, Google Drive).

---

## Cryptography

All cryptography lives in [`internal/crypto/sync_codec.go`](../internal/crypto/sync_codec.go).

| Stage | Primitive & Parameters |
| :--- | :--- |
| **Passphrase normalization** | Unicode NFC normalization before key derivation. |
| **Master key derivation** | **Argon2id** (`t=3`, `m=32 MiB` / `32768 KiB`, `p=2`, 16-byte random salt, 32-byte master key)—tuned to stay responsive on both desktop and mobile devices. |
| **Passphrase verification** | Constant-time comparison against an HKDF-SHA256 verifier (`info = "tamio.v3.keycheck"`) stored in `repo.json`, so wrong passphrases fail fast without downloading snapshots. |
| **Compression** | **zstd** compression before encryption, with a **64 MiB** (`DefaultMaxDecompressedBytes`) decompression cap on read to prevent zip bombs. |
| **Snapshot encryption** | Binary frame `TMO3` + version byte `3`, encrypted with a per-snapshot **HKDF-SHA256** derived **AES-256-GCM** key (`info = "tamio.v3.enc\|..."`) and bound AAD (`"tamio.v3\|..."`). |
| **Head authentication** | Each `heads/<device_id>.json` is authenticated with an **HKDF-SHA256** derived **HMAC-SHA256** (`info = "tamio.v3.head"`) and pins the snapshot's SHA-256 digest. |

---

## Deterministic Merge & Garbage Collection

Implemented in [`internal/syncengine/`](../internal/syncengine/).

- **Per-item Last-Write-Wins (LWW):** Reconciles `machines`, `identities`, `snippets`, `portForwards`, `knownHosts`, and `preferences` independently using monotonic timestamps and deterministic SHA-256 digest tie-breaking.
- **180-day tombstones:** Deleted items carry tombstones for 180 days so offline devices don't resurrect removed entries when rejoining.
- **7 per-kind sync toggles:** Enable or disable sync independently for **Servers**, **Identities**, **Snippets**, **Port Forwards**, **Known Hosts**, **Settings**, and **Activity** (Settings → OpenDAL Backup).
- **Agent activity reconciliation:** Merges `AgentActivity` across devices with a 200-entry cap and 600-rune tail limit per entry.
- **Safe Garbage Collection:** Keeps the latest `N` snapshots per device (default `10`), enforces a **24-hour grace window** (`DefaultGCGraceWindow`) for recent unreferenced blobs, and **never deletes** any snapshot currently referenced by any active device head.

---

## Importing Legacy macOS Tamio `v2` Backups

Tamigo includes a full read-only decoder ([`internal/crypto/legacy_v2.go`](../internal/crypto/legacy_v2.go)) for legacy macOS Tamio `v0.2.21` iCloud KVS `SyncEnvelope v2` JSON blobs:

- **KDF:** `PBKDF2-HMAC-SHA256` (`600,000` rounds, 16-byte salt) over the Unicode NFC-normalized passphrase.
- **Cipher:** AES-256-GCM with explicit AAD `"sb.moe.tamio.sync.v1"`.
- **Compression:** Raw DEFLATE (RFC 1951), bounded by the 64 MiB decompression cap.
- **Schema conversion:** Translates Swift Apple-epoch timestamps (`2001-01-01T00:00:00Z`, Unix offset `978307200`) and synthesized `PreferenceValue` payloads into canonical Tamigo records, merges them cleanly into your local vault, and publishes them to your active OpenDAL `v3` repository on next sync.
