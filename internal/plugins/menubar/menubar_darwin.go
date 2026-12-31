//go:build darwin

package menubar

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/pocketlake/tuck/internal/sysbridge"
)

type darwinNativeBackend struct{}

func newDefaultNativeBackend() NativeBackend {
	return darwinNativeBackend{}
}

func (darwinNativeBackend) SetController(state ControllerState) error {
	return sysbridge.MenuBarSetControllerV2(
		state.Enabled,
		state.HiddenCollapsed,
		state.AlwaysHiddenEnabled,
		state.AlwaysHiddenCollapsed,
		state.ShowDragMarkers,
		state.Style,
		state.Trigger,
		state.HoverDelayMs,
		state.Generation,
	)
}

func (darwinNativeBackend) SetSeparatorExpanded(expanded bool) {
	sysbridge.MenuBarSetSeparatorExpanded(expanded)
}

func (darwinNativeBackend) SetMoveOverride(active, compactSep, anchorSpacer, anchorAHSpacer bool) {
	sysbridge.MenuBarSetMoveOverride(active, compactSep, anchorSpacer, anchorAHSpacer)
}

func (darwinNativeBackend) MoveWindowAnchored(srcWID uint32, ownerPID int32, targetWID uint32, placeLeft bool) error {
	return sysbridge.MenuBarMoveWindowAnchored(srcWID, ownerPID, targetWID, placeLeft)
}

func (darwinNativeBackend) ProbeGeometry() (LiveSnapshot, error) {
	raw, err := sysbridge.MenuBarProbeGeometryJSON()
	if err != nil {
		return LiveSnapshot{}, fmt.Errorf("bridge probe geometry: %w", err)
	}
	var snap LiveSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return LiveSnapshot{}, fmt.Errorf("parse geometry json: %w", err)
	}
	return snap, nil
}

func (darwinNativeBackend) ResolveAXIdentities(timeoutMs int) (map[uint32]AXIdentity, error) {
	raw, err := sysbridge.MenuBarResolveAXJSON(timeoutMs)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Trusted    bool                  `json:"trusted"`
		Identities map[string]AXIdentity `json:"identities"`
	}
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		return nil, err
	}
	out := make(map[uint32]AXIdentity, len(resp.Identities))
	for k, v := range resp.Identities {
		if id, err := strconv.ParseUint(k, 10, 32); err == nil && id > 0 {
			out[uint32(id)] = v
		}
	}
	return out, nil
}

func (darwinNativeBackend) CaptureIcons(windowIDs []uint32) (IconCaptureResult, error) {
	if len(windowIDs) == 0 {
		return IconCaptureResult{Icons: map[uint32]CapturedIcon{}}, nil
	}
	parts := make([]string, 0, len(windowIDs))
	for _, wid := range windowIDs {
		if wid > 0 {
			parts = append(parts, strconv.FormatUint(uint64(wid), 10))
		}
	}
	raw, err := sysbridge.MenuBarCaptureIconsJSON(strings.Join(parts, ","))
	if err != nil {
		return IconCaptureResult{}, err
	}
	var resp struct {
		ScreenCaptureAccess bool `json:"screen_capture_access"`
		Icons               map[string]struct {
			PNGB64        string `json:"png_b64"`
			HasRealPixels bool   `json:"has_real_pixels"`
			EmptyOnScreen bool   `json:"empty_on_screen"`
			Source        string `json:"source"`
		} `json:"icons"`
	}
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		return IconCaptureResult{}, err
	}
	res := IconCaptureResult{
		ScreenCaptureAccess: resp.ScreenCaptureAccess,
		Icons:               make(map[uint32]CapturedIcon, len(resp.Icons)),
	}
	for k, v := range resp.Icons {
		id, err := strconv.ParseUint(k, 10, 32)
		if err != nil || id == 0 {
			continue
		}
		var pngBytes []byte
		if v.PNGB64 != "" {
			if decoded, err := base64.StdEncoding.DecodeString(v.PNGB64); err == nil {
				pngBytes = decoded
			}
		}
		res.Icons[uint32(id)] = CapturedIcon{
			PNGData:       pngBytes,
			HasRealPixels: v.HasRealPixels,
			EmptyOnScreen: v.EmptyOnScreen,
			Source:        v.Source,
		}
	}
	return res, nil
}

func (darwinNativeBackend) ClearIconCache() {
	sysbridge.MenuBarClearIconCache()
}

func (darwinNativeBackend) CmdDrag(fromX, fromY, toX, toY, steps int) error {
	return sysbridge.MenuBarCmdDragEx(fromX, fromY, toX, toY, steps)
}

func (darwinNativeBackend) ClickAt(x, y int) error {
	return sysbridge.MenuBarClickAt(x, y)
}

func (darwinNativeBackend) IsMouseInBar() bool {
	return sysbridge.MenuBarIsMouseInBar()
}

func (darwinNativeBackend) UserIdleMs() int {
	return sysbridge.MenuBarUserIdleMs()
}

func (darwinNativeBackend) WaitEvent(timeoutMs int) (NativeEvent, bool) {
	raw, err := sysbridge.MenuBarWaitEventJSON(timeoutMs)
	if err != nil || strings.TrimSpace(raw) == "" {
		return NativeEvent{}, false
	}
	var ev NativeEvent
	if err := json.Unmarshal([]byte(raw), &ev); err != nil || ev.Type == "" {
		return NativeEvent{}, false
	}
	return ev, true
}

func (darwinNativeBackend) WakeEvents() {
	sysbridge.MenuBarWakeEvents()
}
