#!/usr/bin/env bash
# Shared macOS code signing helpers for Tuck local builds and CI packaging.
# Compatible with macOS system Bash 3.2+.
#
# Identity resolution order:
#   1. TUCK_CODESIGN_IDENTITY env var (explicit override; "-" forces ad-hoc)
#   2. CODESIGN_IDENTITY env var (standard override; "-" forces ad-hoc)
#   3. Keychain auto-discovery via `security find-identity -v -p codesigning`:
#      - Prefer valid "Developer ID Application: ..." (using 40-hex SHA-1 to avoid ambiguity)
#      - Fall back to valid "Apple Development: ..." (using 40-hex SHA-1)
#   4. Smooth fallback to "-" (ad-hoc) when no valid signing identity is available.

tuck_trim_ws() {
  local s="$1"
  s="${s#"${s%%[![:space:]]*}"}"
  s="${s%"${s##*[![:space:]]}"}"
  printf '%s' "$s"
}

# Parses `security find-identity -v -p codesigning` output on stdin.
# Prints "<sha1>\t<label>\t<source>" for the preferred valid identity, or empty if none.
tuck_select_keychain_identity() {
  awk '
    !/\(CSSMERR_/ && /^[[:space:]]*[0-9]+\)[[:space:]]+[0-9A-Fa-f]{40}[[:space:]]+"[^"]+"/ {
      sha = $2
      q1 = index($0, "\"")
      rest = substr($0, q1 + 1)
      q2 = index(rest, "\"")
      if (q1 == 0 || q2 == 0) next
      label = substr(rest, 1, q2 - 1)
      if (dev_id_sha == "" && index(label, "Developer ID Application:") == 1) {
        dev_id_sha = sha
        dev_id_label = label
      } else if (apple_dev_sha == "" && index(label, "Apple Development:") == 1) {
        apple_dev_sha = sha
        apple_dev_label = label
      }
    }
    END {
      if (dev_id_sha != "") {
        printf "%s\t%s\t%s\n", dev_id_sha, dev_id_label, "keychain:Developer ID Application"
      } else if (apple_dev_sha != "") {
        printf "%s\t%s\t%s\n", apple_dev_sha, apple_dev_label, "keychain:Apple Development"
      }
    }
  '
}

# Resolves the signing identity and sets:
#   RESOLVED_CODESIGN_IDENTITY  - value passed to `codesign --sign` (SHA-1, explicit name, or "-")
#   RESOLVED_CODESIGN_LABEL     - human-readable label for logs
#   RESOLVED_CODESIGN_SOURCE    - origin tag (env:*, keychain:*, or fallback:ad-hoc)
resolve_codesign_identity() {
  local explicit_tuck explicit_std security_bin raw_identities selected
  explicit_tuck="$(tuck_trim_ws "${TUCK_CODESIGN_IDENTITY:-}")"
  explicit_std="$(tuck_trim_ws "${CODESIGN_IDENTITY:-}")"

  if [[ -n "$explicit_tuck" ]]; then
    RESOLVED_CODESIGN_IDENTITY="$explicit_tuck"
    if [[ "$explicit_tuck" == "-" ]]; then
      RESOLVED_CODESIGN_LABEL="ad-hoc (-)"
    else
      RESOLVED_CODESIGN_LABEL="$explicit_tuck"
    fi
    RESOLVED_CODESIGN_SOURCE="env:TUCK_CODESIGN_IDENTITY"
    return 0
  fi

  if [[ -n "$explicit_std" ]]; then
    RESOLVED_CODESIGN_IDENTITY="$explicit_std"
    if [[ "$explicit_std" == "-" ]]; then
      RESOLVED_CODESIGN_LABEL="ad-hoc (-)"
    else
      RESOLVED_CODESIGN_LABEL="$explicit_std"
    fi
    RESOLVED_CODESIGN_SOURCE="env:CODESIGN_IDENTITY"
    return 0
  fi

  security_bin="${TUCK_SECURITY_BIN:-security}"
  raw_identities=""
  if command -v "$security_bin" >/dev/null 2>&1 || [[ -x "$security_bin" ]]; then
    raw_identities="$("$security_bin" find-identity -v -p codesigning 2>/dev/null || true)"
  fi

  selected="$(printf '%s\n' "$raw_identities" | tuck_select_keychain_identity)"
  if [[ -n "$selected" ]]; then
    IFS=$'\t' read -r RESOLVED_CODESIGN_IDENTITY RESOLVED_CODESIGN_LABEL RESOLVED_CODESIGN_SOURCE <<EOF
$selected
EOF
    return 0
  fi

  RESOLVED_CODESIGN_IDENTITY="-"
  RESOLVED_CODESIGN_LABEL="ad-hoc (-)"
  RESOLVED_CODESIGN_SOURCE="fallback:ad-hoc"
}

# Refreshes sha256 digests in bundled nsgo-extension.yaml manifests after signing .dylibs,
# so NSGo nativeext runtime SHA-256 verification matches the signed .dylib binaries
# before the outer .app bundle seals Contents/Resources.
refresh_bundle_plugin_manifests() {
  local app_bundle="$1"
  local plugins_root="$app_bundle/Contents/Resources/plugins"
  if [[ ! -d "$plugins_root" ]]; then
    return 0
  fi

  local manifest manifest_dir tmp_manifest line stripped rel_path target_file new_sha indent
  while IFS= read -r manifest; do
    [[ -z "$manifest" ]] && continue
    manifest_dir="$(dirname "$manifest")"
    tmp_manifest="${manifest}.tmp.$$"
    rel_path=""
    : > "$tmp_manifest"

    while IFS= read -r line || [[ -n "$line" ]]; do
      stripped="$(tuck_trim_ws "$line")"
      case "$stripped" in
        path:*)
          rel_path="$(tuck_trim_ws "${stripped#path:}")"
          rel_path="${rel_path#\"}"
          rel_path="${rel_path%\"}"
          rel_path="${rel_path#\'}"
          rel_path="${rel_path%\'}"
          printf '%s\n' "$line" >> "$tmp_manifest"
          ;;
        sha256:*)
          if [[ -n "$rel_path" && -f "$manifest_dir/$rel_path" ]]; then
            target_file="$manifest_dir/$rel_path"
            new_sha="$(shasum -a 256 "$target_file" | awk '{print $1}')"
            indent="${line%%[^[:space:]]*}"
            printf '%ssha256: "%s"\n' "$indent" "$new_sha" >> "$tmp_manifest"
            rel_path=""
          else
            printf '%s\n' "$line" >> "$tmp_manifest"
          fi
          ;;
        *)
          printf '%s\n' "$line" >> "$tmp_manifest"
          ;;
      esac
    done < "$manifest"

    mv "$tmp_manifest" "$manifest"
  done < <(find "$plugins_root" -type f -name "nsgo-extension.yaml" | LC_ALL=C sort)
}

# Verifies that every bundled nsgo-extension.yaml sha256 matches its signed .dylib on disk.
verify_bundle_plugin_manifests() {
  local app_bundle="$1"
  local plugins_root="$app_bundle/Contents/Resources/plugins"
  if [[ ! -d "$plugins_root" ]]; then
    return 0
  fi

  local manifest manifest_dir line stripped rel_path expected_sha actual_sha target_file
  while IFS= read -r manifest; do
    [[ -z "$manifest" ]] && continue
    manifest_dir="$(dirname "$manifest")"
    rel_path=""

    while IFS= read -r line || [[ -n "$line" ]]; do
      stripped="$(tuck_trim_ws "$line")"
      case "$stripped" in
        path:*)
          rel_path="$(tuck_trim_ws "${stripped#path:}")"
          rel_path="${rel_path#\"}"
          rel_path="${rel_path%\"}"
          rel_path="${rel_path#\'}"
          rel_path="${rel_path%\'}"
          ;;
        sha256:*)
          if [[ -n "$rel_path" && -f "$manifest_dir/$rel_path" ]]; then
            target_file="$manifest_dir/$rel_path"
            expected_sha="$(tuck_trim_ws "${stripped#sha256:}")"
            expected_sha="${expected_sha#\"}"
            expected_sha="${expected_sha%\"}"
            expected_sha="${expected_sha#\'}"
            expected_sha="${expected_sha%\'}"
            actual_sha="$(shasum -a 256 "$target_file" | awk '{print $1}')"
            if [[ "$expected_sha" != "$actual_sha" ]]; then
              echo "ERROR: manifest sha256 mismatch in $manifest for $rel_path: manifest=${expected_sha}, actual=${actual_sha}" >&2
              return 1
            fi
            rel_path=""
          fi
          ;;
      esac
    done < "$manifest"
  done < <(find "$plugins_root" -type f -name "nsgo-extension.yaml" | LC_ALL=C sort)
}

# Signs a macOS .app bundle inside-out:
#   1. All embedded .dylib libraries
#   2. Refresh bundled nsgo-extension.yaml sha256 digests to match signed .dylibs
#   3. Nested .framework bundles (if any)
#   4. Main executable(s) under Contents/MacOS
#   5. Outer .app bundle
sign_app_bundle() {
  local app_bundle="$1"
  local sign_identity="$2"
  local codesign_bin="${TUCK_CODESIGN_BIN:-codesign}"

  if [[ ! -d "$app_bundle/Contents" ]]; then
    echo "ERROR: invalid app bundle (missing Contents): $app_bundle" >&2
    return 1
  fi

  local dylib
  while IFS= read -r dylib; do
    [[ -z "$dylib" ]] && continue
    "$codesign_bin" --force --sign "$sign_identity" "$dylib"
  done < <(find "$app_bundle/Contents" -type f -name "*.dylib" | LC_ALL=C sort)

  refresh_bundle_plugin_manifests "$app_bundle"

  if [[ -d "$app_bundle/Contents/Frameworks" ]]; then
    local fw
    while IFS= read -r fw; do
      [[ -z "$fw" ]] && continue
      "$codesign_bin" --force --sign "$sign_identity" "$fw"
    done < <(find "$app_bundle/Contents/Frameworks" -maxdepth 1 -type d -name "*.framework" | LC_ALL=C sort)
  fi

  local main_exec="" primary_bin="" bin
  if [[ -f "$app_bundle/Contents/Info.plist" && -x /usr/libexec/PlistBuddy ]]; then
    main_exec="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleExecutable' "$app_bundle/Contents/Info.plist" 2>/dev/null || true)"
  fi
  if [[ -n "$main_exec" && -f "$app_bundle/Contents/MacOS/$main_exec" ]]; then
    primary_bin="$app_bundle/Contents/MacOS/$main_exec"
    "$codesign_bin" --force --sign "$sign_identity" "$primary_bin"
  fi
  if [[ -d "$app_bundle/Contents/MacOS" ]]; then
    while IFS= read -r bin; do
      [[ -z "$bin" ]] && continue
      if [[ "$bin" == "$primary_bin" ]]; then
        continue
      fi
      if [[ -x "$bin" ]]; then
        "$codesign_bin" --force --sign "$sign_identity" "$bin"
      fi
    done < <(find "$app_bundle/Contents/MacOS" -maxdepth 1 -type f | LC_ALL=C sort)
  fi

  "$codesign_bin" --force --sign "$sign_identity" "$app_bundle"
}

# Verifies Bundle ID, embedded .dylib signatures, plugin manifest SHA-256 digests,
# and strict deep .app bundle signature.
verify_app_bundle() {
  local app_bundle="$1"
  local expected_bundle_id="${2:-dev.pocketlake.tuck}"
  local codesign_bin="${TUCK_CODESIGN_BIN:-codesign}"

  if [[ -n "$expected_bundle_id" ]]; then
    local actual_bundle_id
    actual_bundle_id="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$app_bundle/Contents/Info.plist" 2>/dev/null || true)"
    if [[ "$actual_bundle_id" != "$expected_bundle_id" ]]; then
      echo "ERROR: CFBundleIdentifier mismatch: got '${actual_bundle_id}', expected '${expected_bundle_id}'" >&2
      return 1
    fi
  fi

  local dylib
  while IFS= read -r dylib; do
    [[ -z "$dylib" ]] && continue
    "$codesign_bin" --verify --strict "$dylib"
  done < <(find "$app_bundle/Contents" -type f -name "*.dylib" | LC_ALL=C sort)

  verify_bundle_plugin_manifests "$app_bundle"

  "$codesign_bin" --verify --deep --strict "$app_bundle"
}

# Prints a concise summary of the bundle's actual signature authority/type.
describe_app_signature() {
  local app_bundle="$1"
  local codesign_bin="${TUCK_CODESIGN_BIN:-codesign}"
  local details authority team sig_type

  details="$("$codesign_bin" -dvv "$app_bundle" 2>&1 || true)"
  authority="$(printf '%s\n' "$details" | awk -F= '/^Authority=/{print $2; exit}')"
  team="$(printf '%s\n' "$details" | awk -F= '/^TeamIdentifier=/{print $2; exit}')"
  sig_type="$(printf '%s\n' "$details" | awk -F= '/^Signature=/{print $2; exit}')"

  if [[ -n "$authority" ]]; then
    if [[ -n "$team" && "$team" != "not set" ]]; then
      printf '%s (Team: %s)' "$authority" "$team"
    else
      printf '%s' "$authority"
    fi
  elif [[ -n "$sig_type" ]]; then
    printf '%s' "$sig_type"
  else
    printf 'unknown'
  fi
}

# Optional standalone CLI mode for diagnostics and automated tests.
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  set -euo pipefail
  case "${1:-}" in
    resolve)
      resolve_codesign_identity
      printf 'identity=%s\nlabel=%s\nsource=%s\n' \
        "$RESOLVED_CODESIGN_IDENTITY" \
        "$RESOLVED_CODESIGN_LABEL" \
        "$RESOLVED_CODESIGN_SOURCE"
      ;;
    sign)
      if [[ $# -lt 2 ]]; then
        echo "Usage: $0 sign <path/to/App.app> [identity]" >&2
        exit 1
      fi
      if [[ $# -ge 3 ]]; then
        sign_app_bundle "$2" "$3"
      else
        resolve_codesign_identity
        sign_app_bundle "$2" "$RESOLVED_CODESIGN_IDENTITY"
      fi
      ;;
    verify)
      if [[ $# -lt 2 ]]; then
        echo "Usage: $0 verify <path/to/App.app> [expected_bundle_id]" >&2
        exit 1
      fi
      verify_app_bundle "$2" "${3:-dev.pocketlake.tuck}"
      ;;
    *)
      echo "Usage: $0 {resolve|sign <app> [identity]|verify <app> [bundle_id]}" >&2
      exit 1
      ;;
  esac
fi
