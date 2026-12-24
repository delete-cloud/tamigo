#!/bin/bash
# Shared between the hosted Mac (both targets) and native matrix jobs.
set -euo pipefail
archs=("$@")
# MyGo spawns cargo from PATH. The VM's default may differ from rustup stable.
export RUSTUP_TOOLCHAIN=stable
cargo_bin=$(rustup which --toolchain stable cargo)
RUSTC=$(rustup which --toolchain stable rustc)
export RUSTC
export PATH="${cargo_bin%/*}:$PATH"
test "$(command -v cargo)" = "$cargo_bin"
for arch in "${archs[@]}"; do
    case "$arch" in
        arm64) triple=aarch64-apple-darwin ;;
        amd64) triple=x86_64-apple-darwin ;;
        *) exit 1 ;;
    esac
    test -d "$("$RUSTC" --print target-libdir --target "$triple")"
done
if [ -z "${VERSION:-}" ]; then
    VERSION=$(plutil -extract version raw mygo.json)
fi
for arch in "${archs[@]}"; do
    case "$arch" in
        arm64) cpu=arm64; label=arm64 ;;
        amd64) cpu=x86_64; label=x64 ;;
        *) exit 1 ;;
    esac
    out="build/darwin-$arch"
    go tool mygo build -platform "darwin/$arch" -version "$VERSION"
    app="$out/Tamigo.app/Contents"
    dylib="$app/Resources/libtamio_opendal.dylib"
    test "$(lipo -archs "$app/MacOS/Tamigo")" = "$cpu"
    test "$(lipo -archs "$dylib")" = "$cpu"
    test "$(otool -D "$dylib" | tail -n1 | tr -d '[:space:]')" = "@rpath/libtamio_opendal.dylib"
    dmg="$out/tamigo-$VERSION-$arch.dmg"
    hdiutil verify -quiet "$dmg"
    if [ "$RELEASE" = 1 ]; then
        mkdir -p release-stage
        cp "$dmg" "release-stage/tamigo-$VERSION-macos-$label.dmg"
    fi
    CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "$out/tamigo-mcp" ./cmd/tamio-mcp
    test "$(lipo -archs "$out/tamigo-mcp")" = "$cpu"
done
# The arm64 job owns the universal relay when building natively.
if [ "$RELEASE" = 1 ] && [ "${archs[0]}" = arm64 ]; then
    tmp=$(mktemp -d)
    if [ "${#archs[@]}" = 1 ]; then
        CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$tmp/intel" ./cmd/tamio-mcp
    else
        cp build/darwin-amd64/tamigo-mcp "$tmp/intel"
    fi
    lipo -create -output "$tmp/tamigo-mcp" build/darwin-arm64/tamigo-mcp "$tmp/intel"
    for cpu in arm64 x86_64; do
        lipo "$tmp/tamigo-mcp" -verify_arch "$cpu"
    done
    chmod +x "$tmp/tamigo-mcp"
    COPYFILE_DISABLE=1 tar -C "$tmp" -czf "release-stage/tamigo-mcp-$VERSION-darwin-universal.tar.gz" tamigo-mcp
    rm -f "$tmp/intel" "$tmp/tamigo-mcp"
    rmdir "$tmp"
fi
