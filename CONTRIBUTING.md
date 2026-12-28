# Contributing to Tuck

This document holds developer, build, testing, and debugging details moved out of the consumer-facing [README.md](README.md) ([简体中文](README.zh-CN.md)). For internal plugin architecture and C ABI contracts, see [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Development Prerequisites

- macOS on Apple Silicon (`darwin/arm64`)
- Xcode Command Line Tools (`clang` with Objective-C ARC and macOS SDK frameworks)
- Go `1.27.5+`
- `nsgo` CLI `v0.7.0+` (for packaging `Tuck.app`)

## Build & Test Workflow

Native `.dylib` libraries (`libside_chord.dylib`, `libmouse_dpi.dylib`, and `libtuck_sys.dylib`) are git-ignored under `plugins/*/lib/` and must be built before running the app or tests.

```sh
# 1. Build all native plugins and the macOS system bridge (.dylib + SHA-256 manifests)
./scripts/build-plugins.sh

# 2. Run the full unit, UI (nsgotest), and documentation test suite
go test -v -count=1 ./...

# 3. Run directly from source with the main window visible
go run . --show-window

# 4. Package a standalone ad-hoc signed Tuck.app bundle
./scripts/build-app.sh
open dist/Tuck-*-macos_arm64/Tuck.app
```

## CLI Flags & Environment Variables

These flags and environment variables are useful for isolated development, UI inspection, and testing without disturbing a live Tuck installation:

| Flag / Env | Default | Purpose |
| --- | --- | --- |
| `--show-window` / `TUCK_SHOW_WINDOW=1` | `false` | Open the main window immediately on launch instead of starting hidden in the menu bar |
| `--show-tray-panel` | `false` | Open the menu bar tray popover on launch |
| `--config <path>` / `TUCK_CONFIG_DIR` | `~/.config/tuck/config.json` | Use an isolated config file or directory |
| `--plugins-dir <path>` | Bundled + `~/.config/tuck/plugins` | Override external `.dylib` plugin discovery path |
| `--lock-file <path>` | `/tmp/tuck.lock` | Override the single-instance lock file for parallel dev runs |
| `--enable-live-hook` | `false` | Start with live mouse side-button interception enabled (ignored if a conflicting daemon lock is detected) |
| `--appearance <system\|dark\|light>` | `system` | Force initial window appearance |
| `--page <overview\|menubar\|capture\|keepawake\|sidechord\|mousedpi>` | `overview` | Open directly on a specific tool page |
| `--expand <up\|down\|chord>` | *(empty)* | Open the side-chord page with a gesture drawer expanded |
| `--tab <side-chord\|mouse-dpi>` | `side-chord` | Select initial tab in the mouse workspace |
| `--demo-capture-hud` / `--demo-pin` | `false` | Launch capture HUD or floating Pin showcase windows |
| `--demo-dpi-state <tcc-denied\|connected-restore>` | *(empty)* | Render a deterministic Mouse DPI showcase state without touching hardware |
| `--window-width` / `--window-height` | `1040` / `660` | Override initial window dimensions in points |
| `TUCK_CONFLICT_LOCKS` | *(empty)* | Comma-separated read-only lock paths for external input daemons; keeps Tuck in safe preview mode when active |
| `TUCK_CODESIGN_IDENTITY` | `-` (ad-hoc) | Optional signing certificate identity for `./scripts/build-app.sh` so macOS TCC grants survive rebuilds |

## Bundle Identity & macOS TCC Notes

- **Bundle ID (`v0.3.1+`)**: `dev.pocketlake.tuck` (older `v0.3.0` builds used `dev.grinzero.tuck`).
- **Input Monitoring (`ListenEvent`)**: Logitech HID++ 2.0 DPI control calls `IOHIDManagerOpen` / `IOHIDDeviceOpen`, which macOS gates under **Privacy & Security → Input Monitoring**.
- **Local rebuilds & ad-hoc signing**: `./scripts/build-app.sh` verifies `CFBundleIdentifier == dev.pocketlake.tuck` and defaults to ad-hoc signing (`--sign -`). Because ad-hoc builds change CDHash on every rebuild (and `v0.3.1` changed Bundle ID from `dev.grinzero.tuck`), remove stale entries in Input Monitoring and re-add the rebuilt `Tuck.app`—or export `TUCK_CODESIGN_IDENTITY="<Your Certificate>"` to keep TCC grants stable across rebuilds.

## Safety Invariants to Preserve

Any PR touching input hooks, power management, or hardware HID must keep these invariants intact:

1. **Middle wheel click passthrough**: `buttonNumber == 2` must return immediately on the first line of the `CGEventTap` callback untouched.
2. **Bare `ESC` guard**: never broadcast an unmodified bare `ESC` via `CGEventPost` in live interception mode.
3. **Read-only HID probe & non-exclusive DPI transport**: `side-chord` only inspects `IOHIDDevice` metadata read-only; `mouse-dpi` opens HID++ 2.0 vendor channels non-exclusively (`kIOHIDOptionsTypeNone`) per transaction, monitors reconnect/wake via read-only IORegistry + system power notifications, and never writes hardware DPI unless a target DPI has been explicitly saved in `preferred_dpi`.
4. **Guaranteed KeepAwake release**: every `IOPMAssertion` must be released on stop, plugin close, normal exit, `SIGINT`, and `SIGTERM`.
5. **Isolated safe defaults**: `live_capture` defaults to `false`, and Tuck holds its own `/tmp/tuck.lock` without preempting external daemons.

## Documentation Expectations

- Keep [README.md](README.md) and [README.zh-CN.md](README.zh-CN.md) strictly consumer-focused and structurally mirrored (same sections, tables, and links).
- Put maintainer internals, CLI debugging flags, and plugin ABI details here or in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).
- Run `go test -count=1 ./...` to verify all relative links, embedded screenshot assets, and bilingual README parity pass `docs_test.go`.

## Licensing

All contributions are licensed under the [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE). Do not relicense or remove the AGPL-3.0 license file.
