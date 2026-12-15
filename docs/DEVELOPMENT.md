# Development, Testing & Packaging

This guide covers building Tamigo from source, running the full Rust + Go test suites, and packaging native artifacts for all five target platforms.

---

## Prerequisites

| Requirement | Version / Details |
| :--- | :--- |
| **Go** | `1.27.3+` (MyGo CLI runs automatically via `go tool mygo`, pinned in [`go.mod`](../go.mod)) |
| **Rust** | `stable` via `rustup`, plus target triples for whichever platforms you build |
| **Linux glibc 2.28 builds** | `zig` (`0.14+`) + `cargo-zigbuild` so `mygo build` links `libtamio_opendal.so` against `glibc 2.28` |
| **iOS builds** | macOS + Xcode + `rustup target add aarch64-apple-ios aarch64-apple-ios-sim` |
| **Android builds** | JDK 17 + Android SDK (`platforms;android-36`, `cmake;3.22.1`) + NDK (`ndk;27.1.12297006`) + `cargo-ndk` + `rustup target add aarch64-linux-android armv7-linux-androideabi x86_64-linux-android` |

---

## Local Verification & Tests

```sh
# 1. Run Rust OpenDAL FFI crate tests
cargo test --manifest-path internal/opendalnative/desktopffi/rust/Cargo.toml

# 2. Build and stage the host OpenDAL shared library into .mygo/native/<goos>-<goarch>/
./scripts/build-opendal.sh

# 3. Run the full Go race test suite against the real Rust OpenDAL FFI library
#    (uses libtamio_opendal.dylib on macOS, libtamio_opendal.so on Linux, tamio_opendal.dll on Windows)
LIB_EXT="$(case "$(go env GOOS)" in darwin) echo libtamio_opendal.dylib ;; windows) echo tamio_opendal.dll ;; *) echo libtamio_opendal.so ;; esac)"
TAMIO_OPENDAL_LIB="$PWD/.mygo/native/$(go env GOOS)-$(go env GOARCH)/$LIB_EXT" \
  go test -race -count=1 ./...

# 4. Run static analysis
go vet ./...
go tool mygo vet
```

---

## Packaging for All 5 Platforms

All native build outputs are written under `build/` (configured in [`mygo.json`](../mygo.json)).

### macOS (`arm64` & `x64` separate DMGs)

`go tool mygo build` compiles `libtamio_opendal.dylib` directly via `internal/opendalnative/desktopffi/mygo-plugin.json` (with `@rpath/libtamio_opendal.dylib` set by `build.rs`). Build Apple Silicon (`aarch64-apple-darwin`) and Intel (`x86_64-apple-darwin`) disk images separately so each DMG only bundles its own native libraries (`build/darwin-arm64/tamigo-<ver>-arm64.dmg` and `build/darwin-amd64/tamigo-<ver>-amd64.dmg`; releases stage them as `tamigo-<ver>-macos-arm64.dmg` and `tamigo-<ver>-macos-x64.dmg`):

```sh
# Apple Silicon (arm64)
go tool mygo build -platform darwin/arm64

# Intel (x64 / amd64)
go tool mygo build -platform darwin/amd64
```

### Linux x86_64 (`.tar.gz`, `.deb`, `.rpm`, `PKGBUILD`)

With `zig` and `cargo-zigbuild` on `PATH`, `mygo build` automatically links `libtamio_opendal.so` against `glibc 2.28` (`x86_64-unknown-linux-gnu.2.28`):

```sh
go tool mygo build -platform linux/amd64
```

### Windows x86_64 (Portable `.zip` with `Tamigo.exe`)

`internal/opendalnative/desktopffi/rust/.cargo/config.toml` statically links the CRT (`+crt-static`) on MSVC and `libgcc`/`libwinpthread` on MinGW-w64 so `tamio_opendal.dll` runs on fresh Windows machines without VC++ Redistributable or MinGW DLLs:

```sh
go tool mygo build -platform windows/amd64 -skip-installer
```

### iOS (Unsigned `tamigo-*.ipa` + Simulator `.app`)

```sh
./scripts/build-opendal-ios.sh
go tool mygo build -platform ios
go tool mygo build -platform ios/simulator
```

### Android (16 KB Page-Aligned `arm64` APK + Multi-ABI AAB)

Set `ANDROID_NDK_HOME` / `ANDROID_NDK_ROOT` to your NDK `27.1.12297006` directory. `./scripts/build-opendal-android.sh` cleans `jniLibs` before staging and embeds `DT_SONAME=libtamio_opendal.so` alongside 16 KB ELF page alignment:

```sh
# Slim single-ABI arm64-v8a APK (for direct sideloading; staged in releases as tamigo-<ver>-android-arm64.apk)
ANDROID_ABIS=arm64-v8a ./scripts/build-opendal-android.sh
go tool mygo build -platform android/arm64

# Full 3-ABI bundle for Play Store delivery (staged in releases as tamigo-<ver>-android.aab)
ANDROID_ABIS="arm64-v8a armeabi-v7a x86_64" ./scripts/build-opendal-android.sh
go tool mygo build -platform android
```

For persistent release signing in `.github/workflows/release.yml` (required for in-place APK upgrades and Google Play uploads), configure repository secrets `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, and (optionally) `ANDROID_KEY_PASSWORD`.

### Standalone MCP Stdio Relay (`tamigo-mcp`)

The MCP relay binary is pure Go (`CGO_ENABLED=0`) and cross-compiles cleanly from any OS:

```sh
# macOS / Linux
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o build/tamigo-mcp ./cmd/tamio-mcp

# Windows
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o build/tamigo-mcp.exe ./cmd/tamio-mcp
```

---

## Continuous Integration

[`.github/workflows/ci.yml`](../.github/workflows/ci.yml) runs five jobs on every push to `main` and every pull request:

1. `rust-opendal-test` — `cargo test --locked --all-targets` for the OpenDAL FFI crate.
2. `go-test` — builds `libtamio_opendal.so` and runs `go test -race -count=1 ./...` (including the PE32/PE32+ import directory parser tests in [`scripts/check_pe_imports_test.go`](../scripts/check_pe_imports_test.go)), `go vet ./...`, and `go tool mygo vet`.
3. `build-desktop` — packages macOS Apple Silicon (`arm64`), macOS Intel (`x64`), Linux x86_64, Windows x86_64 (verifying `tamio_opendal.dll` imports via [`scripts/check-pe-imports.go`](../scripts/check-pe-imports.go)), and platform-matched `tamigo-mcp` binaries.
4. `build-ios` — builds `TamioOpenDAL.xcframework`, unsigned `.ipa`, and iOS Simulator `.app`.
5. `build-android` — builds 16 KB ELF-aligned `libtamio_opendal.so` (`arm64-v8a`) and Android `.apk` + `.aab`.

### Self-Hosted macOS Runner (`kinadeAir`) Policy

To avoid GitHub-hosted macOS runner queue delays while keeping this public repository safe:

- **Trusted upstream builds only**: macOS desktop (`macos-arm64`, `macos-x64`) jobs route to the self-hosted Apple Silicon runner `kinadeAir` (labels `["self-hosted", "macOS", "ARM64", "kinadeAir"]`) **only** for:
  - `push` events directly on `delete-cloud/tamio-mygo` (`main` branch in `ci.yml`), and
  - maintainer-triggered releases (`v*` tag push or `workflow_dispatch` on `delete-cloud/tamio-mygo` in `release.yml`).
- **iOS builds**: `build-ios` currently runs on GitHub-hosted `macos-latest` (which includes the pre-installed Xcode iOS platform disk image required by `xcodebuild -destination generic/platform=iOS`, and runs in parallel with `kinadeAir`'s macOS desktop jobs). Once `xcodebuild -downloadPlatform iOS` is installed on `kinadeAir`, `build-ios` can optionally target `kinadeAir` as well.
- **Pull requests & forks**: All `pull_request` events (including untrusted external forks) and any workflow runs on forked repositories **never** touch `kinadeAir`; they always run on ephemeral GitHub-hosted `macos-latest` runners.
- **Workspace hygiene**: Every macOS job explicitly clears `build/`, `release-stage/`, `.mygo/native/`, and `internal/opendalnative/mobilebridge/swift/TamioOpenDAL.xcframework` before building so artifacts never leak across sequential self-hosted runs.
