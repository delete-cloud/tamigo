#!/usr/bin/env bash
# Exercise both gates with temporary keys only. Never sign CI builds with release credentials.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
sdk="${ANDROID_HOME:-$ANDROID_SDK_ROOT}"
tools="$sdk/build-tools/36.0.0"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"

reject() {
  if "$@" > error.log 2>&1; then
    echo "Expected rejection: $1 $2" >&2
    exit 1
  fi
}

export ANDROID_KEYSTORE_PASSWORD=fixture-only ANDROID_KEY_PASSWORD=fixture-only ANDROID_KEY_ALIAS=fixture
echo '<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="test.fixture"><uses-sdk android:minSdkVersion="26"/><application/></manifest>' > AndroidManifest.xml
"$tools/aapt" package -f -M AndroidManifest.xml -I "$sdk/platforms/android-36/android.jar" -F unsigned.apk
mkdir -p base/manifest
cp AndroidManifest.xml base/manifest/
jar cf unsigned.aab base
for key in good other; do
  keytool -genkeypair -alias fixture -keyalg RSA -keysize 2048 -validity 2 -dname "CN=$key" \
    -keystore "$key.p12" -storetype PKCS12 -storepass:env ANDROID_KEYSTORE_PASSWORD
  "$tools/apksigner" sign --ks "$key.p12" --ks-pass env:ANDROID_KEYSTORE_PASSWORD \
    --out "$key.apk" unsigned.apk
  jarsigner -keystore "$key.p12" -storepass:env ANDROID_KEYSTORE_PASSWORD \
    -signedjar "$key.aab" unsigned.aab fixture
done

# Change the pin in a temporary copy only. The release entry point has no override.
pin="$(keytool -exportcert -alias fixture -keystore good.p12 -storepass:env ANDROID_KEYSTORE_PASSWORD |
  shasum -a 256 | awk '{print toupper($1)}')"
sed -E "s/(String PIN = \")[A-F0-9]{64}/\\1$pin/" "$here/SigningKey.java" > SigningKey.java
cp "$here/VerifyArtifacts.java" "$here/verify.sh" .
export ANDROID_KEYSTORE_BASE64
ANDROID_KEYSTORE_BASE64="$(base64 < good.p12 | tr -d '\n')"
java SigningKey.java restored.p12
cmp good.p12 restored.p12
reject java "$here/SigningKey.java"
grep -q 'Unexpected Android signing certificate' error.log
for var in ANDROID_KEYSTORE_BASE64 ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_ALIAS ANDROID_KEY_PASSWORD; do
  reject env -u "$var" java SigningKey.java
  grep -q "Missing $var" error.log
done
reject env ANDROID_KEYSTORE_BASE64=invalid! java SigningKey.java
reject env ANDROID_KEYSTORE_PASSWORD=wrong java SigningKey.java
reject env ANDROID_KEY_PASSWORD=wrong java SigningKey.java
reject env ANDROID_KEY_ALIAS=unknown java SigningKey.java
reject env ANDROID_KEYSTORE_BASE64="$(base64 < other.p12 | tr -d '\n')" java SigningKey.java
grep -q 'Unexpected Android signing certificate' error.log

bash verify.sh good.apk good.aab
reject bash verify.sh unsigned.apk good.aab
reject bash verify.sh other.apk good.aab
grep -q 'Unexpected Android signing certificate' error.log
reject bash verify.sh good.apk other.aab
grep -q 'Unexpected Android signing certificate' error.log
reject bash verify.sh good.apk unsigned.aab
echo extra > unsigned.txt
jar uf good.aab unsigned.txt
reject bash verify.sh good.apk good.aab
grep -q 'Missing or ambiguous AAB entry signature' error.log
echo "Android release signing checks passed"
