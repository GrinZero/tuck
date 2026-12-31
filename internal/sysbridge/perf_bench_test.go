//go:build darwin

package sysbridge

import (
	"testing"
)

func BenchmarkMenuBarProbeGeometryJSON(b *testing.B) {
	if err := BridgeError(); err != nil {
		b.Skipf("bridge unavailable: %v", err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		raw, err := MenuBarProbeGeometryJSON()
		if err != nil || len(raw) == 0 {
			b.Fatalf("probe failed: err=%v len=%d", err, len(raw))
		}
	}
}

func BenchmarkMenuBarResolveAXJSON(b *testing.B) {
	if err := BridgeError(); err != nil {
		b.Skipf("bridge unavailable: %v", err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		raw, err := MenuBarResolveAXJSON(180)
		if err != nil || len(raw) == 0 {
			b.Fatalf("resolve_ax failed: err=%v len=%d", err, len(raw))
		}
	}
}

func BenchmarkCapturePollEventJSON_Idle(b *testing.B) {
	if err := BridgeError(); err != nil {
		b.Skipf("bridge unavailable: %v", err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = CaptureOverlayPollEventJSON()
	}
}
