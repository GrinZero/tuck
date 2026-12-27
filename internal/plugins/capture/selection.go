package capture

import (
	"fmt"
	"math"
)

// SelectionPhase describes the interactive state of the Snipaste-style region selector.
type SelectionPhase string

const (
	PhaseSelecting   SelectionPhase = "selecting"    // Hovering with crosshair + magnifier + window auto-snap
	PhaseDraggingNew SelectionPhase = "dragging_new" // Sweeping a new free-form selection box
	PhaseSelected    SelectionPhase = "selected"     // Selection locked; HUD visible; ready to move/resize/annotate
	PhaseMoving      SelectionPhase = "moving"       // Dragging selection interior to reposition
	PhaseResizing    SelectionPhase = "resizing"     // Dragging one of the 8 circular handles to resize
)

// ResizeHandle identifies the 8 corner/edge handles or selection body for hit-testing.
type ResizeHandle string

const (
	HandleNone ResizeHandle = "none"
	HandleBody ResizeHandle = "body"
	HandleNW   ResizeHandle = "nw"
	HandleN    ResizeHandle = "n"
	HandleNE   ResizeHandle = "ne"
	HandleE    ResizeHandle = "e"
	HandleSE   ResizeHandle = "se"
	HandleS    ResizeHandle = "s"
	HandleSW   ResizeHandle = "sw"
	HandleW    ResizeHandle = "w"
)

// FloatRect represents a rectangle in logical display points (top-left origin).
type FloatRect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Empty reports whether the rectangle has negligible area.
func (r FloatRect) Empty() bool {
	return r.W < 1 || r.H < 1
}

// Contains reports whether point (x, y) lies inside the rectangle.
func (r FloatRect) Contains(x, y float64) bool {
	return x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H
}

// Clamp restricts the rectangle inside [0, maxW] x [0, maxH] while preserving positive size.
func (r FloatRect) Clamp(maxW, maxH float64) FloatRect {
	if maxW <= 0 || maxH <= 0 {
		return r
	}
	x0 := clampFloat(r.X, 0, maxW)
	y0 := clampFloat(r.Y, 0, maxH)
	x1 := clampFloat(r.X+r.W, 0, maxW)
	y1 := clampFloat(r.Y+r.H, 0, maxH)
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	if y1 < y0 {
		y0, y1 = y1, y0
	}
	return FloatRect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// NormalizeRectFromPoints converts two arbitrary drag endpoints into a positive-size rectangle.
func NormalizeRectFromPoints(a, b Point2D) FloatRect {
	x0 := math.Min(a.X, b.X)
	y0 := math.Min(a.Y, b.Y)
	x1 := math.Max(a.X, b.X)
	y1 := math.Max(a.Y, b.Y)
	return FloatRect{
		X: math.Round(x0),
		Y: math.Round(y0),
		W: math.Round(x1 - x0),
		H: math.Round(y1 - y0),
	}
}

// LogicalRectToPixelRect converts a logical-point selection rectangle into exact backing-store pixel
// coordinates (e.g. 2x Retina) clamped to the captured image bounds with zero drift.
func LogicalRectToPixelRect(sel FloatRect, scale float64, imgW, imgH int) Rect2D {
	if scale <= 0 {
		scale = 1.0
	}
	if imgW <= 0 || imgH <= 0 {
		return Rect2D{}
	}
	x0 := int(math.Round(sel.X * scale))
	y0 := int(math.Round(sel.Y * scale))
	x1 := int(math.Round((sel.X + sel.W) * scale))
	y1 := int(math.Round((sel.Y + sel.H) * scale))

	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > imgW {
		x1 = imgW
	}
	if y1 > imgH {
		y1 = imgH
	}
	if x1 <= x0 {
		x1 = min(imgW, x0+1)
	}
	if y1 <= y0 {
		y1 = min(imgH, y0+1)
	}
	return Rect2D{
		X: x0,
		Y: y0,
		W: x1 - x0,
		H: y1 - y0,
	}
}

// HandlePoint returns the exact center coordinate of one of the 8 selection handles.
func HandlePoint(r FloatRect, h ResizeHandle) Point2D {
	midX := r.X + r.W*0.5
	midY := r.Y + r.H*0.5
	switch h {
	case HandleNW:
		return Point2D{X: r.X, Y: r.Y}
	case HandleN:
		return Point2D{X: midX, Y: r.Y}
	case HandleNE:
		return Point2D{X: r.X + r.W, Y: r.Y}
	case HandleE:
		return Point2D{X: r.X + r.W, Y: midY}
	case HandleSE:
		return Point2D{X: r.X + r.W, Y: r.Y + r.H}
	case HandleS:
		return Point2D{X: midX, Y: r.Y + r.H}
	case HandleSW:
		return Point2D{X: r.X, Y: r.Y + r.H}
	case HandleW:
		return Point2D{X: r.X, Y: midY}
	default:
		return Point2D{X: midX, Y: midY}
	}
}

// AllHandles lists all 8 selection handles in clockwise order starting at top-left.
var AllHandles = [8]ResizeHandle{
	HandleNW, HandleN, HandleNE, HandleE,
	HandleSE, HandleS, HandleSW, HandleW,
}

// HitTestSelection determines whether point (x, y) hits one of the 8 handles, the interior body, or outside.
func HitTestSelection(r FloatRect, x, y, handleRadius float64) ResizeHandle {
	if r.Empty() {
		return HandleNone
	}
	if handleRadius <= 0 {
		handleRadius = 9.0
	}
	// Check corners first so tiny selections prioritize corners over edge midpoints.
	order := [8]ResizeHandle{
		HandleNW, HandleNE, HandleSE, HandleSW,
		HandleN, HandleE, HandleS, HandleW,
	}
	for _, h := range order {
		pt := HandlePoint(r, h)
		if math.Hypot(x-pt.X, y-pt.Y) <= handleRadius {
			return h
		}
	}
	if r.Contains(x, y) {
		return HandleBody
	}
	return HandleNone
}

// ResizeRectFromHandle applies a drag on handle h to anchor rectangle orig, normalizing flipped edges
// and clamping within screen dimensions [0, screenW] x [0, screenH].
func ResizeRectFromHandle(orig FloatRect, h ResizeHandle, x, y, screenW, screenH float64) FloatRect {
	x = clampFloat(x, 0, screenW)
	y = clampFloat(y, 0, screenH)

	left := orig.X
	top := orig.Y
	right := orig.X + orig.W
	bottom := orig.Y + orig.H

	switch h {
	case HandleNW:
		left, top = x, y
	case HandleN:
		top = y
	case HandleNE:
		right, top = x, y
	case HandleE:
		right = x
	case HandleSE:
		right, bottom = x, y
	case HandleS:
		bottom = y
	case HandleSW:
		left, bottom = x, y
	case HandleW:
		left = x
	default:
		return orig
	}

	if left > right {
		left, right = right, left
	}
	if top > bottom {
		top, bottom = bottom, top
	}
	w := math.Max(4, math.Round(right-left))
	hVal := math.Max(4, math.Round(bottom-top))
	out := FloatRect{
		X: math.Round(left),
		Y: math.Round(top),
		W: w,
		H: hVal,
	}
	return out.Clamp(screenW, screenH)
}

// MoveRectClamped shifts rectangle r by (dx, dy) while keeping its full size inside [0, screenW] x [0, screenH].
func MoveRectClamped(r FloatRect, dx, dy, screenW, screenH float64) FloatRect {
	nx := math.Round(r.X + dx)
	ny := math.Round(r.Y + dy)
	if nx < 0 {
		nx = 0
	}
	if ny < 0 {
		ny = 0
	}
	if screenW > 0 && nx+r.W > screenW {
		nx = math.Max(0, screenW-r.W)
	}
	if screenH > 0 && ny+r.H > screenH {
		ny = math.Max(0, screenH-r.H)
	}
	return FloatRect{X: nx, Y: ny, W: r.W, H: r.H}
}

// FindSnapWindowOnScreen finds the topmost visible window containing logical screen-local point (x, y)
// and clips its bounds to [0, screenW] x [0, screenH].
func FindSnapWindowOnScreen(windows []WindowBounds, screenOriginX, screenOriginY, screenW, screenH, localX, localY float64) (WindowBounds, FloatRect, bool) {
	globalX := int(math.Round(screenOriginX + localX))
	globalY := int(math.Round(screenOriginY + localY))
	for _, w := range windows {
		if w.Width < 24 || w.Height < 24 {
			continue
		}
		if globalX >= w.X && globalX <= w.X+w.Width && globalY >= w.Y && globalY <= w.Y+w.Height {
			localRect := FloatRect{
				X: float64(w.X) - screenOriginX,
				Y: float64(w.Y) - screenOriginY,
				W: float64(w.Width),
				H: float64(w.Height),
			}.Clamp(screenW, screenH)
			if localRect.W >= 16 && localRect.H >= 16 {
				return w, localRect, true
			}
		}
	}
	return WindowBounds{}, FloatRect{}, false
}

// FormatHexColor returns uppercase "#RRGGBB" for an RGB triplet.
func FormatHexColor(r, g, b uint8) string {
	return fmt.Sprintf("#%02X%02X%02X", r, g, b)
}

// FormatRGBColor returns "rgb(R, G, B)" for an RGB triplet.
func FormatRGBColor(r, g, b uint8) string {
	return fmt.Sprintf("rgb(%d, %d, %d)", r, g, b)
}

// SelectionSession implements the full Snipaste-style selection interaction state machine
// (hover window snap -> click to snap or drag to create -> move / 8-handle resize / 1px nudge).
type SelectionSession struct {
	ScreenOriginX float64
	ScreenOriginY float64
	ScreenW       float64
	ScreenH       float64
	AutoSnap      bool
	Windows       []WindowBounds

	Phase          SelectionPhase
	Cursor         Point2D
	Selection      FloatRect
	HoveredWindow  WindowBounds
	HoveredRect    FloatRect
	HasHoverWindow bool
	SnapLabel      string

	dragStart    Point2D
	dragOrigRect FloatRect
	activeHandle ResizeHandle
	dragMoved    bool
}

// NewSelectionSession initializes a fresh selection state machine for one display.
func NewSelectionSession(originX, originY, screenW, screenH float64, windows []WindowBounds, autoSnap bool) *SelectionSession {
	return &SelectionSession{
		ScreenOriginX: originX,
		ScreenOriginY: originY,
		ScreenW:       screenW,
		ScreenH:       screenH,
		AutoSnap:      autoSnap,
		Windows:       windows,
		Phase:         PhaseSelecting,
		SnapLabel:     "自由选区",
	}
}

// OnMouseMove updates crosshair / auto-snap hover or active drag/move/resize geometry.
func (s *SelectionSession) OnMouseMove(x, y float64) {
	x = clampFloat(x, 0, s.ScreenW)
	y = clampFloat(y, 0, s.ScreenH)
	s.Cursor = Point2D{X: x, Y: y}

	switch s.Phase {
	case PhaseSelecting:
		s.updateHoverWindow(x, y)
	case PhaseDraggingNew:
		if math.Hypot(x-s.dragStart.X, y-s.dragStart.Y) >= 4 {
			s.dragMoved = true
		}
		if s.dragMoved {
			s.Selection = NormalizeRectFromPoints(s.dragStart, s.Cursor).Clamp(s.ScreenW, s.ScreenH)
			s.SnapLabel = "自由选区"
		}
	case PhaseMoving:
		dx := x - s.dragStart.X
		dy := y - s.dragStart.Y
		s.Selection = MoveRectClamped(s.dragOrigRect, dx, dy, s.ScreenW, s.ScreenH)
	case PhaseResizing:
		s.Selection = ResizeRectFromHandle(s.dragOrigRect, s.activeHandle, x, y, s.ScreenW, s.ScreenH)
	}
}

// OnMouseDown begins a new selection drag, a window snap click, a move, or an 8-handle resize.
func (s *SelectionSession) OnMouseDown(x, y float64) {
	x = clampFloat(x, 0, s.ScreenW)
	y = clampFloat(y, 0, s.ScreenH)
	s.Cursor = Point2D{X: x, Y: y}

	switch s.Phase {
	case PhaseSelecting:
		s.updateHoverWindow(x, y)
		s.Phase = PhaseDraggingNew
		s.dragStart = s.Cursor
		s.dragMoved = false
	case PhaseSelected:
		hit := HitTestSelection(s.Selection, x, y, 9.0)
		switch hit {
		case HandleNone:
			// Clicking outside starts a fresh selection sweep (classic Snipaste behavior).
			s.Phase = PhaseDraggingNew
			s.dragStart = s.Cursor
			s.dragMoved = false
			s.Selection = FloatRect{}
		case HandleBody:
			s.Phase = PhaseMoving
			s.dragStart = s.Cursor
			s.dragOrigRect = s.Selection
		default:
			s.Phase = PhaseResizing
			s.dragStart = s.Cursor
			s.dragOrigRect = s.Selection
			s.activeHandle = hit
		}
	}
}

// OnMouseUp finalizes drag selection, window click snap, move, or resize.
// Returns true if a valid non-empty selection is now locked in PhaseSelected.
func (s *SelectionSession) OnMouseUp(x, y float64) bool {
	x = clampFloat(x, 0, s.ScreenW)
	y = clampFloat(y, 0, s.ScreenH)
	s.Cursor = Point2D{X: x, Y: y}

	switch s.Phase {
	case PhaseDraggingNew:
		if s.dragMoved {
			rect := NormalizeRectFromPoints(s.dragStart, s.Cursor).Clamp(s.ScreenW, s.ScreenH)
			if rect.W >= 4 && rect.H >= 4 {
				s.Selection = rect
				s.SnapLabel = "自由选区"
				s.Phase = PhaseSelected
				return true
			}
		} else if s.HasHoverWindow && s.HoveredRect.W >= 16 && s.HoveredRect.H >= 16 {
			s.Selection = s.HoveredRect
			if s.HoveredWindow.Owner != "" {
				s.SnapLabel = "窗口吸附 · " + s.HoveredWindow.Owner
			} else {
				s.SnapLabel = "窗口吸附"
			}
			s.Phase = PhaseSelected
			return true
		}
		s.Selection = FloatRect{}
		s.Phase = PhaseSelecting
		return false
	case PhaseMoving, PhaseResizing:
		s.Phase = PhaseSelected
		s.activeHandle = HandleNone
		return !s.Selection.Empty()
	default:
		return s.Phase == PhaseSelected && !s.Selection.Empty()
	}
}

// Nudge shifts the locked selection by (dx, dy) points clamped inside screen bounds.
func (s *SelectionSession) Nudge(dx, dy float64) bool {
	if s.Phase != PhaseSelected || s.Selection.Empty() {
		return false
	}
	s.Selection = MoveRectClamped(s.Selection, dx, dy, s.ScreenW, s.ScreenH)
	return true
}

// Reset returns the state machine back to PhaseSelecting.
func (s *SelectionSession) Reset() {
	s.Phase = PhaseSelecting
	s.Selection = FloatRect{}
	s.activeHandle = HandleNone
	s.dragMoved = false
	s.SnapLabel = "自由选区"
}

func (s *SelectionSession) updateHoverWindow(x, y float64) {
	if !s.AutoSnap {
		s.HasHoverWindow = false
		s.HoveredRect = FloatRect{}
		return
	}
	w, rect, ok := FindSnapWindowOnScreen(s.Windows, s.ScreenOriginX, s.ScreenOriginY, s.ScreenW, s.ScreenH, x, y)
	s.HasHoverWindow = ok
	s.HoveredWindow = w
	s.HoveredRect = rect
	if ok && w.Owner != "" {
		s.SnapLabel = "窗口吸附 · " + w.Owner
	} else {
		s.SnapLabel = "自由选区"
	}
}

func clampFloat(v, lo, hi float64) float64 {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
