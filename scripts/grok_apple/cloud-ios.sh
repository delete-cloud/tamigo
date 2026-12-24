rustup target add --toolchain stable aarch64-apple-ios aarch64-apple-ios-sim
./scripts/build-opendal-ios.sh
go tool mygo build -platform ios -version "$VERSION"
files=("tamigo-$VERSION.ipa")
cp "build/ios-arm64/${files[0]}" "$artifacts/"
if [ "$RELEASE" = 0 ]; then
    go tool mygo build -platform ios/simulator
    ditto -c -k --keepParent build/ios-simulator/Tamigo.app "$artifacts/Tamigo-simulator.zip"
    files+=(Tamigo-simulator.zip)
fi
