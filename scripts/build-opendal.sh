#!/usr/bin/env bash
# Builds libtamio_opendal (cdylib) for the host desktop platform (or explicit
# RUST_TARGET / GOOS_TARGET / GOARCH_TARGET) and stages it into
# .mygo/native/<goos>-<goarch>/ for `go test` and `go run`.
# Note: `go tool mygo build` compiles the crate directly via
# internal/opendalnative/desktopffi/mygo-plugin.json.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CRATE_DIR="$ROOT_DIR/internal/opendalnative/desktopffi/rust"
PROFILE="${PROFILE:-release}"
EXPLICIT_TOOLCHAIN="${RUST_TOOLCHAIN:-}"
RUST_TOOLCHAIN="${RUST_TOOLCHAIN:-stable}"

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

HOST_OS="$(go env GOOS)"
HOST_ARCH="$(go env GOARCH)"
GOOS_TARGET="${GOOS_TARGET:-$HOST_OS}"
GOARCH_TARGET="${GOARCH_TARGET:-$HOST_ARCH}"

if [ -z "${RUST_TARGET:-}" ]; then
  case "${GOOS_TARGET}-${GOARCH_TARGET}" in
    darwin-arm64)  RUST_TARGET="aarch64-apple-darwin" ;;
    darwin-amd64)  RUST_TARGET="x86_64-apple-darwin" ;;
    linux-amd64)   RUST_TARGET="x86_64-unknown-linux-gnu" ;;
    linux-arm64)   RUST_TARGET="aarch64-unknown-linux-gnu" ;;
    windows-amd64)
      if [ "$HOST_OS" = "windows" ]; then
        RUST_TARGET="x86_64-pc-windows-msvc"
      else
        RUST_TARGET="x86_64-pc-windows-gnu"
      fi
      ;;
    windows-arm64)
      if [ "$HOST_OS" = "windows" ]; then
        RUST_TARGET="aarch64-pc-windows-msvc"
      else
        RUST_TARGET="aarch64-pc-windows-gnullvm"
      fi
      ;;
    *)
      echo "Unsupported GOOS/GOARCH combination: ${GOOS_TARGET}/${GOARCH_TARGET}" >&2
      exit 1
      ;;
  esac
fi

case "${GOOS_TARGET}" in
  darwin)  LIB_NAME="libtamio_opendal.dylib" ;;
  windows) LIB_NAME="tamio_opendal.dll" ;;
  *)       LIB_NAME="libtamio_opendal.so" ;;
esac

CARGO_ARGS=(build --manifest-path "$CRATE_DIR/Cargo.toml" --target "$RUST_TARGET")
if [ "$PROFILE" = "release" ]; then
  CARGO_ARGS+=(--release)
fi

if [ "$GOOS_TARGET" = "darwin" ]; then
  export MACOSX_DEPLOYMENT_TARGET="${MACOSX_DEPLOYMENT_TARGET:-13.0}"
fi

echo "==> Building tamio-opendal (${RUST_TARGET}, ${PROFILE}) via ${CARGO_CMD}"
# shellcheck disable=SC2086
$CARGO_CMD "${CARGO_ARGS[@]}"

ARTIFACT="$CRATE_DIR/target/${RUST_TARGET}/${PROFILE}/${LIB_NAME}"
if [ ! -f "$ARTIFACT" ]; then
  echo "Expected built library at $ARTIFACT, not found" >&2
  exit 1
fi

STAGE_DIR="$ROOT_DIR/.mygo/native/${GOOS_TARGET}-${GOARCH_TARGET}"
mkdir -p "$STAGE_DIR"
cp "$ARTIFACT" "$STAGE_DIR/$LIB_NAME"

if [ "$GOOS_TARGET" = "darwin" ] && command -v install_name_tool >/dev/null 2>&1; then
  install_name_tool -id "@rpath/${LIB_NAME}" "$STAGE_DIR/$LIB_NAME"
fi

echo "==> Staged $STAGE_DIR/$LIB_NAME ($(du -h "$STAGE_DIR/$LIB_NAME" | awk '{print $1}'))"
