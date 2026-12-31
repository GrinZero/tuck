//go:build darwin

package sysbridge

import (
	"encoding/json"
	"testing"
)

type probeGeometrySummary struct {
	Items []json.RawMessage `json:"items"`
}

type resolveAXSummary struct {
	Trusted    bool                       `json:"trusted"`
	Identities map[string]json.RawMessage `json:"identities"`
}

// BenchmarkMenuBarProbeGeometryJSON measures live CGWindowList menu-bar geometry probing
// and reports the real item count processed per operation.
func BenchmarkMenuBarProbeGeometryJSON(b *testing.B) {
	if err := BridgeError(); err != nil {
		b.Skipf("bridge unavailable: %v", err)
	}
	warmRaw, err := MenuBarProbeGeometryJSON()
	if err != nil || len(warmRaw) == 0 {
		b.Fatalf("probe preflight failed: err=%v len=%d", err, len(warmRaw))
	}
	var pre probeGeometrySummary
	if err := json.Unmarshal([]byte(warmRaw), &pre); err != nil {
		b.Fatalf("probe preflight invalid JSON: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	var totalItems float64
	for i := 0; i < b.N; i++ {
		raw, err := MenuBarProbeGeometryJSON()
		if err != nil || len(raw) == 0 {
			b.Fatalf("probe failed: err=%v len=%d", err, len(raw))
		}
		var snap probeGeometrySummary
		if err := json.Unmarshal([]byte(raw), &snap); err != nil {
			b.Fatalf("probe invalid JSON: %v", err)
		}
		totalItems += float64(len(snap.Items))
	}
	b.ReportMetric(totalItems/float64(b.N), "items/op")
}

// BenchmarkMenuBarResolveAXJSON_Warm measures steady-state AX resolution with a warm
// negative-PID TTL cache. It skips when Accessibility TCC is not granted so untrusted
// empty fast-rejects are never mistaken for real AX traversal throughput.
func BenchmarkMenuBarResolveAXJSON_Warm(b *testing.B) {
	if err := BridgeError(); err != nil {
		b.Skipf("bridge unavailable: %v", err)
	}
	if !AccessibilityTrusted() {
		b.Skip("Accessibility permission not granted to test binary; skipping to avoid measuring untrusted empty fast-reject")
	}
	MenuBarClearAXCache()
	warmRaw, err := MenuBarResolveAXJSON(180)
	if err != nil || len(warmRaw) == 0 {
		b.Fatalf("resolve_ax warmup failed: err=%v len=%d", err, len(warmRaw))
	}
	var pre resolveAXSummary
	if err := json.Unmarshal([]byte(warmRaw), &pre); err != nil {
		b.Fatalf("resolve_ax warmup invalid JSON: %v", err)
	}
	if !pre.Trusted {
		b.Skip("AX bridge reported trusted=false; skipping to avoid measuring untrusted empty fast-reject")
	}

	b.ReportAllocs()
	b.ResetTimer()
	var totalIDs float64
	for i := 0; i < b.N; i++ {
		raw, err := MenuBarResolveAXJSON(180)
		if err != nil || len(raw) == 0 {
			b.Fatalf("resolve_ax failed: err=%v len=%d", err, len(raw))
		}
		var res resolveAXSummary
		if err := json.Unmarshal([]byte(raw), &res); err != nil || !res.Trusted {
			b.Fatalf("resolve_ax invalid/untrusted JSON: err=%v trusted=%v", err, res.Trusted)
		}
		totalIDs += float64(len(res.Identities))
	}
	b.ReportMetric(totalIDs/float64(b.N), "identities/op")
}

// BenchmarkMenuBarResolveAXJSON_Cold clears the negative-PID TTL cache before every
// timed iteration so real cold AX traversal cost is measured separately from warm cache hits.
func BenchmarkMenuBarResolveAXJSON_Cold(b *testing.B) {
	if err := BridgeError(); err != nil {
		b.Skipf("bridge unavailable: %v", err)
	}
	if !AccessibilityTrusted() {
		b.Skip("Accessibility permission not granted to test binary; skipping to avoid measuring untrusted empty fast-reject")
	}
	MenuBarClearAXCache()
	preRaw, err := MenuBarResolveAXJSON(180)
	if err != nil || len(preRaw) == 0 {
		b.Fatalf("resolve_ax preflight failed: err=%v len=%d", err, len(preRaw))
	}
	var pre resolveAXSummary
	if err := json.Unmarshal([]byte(preRaw), &pre); err != nil {
		b.Fatalf("resolve_ax preflight invalid JSON: %v", err)
	}
	if !pre.Trusted {
		b.Skip("AX bridge reported trusted=false; skipping to avoid measuring untrusted empty fast-reject")
	}

	b.ReportAllocs()
	b.ResetTimer()
	var totalIDs float64
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		MenuBarClearAXCache()
		b.StartTimer()
		raw, err := MenuBarResolveAXJSON(180)
		if err != nil || len(raw) == 0 {
			b.Fatalf("resolve_ax failed: err=%v len=%d", err, len(raw))
		}
		var res resolveAXSummary
		if err := json.Unmarshal([]byte(raw), &res); err != nil || !res.Trusted {
			b.Fatalf("resolve_ax invalid/untrusted JSON: err=%v trusted=%v", err, res.Trusted)
		}
		totalIDs += float64(len(res.Identities))
	}
	b.ReportMetric(totalIDs/float64(b.N), "identities/op")
}

// BenchmarkCapturePollEventJSON_Idle measures single non-blocking poll cost on an empty
// event queue (used as a microbenchmark baseline; production uses blocking CaptureWaitEvents).
func BenchmarkCapturePollEventJSON_Idle(b *testing.B) {
	if err := BridgeError(); err != nil {
		b.Skipf("bridge unavailable: %v", err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = CaptureOverlayPollEventJSON()
	}
}
