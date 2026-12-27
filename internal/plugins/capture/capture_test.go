package capture_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/GrinZero/tuck/internal/config"
	"github.com/GrinZero/tuck/internal/plugin"
	"github.com/GrinZero/tuck/internal/plugins/capture"
)

func TestCaptureAnnotationsPinLifecycleAndSwatches(t *testing.T) {
	// QA Fix #4: 6th swatch must be high-contrast in both Dark and Light
	darkSwatches := capture.PaletteSwatches(true)
	lightSwatches := capture.PaletteSwatches(false)
	if darkSwatches[5] != "#F8FAFC" || lightSwatches[5] != "#1E293B" {
		t.Fatalf("unexpected 6th swatch colors: dark=%s light=%s", darkSwatches[5], lightSwatches[5])
	}

	// Annotation stack with all 7 tools + Undo/Redo
	stack := capture.NewAnnotationStack()
	tools := []capture.ToolKind{
		capture.ToolRect, capture.ToolEllipse, capture.ToolArrow,
		capture.ToolPen, capture.ToolMosaic, capture.ToolText, capture.ToolNumber,
	}
	for _, tool := range tools {
		stack.Add(capture.Annotation{
			Tool:        tool,
			ColorHex:    "#FF5C72",
			StrokeWidth: 3.5,
			Start:       capture.Point2D{X: 20, Y: 20},
			End:         capture.Point2D{X: 160, Y: 100},
			Points:      []capture.Point2D{{X: 20, Y: 20}, {X: 80, Y: 60}, {X: 140, Y: 90}},
			Text:        "测试标注",
		})
	}
	if len(stack.Items) != 7 {
		t.Fatalf("expected 7 annotations, got %d", len(stack.Items))
	}
	if !stack.Undo() || len(stack.Items) != 6 {
		t.Fatalf("Undo failed")
	}
	if !stack.Redo() || len(stack.Items) != 7 {
		t.Fatalf("Redo failed")
	}

	// Raster rendering produces valid PNG & JPG
	base := capture.GeneratePreviewCanvas(420, 260, true)
	out := capture.RenderAnnotatedImage(base, capture.Rect2D{X: 0, Y: 0, W: 420, H: 260}, stack.Items)
	pngBytes, err := capture.EncodeImage(out, "png")
	if err != nil || len(pngBytes) < 100 {
		t.Fatalf("EncodeImage PNG failed: err=%v len=%d", err, len(pngBytes))
	}
	jpgBytes, err := capture.EncodeImage(out, "jpg")
	if err != nil || len(jpgBytes) < 100 {
		t.Fatalf("EncodeImage JPG failed: err=%v len=%d", err, len(jpgBytes))
	}

	// Plugin Pin lifecycle & file save
	p := capture.New(plugin.HostCallbacks{})
	defer func() { _ = p.Close() }()
	_ = p.Activate()

	saveDir := filepath.Join(t.TempDir(), "Shots")
	cc := config.DefaultCaptureConfig()
	cc.SaveDir = saveDir
	raw, _ := json.Marshal(cc)
	if err := p.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}

	savedPath, err := p.SaveImage(out)
	if err != nil {
		t.Fatalf("SaveImage: %v", err)
	}
	if _, err := os.Stat(savedPath); err != nil {
		t.Fatalf("saved screenshot missing: %v", err)
	}

	pin, err := p.AddPin("测试贴图", out)
	if err != nil || pin.ID == "" {
		t.Fatalf("AddPin failed: %v", err)
	}
	if got := p.AdjustPinScale(pin.ID, 500); got != 400 {
		t.Fatalf("scale upper clamp = %d want 400", got)
	}
	if got := p.AdjustPinScale(pin.ID, -500); got != 25 {
		t.Fatalf("scale lower clamp = %d want 25", got)
	}
	if got := p.CyclePinOpacity(pin.ID, 0); got != 80 {
		t.Fatalf("opacity cycle = %d want 80", got)
	}
	if hidden := p.ToggleAllPinsVisibility(); !hidden || p.Status().VisiblePinCount() != 0 {
		t.Fatalf("expected all pins hidden, got hidden=%v visible=%d", hidden, p.Status().VisiblePinCount())
	}
	if hidden := p.ToggleAllPinsVisibility(); hidden || p.Status().VisiblePinCount() != 1 {
		t.Fatalf("expected all pins restored, got hidden=%v visible=%d", hidden, p.Status().VisiblePinCount())
	}
	p.RemovePin(pin.ID)
	if len(p.Status().Pins) != 0 {
		t.Fatalf("expected 0 pins after RemovePin")
	}
}
