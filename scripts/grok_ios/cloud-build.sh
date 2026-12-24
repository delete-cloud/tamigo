#!/bin/bash
set -euo pipefail
test "$(uname -sm)" = "Darwin arm64"
sw_vers
xcodebuild -version
stage=$(mktemp -d)
cd "$stage"
curl -fsSL --retry 2 "https://codeload.github.com/delete-cloud/tamigo/legacy.tar.gz/$COMMIT" -o source.tar.gz
echo "$SOURCE_SHA  source.tar.gz" | shasum -a 256 -c -
mkdir source
tar -xzf source.tar.gz --strip-components 1 -C source
cd source
go version
rustup target add --toolchain stable aarch64-apple-ios aarch64-apple-ios-sim
export RUST_TOOLCHAIN=stable
./scripts/build-opendal-ios.sh
go tool mygo build -platform ios -version "$VERSION"
artifacts=/opt/cursor/artifacts
mkdir -p "$artifacts"
files=("tamigo-$VERSION.ipa")
cp "build/ios-arm64/${files[0]}" "$artifacts/"
if [ "$RELEASE" = 0 ]; then
    go tool mygo build -platform ios/simulator
    ditto -c -k --keepParent build/ios-simulator/Tamigo.app "$artifacts/Tamigo-simulator.zip"
    files+=(Tamigo-simulator.zip)
fi
cd "$artifacts"
{
    echo "$COMMIT $SOURCE_SHA"
    uname -sm
    xcodebuild -version
    go version
    rustc +stable --version
    shasum -a 256 "${files[@]}"
} > build.txt
cat build.txt
shasum -a 256 build.txt
