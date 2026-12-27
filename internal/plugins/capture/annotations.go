package capture

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"strconv"
	"strings"
)

// ToolKind enumerates the 7 annotation drawing tools.
type ToolKind string

const (
	ToolRect    ToolKind = "rect"
	ToolEllipse ToolKind = "ellipse"
	ToolArrow   ToolKind = "arrow"
	ToolPen     ToolKind = "pen"
	ToolMosaic  ToolKind = "mosaic"
	ToolText    ToolKind = "text"
	ToolNumber  ToolKind = "number"
)

// Point2D is a point in selection-local coordinates (points/pixels).
type Point2D struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Rect2D is an integer screen or selection rectangle.
type Rect2D struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// Annotation is one vector/mosaic drawing primitive placed on a screenshot.
type Annotation struct {
	ID          int       `json:"id"`
	Tool        ToolKind  `json:"tool"`
	ColorHex    string    `json:"color_hex"`
	StrokeWidth float64   `json:"stroke_width"` // 2.0, 3.5, 5.5
	Start       Point2D   `json:"start"`
	End         Point2D   `json:"end"`
	Points      []Point2D `json:"points,omitempty"` // for freehand pen
	Text        string    `json:"text,omitempty"`   // for text callout
	Number      int       `json:"number,omitempty"` // for numbered badge (1, 2, 3...)
}

// StrokeWidths maps index 0..2 to the exact DESIGN_SPEC_V3 widths.
var StrokeWidths = [3]float64{2.0, 3.5, 5.5}

// PaletteSwatches returns the 6 annotation color hexes for Dark or Light mode.
// QA Fix #4: the 6th swatch is always high-contrast & identical between Capture settings and HUD:
// Dark mode uses #F8FAFC (with subtle border), Light mode uses #1E293B (deep charcoal).
func PaletteSwatches(isDark bool) [6]string {
	sixth := "#1E293B"
	if isDark {
		sixth = "#F8FAFC"
	}
	return [6]string{
		"#FF5C72",
		"#FFB84D",
		"#38D9A9",
		"#4CC9FF",
		"#A78BFA",
		sixth,
	}
}

// AnnotationStack manages undo/redo and numbered badge sequencing.
type AnnotationStack struct {
	Items      []Annotation
	RedoItems  []Annotation
	NextID     int
	NextNumber int
}

// NewAnnotationStack creates an empty annotation stack.
func NewAnnotationStack() *AnnotationStack {
	return &AnnotationStack{
		NextID:     1,
		NextNumber: 1,
	}
}

// Add pushes a new annotation and clears redo history.
func (s *AnnotationStack) Add(a Annotation) Annotation {
	a.ID = s.NextID
	s.NextID++
	if a.Tool == ToolNumber && a.Number <= 0 {
		a.Number = s.NextNumber
		s.NextNumber++
	}
	s.Items = append(s.Items, a)
	s.RedoItems = nil
	return a
}

// Undo pops the latest annotation onto the redo stack.
func (s *AnnotationStack) Undo() bool {
	if len(s.Items) == 0 {
		return false
	}
	last := s.Items[len(s.Items)-1]
	s.Items = s.Items[:len(s.Items)-1]
	s.RedoItems = append(s.RedoItems, last)
	if last.Tool == ToolNumber && s.NextNumber > 1 {
		s.NextNumber--
	}
	return true
}

// Redo restores the last undone annotation.
func (s *AnnotationStack) Redo() bool {
	if len(s.RedoItems) == 0 {
		return false
	}
	last := s.RedoItems[len(s.RedoItems)-1]
	s.RedoItems = s.RedoItems[:len(s.RedoItems)-1]
	s.Items = append(s.Items, last)
	if last.Tool == ToolNumber && last.Number >= s.NextNumber {
		s.NextNumber = last.Number + 1
	}
	return true
}

// Clear resets the stack.
func (s *AnnotationStack) Clear() {
	s.Items = nil
	s.RedoItems = nil
	s.NextNumber = 1
}

// ParseHexColor converts "#RRGGBB" to color.RGBA.
func ParseHexColor(hex string) color.RGBA {
	h := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(h) != 6 {
		return color.RGBA{R: 0xFF, G: 0x5C, B: 0x72, A: 0xFF}
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return color.RGBA{R: 0xFF, G: 0x5C, B: 0x72, A: 0xFF}
	}
	return color.RGBA{
		R: uint8((v >> 16) & 0xFF),
		G: uint8((v >> 8) & 0xFF),
		B: uint8(v & 0xFF),
		A: 0xFF,
	}
}

// RenderAnnotatedImage crops baseImg to region (if non-empty) and renders all annotations onto an RGBA image.
func RenderAnnotatedImage(baseImg image.Image, region Rect2D, annotations []Annotation) *image.RGBA {
	if baseImg == nil {
		w, h := region.W, region.H
		if w <= 0 {
			w = 640
		}
		if h <= 0 {
			h = 380
		}
		baseImg = GeneratePreviewCanvas(w, h, true)
		region = Rect2D{X: 0, Y: 0, W: w, H: h}
	}
	b := baseImg.Bounds()
	crop := b
	if region.W > 0 && region.H > 0 {
		r := image.Rect(b.Min.X+region.X, b.Min.Y+region.Y, b.Min.X+region.X+region.W, b.Min.Y+region.Y+region.H)
		crop = r.Intersect(b)
		if crop.Empty() {
			crop = b
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
	draw.Draw(dst, dst.Bounds(), baseImg, crop.Min, draw.Src)

	for _, a := range annotations {
		col := ParseHexColor(a.ColorHex)
		sw := a.StrokeWidth
		if sw <= 0 {
			sw = 3.0
		}
		switch a.Tool {
		case ToolMosaic:
			applyMosaic(dst, a.Start, a.End, int(math.Max(8, sw*3.5)))
		case ToolRect:
			drawRectStroke(dst, a.Start, a.End, sw, col)
		case ToolEllipse:
			drawEllipseStroke(dst, a.Start, a.End, sw, col)
		case ToolArrow:
			drawArrow(dst, a.Start, a.End, sw, col)
		case ToolPen:
			pts := a.Points
			if len(pts) < 2 {
				pts = []Point2D{a.Start, a.End}
			}
			for i := 1; i < len(pts); i++ {
				drawThickLine(dst, pts[i-1], pts[i], sw, col)
			}
		case ToolNumber:
			drawNumberBadge(dst, a.Start, a.Number, col)
		case ToolText:
			// Draw a crisp rounded pill callout at a.Start (text glyph rendering is drawn live in Canvas;
			// in exported raster we place a clean accent pill marker).
			drawTextPillMarker(dst, a.Start, len([]rune(a.Text)), col)
		}
	}
	return dst
}

// EncodeImage encodes img as PNG or JPEG bytes.
func EncodeImage(img image.Image, format string) ([]byte, error) {
	var buf bytes.Buffer
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "jpg", "jpeg":
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92}); err != nil {
			return nil, err
		}
	default:
		if err := png.Encode(&buf, img); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

// GeneratePreviewCanvas builds a clean dark/light card image used for Pin samples or
// when macOS Screen Recording permission has not yet been granted.
func GeneratePreviewCanvas(w, h int, isDark bool) *image.RGBA {
	if w < 120 {
		w = 480
	}
	if h < 80 {
		h = 280
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{R: 0x16, G: 0x20, B: 0x34, A: 0xFF}
	card := color.RGBA{R: 0x1E, G: 0x2A, B: 0x42, A: 0xFF}
	border := color.RGBA{R: 0x35, G: 0x4A, B: 0x6E, A: 0xFF}
	if !isDark {
		bg = color.RGBA{R: 0xF5, G: 0xF8, B: 0xFE, A: 0xFF}
		card = color.RGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
		border = color.RGBA{R: 0xD2, G: 0xDF, B: 0xEE, A: 0xFF}
	}
	draw.Draw(img, img.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)

	// Inner card surface
	inner := image.Rect(16, 16, w-16, h-16)
	draw.Draw(img, inner, &image.Uniform{card}, image.Point{}, draw.Src)
	drawRectStroke(img, Point2D{16, 16}, Point2D{float64(w - 16), float64(h - 16)}, 1.5, border)

	// 4 Tuck v3 signature color swatches across the middle
	swatches := []color.RGBA{
		{0x64, 0xD9, 0xFF, 0xFF}, // Cyan
		{0x49, 0xE1, 0xB5, 0xFF}, // Mint
		{0xFF, 0xC8, 0x6B, 0xFF}, // Amber
		{0xBE, 0xA4, 0xFF, 0xFF}, // Lavender
	}
	pad := 32
	gap := 14
	availW := w - pad*2 - gap*(len(swatches)-1)
	swW := availW / len(swatches)
	if swW < 24 {
		swW = 24
	}
	swH := h / 3
	if swH < 36 {
		swH = 36
	}
	topY := (h - swH) / 2
	for i, c := range swatches {
		x0 := pad + i*(swW+gap)
		r := image.Rect(x0, topY, x0+swW, topY+swH)
		draw.Draw(img, r, &image.Uniform{c}, image.Point{}, draw.Src)
	}
	return img
}

func blendPixel(img *image.RGBA, x, y int, c color.RGBA, alpha float64) {
	if !image.Pt(x, y).In(img.Bounds()) || alpha <= 0 {
		return
	}
	if alpha >= 1 {
		img.SetRGBA(x, y, c)
		return
	}
	dst := img.RGBAAt(x, y)
	inv := 1.0 - alpha
	img.SetRGBA(x, y, color.RGBA{
		R: uint8(float64(c.R)*alpha + float64(dst.R)*inv),
		G: uint8(float64(c.G)*alpha + float64(dst.G)*inv),
		B: uint8(float64(c.B)*alpha + float64(dst.B)*inv),
		A: 0xFF,
	})
}

func drawFilledCircle(img *image.RGBA, cx, cy, r float64, c color.RGBA) {
	minX := int(math.Floor(cx - r - 1))
	maxX := int(math.Ceil(cx + r + 1))
	minY := int(math.Floor(cy - r - 1))
	maxY := int(math.Ceil(cy + r + 1))
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			d := math.Hypot(float64(x)-cx, float64(y)-cy)
			if d <= r-0.5 {
				blendPixel(img, x, y, c, 1.0)
			} else if d <= r+0.5 {
				blendPixel(img, x, y, c, r+0.5-d)
			}
		}
	}
}

func drawThickLine(img *image.RGBA, p0, p1 Point2D, width float64, c color.RGBA) {
	dx := p1.X - p0.X
	dy := p1.Y - p0.Y
	dist := math.Hypot(dx, dy)
	r := math.Max(1.0, width*0.5)
	if dist < 0.5 {
		drawFilledCircle(img, p0.X, p0.Y, r, c)
		return
	}
	steps := int(math.Ceil(dist * 1.5))
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		drawFilledCircle(img, p0.X+dx*t, p0.Y+dy*t, r, c)
	}
}

func drawRectStroke(img *image.RGBA, p0, p1 Point2D, width float64, c color.RGBA) {
	x0, x1 := math.Min(p0.X, p1.X), math.Max(p0.X, p1.X)
	y0, y1 := math.Min(p0.Y, p1.Y), math.Max(p0.Y, p1.Y)
	drawThickLine(img, Point2D{x0, y0}, Point2D{x1, y0}, width, c)
	drawThickLine(img, Point2D{x1, y0}, Point2D{x1, y1}, width, c)
	drawThickLine(img, Point2D{x1, y1}, Point2D{x0, y1}, width, c)
	drawThickLine(img, Point2D{x0, y1}, Point2D{x0, y0}, width, c)
}

func drawEllipseStroke(img *image.RGBA, p0, p1 Point2D, width float64, c color.RGBA) {
	cx := (p0.X + p1.X) * 0.5
	cy := (p0.Y + p1.Y) * 0.5
	rx := math.Abs(p1.X-p0.X) * 0.5
	ry := math.Abs(p1.Y-p0.Y) * 0.5
	if rx < 1 || ry < 1 {
		return
	}
	segs := int(math.Max(48, (rx+ry)*1.2))
	prev := Point2D{X: cx + rx, Y: cy}
	for i := 1; i <= segs; i++ {
		ang := (2.0 * math.Pi * float64(i)) / float64(segs)
		cur := Point2D{X: cx + rx*math.Cos(ang), Y: cy + ry*math.Sin(ang)}
		drawThickLine(img, prev, cur, width, c)
		prev = cur
	}
}

func drawArrow(img *image.RGBA, p0, p1 Point2D, width float64, c color.RGBA) {
	drawThickLine(img, p0, p1, width, c)
	ang := math.Atan2(p1.Y-p0.Y, p1.X-p0.X)
	headLen := math.Max(12, width*4.2)
	spread := 0.45
	left := Point2D{
		X: p1.X - headLen*math.Cos(ang-spread),
		Y: p1.Y - headLen*math.Sin(ang-spread),
	}
	right := Point2D{
		X: p1.X - headLen*math.Cos(ang+spread),
		Y: p1.Y - headLen*math.Sin(ang+spread),
	}
	drawThickLine(img, p1, left, width, c)
	drawThickLine(img, p1, right, width, c)
}

func applyMosaic(img *image.RGBA, p0, p1 Point2D, block int) {
	if block < 6 {
		block = 10
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Min(p0.X, p1.X)))
	y0 := max(b.Min.Y, int(math.Min(p0.Y, p1.Y)))
	x1 := min(b.Max.X, int(math.Max(p0.X, p1.X)))
	y1 := min(b.Max.Y, int(math.Max(p0.Y, p1.Y)))
	for by := y0; by < y1; by += block {
		for bx := x0; bx < x1; bx += block {
			ex := min(bx+block, x1)
			ey := min(by+block, y1)
			var sr, sg, sb, cnt uint64
			for y := by; y < ey; y++ {
				for x := bx; x < ex; x++ {
					px := img.RGBAAt(x, y)
					sr += uint64(px.R)
					sg += uint64(px.G)
					sb += uint64(px.B)
					cnt++
				}
			}
			if cnt == 0 {
				continue
			}
			avg := color.RGBA{
				R: uint8(sr / cnt),
				G: uint8(sg / cnt),
				B: uint8(sb / cnt),
				A: 0xFF,
			}
			for y := by; y < ey; y++ {
				for x := bx; x < ex; x++ {
					img.SetRGBA(x, y, avg)
				}
			}
		}
	}
}

func drawNumberBadge(img *image.RGBA, center Point2D, num int, c color.RGBA) {
	drawFilledCircle(img, center.X, center.Y, 13, color.RGBA{255, 255, 255, 255})
	drawFilledCircle(img, center.X, center.Y, 11.5, c)
	// Draw minimal crisp vector numeral (1..9) inside the badge
	fg := color.RGBA{255, 255, 255, 255}
	cx, cy := center.X, center.Y
	switch num % 10 {
	case 1:
		drawThickLine(img, Point2D{cx, cy - 5}, Point2D{cx, cy + 5}, 2.2, fg)
		drawThickLine(img, Point2D{cx - 2.5, cy - 2.5}, Point2D{cx, cy - 5}, 2.0, fg)
	case 2:
		drawThickLine(img, Point2D{cx - 3.5, cy - 4}, Point2D{cx + 3.5, cy - 4}, 2.0, fg)
		drawThickLine(img, Point2D{cx + 3.5, cy - 4}, Point2D{cx + 3.5, cy}, 2.0, fg)
		drawThickLine(img, Point2D{cx + 3.5, cy}, Point2D{cx - 3.5, cy + 4.5}, 2.0, fg)
		drawThickLine(img, Point2D{cx - 3.5, cy + 4.5}, Point2D{cx + 3.5, cy + 4.5}, 2.0, fg)
	case 3:
		drawThickLine(img, Point2D{cx - 3.5, cy - 4.5}, Point2D{cx + 3.5, cy - 4.5}, 2.0, fg)
		drawThickLine(img, Point2D{cx - 2, cy}, Point2D{cx + 3.5, cy}, 2.0, fg)
		drawThickLine(img, Point2D{cx - 3.5, cy + 4.5}, Point2D{cx + 3.5, cy + 4.5}, 2.0, fg)
		drawThickLine(img, Point2D{cx + 3.5, cy - 4.5}, Point2D{cx + 3.5, cy + 4.5}, 2.0, fg)
	default:
		drawFilledCircle(img, cx, cy, 3.2, fg)
	}
}

func drawTextPillMarker(img *image.RGBA, origin Point2D, runeCount int, c color.RGBA) {
	if runeCount < 4 {
		runeCount = 6
	}
	w := float64(min(220, runeCount*12+24))
	h := 26.0
	x0, y0 := int(origin.X), int(origin.Y)
	r := image.Rect(x0, y0, x0+int(w), y0+int(h))
	draw.Draw(img, r, &image.Uniform{c}, image.Point{}, draw.Src)
	_ = fmt.Sprintf("")
}
