#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT_DIR"

echo "==> Step 1: Building nativeext & purego system libraries (.dylib)"
./scripts/build-plugins.sh

echo "==> Step 2: Building macOS arm64 Tuck.app bundle with nsgo"
rm -rf "$ROOT_DIR/dist"
GOTOOLCHAIN=go1.27.5 nsgo build -target macos_arm64 -output "$ROOT_DIR/dist" "$ROOT_DIR"

APP_BUNDLE="$(find "$ROOT_DIR/dist" -maxdepth 3 -name "*.app" -print -quit)"
if [[ -z "$APP_BUNDLE" ]]; then
  echo "ERROR: no .app bundle found under $ROOT_DIR/dist" >&2
  exit 1
fi

echo "==> Step 3: Embedding built-in native plugins & system bridge into $APP_BUNDLE/Contents/Resources/plugins"
DEST_SIDE="$APP_BUNDLE/Contents/Resources/plugins/side-chord"
rm -rf "$DEST_SIDE"
mkdir -p "$DEST_SIDE/lib/macos-arm64"
cp "$ROOT_DIR/plugins/side-chord/nsgo-extension.yaml" "$DEST_SIDE/nsgo-extension.yaml"
cp "$ROOT_DIR/plugins/side-chord/lib/macos-arm64/libside_chord.dylib" "$DEST_SIDE/lib/macos-arm64/libside_chord.dylib"

DEST_DPI="$APP_BUNDLE/Contents/Resources/plugins/mouse-dpi"
rm -rf "$DEST_DPI"
mkdir -p "$DEST_DPI/lib/macos-arm64"
cp "$ROOT_DIR/plugins/mouse-dpi/nsgo-extension.yaml" "$DEST_DPI/nsgo-extension.yaml"
cp "$ROOT_DIR/plugins/mouse-dpi/lib/macos-arm64/libmouse_dpi.dylib" "$DEST_DPI/lib/macos-arm64/libmouse_dpi.dylib"

DEST_SYS="$APP_BUNDLE/Contents/Resources/plugins/tuck-sys"
rm -rf "$DEST_SYS"
mkdir -p "$DEST_SYS/lib/macos-arm64"
cp "$ROOT_DIR/plugins/tuck-sys/lib/macos-arm64/libtuck_sys.dylib" "$DEST_SYS/lib/macos-arm64/libtuck_sys.dylib"

echo "==> Step 4: Re-applying ad-hoc codesign after embedding native libraries"
codesign --force --deep --sign - "$APP_BUNDLE"

echo "==> Build complete: $APP_BUNDLE"
ls -la "$APP_BUNDLE/Contents/MacOS" "$DEST_SIDE" "$DEST_DPI" "$DEST_SYS/lib/macos-arm64"
