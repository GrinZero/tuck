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
	return RenderAnnotatedImageScaled(baseImg, region, annotations, 1.0)
}

const (
	maxRenderDim      = 16384
	maxPreviewDim     = 4096
	maxBrushRadius    = 512.0
	maxLineSteps      = 8192
	maxEllipseSegs    = 1024
	maxTextRunes      = 512
	maxGlyphPixelSize = 32
)

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFinitePoint(p Point2D) bool {
	return isFinite(p.X) && isFinite(p.Y)
}

// RenderAnnotatedImageScaled crops baseImg to pixel region and renders logical-coordinate annotations
// scaled by backingScale (e.g. 2.0 on Retina displays) so exported bitmaps match live display pixels 1:1.
func RenderAnnotatedImageScaled(baseImg image.Image, region Rect2D, annotations []Annotation, scale float64) *image.RGBA {
	if !isFinite(scale) || scale <= 0 {
		scale = 1.0
	} else if scale > 8.0 {
		scale = 8.0
	}
	if baseImg == nil {
		w, h := region.W, region.H
		if w <= 0 {
			w = 640
		}
		if h <= 0 {
			h = 380
		}
		if w > maxPreviewDim {
			w = maxPreviewDim
		}
		if h > maxPreviewDim {
			h = maxPreviewDim
		}
		baseImg = GeneratePreviewCanvas(w, h, true)
		region = Rect2D{X: 0, Y: 0, W: w, H: h}
	}
	b := baseImg.Bounds()
	if b.Empty() {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	crop := b
	if region.W > 0 && region.H > 0 {
		r := image.Rect(b.Min.X+region.X, b.Min.Y+region.Y, b.Min.X+region.X+region.W, b.Min.Y+region.Y+region.H)
		crop = r.Intersect(b)
		if crop.Empty() {
			crop = b
		}
	}
	outW, outH := crop.Dx(), crop.Dy()
	if outW > maxRenderDim {
		outW = maxRenderDim
	}
	if outH > maxRenderDim {
		outH = maxRenderDim
	}
	dst := image.NewRGBA(image.Rect(0, 0, outW, outH))
	draw.Draw(dst, dst.Bounds(), baseImg, crop.Min, draw.Src)

	scalePt := func(pt Point2D) Point2D {
		return Point2D{X: pt.X * scale, Y: pt.Y * scale}
	}

	for _, a := range annotations {
		col := ParseHexColor(a.ColorHex)
		sw := a.StrokeWidth
		if !isFinite(sw) || sw <= 0 {
			sw = 3.0
		} else if sw > 128.0 {
			sw = 128.0
		}
		swPx := sw * scale
		start := scalePt(a.Start)
		end := scalePt(a.End)
		switch a.Tool {
		case ToolMosaic:
			if !isFinitePoint(start) || !isFinitePoint(end) {
				continue
			}
			applyMosaic(dst, start, end, int(math.Max(8*scale, swPx*3.5)))
		case ToolRect:
			if !isFinitePoint(start) || !isFinitePoint(end) {
				continue
			}
			drawRectStroke(dst, start, end, swPx, col)
		case ToolEllipse:
			if !isFinitePoint(start) || !isFinitePoint(end) {
				continue
			}
			drawEllipseStroke(dst, start, end, swPx, col)
		case ToolArrow:
			if !isFinitePoint(start) || !isFinitePoint(end) {
				continue
			}
			drawArrow(dst, start, end, swPx, col)
		case ToolPen:
			pts := a.Points
			if len(pts) < 2 {
				pts = []Point2D{a.Start, a.End}
			}
			for i := 1; i < len(pts); i++ {
				p0, p1 := scalePt(pts[i-1]), scalePt(pts[i])
				if !isFinitePoint(p0) || !isFinitePoint(p1) {
					continue
				}
				drawThickLine(dst, p0, p1, swPx, col)
			}
		case ToolNumber:
			if !isFinitePoint(start) {
				continue
			}
			drawNumberBadgeScaled(dst, start, a.Number, col, scale)
		case ToolText:
			if !isFinitePoint(start) {
				continue
			}
			drawTextAnnotation(dst, start, a.Text, swPx, col, scale)
		}
	}
	return dst
}

// EncodeImage encodes img as PNG or JPEG bytes.
func EncodeImage(img image.Image, format string) ([]byte, error) {
	if img == nil {
		return nil, fmt.Errorf("cannot encode nil image")
	}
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
	if w > maxPreviewDim {
		w = maxPreviewDim
	}
	if h > maxPreviewDim {
		h = maxPreviewDim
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
	if img == nil || !isFinite(cx) || !isFinite(cy) || !isFinite(r) || r <= 0 {
		return
	}
	if r > maxBrushRadius {
		r = maxBrushRadius
	}
	b := img.Bounds()
	minX := max(b.Min.X, int(math.Floor(cx-r-1)))
	maxX := min(b.Max.X-1, int(math.Ceil(cx+r+1)))
	minY := max(b.Min.Y, int(math.Floor(cy-r-1)))
	maxY := min(b.Max.Y-1, int(math.Ceil(cy+r+1)))
	if minX > maxX || minY > maxY {
		return
	}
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
	if img == nil || !isFinitePoint(p0) || !isFinitePoint(p1) || !isFinite(width) {
		return
	}
	dx := p1.X - p0.X
	dy := p1.Y - p0.Y
	dist := math.Hypot(dx, dy)
	if !isFinite(dist) {
		return
	}
	r := math.Min(maxBrushRadius, math.Max(1.0, width*0.5))
	if dist < 0.5 {
		drawFilledCircle(img, p0.X, p0.Y, r, c)
		return
	}
	steps := int(math.Ceil(dist * 1.5))
	if steps > maxLineSteps {
		steps = maxLineSteps
	}
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		drawFilledCircle(img, p0.X+dx*t, p0.Y+dy*t, r, c)
	}
}

func drawRectStroke(img *image.RGBA, p0, p1 Point2D, width float64, c color.RGBA) {
	if img == nil || !isFinitePoint(p0) || !isFinitePoint(p1) {
		return
	}
	x0, x1 := math.Min(p0.X, p1.X), math.Max(p0.X, p1.X)
	y0, y1 := math.Min(p0.Y, p1.Y), math.Max(p0.Y, p1.Y)
	drawThickLine(img, Point2D{x0, y0}, Point2D{x1, y0}, width, c)
	drawThickLine(img, Point2D{x1, y0}, Point2D{x1, y1}, width, c)
	drawThickLine(img, Point2D{x1, y1}, Point2D{x0, y1}, width, c)
	drawThickLine(img, Point2D{x0, y1}, Point2D{x0, y0}, width, c)
}

func drawEllipseStroke(img *image.RGBA, p0, p1 Point2D, width float64, c color.RGBA) {
	if img == nil || !isFinitePoint(p0) || !isFinitePoint(p1) {
		return
	}
	cx := (p0.X + p1.X) * 0.5
	cy := (p0.Y + p1.Y) * 0.5
	rx := math.Abs(p1.X-p0.X) * 0.5
	ry := math.Abs(p1.Y-p0.Y) * 0.5
	if !isFinite(cx) || !isFinite(cy) || !isFinite(rx) || !isFinite(ry) || rx < 1 || ry < 1 {
		return
	}
	segs := int(math.Max(48, (rx+ry)*1.2))
	if segs > maxEllipseSegs {
		segs = maxEllipseSegs
	}
	prev := Point2D{X: cx + rx, Y: cy}
	for i := 1; i <= segs; i++ {
		ang := (2.0 * math.Pi * float64(i)) / float64(segs)
		cur := Point2D{X: cx + rx*math.Cos(ang), Y: cy + ry*math.Sin(ang)}
		drawThickLine(img, prev, cur, width, c)
		prev = cur
	}
}

func drawArrow(img *image.RGBA, p0, p1 Point2D, width float64, c color.RGBA) {
	if img == nil || !isFinitePoint(p0) || !isFinitePoint(p1) || !isFinite(width) {
		return
	}
	drawThickLine(img, p0, p1, width, c)
	ang := math.Atan2(p1.Y-p0.Y, p1.X-p0.X)
	headLen := math.Min(maxBrushRadius, math.Max(12, width*4.2))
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
	if img == nil || !isFinitePoint(p0) || !isFinitePoint(p1) {
		return
	}
	if block < 6 {
		block = 10
	} else if block > 512 {
		block = 512
	}
	b := img.Bounds()
	minXf := math.Min(p0.X, p1.X)
	maxXf := math.Max(p0.X, p1.X)
	minYf := math.Min(p0.Y, p1.Y)
	maxYf := math.Max(p0.Y, p1.Y)
	x0 := max(b.Min.X, int(math.Max(float64(b.Min.X), math.Min(float64(b.Max.X), minXf))))
	y0 := max(b.Min.Y, int(math.Max(float64(b.Min.Y), math.Min(float64(b.Max.Y), minYf))))
	x1 := min(b.Max.X, int(math.Max(float64(b.Min.X), math.Min(float64(b.Max.X), maxXf))))
	y1 := min(b.Max.Y, int(math.Max(float64(b.Min.Y), math.Min(float64(b.Max.Y), maxYf))))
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
	drawNumberBadgeScaled(img, center, num, c, 1.0)
}

func drawNumberBadgeScaled(img *image.RGBA, center Point2D, num int, c color.RGBA, scale float64) {
	if num < 1 {
		num = 1
	}
	rOuter := 13.0 * scale
	rInner := 11.2 * scale
	drawFilledCircle(img, center.X, center.Y, rOuter, color.RGBA{255, 255, 255, 255})
	drawFilledCircle(img, center.X, center.Y, rInner, c)

	fg := color.RGBA{255, 255, 255, 255}
	// If badge fill is very light (e.g. #F8FAFC), use dark numeral ink for high contrast.
	luma := 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
	if luma > 205 {
		fg = color.RGBA{0x1E, 0x29, 0x3B, 0xFF}
	}

	label := strconv.Itoa(num)
	px := max(1, int(math.Round(1.8*scale)))
	if len(label) >= 2 {
		px = max(1, int(math.Round(1.4*scale)))
	}
	charW := 5 * px
	gap := px
	totalW := len(label)*charW + (len(label)-1)*gap
	charH := 7 * px
	startX := int(math.Round(center.X)) - totalW/2
	startY := int(math.Round(center.Y)) - charH/2
	for i, ch := range label {
		drawBitmapGlyph5x7(img, startX+i*(charW+gap), startY, ch, px, fg)
	}
}

func drawTextAnnotation(img *image.RGBA, origin Point2D, text string, strokeWidthPx float64, c color.RGBA, scale float64) {
	if img == nil || !isFinitePoint(origin) || !isFinite(strokeWidthPx) || !isFinite(scale) {
		return
	}
	txt := strings.TrimSpace(text)
	if txt == "" {
		return
	}
	px := max(2, int(math.Round((strokeWidthPx/1.5)*0.9)))
	if px < int(math.Round(2*scale)) {
		px = max(2, int(math.Round(2*scale)))
	}
	if px > maxGlyphPixelSize {
		px = maxGlyphPixelSize
	}
	runes := []rune(txt)
	if len(runes) > maxTextRunes {
		runes = runes[:maxTextRunes]
	}
	charW := 5 * px
	gap := max(1, px)
	charH := 7 * px
	padX := 8 * px / 2
	padY := 5 * px / 2
	totalW := len(runes)*charW + max(0, len(runes)-1)*gap

	// Subtle dark backdrop pill for readability over bright or noisy screenshots.
	x0 := int(math.Round(origin.X))
	y0 := int(math.Round(origin.Y))
	bg := color.RGBA{0x0D, 0x13, 0x22, 0xD8}
	luma := 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
	if luma < 75 {
		bg = color.RGBA{0xF8, 0xFA, 0xFC, 0xE6}
	}
	b := img.Bounds()
	minY := max(b.Min.Y, y0)
	maxY := min(b.Max.Y, y0+charH+padY*2)
	minX := max(b.Min.X, x0)
	maxX := min(b.Max.X, x0+totalW+padX*2)
	for y := minY; y < maxY; y++ {
		for x := minX; x < maxX; x++ {
			blendPixel(img, x, y, bg, float64(bg.A)/255.0)
		}
	}
	gx := x0 + padX
	gy := y0 + padY
	for i, r := range runes {
		drawBitmapGlyph5x7(img, gx+i*(charW+gap), gy, r, px, c)
	}
}

var bitmapFont5x7 = map[rune][7]uint8{
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x06, 0x08, 0x10, 0x1F},
	'3': {0x1E, 0x01, 0x01, 0x0E, 0x01, 0x01, 0x1E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x0E, 0x10, 0x1E, 0x11, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x01, 0x0E},
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x12, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	':': {0x00, 0x04, 0x00, 0x00, 0x00, 0x04, 0x00},
	'.': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x04},
	'!': {0x04, 0x04, 0x04, 0x04, 0x04, 0x00, 0x04},
	'#': {0x0A, 0x1F, 0x0A, 0x0A, 0x1F, 0x0A, 0x00},
}

func drawBitmapGlyph5x7(img *image.RGBA, x0, y0 int, ch rune, px int, c color.RGBA) {
	if ch >= 'a' && ch <= 'z' {
		ch = ch - 'a' + 'A'
	}
	rows, ok := bitmapFont5x7[ch]
	if !ok {
		// Non-ASCII (e.g. CJK in Go headless fallback): render a crisp outlined glyph block.
		rows = [7]uint8{0x1F, 0x11, 0x15, 0x15, 0x11, 0x1F, 0x00}
	}
	for r := 0; r < 7; r++ {
		bits := rows[r]
		for col := 0; col < 5; col++ {
			if (bits & (1 << (4 - col))) == 0 {
				continue
			}
			for dy := 0; dy < px; dy++ {
				for dx := 0; dx < px; dx++ {
					blendPixel(img, x0+col*px+dx, y0+r*px+dy, c, 1.0)
				}
			}
		}
	}
}
