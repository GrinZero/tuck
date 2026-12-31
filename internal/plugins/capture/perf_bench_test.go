package capture_test

import (
	"image"
	"image/color"
	"testing"

	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/capture"
)

// NOTE: All benchmarks in this file measure Go-side software annotation rasterization,
// PNG encoding, and in-memory Capture plugin status queries. They do NOT measure native
// ScreenCaptureKit / AppKit desktop frame acquisition.

func makeBenchBaseImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		row := y * img.Stride
		for x := 0; x < w; x++ {
			off := row + x*4
			img.Pix[off] = uint8(x)
			img.Pix[off+1] = uint8(y)
			img.Pix[off+2] = 96
			img.Pix[off+3] = 255
		}
	}
	return img
}

func makeBenchAnnotations() []capture.Annotation {
	return []capture.Annotation{
		{Tool: capture.ToolRect, ColorHex: "#FF5C72", StrokeWidth: 4, Start: capture.Point2D{X: 30, Y: 30}, End: capture.Point2D{X: 520, Y: 320}},
		{Tool: capture.ToolEllipse, ColorHex: "#4CC9FF", StrokeWidth: 4, Start: capture.Point2D{X: 80, Y: 60}, End: capture.Point2D{X: 580, Y: 360}},
		{Tool: capture.ToolArrow, ColorHex: "#F59E0B", StrokeWidth: 4, Start: capture.Point2D{X: 40, Y: 380}, End: capture.Point2D{X: 600, Y: 80}},
		{Tool: capture.ToolPen, ColorHex: "#34D399", StrokeWidth: 4, Points: []capture.Point2D{
			{X: 50, Y: 100}, {X: 150, Y: 180}, {X: 280, Y: 120}, {X: 410, Y: 260}, {X: 560, Y: 210},
		}},
		{Tool: capture.ToolMosaic, ColorHex: "#FF5C72", StrokeWidth: 4, Start: capture.Point2D{X: 120, Y: 120}, End: capture.Point2D{X: 440, Y: 300}},
		{Tool: capture.ToolNumber, ColorHex: "#A855F7", Start: capture.Point2D{X: 200, Y: 160}, Number: 12},
		{Tool: capture.ToolText, ColorHex: "#F8FAFC", Start: capture.Point2D{X: 100, Y: 340}, Text: "TUCK PERF 100X"},
	}
}

// BenchmarkGoAnnotationRaster_AllTools measures Go software annotation rasterization
// across all 7 tools on a 1600x1000 Retina-scaled RGBA buffer (not native desktop capture).
func BenchmarkGoAnnotationRaster_AllTools(b *testing.B) {
	base := makeBenchBaseImage(1600, 1000)
	rect := capture.Rect2D{X: 0, Y: 0, W: 1600, H: 1000}
	items := makeBenchAnnotations()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := capture.RenderAnnotatedImageScaled(base, rect, items, 2.0)
		if out == nil || out.Bounds().Dx() != 1600 {
			b.Fatalf("unexpected rendered image: %v", out)
		}
	}
}

// BenchmarkGoAnnotationRaster_ThickLineAndArrow measures Go software rasterization
// for thick anti-aliased arrows and multi-segment pen strokes (not native desktop capture).
func BenchmarkGoAnnotationRaster_ThickLineAndArrow(b *testing.B) {
	base := makeBenchBaseImage(1600, 1000)
	rect := capture.Rect2D{X: 0, Y: 0, W: 1600, H: 1000}
	items := []capture.Annotation{
		{Tool: capture.ToolArrow, ColorHex: "#FF5C72", StrokeWidth: 6, Start: capture.Point2D{X: 20, Y: 20}, End: capture.Point2D{X: 760, Y: 480}},
		{Tool: capture.ToolPen, ColorHex: "#4CC9FF", StrokeWidth: 6, Points: []capture.Point2D{
			{X: 20, Y: 450}, {X: 220, Y: 50}, {X: 450, Y: 450}, {X: 760, Y: 40},
		}},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := capture.RenderAnnotatedImageScaled(base, rect, items, 2.0)
		if out == nil || out.Bounds().Dx() != 1600 {
			b.Fatalf("unexpected rendered image: %v", out)
		}
	}
}

// BenchmarkGoAnnotationRaster_Mosaic measures Go software mosaic pixelation over a
// 700x420 region on a 1600x1000 RGBA buffer (not native desktop capture).
func BenchmarkGoAnnotationRaster_Mosaic(b *testing.B) {
	base := makeBenchBaseImage(1600, 1000)
	rect := capture.Rect2D{X: 0, Y: 0, W: 1600, H: 1000}
	items := []capture.Annotation{
		{Tool: capture.ToolMosaic, StrokeWidth: 4, Start: capture.Point2D{X: 40, Y: 40}, End: capture.Point2D{X: 740, Y: 460}},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := capture.RenderAnnotatedImageScaled(base, rect, items, 2.0)
		if out == nil || out.Bounds().Dx() != 1600 {
			b.Fatalf("unexpected rendered image: %v", out)
		}
	}
}

// BenchmarkGoPNGEncode measures Go PNG encoding speed (BestSpeed) for a 1280x800 RGBA image.
func BenchmarkGoPNGEncode(b *testing.B) {
	base := makeBenchBaseImage(1280, 800)
	for y := 100; y < 700; y++ {
		for x := 100; x < 1180; x++ {
			base.SetRGBA(x, y, color.RGBA{R: 32, G: 44, B: 68, A: 255})
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		encoded, err := capture.EncodeImage(base, "png")
		if err != nil || len(encoded) == 0 {
			b.Fatalf("EncodeImage failed: err=%v len=%d", err, len(encoded))
		}
	}
}

// BenchmarkCapturePluginStatus_Cached measures Go-side Capture plugin Status() snapshot cost
// (with cached ScreenCapture TCC check, not a native capture frame).
func BenchmarkCapturePluginStatus_Cached(b *testing.B) {
	p := capture.New(plugin.HostCallbacks{})
	defer func() { _ = p.Close() }()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = p.Status()
	}
}
