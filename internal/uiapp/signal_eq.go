package uiapp

import (
	"bytes"
	"maps"
	"slices"
	"unsafe"

	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/capture"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
)

func bytesEqualFast(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	if unsafe.SliceData(a) == unsafe.SliceData(b) {
		return true
	}
	return bytes.Equal(a, b)
}

func intPtrEqual(a, b *int) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func snapshotsEqual(a, b []plugin.Snapshot) bool {
	return slices.Equal(a, b)
}

func menuBarConfigEqual(a, b config.MenuBarConfig) bool {
	return a.Enabled == b.Enabled &&
		a.Collapsed == b.Collapsed &&
		a.ExpandMode == b.ExpandMode &&
		a.ExpandTrigger == b.ExpandTrigger &&
		a.HoverDelayMs == b.HoverDelayMs &&
		a.AutoCollapse == b.AutoCollapse &&
		a.AutoCollapseSec == b.AutoCollapseSec &&
		a.SeparatorStyle == b.SeparatorStyle &&
		a.AlwaysHiddenEnabled == b.AlwaysHiddenEnabled &&
		slices.Equal(a.AlwaysVisible, b.AlwaysVisible) &&
		slices.Equal(a.HiddenItems, b.HiddenItems) &&
		slices.Equal(a.AlwaysHiddenItems, b.AlwaysHiddenItems)
}

func liveMenuItemsEqual(a, b []menubar.LiveMenuItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		ia, ib := &a[i], &b[i]
		if ia.ID != ib.ID ||
			ia.IdentityKey != ib.IdentityKey ||
			ia.Disambiguator != ib.Disambiguator ||
			ia.WindowID != ib.WindowID ||
			ia.DisplayID != ib.DisplayID ||
			ia.SourcePID != ib.SourcePID ||
			ia.OwnerPID != ib.OwnerPID ||
			ia.Owner != ib.Owner ||
			ia.AppName != ib.AppName ||
			ia.BundleID != ib.BundleID ||
			ia.Title != ib.Title ||
			ia.Badge != ib.Badge ||
			ia.Zone != ib.Zone ||
			ia.X != ib.X ||
			ia.Y != ib.Y ||
			ia.Width != ib.Width ||
			ia.Height != ib.Height ||
			ia.OnScreen != ib.OnScreen ||
			ia.Immovable != ib.Immovable ||
			ia.HasRealPixels != ib.HasRealPixels ||
			ia.PixelSource != ib.PixelSource ||
			ia.IconPNGB64 != ib.IconPNGB64 ||
			ia.AltOnScreen != ib.AltOnScreen ||
			ia.AltX != ib.AltX ||
			ia.AltY != ib.AltY ||
			!bytesEqualFast(ia.PNGData, ib.PNGData) {
			return false
		}
	}
	return true
}

func menuBarStatusEqual(a, b menubar.Status) bool {
	if a.Enabled != b.Enabled ||
		a.TemporaryReveal != b.TemporaryReveal ||
		a.Collapsed != b.Collapsed ||
		a.ExpandMode != b.ExpandMode ||
		a.ExpandTrigger != b.ExpandTrigger ||
		a.HoverDelayMs != b.HoverDelayMs ||
		a.AutoCollapse != b.AutoCollapse ||
		a.AutoCollapseSec != b.AutoCollapseSec ||
		a.SeparatorStyle != b.SeparatorStyle ||
		a.AlwaysHiddenEnabled != b.AlwaysHiddenEnabled ||
		a.AlwaysHiddenCollapsed != b.AlwaysHiddenCollapsed ||
		a.Health != b.Health ||
		a.HealthMessage != b.HealthMessage ||
		a.ConflictLevel != b.ConflictLevel ||
		a.ConflictDetected != b.ConflictDetected ||
		a.ExternalSpacerCount != b.ExternalSpacerCount ||
		a.ReadOnlyConflict != b.ReadOnlyConflict ||
		a.BridgeError != b.BridgeError ||
		a.ScreenCaptureAccess != b.ScreenCaptureAccess ||
		a.AccessibilityTrusted != b.AccessibilityTrusted ||
		a.NativeSpacerOn != b.NativeSpacerOn ||
		a.SystemDragActive != b.SystemDragActive ||
		a.TrayVisible != b.TrayVisible ||
		a.FullScreen != b.FullScreen ||
		a.MenuBarAutoHide != b.MenuBarAutoHide ||
		a.SeparatorFound != b.SeparatorFound ||
		a.SeparatorX != b.SeparatorX ||
		a.SeparatorWidth != b.SeparatorWidth ||
		a.SeparatorOnScreen != b.SeparatorOnScreen ||
		a.SpacerOrderValid != b.SpacerOrderValid ||
		a.NotchLeftX != b.NotchLeftX ||
		a.NotchRightX != b.NotchRightX ||
		a.Generation != b.Generation ||
		a.PendingReconcileCount != b.PendingReconcileCount ||
		a.LastActionNote != b.LastActionNote ||
		a.LastError != b.LastError ||
		a.Metrics != b.Metrics ||
		a.TuckBar.Open != b.TuckBar.Open ||
		a.TuckBar.AnchorX != b.TuckBar.AnchorX ||
		a.TuckBar.AnchorY != b.TuckBar.AnchorY ||
		a.TuckBar.DisplayID != b.TuckBar.DisplayID ||
		a.TuckBar.ShowAlwaysHidden != b.TuckBar.ShowAlwaysHidden ||
		a.TuckBar.BusyItemKey != b.TuckBar.BusyItemKey ||
		a.TuckBar.Notice != b.TuckBar.Notice {
		return false
	}
	return slices.Equal(a.AlwaysVisible, b.AlwaysVisible) &&
		slices.Equal(a.HiddenItems, b.HiddenItems) &&
		slices.Equal(a.AlwaysHiddenItems, b.AlwaysHiddenItems) &&
		slices.Equal(a.ConflictManagers, b.ConflictManagers) &&
		slices.Equal(a.PendingReconcileItems, b.PendingReconcileItems) &&
		slices.Equal(a.UnmatchedConfigItems, b.UnmatchedConfigItems) &&
		slices.Equal(a.ReconcileDiagnostics, b.ReconcileDiagnostics) &&
		liveMenuItemsEqual(a.LiveItems, b.LiveItems) &&
		liveMenuItemsEqual(a.TuckBar.Items, b.TuckBar.Items)
}

func captureStatusEqual(a, b capture.Status) bool {
	if a.Enabled != b.Enabled ||
		a.ScreenCaptureAccess != b.ScreenCaptureAccess ||
		a.PinsHidden != b.PinsHidden ||
		a.LastSavedPath != b.LastSavedPath ||
		a.LastNotice != b.LastNotice ||
		len(a.Pins) != len(b.Pins) {
		return false
	}
	for i := range a.Pins {
		pa, pb := &a.Pins[i], &b.Pins[i]
		if pa.ID != pb.ID ||
			pa.Title != pb.Title ||
			pa.Width != pb.Width ||
			pa.Height != pb.Height ||
			pa.PixelW != pb.PixelW ||
			pa.PixelH != pb.PixelH ||
			pa.ScreenX != pb.ScreenX ||
			pa.ScreenY != pb.ScreenY ||
			pa.HasOrigin != pb.HasOrigin ||
			pa.ScalePct != pb.ScalePct ||
			pa.OpacityPct != pb.OpacityPct ||
			pa.Visible != pb.Visible ||
			!pa.CreatedAt.Equal(pb.CreatedAt) ||
			!bytesEqualFast(pa.PNGData, pb.PNGData) {
			return false
		}
	}
	return true
}

func hidDevicesEqual(a, b []HIDDevice) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		da, db := &a[i], &b[i]
		if da.Product != db.Product ||
			da.Manufacturer != db.Manufacturer ||
			da.VendorIDHex != db.VendorIDHex ||
			da.ProductIDHex != db.ProductIDHex ||
			da.Transport != db.Transport ||
			da.IsM575 != db.IsM575 ||
			da.ReadOnlyProbe != db.ReadOnlyProbe ||
			!intPtrEqual(da.BatteryPercent, db.BatteryPercent) {
			return false
		}
	}
	return true
}

func dpiConfigEqual(a, b config.MouseDPIConfig) bool {
	return a.Enabled == b.Enabled &&
		a.AutoApplyOnLaunch == b.AutoApplyOnLaunch &&
		a.AutoRestoreOnReconnect == b.AutoRestoreOnReconnect &&
		maps.Equal(a.PreferredDPI, b.PreferredDPI)
}

func dpiDevicesEqual(a, b []DPIDevice) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		da, db := &a[i], &b[i]
		if da.DeviceKey != db.DeviceKey ||
			da.ModelKey != db.ModelKey ||
			da.Product != db.Product ||
			da.Manufacturer != db.Manufacturer ||
			da.VendorIDHex != db.VendorIDHex ||
			da.ProductIDHex != db.ProductIDHex ||
			da.Transport != db.Transport ||
			!intPtrEqual(da.BatteryPercent, db.BatteryPercent) ||
			da.IsM575 != db.IsM575 ||
			da.DeviceIndex != db.DeviceIndex ||
			da.HIDPPSupported != db.HIDPPSupported ||
			da.FeatureIndex != db.FeatureIndex ||
			da.DPIFeatureVersion != db.DPIFeatureVersion ||
			da.OnboardProfilesSupported != db.OnboardProfilesSupported ||
			da.CurrentDPI != db.CurrentDPI ||
			da.DefaultDPI != db.DefaultDPI ||
			da.IsRange != db.IsRange ||
			da.MinDPI != db.MinDPI ||
			da.MaxDPI != db.MaxDPI ||
			da.Step != db.Step ||
			da.PermissionDenied != db.PermissionDenied ||
			da.IOReturn != db.IOReturn ||
			da.IOReturnHex != db.IOReturnHex ||
			da.ReadOnlyFallback != db.ReadOnlyFallback ||
			da.Error != db.Error ||
			!slices.Equal(da.DiscreteDPIs, db.DiscreteDPIs) {
			return false
		}
	}
	return true
}
