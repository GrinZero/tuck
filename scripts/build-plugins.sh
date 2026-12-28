#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
SYS_DIR="$ROOT_DIR/plugins/tuck-sys"

NSGO_HEADER=""
if command -v go >/dev/null 2>&1; then
  NSGO_DIR="$(GOTOOLCHAIN=go1.27.5 go list -m -f '{{.Dir}}' github.com/nsgo-dev/nsgo 2>/dev/null || true)"
  if [[ -n "$NSGO_DIR" && -f "$NSGO_DIR/nativeext/include/nsgo_nativeext.h" ]]; then
    NSGO_HEADER="$NSGO_DIR/nativeext/include/nsgo_nativeext.h"
  fi
fi

ARCH="$(uname -m)"
if [[ "$ARCH" == "arm64" ]]; then
  TARGET_KEY="macos_arm64"
  ARCH_DIR="macos-arm64"
else
  TARGET_KEY="macos_x64"
  ARCH_DIR="macos-x64"
fi

sync_header() {
  local inc_dir="$1"
  mkdir -p "$inc_dir"
  if [[ -n "$NSGO_HEADER" ]]; then
    install -m 644 "$NSGO_HEADER" "$inc_dir/nsgo_nativeext.h"
  fi
}

# 1. Build Plugin #1: side-chord
SIDE_DIR="$ROOT_DIR/plugins/side-chord"
SIDE_INC="$SIDE_DIR/include"
sync_header "$SIDE_INC"

SIDE_REL="lib/${ARCH_DIR}/libside_chord.dylib"
SIDE_OUT="$SIDE_DIR/$SIDE_REL"
mkdir -p "$(dirname "$SIDE_OUT")"

clang -shared -fPIC -O2 -fobjc-arc \
  -Wall -Wextra -Werror \
  -I"$SIDE_INC" \
  -I"$SIDE_DIR/src" \
  -framework Foundation \
  -framework CoreFoundation \
  -framework CoreGraphics \
  -framework ApplicationServices \
  -framework IOKit \
  -install_name "@rpath/libside_chord.dylib" \
  -o "$SIDE_OUT" \
  "$SIDE_DIR/src/chord_fsm.c" \
  "$SIDE_DIR/src/hid_probe.m" \
  "$SIDE_DIR/src/event_tap.m" \
  "$SIDE_DIR/src/plugin_entry.m"

SIDE_SHA="$(shasum -a 256 "$SIDE_OUT" | awk '{print $1}')"

cat > "$SIDE_DIR/nsgo-extension.yaml" <<EOF
schema_version: 1
id: dev.pocketlake.tuck.side-chord
name: 双侧键 3×2 和弦引擎
version: 0.3.2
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
    path: ${SIDE_REL}
    format: dylib
    sha256: "${SIDE_SHA}"
EOF

echo "Built $SIDE_OUT"
echo "Manifest updated: $SIDE_DIR/nsgo-extension.yaml (sha256=${SIDE_SHA})"

# 2. Build Plugin #2: mouse-dpi (HID++ 2.0)
DPI_DIR="$ROOT_DIR/plugins/mouse-dpi"
DPI_INC="$DPI_DIR/include"
sync_header "$DPI_INC"

DPI_REL="lib/${ARCH_DIR}/libmouse_dpi.dylib"
DPI_OUT="$DPI_DIR/$DPI_REL"
mkdir -p "$(dirname "$DPI_OUT")"

clang -shared -fPIC -O2 -fobjc-arc \
  -Wall -Wextra -Werror \
  -I"$DPI_INC" \
  -I"$DPI_DIR/src" \
  -framework Foundation \
  -framework CoreFoundation \
  -framework IOKit \
  -framework Security \
  -install_name "@rpath/libmouse_dpi.dylib" \
  -o "$DPI_OUT" \
  "$DPI_DIR/src/hidpp20.c" \
  "$DPI_DIR/src/hid_transport.m" \
  "$DPI_DIR/src/plugin_entry.m"

DPI_SHA="$(shasum -a 256 "$DPI_OUT" | awk '{print $1}')"

cat > "$DPI_DIR/nsgo-extension.yaml" <<EOF
schema_version: 1
id: dev.pocketlake.tuck.mouse-dpi
name: 鼠标 DPI（HID++ 2.0）
version: 0.3.2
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
    path: ${DPI_REL}
    format: dylib
    sha256: "${DPI_SHA}"
EOF

echo "Built $DPI_OUT"
echo "Manifest updated: $DPI_DIR/nsgo-extension.yaml (sha256=${DPI_SHA})"

# 3. Build unified purego macOS system helper (IOKit KeepAwake, NSStatusItem MenuBar, Snipaste Capture & Pin)
SYS_LIB_REL="lib/${ARCH_DIR}/libtuck_sys.dylib"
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
  "$SYS_DIR/src/tuck_menubar.m" \
  "$SYS_DIR/src/tuck_capture.m"

echo "Built $SYS_OUT_PATH"
