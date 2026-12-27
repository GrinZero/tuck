//go:build darwin

package keepawake

import "github.com/pocketlake/tuck/internal/sysbridge"

const (
	assertionTypeDisplaySleep = "PreventUserIdleDisplaySleep"
	assertionTypeSystemSleep  = "PreventUserIdleSystemSleep"
)

type darwinPowerBackend struct{}

func newNativePowerBackend() PowerBackend {
	return darwinPowerBackend{}
}

func (darwinPowerBackend) Acquire(assertionType string, reason string) (uint32, error) {
	return sysbridge.IOPMAcquire(assertionType, reason)
}

func (darwinPowerBackend) Release(assertionID uint32) error {
	return sysbridge.IOPMRelease(assertionID)
}

func (darwinPowerBackend) ReadPowerInfo() PowerInfo {
	hasBat, pct, onAC := sysbridge.IOPSReadPower()
	return PowerInfo{
		HasBattery:     hasBat,
		BatteryPercent: pct,
		OnACPower:      onAC,
	}
}
