# Architecture & Plugin Authoring

This document holds maintainer and plugin-author internals kept out of the top-level [README.md](../README.md).

## Dual-Track Plugin Runtime

The host manager (`internal/plugin/manager.go`) abstracts plugin discovery and lifecycle behind two runtime-agnostic interfaces: `PluginBackend` and `PluginInstance`.

| Track | Status | Mechanism | Manifest |
| --- | --- | --- | --- |
| `nativeext` | Active (MVP) | NSGo `nativeext.Host` (`purego.Dlopen`, versioned C ABI v1, SHA-256 verification, resident unload safety) | `nsgo-extension.yaml` |
| `nsgo-tsx` | Reserved (Phase 2) | Signed sandboxed TSX plugin bundles behind `TSXBackendStub` | `toolkit-tsx-plugin.yaml` |

### Host Extension Services

Native plugins interact with the host solely through `nsgo_nativeext_host_v1`:

- `toolkit.plugins/register_meta`: declares plugin name, version, description, and host-owned settings view kind.
- `toolkit.events/emit` (`ThreadSafe: true`): streams runtime action/status events from background OS threads (such as `CGEventTap`'s `CFRunLoop` thread) back to the NSGo engine goroutine.
- `toolkit.host/frontmost_app` (`ThreadSafe: true`): queries the host's `desktop.FrontmostApp` snapshot.

## Plugin #1: Side-Button 3×2 Chord Engine (`plugins/side-chord`)

- `src/chord_fsm.c`: pure C11 deterministic 3×2 state machine with virtual clock deadlines, overlap consumption guards, and 6-slot expression parsing (`key`, `hold:`, `repeat:`, `passthrough`).
- `src/event_tap.m`: macOS `CGEventTap` + `CGEventKeyboard` synthesizer running on a dedicated `CFRunLoop` thread. **Hard invariant:** `buttonNumber == 2` (middle wheel click) returns immediately on the first line of the callback untouched.
- `src/hid_probe.m`: strictly read-only `IOServiceMatching("IOHIDDevice")` property enumeration via `IORegistryEntryCreateCFProperty`. Never opens HID devices for write and never alters hardware DPI.
- `src/plugin_entry.m`: exports `nsgo_nativeext_entry_v1` and handles `apply_config`, `get_status`, `probe_devices`, and `simulate_event` (zero-side-effect dry-run simulation).

## Rebranding & Renaming

Placeholder identifiers (`macOS Toolkit`, `macos-toolkit`, `dev.macos-toolkit.app`, lock path `/tmp/macos-toolkit-nsgo.lock`) are centralized in:

- `internal/brand/brand.go`
- `nsgo.yaml`
- `go.mod`

Updating these three files rebrands the app, bundle ID, config directory, and lock prefix without chasing scattered strings.

## Build & Verification Commands

```sh
# 1. Build plugin #1 (.dylib + SHA-256 manifest)
./scripts/build-plugins.sh

# 2. Run all unit & nsgotest UI integration tests
go test -v -count=1 ./...

# 3. Package macOS arm64 .app bundle with embedded plugins
./scripts/build-app.sh
```
