# Architecture & Plugin Authoring

This document holds maintainer and plugin-author internals kept out of the top-level [README.md](../README.md) ([简体中文](../README.zh-CN.md)). For local development setup, CLI flags, and contribution guidelines, see [CONTRIBUTING.md](../CONTRIBUTING.md).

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

- Plugin ID: `dev.pocketlake.tuck.side-chord`
- `src/chord_fsm.c`: pure C11 deterministic 3×2 state machine with virtual clock deadlines, overlap consumption guards, and 6-slot expression parsing (`key`, `hold:`, `repeat:`, `passthrough`).
- `src/event_tap.m`: macOS `CGEventTap` + `CGEventKeyboard` synthesizer running on a dedicated `CFRunLoop` thread. **Hard invariant:** `buttonNumber == 2` (middle wheel click) returns immediately on the first line of the callback untouched.
- `src/hid_probe.m`: strictly read-only `IOServiceMatching("IOHIDDevice")` property enumeration via `IORegistryEntryCreateCFProperty`. Never opens HID devices for write and never alters hardware DPI.
- `src/plugin_entry.m`: exports `nsgo_nativeext_entry_v1` and handles `apply_config`, `get_status`, `probe_devices`, and `simulate_event` (zero-side-effect dry-run simulation).

## Plugin #2: Mouse DPI Controller (`plugins/mouse-dpi`)

- Plugin ID: `dev.pocketlake.tuck.mouse-dpi`
- `src/hidpp20.c` / `src/hidpp20.h`: pure C11 HID++ 2.0 long-report codec (`0x11`), Feature Root (`0x0000`) lookup, Adjustable DPI (`0x2201`) range & discrete list parsing, Onboard Profiles (`0x8100`) capability detection, DPI clamping/snapping, and error frame matching.
- `src/hid_transport.m`: serialized non-exclusive macOS IOKit `IOHIDDevice` transport (`kIOHIDOptionsTypeNone`) with static session input buffer, per-transaction open/close lifecycle, explicit TCC Input Monitoring (`ListenEvent` / `kIOReturnNotPermitted`) detection with read-only IORegistry fallback probing and runtime app identity/signing inspection, direct BLE/USB (`0xFF`) and receiver slot (`0x01..0x06`) probing, strict write-then-readback verification, and a zero-interference read-only IORegistry (`IOServiceAddMatchingNotification`) + system wake (`IORegisterForSystemPower`) monitor thread.
- `src/plugin_entry.m`: exports `nsgo_nativeext_entry_v1`, emits asynchronous `dpi_device_connected` / `dpi_device_disconnected` / `dpi_system_wake` host events, and handles `list_devices`, `set_dpi`, `request_input_monitoring`, `apply_config`, `get_status`, and deterministic offline `test_codec`.

## Brand & Assets

Brand metadata (`Tuck`, `dev.pocketlake.tuck`, `~/.config/tuck/config.json`, `/tmp/tuck.lock`) lives in `internal/brand/brand.go` and `nsgo.yaml`. Icon sources and generated `.icns` assets live under `assets/icons/` and are embedded via `assets/embed.go`.

## Build & Verification Commands

```sh
# 1. Build all native plugins & system bridge (.dylib + SHA-256 manifests)
./scripts/build-plugins.sh

# 2. Run all unit, nsgotest UI integration, and documentation tests
go test -v -count=1 ./...

# 3. Package macOS arm64 Tuck.app bundle with embedded plugins
./scripts/build-app.sh
```
