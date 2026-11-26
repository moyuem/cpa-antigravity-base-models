#!/usr/bin/env bash
# Build the plugin for the current platform (Linux .so / macOS .dylib).
# Usage: ./build.sh [OUT_DIR]   (default: dist)
# Cross-compile a Windows DLL from Linux/macOS with zig:
#   CC="zig cc -target x86_64-windows-gnu" GOOS=windows GOARCH=amd64 ./build.sh
set -euo pipefail
cd "$(dirname "$0")"

OUT_DIR="${1:-dist}"
GOOS="${GOOS:-$(go env GOOS)}"
GOARCH="${GOARCH:-$(go env GOARCH)}"
case "$GOOS" in
  windows) EXT=dll ;;
  darwin)  EXT=dylib ;;
  *)       EXT=so ;;
esac

# Pin a baseline instruction set so the binary runs on older CPUs too.
if [ "$GOARCH" = "amd64" ]; then
  export GOAMD64="${GOAMD64:-v1}"
fi

if [ "$GOOS" = "$(go env GOHOSTOS)" ] && [ "$GOARCH" = "$(go env GOHOSTARCH)" ]; then
  go test ./...
fi

TARGET="$OUT_DIR/$GOOS/$GOARCH"
mkdir -p "$TARGET"
CGO_ENABLED=1 GOOS="$GOOS" GOARCH="$GOARCH" \
  go build -trimpath -ldflags="-s -w" -buildmode=c-shared -o "$TARGET/antigravity-base-models.$EXT" .
rm -f "$TARGET/antigravity-base-models.h"
echo "Built $TARGET/antigravity-base-models.$EXT"
