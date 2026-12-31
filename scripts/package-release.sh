#!/usr/bin/env bash
set -euo pipefail

# Packages a built and signed Tuck.app bundle into release artifacts:
#   - Tuck-<version>-macos-<arch>.dmg (with Tuck.app, Applications symlink, LICENSE)
#   - Tuck-<version>-macos-<arch>.zip (ditto archive preserving signatures/resources)
#   - SHA256SUMS.txt
#
# Compatible with macOS system Bash 3.2+.

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=scripts/codesign-lib.sh
source "$ROOT_DIR/scripts/codesign-lib.sh"

APP_BUNDLE=""
OUT_DIR="$ROOT_DIR/dist/release"
REQUESTED_VERSION=""
REQUESTED_SIGN_IDENTITY=""
REBUILD=0

usage() {
  cat <<'EOF'
Usage: ./scripts/package-release.sh [options]

Options:
  --app <path>       Path to built Tuck.app (default: auto-detect under dist/)
  --version <ver>    Release version string (e.g. 0.3.6 or v0.3.6; default: from Info.plist / nsgo.yaml)
  --out-dir <dir>    Output directory for release artifacts (default: ./dist/release)
  --sign <identity>  Override TUCK_CODESIGN_IDENTITY when rebuilding (use '-' for ad-hoc)
  --rebuild          Run ./scripts/build-app.sh before packaging
  -h, --help         Show this help message
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --app)
      [[ $# -ge 2 ]] || { echo "ERROR: --app requires a value" >&2; exit 1; }
      APP_BUNDLE="$2"
      shift 2
      ;;
    --version)
      [[ $# -ge 2 ]] || { echo "ERROR: --version requires a value" >&2; exit 1; }
      REQUESTED_VERSION="$2"
      shift 2
      ;;
    --out-dir)
      [[ $# -ge 2 ]] || { echo "ERROR: --out-dir requires a value" >&2; exit 1; }
      OUT_DIR="$2"
      shift 2
      ;;
    --sign)
      [[ $# -ge 2 ]] || { echo "ERROR: --sign requires a value" >&2; exit 1; }
      REQUESTED_SIGN_IDENTITY="$2"
      shift 2
      ;;
    --rebuild)
      REBUILD=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "ERROR: Unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

case "$OUT_DIR" in
  /*) ;;
  *) OUT_DIR="$ROOT_DIR/$OUT_DIR" ;;
esac

if [[ -n "$REQUESTED_SIGN_IDENTITY" ]]; then
  export TUCK_CODESIGN_IDENTITY="$REQUESTED_SIGN_IDENTITY"
fi

if [[ "$REBUILD" -eq 1 ]]; then
  "$ROOT_DIR/scripts/build-app.sh"
fi

if [[ -z "$APP_BUNDLE" ]]; then
  APP_BUNDLE="$(find "$ROOT_DIR/dist" -maxdepth 3 -name "Tuck.app" -print -quit 2>/dev/null || true)"
fi

if [[ -z "$APP_BUNDLE" || ! -d "$APP_BUNDLE" ]]; then
  echo "ERROR: Tuck.app not found. Run ./scripts/build-app.sh first or pass --rebuild / --app <path>." >&2
  exit 1
fi

ARCH="$(uname -m)"
if [[ "$ARCH" == "arm64" ]]; then
  ARCH_DIR="macos-arm64"
else
  ARCH_DIR="macos-x64"
fi

PLIST_PATH="$APP_BUNDLE/Contents/Info.plist"
MAIN_BIN="$APP_BUNDLE/Contents/MacOS/Tuck"
LICENSE_PATH="$ROOT_DIR/LICENSE"

for req_file in \
  "$PLIST_PATH" \
  "$LICENSE_PATH" \
  "$APP_BUNDLE/Contents/Resources/plugins/side-chord/nsgo-extension.yaml" \
  "$APP_BUNDLE/Contents/Resources/plugins/side-chord/lib/${ARCH_DIR}/libside_chord.dylib" \
  "$APP_BUNDLE/Contents/Resources/plugins/mouse-dpi/nsgo-extension.yaml" \
  "$APP_BUNDLE/Contents/Resources/plugins/mouse-dpi/lib/${ARCH_DIR}/libmouse_dpi.dylib" \
  "$APP_BUNDLE/Contents/Resources/plugins/tuck-sys/lib/${ARCH_DIR}/libtuck_sys.dylib"
do
  if [[ ! -s "$req_file" ]]; then
    echo "ERROR: Missing or empty required file: $req_file" >&2
    exit 1
  fi
done

if [[ ! -x "$MAIN_BIN" ]]; then
  echo "ERROR: Missing executable at $MAIN_BIN" >&2
  exit 1
fi

echo "==> Verifying Info.plist and bundle signature: $APP_BUNDLE"
plutil -lint "$PLIST_PATH"
verify_app_bundle "$APP_BUNDLE" "dev.pocketlake.tuck"
SIG_SUMMARY="$(describe_app_signature "$APP_BUNDLE")"
echo "    Signature : $SIG_SUMMARY"

VERSION="${REQUESTED_VERSION#v}"
if [[ -z "$VERSION" ]]; then
  VERSION="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$PLIST_PATH" 2>/dev/null || true)"
fi
if [[ -z "$VERSION" && -f "$ROOT_DIR/nsgo.yaml" ]]; then
  VERSION="$(awk -F: '/^[[:space:]]*version[[:space:]]*:/ { gsub(/["'\''[:space:]]/, "", $2); print $2; exit }' "$ROOT_DIR/nsgo.yaml")"
fi
if [[ -z "$VERSION" ]]; then
  echo "ERROR: Unable to determine release version from --version, Info.plist, or nsgo.yaml" >&2
  exit 1
fi

DMG_NAME="Tuck-${VERSION}-macos-${ARCH}.dmg"
ZIP_NAME="Tuck-${VERSION}-macos-${ARCH}.zip"
OUT_DMG="$OUT_DIR/$DMG_NAME"
OUT_ZIP="$OUT_DIR/$ZIP_NAME"
SUMS_FILE="$OUT_DIR/SHA256SUMS.txt"

mkdir -p "$OUT_DIR"
rm -f "$OUT_DMG" "$OUT_ZIP" "$SUMS_FILE"

STAGING_DIR="$(mktemp -d "$OUT_DIR/.dmg-staging.XXXXXX")"
VERIFY_DIR="$(mktemp -d "${TMPDIR:-/tmp}/tuck-zip-verify.XXXXXX")"
cleanup() {
  rm -rf "$STAGING_DIR" "$VERIFY_DIR"
}
trap cleanup EXIT

echo "==> Creating ZIP archive: $OUT_ZIP"
ditto -c -k --sequesterRsrc --keepParent "$APP_BUNDLE" "$OUT_ZIP"

echo "==> Verifying ZIP extraction & bundle signature"
ditto -x -k "$OUT_ZIP" "$VERIFY_DIR"
verify_app_bundle "$VERIFY_DIR/Tuck.app" "dev.pocketlake.tuck"

echo "==> Preparing DMG staging directory (Tuck.app + Applications symlink + LICENSE)"
ditto "$APP_BUNDLE" "$STAGING_DIR/Tuck.app"
cp "$LICENSE_PATH" "$STAGING_DIR/LICENSE"
ln -s /Applications "$STAGING_DIR/Applications"

echo "==> Creating DMG image: $OUT_DMG"
DMG_CREATED=0
for attempt in 1 2 3; do
  if hdiutil create \
    -volname "Tuck ${VERSION}" \
    -srcfolder "$STAGING_DIR" \
    -ov \
    -format UDZO \
    -imagekey zlib-level=9 \
    "$OUT_DMG"; then
    DMG_CREATED=1
    break
  fi
  echo "WARN: hdiutil create attempt ${attempt} failed; retrying in 2s..." >&2
  rm -f "$OUT_DMG"
  sleep 2
done

if [[ "$DMG_CREATED" -ne 1 ]]; then
  echo "ERROR: Failed to create DMG image after 3 attempts" >&2
  exit 1
fi

echo "==> Verifying DMG image integrity"
hdiutil verify "$OUT_DMG"

echo "==> Generating and verifying SHA256SUMS.txt"
(
  cd "$OUT_DIR"
  shasum -a 256 "$DMG_NAME" "$ZIP_NAME" > SHA256SUMS.txt
  shasum -a 256 -c SHA256SUMS.txt
)

echo "==> Release packaging complete:"
ls -lh "$OUT_DMG" "$OUT_ZIP" "$SUMS_FILE"
