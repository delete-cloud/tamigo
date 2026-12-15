#!/usr/bin/env bash
# Builds 16 KB page-aligned libtamio_opendal.so for Android ABIs via cargo-ndk
# and stages them into internal/opendalnative/mobilebridge/kotlin/src/main/jniLibs/.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CRATE_DIR="$ROOT_DIR/internal/opendalnative/desktopffi/rust"
JNILIBS_DIR="$ROOT_DIR/internal/opendalnative/mobilebridge/kotlin/src/main/jniLibs"
MIN_SDK="${ANDROID_MIN_SDK:-26}"
PROFILE="${PROFILE:-release}"
RUST_TOOLCHAIN="${RUST_TOOLCHAIN:-1.99.1}"
ABIS="${ANDROID_ABIS:-arm64-v8a armeabi-v7a x86_64}"

if ! command -v cargo-ndk >/dev/null 2>&1; then
  echo "cargo-ndk is required (install with: cargo install cargo-ndk)" >&2
  exit 1
fi

if [ -z "${ANDROID_NDK_HOME:-}" ] && [ -z "${ANDROID_HOME:-}" ]; then
  echo "ANDROID_NDK_HOME or ANDROID_HOME must be set to cross-compile for Android" >&2
  exit 1
fi

if [ -x "/opt/homebrew/opt/rustup/bin/rustup" ]; then
  export PATH="/opt/homebrew/opt/rustup/bin:$PATH"
  export RUSTC="$(/opt/homebrew/opt/rustup/bin/rustup which --toolchain "${RUST_TOOLCHAIN}" rustc)"
  CARGO_CMD="/opt/homebrew/opt/rustup/bin/rustup run ${RUST_TOOLCHAIN} cargo"
elif command -v rustup >/dev/null 2>&1; then
  export RUSTC="$(rustup which --toolchain "${RUST_TOOLCHAIN}" rustc)"
  CARGO_CMD="rustup run ${RUST_TOOLCHAIN} cargo"
else
  CARGO_CMD="cargo"
fi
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
# Android 15+ requires 16 KB ELF LOAD segment alignment for Play Store compliance.
export RUSTFLAGS="${RUSTFLAGS:-} -C link-arg=-Wl,-z,max-page-size=16384"

echo "==> Building libtamio_opendal.so for Android ABIs (${ABIS}, minSdk=${MIN_SDK})"
# cargo-ndk inspects Cargo.toml in CWD before forwarding flags to cargo.
(
  cd "$CRATE_DIR"
  # shellcheck disable=SC2086
  $CARGO_CMD ndk "${TARGET_ARGS[@]}" --platform "$MIN_SDK" -o "$JNILIBS_DIR" \
    build "${PROFILE_ARGS[@]}"
)

echo "==> Staged Android shared libraries under $JNILIBS_DIR"
find "$JNILIBS_DIR" -name "libtamio_opendal.so" -exec ls -lh {} +
