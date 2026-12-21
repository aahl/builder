#!/usr/bin/env bash
# Create a local JKS from the public AOSP testkey so CI/dev builds have a stable
# signing certificate without private release secrets. Never commit the generated keystore.
set -euo pipefail

out="${1:-$(cd "$(dirname "$0")/.." && pwd)/android/aosp-testkey.jks}"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

base="https://android.googlesource.com/platform/build/+/refs/heads/main/target/product/security"
curl -fsSL "$base/testkey.pk8?format=TEXT" | openssl base64 -d -A > "$tmp/testkey.pk8"
curl -fsSL "$base/testkey.x509.pem?format=TEXT" | openssl base64 -d -A > "$tmp/testkey.x509.pem"
openssl pkcs8 -inform DER -nocrypt -in "$tmp/testkey.pk8" -out "$tmp/testkey.key"
openssl pkcs12 -export -in "$tmp/testkey.x509.pem" -inkey "$tmp/testkey.key" \
    -name aosp-testkey -out "$tmp/testkey.p12" -passout pass:android
keytool -importkeystore \
    -srckeystore "$tmp/testkey.p12" -srcstoretype PKCS12 -srcstorepass android \
    -srcalias aosp-testkey -srckeypass android \
    -deststoretype JKS -destkeystore "$out" -deststorepass android \
    -destalias aosp-testkey -destkeypass android -noprompt
echo "Wrote $out (alias aosp-testkey, store/key password android)"
