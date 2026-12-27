# Tuck

A minimal, plugin-driven macOS menu bar utility box built with [NSGo](https://github.com/nsgo-dev/nsgo).

## What's Inside

- **Menu bar host**: launches hidden in the macOS menu bar (`StartHidden` + `HideDock`), manages plugin lifecycles, guides macOS Accessibility permission (`desktop.GuidePermission`), tracks the active app (`desktop.FrontmostApp`), and hot-reloads `~/.config/tuck/config.json`.
- **Unified unsandboxed native plugin host**: ships first-class built-in native plugins alongside dynamically discovered `.dylib` `nativeext` extensions (`~/.config/tuck/plugins/` + bundled `Contents/Resources/plugins/`), sharing macOS system APIs, local filesystem access, tray popovers, and a Metal 4× MSAA 3D Tide Whale stage.
- **Menu Bar Organizer (Ice-style)**: live macOS menu bar item discovery (`CGWindowList` + `AXExtrasMenuBar`), real 2× Retina transparent icon slicing, dual horizontal glass capsules (Visible / Hidden), click-to-move zone switching, and dual `NSStatusItem` collapse/expand.
- **Lightweight Screenshot, Live Annotations & Desktop Pin (Snipaste-style)**: instant frozen-screen capture (`F1` region capture & annotate, `F3` capture & direct Pin, `⌘⇧H` toggle all Pins), auto window snapping, pixel magnifier loupe, 7 live annotation tools (rectangle, ellipse, arrow, pen, mosaic, inline text, numbered callout) with undo/redo, 2× Retina clipboard export, and floating desktop Pin windows (scroll zoom, `⌥ + scroll` 10% opacity, `100% → 70% → 40%` opacity toggle).
- **Keep Awake (IOKit)**: native `IOPMAssertion` power management with quick presets, low-battery auto-disable, display-sleep option, AC auto-enable, lid-close policy, and guaranteed assertion release on stop/exit/`SIGINT`/`SIGTERM`.
- **Mouse Side-Button 3×2 Chord Engine**: maps two mouse side buttons (`▲` / `▼`) into 6 customizable slots (`▲+▼` tap defaults to `F1`, pairing naturally with region capture), interactive 3D keycaps, inline drawer editor, and read-only IOKit HID probe.
- **Mouse DPI Controller (HID++ 2.0)**: reads and writes Logitech hardware DPI directly over lightweight non-exclusive IOKit HID++ 2.0 (`Feature 0x2201`, e.g., ERGO M575 `100–2000 DPI` step 50 & Logitech Pebble `400–4000 DPI` step 100) without installing Logi Options+.

## Quick Start

By default, Tuck starts in **safe dry-run isolation** (`live_capture: false`) using `/tmp/tuck.lock` and does **not** preempt existing mouse input daemons.

```sh
# Build Plugin #1 (.dylib) and run with the settings window open
./scripts/build-plugins.sh
go run . --show-window
```

To build a standalone macOS `.app` bundle (with Plugin #1 embedded in `Contents/Resources/plugins`):

```sh
./scripts/build-app.sh
open "dist/Tuck-0.1.0-macos_arm64/Tuck.app"
```

Pass `--enable-live-hook` or switch to **接管侧键** inside the settings panel or menu bar popover when ready for live mouse interception.

## Requirements

- macOS on Apple Silicon (`darwin/arm64`)
- Go `1.27.5+`
- Clang / Xcode Command Line Tools (for compiling `.dylib` native plugins)
- `nsgo` CLI (`v0.7.0+`) for `.app` packaging

## Default 3×2 Side-Button Preset

Every slot can be edited visually in Tuck or directly in `~/.config/tuck/config.json` (auto hot-reloads):

| Gesture | Default Binding | Supported Syntax |
| --- | --- | --- |
| `▲` Tap (`<190ms`) | `return` (Enter) | Single key or combo (`return`, `f1`, `cmd+c`, `cmd+shift+p`) |
| `▲` Hold (`≥190ms`) | `hold:fn` | `hold:<modifier>` (`hold:fn`, `hold:shift`, `hold:cmd`, …) |
| `▼` Tap (`<240ms`) | `delete` | Any key or `passthrough` |
| `▼` Hold (`≥240ms`) | `repeat:delete` (`45ms` ≈ 22 ch/s) | `repeat:<key>` |
| `▲+▼` Chord Tap (`<240ms`) | `f1` | Any key / combo / `passthrough` |
| `▲+▼` Chord Hold (`≥240ms`) | `escape` | Any key / `hold:` / `repeat:` / `passthrough` |

## Safety & Caveats

- **Middle wheel click (`buttonNumber == 2`)**: hard-wired 100% physical passthrough on the first line of the `CGEventTap` callback (protects Unity / Blender viewport controls).
- **Bare `ESC` broadcast guard**: never broadcasts an unmodified bare `ESC` via `CGEventPost` in live interception mode.
- **Read-only side-chord HID probe & non-exclusive DPI channel**: Plugin #1 enumerates `IOHIDDevice` metadata strictly read-only; Plugin #2 (`mouse-dpi`) opens Logitech HID++ 2.0 vendor channels non-exclusively (`kIOHIDOptionsTypeNone`) only during short read/write transactions and closes immediately (`auto_apply_on_launch` defaults to `false`).
- **Zero interference with existing daemons**: holds its own lock file (`/tmp/tuck.lock`), defaults `live_capture` to `false`, and supports optional read-only conflict avoidance via `TUCK_CONFLICT_LOCKS`.

## Architecture & Plugin Authoring

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the dual-track plugin contract, C ABI v1 services, and build/test commands.

## License

Copyright (C) 2026 Tuck Contributors.

Tuck is licensed under the [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE) (`SPDX-License-Identifier: AGPL-3.0-only`).
