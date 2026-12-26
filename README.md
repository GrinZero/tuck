# macOS Toolkit (Placeholder Name)

A minimal, plugin-driven macOS menu bar utility box built with [NSGo](https://github.com/nsgo-dev/nsgo).

> Placeholder identity (`macos-toolkit`, `dev.macos-toolkit.app`) is centralized in [internal/brand/brand.go](internal/brand/brand.go) and [nsgo.yaml](nsgo.yaml) for one-step renaming once the final name and logo are chosen.

## What's Inside (MVP)

- **Menu bar host (`nsgo` + `desktop.NewTray`)**: launches hidden in the macOS menu bar (`StartHidden` + `HideDock`), manages plugin lifecycles, guides macOS Accessibility permission (`desktop.GuidePermission`), tracks the active app (`desktop.FrontmostApp`), and hot-reloads `config.json`.
- **Dual-track plugin architecture**: ships the active **`nativeext`** track (`.dylib` loaded via `purego.Dlopen` + versioned C ABI v1 + SHA-256 check) and reserves the **`nsgo-tsx`** track for Phase 2 signed sandboxed TSX plugins.
- **Plugin #1 — Side-Button 3×2 Chord Engine**: maps two mouse side buttons (`▲` / `▼`) into 6 customizable slots with hot-reloaded JSON config, a visual 6-slot editor, a dry-run simulator, and read-only IOKit HID device detection.

## Quick Start (Safe Isolated Mode)

By default, the app starts in **safe dry-run isolation** (`live_capture: false`) with its own lock file (`/tmp/macos-toolkit-nsgo.lock`) and does **not** preempt any existing mouse helper daemon.

```sh
# Build the native plugin (.dylib) and run with the settings window open
./scripts/build-plugins.sh
go run . --show-window
```

To build a standalone macOS `.app` bundle (with Plugin #1 embedded in `Contents/Resources/plugins`):

```sh
./scripts/build-app.sh
open "dist/macOS Toolkit-0.1.0-macos_arm64/macOS Toolkit.app"
```

Pass `--enable-live-hook` or toggle **实时侧键拦截 (CGEventTap)** inside the settings panel / tray menu when you are ready for live mouse interception.

## Requirements

- macOS on Apple Silicon (`darwin/arm64`)
- Go `1.27.5+` (automatically fetched if `GOTOOLCHAIN=auto`)
- Clang / Xcode Command Line Tools (to compile `.dylib` native plugins)
- `nsgo` CLI (`v0.7.0+`) for `.app` packaging

## Default 3×2 Side-Button Preset

Every slot can be customized in the settings window or directly in `~/Library/Application Support/macos-toolkit/config.json` (hot-reloads automatically):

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
- **Read-only HID probe**: enumerates `IOHIDDevice` metadata only; never opens HID devices for write and never changes mouse hardware DPI.
- **Zero interference with existing daemons**: uses its own lock file (`/tmp/macos-toolkit-nsgo.lock`), defaults `live_capture` to `false` (safe dry-run isolation), and supports optional read-only conflict avoidance via `MACOS_TOOLKIT_CONFLICT_LOCKS`.

## Architecture & Testing

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the dual-track plugin contract, C ABI details, and build/test commands.

## License

[MIT](LICENSE)
