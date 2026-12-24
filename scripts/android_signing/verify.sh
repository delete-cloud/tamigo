#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
classes="$(mktemp -d)"
trap 'rm -rf "$classes"' EXIT
apksig="${ANDROID_HOME:-$ANDROID_SDK_ROOT}/build-tools/36.0.0/lib/apksigner.jar"
javac -cp "$apksig" -d "$classes" "$here/SigningKey.java" "$here/VerifyArtifacts.java"
java -cp "$classes:$apksig" VerifyArtifacts "$1" "$2"
