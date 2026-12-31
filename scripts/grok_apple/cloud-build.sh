#!/bin/bash
set -euo pipefail
if [ "$PLATFORM" = linux ]; then
    test "$(uname -sm)" = "Linux x86_64"
    cat /etc/os-release
else
    test "$(uname -sm)" = "Darwin arm64"
    sw_vers
    xcodebuild -version
fi
stage=$(mktemp -d)
cd "$stage"
curl -fsSL --retry 2 "https://codeload.github.com/delete-cloud/tamigo/legacy.tar.gz/$COMMIT" -o source.tar.gz
echo "$SOURCE_SHA  source.tar.gz" | shasum -a 256 -c -
mkdir source
tar -xzf source.tar.gz --strip-components 1 -C source
cd source
go version
export RUST_TOOLCHAIN=stable
artifacts=/opt/cursor/artifacts
mkdir -p "$artifacts"
# INSERT_PLATFORM_BUILD
cd "$artifacts"
{
    echo "$COMMIT $SOURCE_SHA"
    uname -sm
    if [ "$PLATFORM" != linux ]; then xcodebuild -version; fi
    go version
    rustc +stable --version
    shasum -a 256 "${files[@]}"
} > build.txt
cat build.txt
shasum -a 256 build.txt
