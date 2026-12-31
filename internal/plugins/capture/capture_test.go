package capture_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/capture"
	"github.com/pocketlake/tuck/internal/sysbridge"
)

func TestCaptureSelectionStateMachineWindowSnapHandlesAndNudge(t *testing.T) {
	windows := []capture.WindowBounds{
		{Owner: "Safari", Title: "Docs", X: 120, Y: 80, Width: 900, Height: 620},
		{Owner: "Finder", Title: "Desktop", X: 50, Y: 40, Width: 1200, Height: 800},
		// Partially off-screen window to test screen clamping
		{Owner: "Terminal", Title: "Edge", X: 1400, Y: 900, Width: 600, Height: 400},
	}

	sess := capture.NewSelectionSession(0, 0, 1728, 1117, windows, true)
	if sess.Phase != capture.PhaseSelecting {
		t.Fatalf("initial phase = %s, want selecting", sess.Phase)
	}

	// 1. Hover over Safari (topmost) -> single click snaps to Safari window
	sess.OnMouseMove(300, 200)
	if !sess.HasHoverWindow || sess.HoveredWindow.Owner != "Safari" {
		t.Fatalf("expected Safari hover snap, got has=%v owner=%q", sess.HasHoverWindow, sess.HoveredWindow.Owner)
	}
	sess.OnMouseDown(300, 200)
	if !sess.OnMouseUp(301, 201) {
		t.Fatalf("single click should lock snapped Safari window")
	}
	if sess.Phase != capture.PhaseSelected {
		t.Fatalf("phase after snap click = %s, want selected", sess.Phase)
	}
	if sess.Selection != (capture.FloatRect{X: 120, Y: 80, W: 900, H: 620}) {
		t.Fatalf("unexpected snapped rect: %+v", sess.Selection)
	}

	// 2. Click outside -> reverse drag (bottom-right to top-left) creates normalized free selection
	sess.OnMouseDown(1500, 900)
	sess.OnMouseMove(1100, 600)
	if !sess.OnMouseUp(1100, 600) {
		t.Fatalf("reverse drag should lock selection")
	}
	if sess.Selection != (capture.FloatRect{X: 1100, Y: 600, W: 400, H: 300}) {
		t.Fatalf("reverse drag rect = %+v, want {1100 600 400 300}", sess.Selection)
	}

	// 3. Drag interior to move + clamp to screen edge
	sess.OnMouseDown(1200, 700)
	sess.OnMouseMove(1800, 1200)
	sess.OnMouseUp(1800, 1200)
	if sess.Selection.X != 1728-400 || sess.Selection.Y != 1117-300 || sess.Selection.W != 400 || sess.Selection.H != 300 {
		t.Fatalf("clamped move rect = %+v", sess.Selection)
	}

	// 4. All 8 handles hit-test accurately
	for _, h := range capture.AllHandles {
		pt := capture.HandlePoint(sess.Selection, h)
		got := capture.HitTestSelection(sess.Selection, pt.X, pt.Y, 9.0)
		if got != h {
			t.Fatalf("HitTestSelection(%s) at (%.1f, %.1f) = %s", h, pt.X, pt.Y, got)
		}
	}

	// 5. Resize NW handle past SE corner -> normalizes flipped edges cleanly
	orig := capture.FloatRect{X: 200, Y: 200, W: 100, H: 80}
	flipped := capture.ResizeRectFromHandle(orig, capture.HandleNW, 400, 350, 1728, 1117)
	if flipped != (capture.FloatRect{X: 300, Y: 280, W: 100, H: 70}) {
		t.Fatalf("flipped NW resize = %+v, want {300 280 100 70}", flipped)
	}

	// 6. Drag SE handle via session
	sess.Selection = capture.FloatRect{X: 100, Y: 100, W: 200, H: 150}
	sess.Phase = capture.PhaseSelected
	sePt := capture.HandlePoint(sess.Selection, capture.HandleSE)
	sess.OnMouseDown(sePt.X, sePt.Y)
	sess.OnMouseMove(sePt.X+50, sePt.Y+40)
	sess.OnMouseUp(sePt.X+50, sePt.Y+40)
	if sess.Selection != (capture.FloatRect{X: 100, Y: 100, W: 250, H: 190}) {
		t.Fatalf("SE handle resize rect = %+v, want {100 100 250 190}", sess.Selection)
	}

	// 7. 1px precision keyboard nudge & edge clamp
	if !sess.Nudge(-1, 1) {
		t.Fatalf("expected Nudge to succeed in PhaseSelected")
	}
	if sess.Selection.X != 99 || sess.Selection.Y != 101 {
		t.Fatalf("after 1px nudge = %+v, want X=99 Y=101", sess.Selection)
	}
	sess.Nudge(-5000, -5000)
	if sess.Selection.X != 0 || sess.Selection.Y != 0 {
		t.Fatalf("nudge should clamp at (0, 0), got %+v", sess.Selection)
	}

	// 8. Off-screen window snap clamps cleanly inside screen
	_, edgeRect, ok := capture.FindSnapWindowOnScreen(windows, 0, 0, 1728, 1117, 1500, 950)
	if !ok {
		t.Fatalf("expected edge Terminal window snap")
	}
	if edgeRect != (capture.FloatRect{X: 1400, Y: 900, W: 328, H: 217}) {
		t.Fatalf("clamped edge window rect = %+v", edgeRect)
	}
}

func TestRetinaCoordinateMappingAndColorFormatting(t *testing.T) {
	// 2x Retina 1728x1117 -> 3456x2234 zero-offset check
	sel := capture.FloatRect{X: 123, Y: 45, W: 400, H: 250}
	px := capture.LogicalRectToPixelRect(sel, 2.0, 3456, 2234)
	if px != (capture.Rect2D{X: 246, Y: 90, W: 800, H: 500}) {
		t.Fatalf("2x Retina pixel rect = %+v, want {246 90 800 500}", px)
	}

	// Edge clamping on out-of-bounds logical rect
	edge := capture.LogicalRectToPixelRect(capture.FloatRect{X: 1700, Y: 1100, W: 200, H: 200}, 2.0, 3456, 2234)
	if edge.X+edge.W > 3456 || edge.Y+edge.H > 2234 || edge.W <= 0 || edge.H <= 0 {
		t.Fatalf("edge pixel rect out of bounds: %+v", edge)
	}

	if got := capture.FormatHexColor(0x4C, 0xC9, 0xFF); got != "#4CC9FF" {
		t.Fatalf("FormatHexColor = %q", got)
	}
	if got := capture.FormatRGBColor(76, 201, 255); got != "rgb(76, 201, 255)" {
		t.Fatalf("FormatRGBColor = %q", got)
	}
}

func TestCaptureAnnotationsPinLifecycleAndSwatches(t *testing.T) {
	// QA Fix #4: 6th swatch must be high-contrast in both Dark and Light
	darkSwatches := capture.PaletteSwatches(true)
	lightSwatches := capture.PaletteSwatches(false)
	if darkSwatches[5] != "#F8FAFC" || lightSwatches[5] != "#1E293B" {
		t.Fatalf("unexpected 6th swatch colors: dark=%s light=%s", darkSwatches[5], lightSwatches[5])
	}

	// Annotation stack with all 7 tools + multi-digit numbered badges + Undo/Redo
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
			Text:        "HELLO 123",
		})
	}
	// Add a 10th badge to ensure two-digit numerals render cleanly
	stack.Add(capture.Annotation{
		Tool:     capture.ToolNumber,
		ColorHex: "#4CC9FF",
		Start:    capture.Point2D{X: 260, Y: 80},
		Number:   12,
	})
	if len(stack.Items) != 8 {
		t.Fatalf("expected 8 annotations, got %d", len(stack.Items))
	}
	if !stack.Undo() || len(stack.Items) != 7 {
		t.Fatalf("Undo failed")
	}
	if !stack.Redo() || len(stack.Items) != 8 {
		t.Fatalf("Redo failed")
	}

	// Verify 2x Retina scaled raster rendering modifies pixels vs unannotated base
	base := image.NewRGBA(image.Rect(0, 0, 840, 520))
	for y := 0; y < 520; y++ {
		for x := 0; x < 840; x++ {
			base.SetRGBA(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 90, A: 255})
		}
	}
	plain := capture.RenderAnnotatedImageScaled(base, capture.Rect2D{X: 0, Y: 0, W: 840, H: 520}, nil, 2.0)
	out := capture.RenderAnnotatedImageScaled(base, capture.Rect2D{X: 0, Y: 0, W: 840, H: 520}, stack.Items, 2.0)
	diffPixels := 0
	for i := 0; i < len(out.Pix); i += 4 {
		if out.Pix[i] != plain.Pix[i] || out.Pix[i+1] != plain.Pix[i+1] || out.Pix[i+2] != plain.Pix[i+2] {
			diffPixels++
		}
	}
	if diffPixels < 1500 {
		t.Fatalf("expected significant annotated pixel diff across 7 tools, got %d", diffPixels)
	}

	pngBytes, err := capture.EncodeImage(out, "png")
	if err != nil || len(pngBytes) < 100 {
		t.Fatalf("EncodeImage PNG failed: err=%v len=%d", err, len(pngBytes))
	}
	jpgBytes, err := capture.EncodeImage(out, "jpg")
	if err != nil || len(jpgBytes) < 100 {
		t.Fatalf("EncodeImage JPG failed: err=%v len=%d", err, len(jpgBytes))
	}

	// Plugin Pin lifecycle, SavePNGBytes, & in-place Pin placement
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

	savedPath, err := p.SavePNGBytes(pngBytes)
	if err != nil {
		t.Fatalf("SavePNGBytes: %v", err)
	}
	savedRaw, err := os.ReadFile(savedPath)
	if err != nil || len(savedRaw) < 100 {
		t.Fatalf("saved screenshot invalid: err=%v len=%d", err, len(savedRaw))
	}
	decodedCfg, err := png.DecodeConfig(bytes.NewReader(savedRaw))
	if err != nil || decodedCfg.Width != 840 || decodedCfg.Height != 520 {
		t.Fatalf("saved PNG dims = %dx%d err=%v, want 840x520", decodedCfg.Width, decodedCfg.Height, err)
	}

	pin, err := p.AddPinFromPNG("Safari 贴图", pngBytes, 420, 260, 120, 240, true)
	if err != nil || pin.ID == "" {
		t.Fatalf("AddPinFromPNG failed: %v", err)
	}
	if !pin.HasOrigin || pin.ScreenX != 120 || pin.ScreenY != 240 || pin.Width != 420 || pin.PixelW != 840 {
		t.Fatalf("pin metadata mismatch: %+v", pin)
	}
	p.SetPinScaleAndOpacity(pin.ID, 150, 75)
	if st := p.Status(); st.Pins[0].ScalePct != 150 || st.Pins[0].OpacityPct != 75 {
		t.Fatalf("SetPinScaleAndOpacity mismatch: %+v", st.Pins[0])
	}
	if got := p.AdjustPinScale(pin.ID, 500); got != 400 {
		t.Fatalf("scale upper clamp = %d want 400", got)
	}
	if got := p.AdjustPinScale(pin.ID, -500); got != 25 {
		t.Fatalf("scale lower clamp = %d want 25", got)
	}
	if got := p.CyclePinOpacity(pin.ID, 0); got != 55 {
		t.Fatalf("opacity cycle from 75 = %d want 55", got)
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

	// Real macOS NSPasteboard PNG round-trip check
	if runtime.GOOS == "darwin" {
		if err := capture.CopyPNGToClipboard(pngBytes); err != nil {
			t.Fatalf("CopyPNGToClipboard: %v", err)
		}
		gotPB, err := capture.ReadPNGFromClipboard()
		if err != nil || len(gotPB) < 100 {
			t.Fatalf("ReadPNGFromClipboard failed: err=%v len=%d", err, len(gotPB))
		}
		pbCfg, err := png.DecodeConfig(bytes.NewReader(gotPB))
		if err != nil || pbCfg.Width != 840 || pbCfg.Height != 520 {
			t.Fatalf("clipboard PNG dims = %dx%d err=%v, want 840x520", pbCfg.Width, pbCfg.Height, err)
		}
	}
}

func TestCaptureStabilityNilAndNonFiniteBoundaries(t *testing.T) {
	if _, err := capture.EncodeImage(nil, "png"); err == nil {
		t.Fatalf("expected error from EncodeImage(nil)")
	}

	p := capture.New(plugin.HostCallbacks{})
	defer func() { _ = p.Close() }()
	p.SetStatusListener(func(capture.Status) {
		panic("simulated capture listener panic")
	})

	if _, err := p.AddPin("nil-img", nil); err == nil {
		t.Fatalf("expected error from AddPin(title, nil)")
	}

	// Valid tiny 2x2 PNG with NaN/Inf coords & absurd dimensions must sanitize cleanly.
	tiny := image.NewRGBA(image.Rect(0, 0, 2, 2))
	tinyPNG, err := capture.EncodeImage(tiny, "png")
	if err != nil {
		t.Fatalf("EncodeImage tiny: %v", err)
	}
	pin, err := p.AddPinFromPNG("edge", tinyPNG, 999999, -50, math.NaN(), math.Inf(1), true)
	if err != nil {
		t.Fatalf("AddPinFromPNG with non-finite coords failed: %v", err)
	}
	if pin.HasOrigin || pin.Width > 16384 || pin.Height <= 0 {
		t.Fatalf("expected sanitized pin origin/dimensions, got %+v", pin)
	}

	// RenderAnnotatedImageScaled with nil src, NaN/Inf scale, and extreme/non-finite annotations must never panic or hang.
	if out := capture.RenderAnnotatedImageScaled(nil, capture.Rect2D{W: 10, H: 10}, nil, 1.0); out == nil {
		t.Fatalf("expected non-nil fallback image for nil src")
	}
	base := image.NewRGBA(image.Rect(0, 0, 64, 64))
	extremeAnns := []capture.Annotation{
		{Tool: capture.ToolRect, ColorHex: "bad", StrokeWidth: math.NaN(), Start: capture.Point2D{X: math.NaN(), Y: 0}, End: capture.Point2D{X: 1e9, Y: 1e9}},
		{Tool: capture.ToolEllipse, ColorHex: "#FF0000", StrokeWidth: 500, Start: capture.Point2D{X: -1e7, Y: -1e7}, End: capture.Point2D{X: 1e7, Y: 1e7}},
		{Tool: capture.ToolArrow, ColorHex: "#00FF00", StrokeWidth: math.Inf(1), Start: capture.Point2D{X: -50000, Y: 0}, End: capture.Point2D{X: 50000, Y: 50000}},
		{Tool: capture.ToolPen, ColorHex: "#0000FF", StrokeWidth: 2, Points: []capture.Point2D{{X: math.NaN(), Y: 0}, {X: 10, Y: 10}, {X: 1e8, Y: -1e8}}},
		{Tool: capture.ToolMosaic, ColorHex: "#FFFFFF", StrokeWidth: 0, Start: capture.Point2D{X: -1e6, Y: -1e6}, End: capture.Point2D{X: 1e6, Y: 1e6}},
		{Tool: capture.ToolText, ColorHex: "#FFFFFF", StrokeWidth: 3, Start: capture.Point2D{X: 5, Y: 5}, Text: strings.Repeat("LONGTEXT", 200)},
		{Tool: capture.ToolNumber, ColorHex: "#FFFFFF", StrokeWidth: 3, Start: capture.Point2D{X: 20, Y: 20}, Number: -99},
	}
	out := capture.RenderAnnotatedImageScaled(base, capture.Rect2D{X: -10, Y: -10, W: 120, H: 120}, extremeAnns, math.NaN())
	if out == nil || out.Bounds().Dx() <= 0 || out.Bounds().Dy() <= 0 {
		t.Fatalf("unexpected rendered output for extreme annotations: %v", out)
	}

	// GeneratePreviewCanvas clamps zero/negative and absurdly large dimensions cleanly.
	smallPrev := capture.GeneratePreviewCanvas(0, -10, true)
	bigPrev := capture.GeneratePreviewCanvas(99999, 99999, false)
	if smallPrev.Bounds().Dx() < 16 || bigPrev.Bounds().Dx() > 4096 || bigPrev.Bounds().Dy() > 4096 {
		t.Fatalf("GeneratePreviewCanvas failed to clamp bounds: small=%v big=%v", smallPrev.Bounds(), bigPrev.Bounds())
	}
}

// TestNative6KMosaicFullCoverageZeroPrivacyLeak verifies P0 #2: large 6K / 3000x1650 selections
// with fine mosaic strokes adaptively scale block step instead of returning early at 65536 blocks,
// guaranteeing 100% pixel redaction (0 unredacted pixels at top, middle, and bottom-right).
func TestNative6KMosaicFullCoverageZeroPrivacyLeak(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin CoreGraphics mosaic test")
	}
	cases := []struct {
		name    string
		w, h    int32
		blockPt float64
	}{
		{"3000x1650_fine_8pt", 3000, 1650, 8.0},
		{"6K_6016x3384_fine_6pt", 6016, 3384, 6.0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := sysbridge.CaptureVerifyMosaicCoverageJSON(tc.w, tc.h, tc.blockPt)
			if err != nil {
				t.Fatalf("CaptureVerifyMosaicCoverageJSON(%dx%d, %.1f): %v", tc.w, tc.h, tc.blockPt, err)
			}
			var res struct {
				OK                  bool    `json:"ok"`
				EffectiveStep       float64 `json:"effective_step"`
				BlocksDrawn         uint64  `json:"blocks_drawn"`
				UnredactedPixels    uint64  `json:"unredacted_pixels"`
				BottomRightRedacted bool    `json:"bottom_right_redacted"`
				Error               string  `json:"error"`
			}
			if err := json.Unmarshal([]byte(raw), &res); err != nil {
				t.Fatalf("invalid mosaic verify JSON: %v raw=%s", err, raw)
			}
			if !res.OK || res.UnredactedPixels != 0 || !res.BottomRightRedacted || res.BlocksDrawn == 0 || res.BlocksDrawn > 65536 {
				t.Fatalf("PRIVACY REGRESSION on %s: %+v (raw=%s)", tc.name, res, raw)
			}
		})
	}
}
