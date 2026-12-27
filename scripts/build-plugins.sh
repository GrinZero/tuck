#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
PLUGIN_DIR="$ROOT_DIR/plugins/side-chord"
SYS_DIR="$ROOT_DIR/plugins/tuck-sys"
INCLUDE_DIR="$PLUGIN_DIR/include"

# Ensure nsgo_nativeext.h is up to date from the pinned go.mod module when available.
if command -v go >/dev/null 2>&1; then
  NSGO_DIR="$(GOTOOLCHAIN=go1.27.5 go list -m -f '{{.Dir}}' github.com/nsgo-dev/nsgo 2>/dev/null || true)"
  if [[ -n "$NSGO_DIR" && -f "$NSGO_DIR/nativeext/include/nsgo_nativeext.h" ]]; then
    mkdir -p "$INCLUDE_DIR"
    install -m 644 "$NSGO_DIR/nativeext/include/nsgo_nativeext.h" "$INCLUDE_DIR/nsgo_nativeext.h"
  fi
fi

ARCH="$(uname -m)"
if [[ "$ARCH" == "arm64" ]]; then
  TARGET_KEY="macos_arm64"
  LIB_REL="lib/macos-arm64/libside_chord.dylib"
  SYS_LIB_REL="lib/macos-arm64/libtuck_sys.dylib"
else
  TARGET_KEY="macos_x64"
  LIB_REL="lib/macos-x64/libside_chord.dylib"
  SYS_LIB_REL="lib/macos-x64/libtuck_sys.dylib"
fi

# 1. Build side-chord nativeext plugin (.dylib + SHA-256 manifest)
OUT_PATH="$PLUGIN_DIR/$LIB_REL"
mkdir -p "$(dirname "$OUT_PATH")"

clang -shared -fPIC -O2 -fobjc-arc \
  -Wall -Wextra -Werror \
  -I"$INCLUDE_DIR" \
  -I"$PLUGIN_DIR/src" \
  -framework Foundation \
  -framework CoreFoundation \
  -framework CoreGraphics \
  -framework ApplicationServices \
  -framework IOKit \
  -install_name "@rpath/libside_chord.dylib" \
  -o "$OUT_PATH" \
  "$PLUGIN_DIR/src/chord_fsm.c" \
  "$PLUGIN_DIR/src/hid_probe.m" \
  "$PLUGIN_DIR/src/event_tap.m" \
  "$PLUGIN_DIR/src/plugin_entry.m"

SHA256="$(shasum -a 256 "$OUT_PATH" | awk '{print $1}')"

cat > "$PLUGIN_DIR/nsgo-extension.yaml" <<EOF
schema_version: 1
id: dev.grinzero.tuck.side-chord
name: 双侧键 3×2 和弦引擎
version: 0.3.0
abi:
  major: 1
  minor: 0
unload_policy: resident
capabilities:
  required:
    - host_service
  optional:
    - log
    - engine_post
    - resources
targets:
  ${TARGET_KEY}:
    path: ${LIB_REL}
    format: dylib
    sha256: "${SHA256}"
EOF

echo "Built $OUT_PATH"
echo "Manifest updated: $PLUGIN_DIR/nsgo-extension.yaml (sha256=${SHA256})"

# 2. Build unified purego macOS system helper (IOKit KeepAwake, NSStatusItem MenuBar, CGWindowList & NSPasteboard Capture)
SYS_OUT_PATH="$SYS_DIR/$SYS_LIB_REL"
mkdir -p "$(dirname "$SYS_OUT_PATH")"

clang -shared -fPIC -O2 -fobjc-arc \
  -Wall -Wextra -Werror \
  -framework Cocoa \
  -framework Foundation \
  -framework CoreFoundation \
  -framework CoreGraphics \
  -framework ApplicationServices \
  -framework QuartzCore \
  -framework ScreenCaptureKit \
  -framework IOKit \
  -install_name "@rpath/libtuck_sys.dylib" \
  -o "$SYS_OUT_PATH" \
  "$SYS_DIR/src/tuck_sys.m" \
  "$SYS_DIR/src/tuck_capture.m"

echo "Built $SYS_OUT_PATH"
