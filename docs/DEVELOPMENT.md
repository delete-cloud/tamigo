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

Android releases require all four GitHub Actions secrets. Set `ANDROID_KEYSTORE_BASE64` to the single-line Base64 of the PKCS12 file, `ANDROID_KEYSTORE_PASSWORD` to its password, `ANDROID_KEY_ALIAS` to the signing alias, and `ANDROID_KEY_PASSWORD` to the private key password (even if both passwords are identical). The prepare job checks the private key and the pinned certificate in `scripts/android_signing/SigningKey.java` before any platform builds. The Android job verifies the signed APK and AAB before staging them for publication.

Keep the original signing key backed up separately. If a check fails, restore the matching key and credentials. Changing the certificate can break in-place upgrades. Regular CI uses disposable keys for `bash scripts/android_signing/test.sh` and never needs the release secrets.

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
3. `build-macos`, `build-linux` and `build-windows` — package macOS Apple Silicon (`arm64`), macOS Intel (`x64`), Linux x86_64, Windows x86_64 (verifying `tamio_opendal.dll` imports via [`scripts/check-pe-imports.go`](../scripts/check-pe-imports.go)), and platform-matched `tamigo-mcp` binaries.
4. `build-ios` — builds `TamioOpenDAL.xcframework`, unsigned `.ipa`, and iOS Simulator `.app`.
5. `build-android` — builds 16 KB ELF-aligned `libtamio_opendal.so` (`arm64-v8a`) and Android `.apk` + `.aab`.

### Cloud build runners

[macOS](../.github/workflows/macos.yml), [Linux x86_64](../.github/workflows/linux.yml)
and [iOS](../.github/workflows/ios.yml) default to Grok Build in CI and Release for
`delete-cloud/tamigo` on trusted pushes and manual runs from `main` or `v*` tags.
GitHub Actions still runs tests, orchestrates and verifies builds, and publishes releases.

[Build routing](../.github/workflows/desktop-route.yml) also uses Grok for same-repository
PRs to main from owners, members and collaborators when the base branch has the driver.
The controller runs that base revision's scripts and builds the PR merge SHA in the VM.
Forks, bot-triggered PRs, and other PRs use GitHub-hosted builders.
No PR runs on the M1. Set `LINUX_RUNNER=github`, `IOS_RUNNER=github` or `MACOS_RUNNER=github` in Actions
repository variables to switch that platform to GitHub.

Configure the Actions secret `GROK_BUILD_API_KEY` for an account with a macOS
cloud environment for this repository. A Linux runner submits the pinned source
SHA and source archive checksum, downloads the native artifacts and checks
their hashes, bundle metadata and architectures. CI uploads `tamigo-ios`
with the device IPA and simulator app. Release uses the resolved tag commit
and version, and stages only the unsigned IPA in `release-ios`.

One separate macOS task builds both architectures. Linux reads each DMG with
7-Zip and verifies the app, embedded OpenDAL library and MCP architectures.
CI keeps `tamigo-macos-arm64` and `tamigo-macos-x64` with a DMG and matching
`tamigo-mcp` each. Release stages the versioned DMGs as `release-macos-arm64`
and `release-macos-x64`, with the universal MCP archive in the arm64 artifact.
Release builds the resolved tag SHA even when dispatched from main.

Linux requests a separate VM without attaching the repository, leaving the Apple
environment unchanged. It requires Linux x86_64 and downloads the same pinned public
archive. The controller checks the Linux bundle, ELF architecture, OpenDAL glibc
requirement (at most 2.28) and Debian metadata, including the WebKitGTK exclusion. CI keeps
`tamigo-linux-amd64`. Release stages the app tarball, DEB, RPM and MCP tarball
in `release-linux-amd64`. The GitHub fallback uses the same package checks.

The driver waits up to 45 minutes for both macOS targets and 25 minutes each for Linux and iOS.
A timeout can leave a cloud task running. Check the logged agent ID before
retrying because each submission creates a new task.

To use the M1 MacBook Air for CI and Release, set the repository variable
`MACOS_RUNNER` or `IOS_RUNNER` to `m1` for the respective platform and start
a new run. Remove the variable to return to Grok.
This switch is manual so a failed verification remains visible.
To test just the backup without publishing or changing the default, run
`gh workflow run macos.yml --ref main -f use_m1=true` or
`gh workflow run ios.yml --ref main -f use_m1=true`.
The Mac needs the labels `self-hosted`, `macOS`, `ARM64` and `kinadeAir`.
iOS also needs `tamio-ios` and Xcode with the matching iOS platform and Simulator runtime.
