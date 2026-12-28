#!/usr/bin/env bash
set -euo pipefail

# Installs a built Tuck.app bundle into /Applications/Tuck.app cleanly for stable
# bundle identity, macOS TCC permissions, and SMAppService launch-at-login support.
# Usage:
#   ./scripts/install-app.sh [--source /path/to/Tuck.app] [--target /Applications/Tuck.app] [--dry-run]

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=scripts/codesign-lib.sh
source "$ROOT_DIR/scripts/codesign-lib.sh"
SOURCE_APP=""
TARGET_APP="/Applications/Tuck.app"
DRY_RUN=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --source)
      SOURCE_APP="${2:-}"
      shift 2
      ;;
    --target)
      TARGET_APP="${2:-}"
      shift 2
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    -h|--help)
      echo "Usage: $0 [--source /path/to/Tuck.app] [--target /Applications/Tuck.app] [--dry-run]"
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done

if [[ -z "$SOURCE_APP" ]]; then
  SOURCE_APP="$(find "$ROOT_DIR/dist" -maxdepth 3 -name "Tuck.app" -print -quit 2>/dev/null || true)"
fi

if [[ -z "$SOURCE_APP" || ! -d "$SOURCE_APP" ]]; then
  echo "ERROR: Tuck.app not found. Run ./scripts/build-app.sh first or pass --source <path>." >&2
  exit 1
fi

if [[ ! -f "$SOURCE_APP/Contents/Info.plist" || ! -x "$SOURCE_APP/Contents/MacOS/Tuck" ]]; then
  echo "ERROR: Invalid app bundle at $SOURCE_APP" >&2
  exit 1
fi

SIG_SUMMARY="$(describe_app_signature "$SOURCE_APP")"
echo "==> Source bundle: $SOURCE_APP"
echo "==> Signature    : $SIG_SUMMARY"
echo "==> Target bundle: $TARGET_APP"

if [[ "$DRY_RUN" -eq 1 ]]; then
  verify_app_bundle "$SOURCE_APP" "dev.pocketlake.tuck"
  echo "[dry-run] Verified source bundle, embedded .dylibs, manifests, and signature. No files were modified."
  exit 0
fi

TARGET_DIR="$(dirname "$TARGET_APP")"
STAGING_APP="${TARGET_APP}.staging.$$"

rm -rf "$STAGING_APP"
ditto "$SOURCE_APP" "$STAGING_APP"
verify_app_bundle "$STAGING_APP" "dev.pocketlake.tuck"

if [[ -d "$TARGET_APP" ]]; then
  rm -rf "$TARGET_APP"
fi
mv "$STAGING_APP" "$TARGET_APP"

echo "==> Installed successfully: $TARGET_APP"
echo "==> Launch with: open -a \"$TARGET_APP\""
echo "==> Tip: Enable '登录时自动启动' in Tuck Settings -> 全局设置与诊断."
