#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
# Regenerate java/pinsay.dex from java/com/lx04/Say.java. The dex is committed
# because it is CPU-architecture independent (ART compiles it on device), so CI
# does not build it. Run this only after editing the Java source; it needs a JDK
# and an Android SDK (android.jar + d8).
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
SDK=${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}
if [ -z "$SDK" ]; then
    echo "ANDROID_HOME or ANDROID_SDK_ROOT must point at an Android SDK" >&2
    exit 2
fi
ANDROID_JAR=$(ls "$SDK"/platforms/android-*/android.jar 2>/dev/null | sort -V | tail -1)
D8=$(ls "$SDK"/build-tools/*/d8 2>/dev/null | sort -V | tail -1)
if [ -z "$ANDROID_JAR" ] || [ -z "$D8" ]; then
    echo "android.jar or d8 not found under $SDK" >&2
    exit 2
fi
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$TMP/classes"
javac -source 8 -target 8 -classpath "$ANDROID_JAR" -d "$TMP/classes" "$ROOT/java/com/lx04/Say.java"
JAVA_HOME=${JAVA_HOME:-$(dirname "$(dirname "$(command -v javac)")")} "$D8" \
    --min-api 27 --output "$TMP" "$TMP/classes/com/lx04/Say.class"
mv -f "$TMP/classes.dex" "$ROOT/java/pinsay.dex"
echo "java/pinsay.dex updated."
