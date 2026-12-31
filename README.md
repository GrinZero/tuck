# Tuck

An open-source, lightweight **native macOS personal toolbox** that brings your everyday system utilities into a single menu bar app — toggle only what you use instead of running half a dozen separate background apps.

**English** · [简体中文](README.zh-CN.md) · macOS (Apple Silicon) · [GNU AGPL-3.0](LICENSE)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/overview-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/overview-light.png">
  <img alt="Tuck overview showing built-in macOS personal toolbox utilities in a single native window" src="docs/images/overview-dark.png" width="900">
</picture>

## What's Included

Tuck starts quietly in your macOS menu bar (no Dock icon) and gives each utility its own switch. Turn off anything you do not need.

| Tool | What it does | Default on launch | macOS permission |
| --- | --- | --- | --- |
| **Menu Bar Organizer** | Declutters your top menu bar into Visible and Hidden zones with auto-collapse | On | Screen Recording (for real icon previews), Accessibility (to move icons) |
| **Screenshot & Pin** | Freezes the screen for fast region capture, 7 annotation tools, and floating desktop Pins | On | Screen Recording |
| **Keep Awake** | Prevents Mac display/system sleep with quick timers, low-battery stop, and lid policies | Off (standby) | None |
| **Mouse Side-Button 3×2** | Turns two mouse side buttons into 6 tap/hold/chord actions | Safe preview only | Accessibility (when taking over side buttons) |
| **Mouse Hardware DPI** | Reads and writes Logitech HID++ 2.0 mouse DPI directly without Logi Options+ | Read-only until changed | None |

### Menu Bar Organizer

Keep your notch and menu bar tidy without memorizing complex rules. Tuck reads the real icons currently on your macOS menu bar and shows them in two rows — **Visible** and **Hidden**. Click any icon to move it between zones, pick how you want to reveal hidden icons (click, hover, or scroll), choose a separator icon (`<`, `···`, or whale tail), and optionally auto-collapse after 3–15 seconds. macOS fixed right-side system controls stay locked in the visible zone so nothing breaks.

<img alt="Tuck Menu Bar Organizer with Visible and Hidden icon rows" src="docs/images/menubar-dark.png" width="840">

### Lightweight Screenshot & Desktop Pin

Press `F1` to freeze the screen and capture a region with automatic window snapping and a pixel magnifier loupe. Annotate directly on the selection with **7 tools** (rectangle, ellipse, arrow, pen, mosaic, inline text, numbered callout) plus undo/redo, then copy at 2× Retina sharpness, save as PNG/JPG to `~/Desktop/Screenshots`, or pin it on top of every window.

Press `F3` to capture and immediately **Pin** a snippet to your desktop — ideal for referencing error messages, design specs, or verification codes. Scroll to zoom (`25%–400%`), hold `⌥ + Scroll` to adjust opacity (`20%–100%`), double-click to close, or press `⌘⇧H` to hide and restore all Pins in place.

<img alt="Tuck Screenshot and Pin workspace showing F1, F3, and ⌘⇧H hotkeys with 7 annotation tools" src="docs/images/capture-dark.png" width="840">

### Keep Awake

Prevent your Mac from going to sleep during long downloads, builds, or presentations. Pick a preset (`15 min`, `30 min`, `1 hr`, `2 hr`, `5 hr`, or indefinite `∞`), extend an active countdown by `+15 min`, or enable automatic guards:

- **Low-battery protection**: stops automatically when battery drops below your threshold (default `20%`).
- **Allow display sleep**: lets the screen turn off while keeping background tasks running.
- **Auto-enable on AC power**: turns on automatically when you plug in a charger.
- **Guaranteed release**: always restores normal macOS sleep when stopped or when Tuck quits.

<img alt="Tuck Keep Awake panel with countdown timer, quick presets, and battery/lid policies" src="docs/images/keepawake-dark.png" width="840">

### Mouse Side-Button 3×2 & Hardware DPI

Make a standard two-side-button mouse (such as a Logitech ERGO M575) feel like a mini macro pad, without installing bulky vendor suites:

- **6 customizable gestures from 2 side buttons**: map **Up**, **Down**, and **Up+Down chord** separately for tap and hold — single keys, shortcuts (`cmd+c`), held modifiers (`hold:fn`), auto-repeat (`repeat:delete`), or `passthrough`. Fine-tune hold timing with **Fast / Standard / Safe** presets or exact milliseconds.
- **Direct hardware DPI control**: inspect and adjust hardware DPI on compatible Logitech HID++ 2.0 Bluetooth and USB receiver mice (such as ERGO M575 `100–2000 DPI` and Logitech Pebble `400–4000 DPI`) without Logi Options+. Tuck never changes your mouse DPI on startup unless you turn on auto-apply.

<img alt="Tuck Mouse Side-Button 3×2 gesture drawer editor in safe preview mode" src="docs/images/sidechord-dark.png" width="840">

## Getting Started

Install Tuck in one line with the official Homebrew Tap (recommended), or build locally from source on Apple Silicon Macs.

### Install with Homebrew (Recommended)

```sh
brew install --cask pocketlake/tap/tuck
```

The official cask automatically clears the macOS quarantine attribute during install, so no extra `--no-quarantine` flag is needed. Launch **Tuck** from `/Applications` (or Spotlight); it lives quietly in the top-right **menu bar** (look for the whale icon).

### Requirements (Build from Source)

- **macOS on Apple Silicon** (`arm64`)
- **Xcode Command Line Tools** (`xcode-select --install`)
- **Go `1.27.5+`**
- **`nsgo` CLI `v0.7.0+`** (only required to package `Tuck.app`)

### Build & Launch

```sh
git clone https://github.com/pocketlake/tuck.git
cd tuck

# Package Tuck.app (builds all native tools and embeds them into the app bundle)
./scripts/build-app.sh

# Launch Tuck.app (or drag it into /Applications first)
open dist/Tuck-*-macos_arm64/Tuck.app
```

When launched, Tuck lives quietly in the top-right **menu bar** (look for the whale icon). Click it to open the quick popover or the main toolbox window.

Want to try Tuck directly with the main window open without packaging `.app`?

```sh
./scripts/build-plugins.sh
go run . --show-window
```

### macOS Permissions

Tuck only asks for the permissions required by the specific tools you use. If you decline a permission, every other tool continues to work normally.

| Permission | Needed for | System Settings path |
| --- | --- | --- |
| **Screen Recording** | Capturing screenshots, desktop Pins, and live menu bar icon previews | Privacy & Security → Screen & System Audio Recording |
| **Accessibility** | Live mouse side-button remapping and physically moving menu bar icons | Privacy & Security → Accessibility |
| **Input Monitoring** | Reading & writing Logitech HID++ 2.0 mouse hardware DPI (`IOHIDDeviceOpen`) | Privacy & Security → Input Monitoring |

### Safe Defaults

Tuck is designed not to fight your existing setup:

- **Safe preview mode by default**: Mouse Side-Button starts in **Preview Only** (`live_capture: false`) and does not intercept physical mouse clicks until you switch to live takeover in the app (or pass `--enable-live-hook`). If another mouse helper daemon is detected, Tuck automatically stays in preview mode.
- **Middle wheel click never intercepted**: middle-click passes straight through to macOS and apps like Unity or Blender.
- **No accidental hardware DPI writes**: `preferred_dpi` starts empty, so Tuck never writes to mouse hardware until you set and confirm a DPI; once saved, Tuck can automatically restore your target DPI after Bluetooth/HID reconnect, system wake, or app launch.
- **Keep Awake starts in standby**: never holds a wake lock until you turn it on, and always releases it on quit.

## Shortcuts & Controls

### Screenshot & Pin

| Context | Shortcut / Action | Behavior |
| --- | --- | --- |
| **Global** | `F1` | Freeze screen for region capture & annotation |
| **Global** | `F3` | Capture region and immediately Pin to desktop |
| **Global** | `⌘⇧H` | Hide or restore all desktop Pins in place |
| **While capturing** | `1` – `7` | Switch annotation tool (rect, ellipse, arrow, pen, mosaic, text, number) |
| **While capturing** | `C` | Copy hex color (`#RRGGBB`) under the cursor |
| **While capturing** | `P` / `F3` | Pin the current selection to desktop (or switch to direct Pin before selecting) |
| **While capturing** | `↩` or Double-click inside | Copy to clipboard and finish |
| **While capturing** | `⌘S` / `⌘⇧S` | Save to screenshot folder / Save As |
| **While capturing** | `⌘Z` / `⌘⇧Z` | Undo / Redo annotation |
| **While capturing** | Arrow keys (`⇧` + Arrow) | Nudge selection by 1 px (10 px with `⇧`) |
| **While capturing** | `Esc` or Right-click | Cancel capture |
| **On a desktop Pin** | Scroll | Zoom (`25%` – `400%`) |
| **On a desktop Pin** | `⌥ + Scroll` | Adjust opacity in `10%` steps (`20%` – `100%`) |
| **On a desktop Pin** | Hover toolbar → Opacity | Cycle opacity (`100% → 70% → 40%`) |
| **On a desktop Pin** | Double-click / `Esc` / `⌘W` | Close Pin (Right-click for Copy, Save, Reset) |

### Default 3×2 Side-Button Preset

Every slot can be edited visually inside Tuck or directly in `~/.config/tuck/config.json`:

| Gesture | Default action | Supported syntax |
| --- | --- | --- |
| `▲` Tap (`<190ms`) | `return` (Enter) | Single key or combo (`return`, `f1`, `cmd+c`, `cmd+shift+p`) |
| `▲` Hold (`≥190ms`) | `hold:fn` | `hold:<modifier>` (`hold:fn`, `hold:shift`, `hold:cmd`, …) |
| `▼` Tap (`<240ms`) | `delete` (Backspace) | Any key, combo, or `passthrough` |
| `▼` Hold (`≥240ms`) | `repeat:delete` (`45ms` ≈ 22/s) | `repeat:<key>` |
| `▲+▼` Chord Tap (`<240ms`) | `f1` (pairs with region capture) | Any key, combo, or `passthrough` |
| `▲+▼` Chord Hold (`≥240ms`) | `escape` (guarded against bare global broadcast) | Any key, `hold:`, `repeat:`, or `passthrough` |

### Configuration

All settings are stored in a single human-readable JSON file at `~/.config/tuck/config.json` and hot-reload automatically when edited. Screenshots save to `~/Desktop/Screenshots` by default (configurable in the Capture panel).

## FAQ

**Why didn't my mouse side buttons work right after launching Tuck?**  
By design, Mouse Side-Button launches in **Preview Only** mode so it never conflicts with other mouse utilities you may already run. Grant Accessibility permission, then switch from Preview to live takeover in the Mouse Side-Button view (or the menu bar popover).

**Can Tuck replace Ice, Snipaste, KeepingYouAwake, or Logi Options+?**  
For everyday personal workflows — menu bar hiding, quick capture/annotate/pin, timed keep-awake, side-button chords, and Logitech HID++ 2.0 DPI tuning — yes, that is the exact reason Tuck exists. If you still keep any of those apps installed, you can disable the matching tool inside Tuck and use the rest independently.

**Does Tuck support Intel Macs?**  
Currently only Apple Silicon (`darwin/arm64`) is supported and tested.

**How do I uninstall Tuck cleanly?**  
Quit Tuck from the menu bar, move `Tuck.app` to Trash, and optionally remove `~/.config/tuck/` to delete saved settings and any user-installed plugins.

**Can I add my own native plugins?**  
Yes. Tuck loads external `.dylib` plugins from `~/.config/tuck/plugins/`. See [CONTRIBUTING.md](CONTRIBUTING.md) and [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the plugin contract.

## Development & Contributing

Interested in building from source, running the test suite, inspecting CLI flags, or authoring a native plugin?

- [CONTRIBUTING.md](CONTRIBUTING.md) — local dev workflow, build & test commands, CLI flags, and contribution guidelines.
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — plugin host architecture, C ABI contract, and internal design notes.

## License

Copyright (C) 2026 Tuck Contributors.

Tuck is free software licensed under the [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE) (`SPDX-License-Identifier: AGPL-3.0-only`).
