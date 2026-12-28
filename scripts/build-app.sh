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

SIGN_IDENTITY="${TUCK_CODESIGN_IDENTITY:--}"
echo "==> Step 4: Signing $APP_BUNDLE (identity: ${SIGN_IDENTITY})"
codesign --force --deep --sign "$SIGN_IDENTITY" "$APP_BUNDLE"

echo "==> Step 5: Verifying Bundle ID & codesign identity"
EXPECTED_BUNDLE_ID="dev.pocketlake.tuck"
ACTUAL_BUNDLE_ID="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$APP_BUNDLE/Contents/Info.plist" 2>/dev/null || true)"
if [[ "$ACTUAL_BUNDLE_ID" != "$EXPECTED_BUNDLE_ID" ]]; then
  echo "ERROR: CFBundleIdentifier mismatch: got '${ACTUAL_BUNDLE_ID}', expected '${EXPECTED_BUNDLE_ID}'" >&2
  exit 1
fi
codesign --verify --deep --strict "$APP_BUNDLE"
echo "    Bundle ID : $ACTUAL_BUNDLE_ID (v0.3.1+; legacy v0.3.0 used dev.grinzero.tuck)"
if [[ "$SIGN_IDENTITY" == "-" ]]; then
  echo "    Signature : ad-hoc (-) — macOS TCC (Input Monitoring / Accessibility) may require re-toggling after rebuild."
  echo "                Tip: set TUCK_CODESIGN_IDENTITY='<Your Dev Cert>' to preserve TCC grants across rebuilds."
else
  echo "    Signature : $SIGN_IDENTITY"
fi

echo "==> Build complete: $APP_BUNDLE"
ls -la "$APP_BUNDLE/Contents/MacOS" "$DEST_SIDE" "$DEST_DPI" "$DEST_SYS/lib/macos-arm64"
