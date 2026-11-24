#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
# Build only; never connects to USB or deploys to a speaker.
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
OUT="$ROOT/dist"
mkdir -p "$OUT"
cd "$ROOT/client"
for command in lx04-agent lx04-bootstrap lx04-netcheck lx04-searchcheck lx04-websetup; do
    CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
        go build -trimpath -ldflags='-s -w' -o "$OUT/$command" "./cmd/$command"
done
# The PIN player is a tiny prebuilt dex (see java/com/lx04/Say.java). It is
# architecture independent, so it ships as-is instead of being rebuilt in CI.
cp "$ROOT/java/pinsay.dex" "$OUT/pinsay.dex"
python3 - "$OUT" <<'PY'
import hashlib, pathlib, sys
out = pathlib.Path(sys.argv[1])
names = ['lx04-agent', 'lx04-bootstrap', 'lx04-netcheck', 'lx04-searchcheck', 'lx04-websetup', 'pinsay.dex']
lines = [f'{hashlib.sha256((out / name).read_bytes()).hexdigest()}  {name}' for name in names]
(out / 'SHA256SUMS').write_text('\n'.join(lines) + '\n')
print('ARMv7 binaries, pinsay.dex and SHA256SUMS written to dist/. No device operations.')
PY
