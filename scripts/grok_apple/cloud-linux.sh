export RUSTUP_TOOLCHAIN=stable
rustup target add --toolchain stable x86_64-unknown-linux-gnu
# The unconfigured Ubuntu VM has Python but not pip or ensurepip.
tool() {
    curl -fsSL --retry 3 "$1" -o "$stage/tool.whl"
    echo "$2  $stage/tool.whl" | sha256sum -c -
    python3 -m zipfile -e "$stage/tool.whl" "$stage/tools"
}
tool https://files.pythonhosted.org/packages/9d/ef/494f128ea7ec3345850bbd75d2cb7b987006fb5601c37543e8fa83e5e3d4/ziglang-0.14.1-py3-none-manylinux_2_12_x86_64.manylinux2010_x86_64.musllinux_1_1_x86_64.whl \
    6eb9d4d759b292c83810dbee2e9e8e3fbfbf01d864e6e9811bae711fd74e1c2f
tool https://files.pythonhosted.org/packages/42/67/e710130e2dee4b73f6016585025eb41aa6076cd68cd20a5bc6ea3ce97a92/cargo_zigbuild-0.25.1-py3-none-manylinux1_x86_64.manylinux_2_5_x86_64.whl \
    629980ec64a07528b21e0493efe88780fe7faec40a473e25fcbfcff65261b76d
export PATH="$stage/tools/ziglang:$stage/tools/cargo_zigbuild-0.25.1.data/scripts:$PATH"
chmod +x "$stage/tools/ziglang/zig" "$stage"/tools/cargo_zigbuild-*.data/scripts/cargo-zigbuild
zig version
cargo-zigbuild --version
go tool mygo build -platform linux/amd64 -version "$VERSION"
out=build/linux-amd64
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$out/tamigo-mcp" ./cmd/tamio-mcp
(cd "$out" && tar -czf "$artifacts/linux-amd64.tar.gz" -- *)
files=(linux-amd64.tar.gz)
