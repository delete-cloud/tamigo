#!/usr/bin/env bash
# Builds 16 KB page-aligned libtamio_opendal.so with explicit DT_SONAME for
# Android ABIs via cargo-ndk and stages them into
# internal/opendalnative/mobilebridge/kotlin/src/main/jniLibs/.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CRATE_DIR="$ROOT_DIR/internal/opendalnative/desktopffi/rust"
JNILIBS_DIR="$ROOT_DIR/internal/opendalnative/mobilebridge/kotlin/src/main/jniLibs"
MIN_SDK="${ANDROID_MIN_SDK:-26}"
PROFILE="${PROFILE:-release}"
EXPLICIT_TOOLCHAIN="${RUST_TOOLCHAIN:-}"
RUST_TOOLCHAIN="${RUST_TOOLCHAIN:-stable}"
ABIS="${ANDROID_ABIS:-arm64-v8a armeabi-v7a x86_64}"

if ! command -v cargo-ndk >/dev/null 2>&1; then
  echo "cargo-ndk is required (install with: cargo install cargo-ndk)" >&2
  exit 1
fi

if [ -z "${ANDROID_NDK_HOME:-}" ] && [ -z "${ANDROID_HOME:-}" ]; then
  echo "ANDROID_NDK_HOME or ANDROID_HOME must be set to cross-compile for Android" >&2
  exit 1
fi

select_cargo() {
  local rustup_bin=""
  if [ -x "/opt/homebrew/opt/rustup/bin/rustup" ]; then
    export PATH="/opt/homebrew/opt/rustup/bin:$PATH"
    rustup_bin="/opt/homebrew/opt/rustup/bin/rustup"
  elif command -v rustup >/dev/null 2>&1; then
    rustup_bin="$(command -v rustup)"
  fi

  if [ -n "$rustup_bin" ]; then
    if "$rustup_bin" which --toolchain "$RUST_TOOLCHAIN" rustc >/dev/null 2>&1; then
      export RUSTC="$("$rustup_bin" which --toolchain "$RUST_TOOLCHAIN" rustc)"
      CARGO_CMD="$rustup_bin run $RUST_TOOLCHAIN cargo"
      return
    fi
    if [ -n "$EXPLICIT_TOOLCHAIN" ]; then
      echo "Requested RUST_TOOLCHAIN='${EXPLICIT_TOOLCHAIN}' is not installed in rustup" >&2
      exit 1
    fi
  fi

  if command -v cargo >/dev/null 2>&1; then
    CARGO_CMD="cargo"
    return
  fi

  echo "cargo is required (install Rust via https://rustup.rs)" >&2
  exit 1
}

select_cargo

TARGET_ARGS=()
for abi in $ABIS; do
  TARGET_ARGS+=(-t "$abi")
done

PROFILE_ARGS=()
if [ "$PROFILE" = "release" ]; then
  PROFILE_ARGS=(--release)
fi

# Clean stale ABI directories so single-ABI builds never bundle leftover .so files.
rm -rf "$JNILIBS_DIR"
mkdir -p "$JNILIBS_DIR"
# Android 15+ requires 16 KB ELF LOAD segment alignment, and CMake's IMPORTED
# link step requires DT_SONAME=libtamio_opendal.so so libtamio_opendal_jni.so
# never embeds an absolute build-machine path in DT_NEEDED.
export RUSTFLAGS="${RUSTFLAGS:-} -C link-arg=-Wl,-z,max-page-size=16384 -C link-arg=-Wl,-soname,libtamio_opendal.so"

echo "==> Building libtamio_opendal.so for Android ABIs (${ABIS}, minSdk=${MIN_SDK})"
# cargo-ndk inspects Cargo.toml in CWD before forwarding flags to cargo.
(
  cd "$CRATE_DIR"
  # shellcheck disable=SC2086
  $CARGO_CMD ndk "${TARGET_ARGS[@]}" --platform "$MIN_SDK" -o "$JNILIBS_DIR" \
    build "${PROFILE_ARGS[@]}"
)

# Remove transitive cdylib side-effects (e.g. libcrc_fast.so from crc-fast)
# that cargo-ndk copies into jniLibs even though nothing links against them.
find "$JNILIBS_DIR" -type f -name '*.so' ! -name 'libtamio_opendal.so' -print -delete

echo "==> Staged Android shared libraries under $JNILIBS_DIR"
find "$JNILIBS_DIR" -name "*.so" -exec ls -lh {} +
