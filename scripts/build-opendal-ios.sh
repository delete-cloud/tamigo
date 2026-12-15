#!/usr/bin/env bash
# Builds Rust staticlibs for iOS device (aarch64-apple-ios) and Apple Silicon
# iOS Simulator (aarch64-apple-ios-sim) and packages them into
# TamioOpenDAL.xcframework for internal/opendalnative/mobilebridge/swift/.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CRATE_DIR="$ROOT_DIR/internal/opendalnative/desktopffi/rust"
SWIFT_DIR="$ROOT_DIR/internal/opendalnative/mobilebridge/swift"
OUT_XCF="${OUT_XCF:-$SWIFT_DIR/TamioOpenDAL.xcframework}"
PROFILE="${PROFILE:-release}"
EXPLICIT_TOOLCHAIN="${RUST_TOOLCHAIN:-}"
RUST_TOOLCHAIN="${RUST_TOOLCHAIN:-stable}"
IOS_MIN_VERSION="${IOS_MIN_VERSION:-17.0}"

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

PROFILE_FLAG=()
if [ "$PROFILE" = "release" ]; then
  PROFILE_FLAG=(--release)
fi

export IPHONEOS_DEPLOYMENT_TARGET="$IOS_MIN_VERSION"

echo "==> Building libtamio_opendal.a for aarch64-apple-ios (${PROFILE})"
# shellcheck disable=SC2086
SDKROOT="$(xcrun --sdk iphoneos --show-sdk-path)" \
  $CARGO_CMD build --manifest-path "$CRATE_DIR/Cargo.toml" \
  --target aarch64-apple-ios "${PROFILE_FLAG[@]}"

echo "==> Building libtamio_opendal.a for aarch64-apple-ios-sim (${PROFILE})"
# shellcheck disable=SC2086
SDKROOT="$(xcrun --sdk iphonesimulator --show-sdk-path)" \
  $CARGO_CMD build --manifest-path "$CRATE_DIR/Cargo.toml" \
  --target aarch64-apple-ios-sim "${PROFILE_FLAG[@]}"

DEV_LIB="$CRATE_DIR/target/aarch64-apple-ios/${PROFILE}/libtamio_opendal.a"
SIM_LIB="$CRATE_DIR/target/aarch64-apple-ios-sim/${PROFILE}/libtamio_opendal.a"
HEADERS="$CRATE_DIR/include"

for f in "$DEV_LIB" "$SIM_LIB"; do
  if [ ! -f "$f" ]; then
    echo "Missing staticlib artifact: $f" >&2
    exit 1
  fi
done

rm -rf "$OUT_XCF"
echo "==> Creating XCFramework at $OUT_XCF"
xcodebuild -create-xcframework \
  -library "$DEV_LIB" -headers "$HEADERS" \
  -library "$SIM_LIB" -headers "$HEADERS" \
  -output "$OUT_XCF"

echo "==> Built $OUT_XCF"
du -sh "$OUT_XCF" "$DEV_LIB" "$SIM_LIB"
