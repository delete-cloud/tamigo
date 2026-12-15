# Development, Testing & Packaging

This guide covers building Tamigo from source, running the full Rust + Go test suites, and packaging native artifacts for all five target platforms.

---

## Prerequisites

| Requirement | Version / Details |
| :--- | :--- |
| **Go** | `1.27.3+` (MyGo CLI runs automatically via `go tool mygo`, pinned in [`go.mod`](../go.mod)) |
| **Rust** | `stable` via `rustup`, plus target triples for whichever platforms you build |
| **iOS builds** | macOS + Xcode + `rustup target add aarch64-apple-ios aarch64-apple-ios-sim` |
| **Android builds** | JDK 17 + Android SDK (`platforms;android-36`, `cmake;3.22.1`) + NDK (`ndk;27.1.12297006`) + `cargo-ndk` + `rustup target add aarch64-linux-android armv7-linux-androideabi x86_64-linux-android` |

---

## Local Verification & Tests

```sh
# 1. Run Rust OpenDAL FFI crate tests
cargo test --manifest-path internal/opendalnative/desktopffi/rust/Cargo.toml

# 2. Build and stage the host OpenDAL shared library into .mygo/native/<goos>-<goarch>/
RUST_TOOLCHAIN=stable ./scripts/build-opendal.sh

# 3. Run the full Go race test suite against the real Rust OpenDAL FFI library
TAMIO_OPENDAL_LIB="$PWD/.mygo/native/$(go env GOOS)-$(go env GOARCH)/$([ "$(go env GOOS)" = "darwin" ] && echo libtamio_opendal.dylib || echo libtamio_opendal.so)" \
  go test -race -count=1 ./...

# 4. Run static analysis
go vet ./...
go tool mygo vet
```

---

## Packaging for All 5 Platforms

All native build outputs are written under `build/` (configured in [`mygo.json`](../mygo.json)).

### macOS (`arm64` & `x64` separate DMGs)

Build Apple Silicon (`aarch64-apple-darwin`) and Intel (`x86_64-apple-darwin`) disk images separately so each DMG only bundles its own native libraries (`build/darwin-arm64/tamigo-<ver>-arm64.dmg` and `build/darwin-amd64/tamigo-<ver>-amd64.dmg`; releases stage them as `tamigo-<ver>-macos-arm64.dmg` and `tamigo-<ver>-macos-x64.dmg`):

```sh
# Apple Silicon (arm64)
RUST_TOOLCHAIN=stable GOOS_TARGET=darwin GOARCH_TARGET=arm64 ./scripts/build-opendal.sh
go tool mygo build -platform darwin/arm64

# Intel (x64 / amd64)
RUST_TOOLCHAIN=stable GOOS_TARGET=darwin GOARCH_TARGET=amd64 ./scripts/build-opendal.sh
go tool mygo build -platform darwin/amd64
```

### Linux x86_64 (`.tar.gz`, `.deb`, `.rpm`, `PKGBUILD`)

```sh
RUST_TOOLCHAIN=stable GOOS_TARGET=linux GOARCH_TARGET=amd64 ./scripts/build-opendal.sh
go tool mygo build -platform linux/amd64
```

### Windows x86_64 (Portable `.zip` with `Tamigo.exe`)

When cross-compiling with MinGW-w64 (`x86_64-pc-windows-gnu`), or natively on Windows (`x86_64-pc-windows-msvc`):

```sh
RUST_TOOLCHAIN=stable GOOS_TARGET=windows GOARCH_TARGET=amd64 RUST_TARGET=x86_64-pc-windows-gnu ./scripts/build-opendal.sh
go tool mygo build -platform windows/amd64 -skip-installer
```

### iOS (Unsigned `tamigo-*.ipa` + Simulator `.app`)

```sh
RUST_TOOLCHAIN=stable ./scripts/build-opendal-ios.sh
go tool mygo build -platform ios
go tool mygo build -platform ios/simulator
```

### Android (16 KB Page-Aligned `arm64` APK + Multi-ABI AAB)

Set `ANDROID_NDK_HOME` / `ANDROID_NDK_ROOT` to your NDK `27.1.12297006` directory. `./scripts/build-opendal-android.sh` cleans `jniLibs` before staging so single-ABI APK builds never pick up extra architectures:

```sh
# Slim single-ABI arm64-v8a APK (for direct sideloading; staged in releases as tamigo-<ver>-android-arm64.apk)
RUST_TOOLCHAIN=stable ANDROID_ABIS=arm64-v8a ./scripts/build-opendal-android.sh
go tool mygo build -platform android/arm64

# Full 3-ABI bundle for Play Store delivery (staged in releases as tamigo-<ver>-android.aab)
RUST_TOOLCHAIN=stable ANDROID_ABIS="arm64-v8a armeabi-v7a x86_64" ./scripts/build-opendal-android.sh
go tool mygo build -platform android
```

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
2. `go-test` — builds `libtamio_opendal.so` and runs `go test -race -count=1 ./...`, `go vet ./...`, and `go tool mygo vet`.
3. `build-desktop` — packages macOS Apple Silicon (`arm64`), macOS Intel (`x64`), Linux x86_64, Windows x86_64, and platform-matched `tamigo-mcp` binaries.
4. `build-ios` — builds `TamioOpenDAL.xcframework`, unsigned `.ipa`, and iOS Simulator `.app`.
5. `build-android` — builds 16 KB ELF-aligned `libtamio_opendal.so` (`arm64-v8a`) and Android `.apk` + `.aab`.
