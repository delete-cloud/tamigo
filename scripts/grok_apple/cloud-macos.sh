rustup target add --toolchain stable aarch64-apple-darwin x86_64-apple-darwin
/bin/bash -s arm64 amd64 <<'BUILD_MACOS'
# INSERT_MACOS_BUILD
BUILD_MACOS
if [ "$RELEASE" = 1 ]; then
    files=("tamigo-$VERSION-macos-arm64.dmg" "tamigo-$VERSION-macos-x64.dmg" "tamigo-mcp-$VERSION-darwin-universal.tar.gz")
    for file in "${files[@]}"; do cp "release-stage/$file" "$artifacts/"; done
else
    files=()
    for arch in arm64 amd64; do
        dmg="tamigo-$VERSION-$arch.dmg"
        mcp="tamigo-mcp-$arch.tar.gz"
        cp "build/darwin-$arch/$dmg" "$artifacts/"
        COPYFILE_DISABLE=1 tar -C "build/darwin-$arch" -czf "$artifacts/$mcp" tamigo-mcp
        files+=("$dmg" "$mcp")
    done
fi
