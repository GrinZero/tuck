package uiapp

import (
	"encoding/json"
	"fmt"
	"image"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"github.com/pocketlake/tuck/internal/plugins/capture"
	"github.com/pocketlake/tuck/internal/sysbridge"
)

type nativeCaptureEvent struct {
	Action   string  `json:"action"`
	PNGPath  string  `json:"png_path"`
	LogicalW int     `json:"logical_w"`
	LogicalH int     `json:"logical_h"`
	PixelW   int     `json:"pixel_w"`
	PixelH   int     `json:"pixel_h"`
	ScreenX  float64 `json:"screen_x"`
	ScreenY  float64 `json:"screen_y"`
	Title    string  `json:"title"`
	Message  string  `json:"message"`
}

type nativePinEvent struct {
	PinID      string `json:"pin_id"`
	Action     string `json:"action"`
	ScalePct   int    `json:"scale_pct"`
	OpacityPct int    `json:"opacity_pct"`
}

// CaptureOverlayState holds live reactive state for the active screenshot selection & annotation HUD.
type CaptureOverlayState struct {
	Active         *core.Signal[bool]
	DirectPin      *core.Signal[bool]
	FallbackNotice *core.Signal[bool]
	SnapWindowName *core.Signal[string]

	// Selection rectangle in overlay coordinates (points)
	SelX *core.Signal[float64]
	SelY *core.Signal[float64]
	SelW *core.Signal[float64]
	SelH *core.Signal[float64]

	// Active annotation tool & properties
	Tool        *core.Signal[capture.ToolKind]
	StrokeIndex *core.Signal[int] // 0=2pt, 1=3.5pt, 2=5.5pt
	ColorHex    *core.Signal[string]
	DrawVersion *core.Signal[int]
	PreviewPNG  *core.Signal[[]byte]

	// Underlying captured image & undo/redo stack
	BaseImage   image.Image
	SnapWindows []capture.WindowBounds
	Stack       *capture.AnnotationStack

	// Pointer drag tracking
	draggingDraw bool
	dragStart    capture.Point2D
	penPoints    []capture.Point2D
}

// NewCaptureOverlayState creates the reactive overlay state inside cx.
func NewCaptureOverlayState(cx *core.Scope) *CaptureOverlayState {
	return &CaptureOverlayState{
		Active:         core.NewSignal(cx, false),
		DirectPin:      core.NewSignal(cx, false),
		FallbackNotice: core.NewSignal(cx, false),
		SnapWindowName: core.NewSignal(cx, "窗口吸附"),
		SelX:           core.NewSignal(cx, 120.0),
		SelY:           core.NewSignal(cx, 88.0),
		SelW:           core.NewSignal(cx, 712.0),
		SelH:           core.NewSignal(cx, 414.0),
		Tool:           core.NewSignal(cx, capture.ToolArrow),
		StrokeIndex:    core.NewSignal(cx, 1),
		ColorHex:       core.NewSignal(cx, "#FF5C72"),
		DrawVersion:    core.NewSignal(cx, 0),
		PreviewPNG:     core.NewSignalFunc(cx, []byte(nil), func(a, b []byte) bool { return false }),
		Stack:          capture.NewAnnotationStack(),
	}
}

func (s *CaptureOverlayState) renderPreview() {
	region := capture.Rect2D{
		X: 0,
		Y: 0,
		W: int(s.SelW.Get()),
		H: int(s.SelH.Get()),
	}
	rendered := capture.RenderAnnotatedImage(s.BaseImage, region, s.Stack.Items)
	raw, err := capture.EncodeImage(rendered, "png")
	if err == nil {
		s.PreviewPNG.Set(raw)
	}
	s.DrawVersion.Set(s.DrawVersion.Get() + 1)
}

func (s *CaptureOverlayState) exportImage() *image.RGBA {
	region := capture.Rect2D{
		X: 0,
		Y: 0,
		W: int(s.SelW.Get()),
		H: int(s.SelH.Get()),
	}
	return capture.RenderAnnotatedImage(s.BaseImage, region, s.Stack.Items)
}

// StartRegionCapture launches the Snipaste-grade native full-screen frozen screenshot selector
// & annotation HUD on macOS (or falls back to the in-process panel during headless SkipTray tests).
func (c *Controller) StartRegionCapture(directPin bool) {
	if c.capturePlugin == nil {
		return
	}
	cc := c.CaptureConfig.Get()

	// Real macOS desktop path: native full-screen frozen AppKit overlay (covers menu bar, Retina 2x,
	// live crosshair + magnifier + window auto-snap + 8 handles + 7 real annotation tools).
	if !c.opts.SkipTray {
		if c.trayPanel != nil {
			c.trayPanel.Hide()
		}
		wasActive := sysbridge.CaptureOverlayIsActive()
		if err := sysbridge.CaptureOverlayStart(
			directPin,
			c.IsDark.Get(),
			cc.AutoWindowSnap,
			cc.DefaultTool,
			cc.DefaultColor,
			cc.DefaultStroke,
		); err != nil {
			c.BannerNotice.Set("启动区域截图失败：" + err.Error())
			c.appendLog("启动区域截图失败：" + err.Error())
			return
		}
		c.BannerNotice.Set("")
		if wasActive {
			if directPin {
				c.appendLog("已触发贴图热键（已框选区域直接贴图，未框选则切换为松手直接贴图）")
			}
		} else if directPin {
			c.appendLog("已进入快速贴图模式（松手即置顶贴图）")
		} else {
			c.appendLog("已进入全屏区域截图（悬停吸附窗口 / 拖拽框选 / Esc 或右键退出）")
		}
		return
	}

	// Headless / SkipTray unit-test path
	sess := c.CaptureSession
	if sess.Active.Get() {
		if directPin {
			c.FinishCapturePin()
		}
		return
	}
	img, _, fallback := c.capturePlugin.CaptureScreen(c.IsDark.Get())
	wins := capture.ListSnapWindows()
	sess.BaseImage = img
	sess.SnapWindows = wins
	sess.Stack.Clear()
	sess.DirectPin.Set(directPin)
	sess.FallbackNotice.Set(fallback)
	sess.Tool.Set(capture.ToolKind(cc.DefaultTool))
	sess.StrokeIndex.Set(cc.DefaultStroke)
	sess.ColorHex.Set(cc.DefaultColor)

	if len(wins) > 0 && wins[0].Owner != "" {
		sess.SnapWindowName.Set("窗口吸附 · " + wins[0].Owner)
	} else {
		sess.SnapWindowName.Set("窗口吸附")
	}

	b := img.Bounds()
	selW := min(712, max(360, b.Dx()*3/5))
	selH := min(414, max(240, b.Dy()*3/5))
	sess.SelX.Set(84)
	sess.SelY.Set(68)
	sess.SelW.Set(float64(selW))
	sess.SelH.Set(float64(selH))
	sess.renderPreview()

	if directPin {
		c.PinImage("快速贴图", sess.exportImage())
		return
	}

	sess.Active.Set(true)
	c.openOverlayPanel(false)
}

// RequestScreenCapturePermission triggers macOS Screen Recording native registration and
// opens System Settings with the floating drag-guide panel when not yet granted.
func (c *Controller) RequestScreenCapturePermission() {
	c.RequestAndGuidePermission(core.PermissionScreenRecording)
	if c.capturePlugin != nil {
		c.CaptureStatus.Set(c.capturePlugin.Status())
	}
}

func (c *Controller) startNativeCapturePoller(cx *core.Scope) func() {
	return startNativeCaptureEventLoop(
		cx,
		sysbridge.CaptureOverlayPollEventJSON,
		sysbridge.PinPollEventJSON,
		sysbridge.CaptureWaitEvents,
		sysbridge.CaptureWakeEvents,
		func(ev nativeCaptureEvent) {
			if !c.closed.Load() {
				c.handleNativeCaptureEvent(ev)
			}
		},
		func(ev nativePinEvent) {
			if !c.closed.Load() {
				c.handleNativePinEvent(ev)
			}
		},
	)
}

func startNativeCaptureEventLoop(
	cx *core.Scope,
	pollOverlay func() string,
	pollPin func() string,
	waitEvents func(timeoutMs int) (bool, error),
	wakeEvents func(),
	onCapture func(nativeCaptureEvent),
	onPin func(nativePinEvent),
) func() {
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	var stopOnce sync.Once
	postSafe := func(fn func()) {
		if fn == nil || cx == nil || cx.Disposed() {
			return
		}
		cx.Post(func() {
			if cx.Disposed() {
				return
			}
			defer func() {
				if r := recover(); r != nil {
					fmt.Fprintf(os.Stderr, "[tuck] capture event handler recovered panic: %v\n", r)
				}
			}()
			fn()
		})
	}
	go func() {
		defer close(doneCh)
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "[tuck] capture event loop recovered panic: %v\n", r)
			}
		}()
		for {
			select {
			case <-stopCh:
				return
			default:
			}
			// Drain any already-queued capture & pin events before parking on NSCondition.
			drained := false
			for {
				raw := pollOverlay()
				if raw == "" {
					break
				}
				drained = true
				var ev nativeCaptureEvent
				if err := json.Unmarshal([]byte(raw), &ev); err == nil {
					evCopy := ev
					postSafe(func() { onCapture(evCopy) })
				}
			}
			for {
				raw := pollPin()
				if raw == "" {
					break
				}
				drained = true
				var ev nativePinEvent
				if err := json.Unmarshal([]byte(raw), &ev); err == nil {
					evCopy := ev
					postSafe(func() { onPin(evCopy) })
				}
			}
			select {
			case <-stopCh:
				return
			default:
			}
			// Block indefinitely on native NSCondition: 0 idle wakeups/sec and <0.1ms event latency.
			// If native bridge failed to load, exit immediately instead of busy-spinning at 100% CPU.
			hasEvents, err := waitEvents(-1)
			if err != nil {
				return
			}
			if !hasEvents && !drained {
				// Defensive backoff on unexpected non-event wakeup so a buggy/mock waiter can never spin.
				select {
				case <-stopCh:
					return
				case <-time.After(50 * time.Millisecond):
				}
			}
		}
	}()
	return func() {
		stopOnce.Do(func() {
			close(stopCh)
		})
		if wakeEvents != nil {
			wakeEvents()
		}
		<-doneCh
	}
}

func (c *Controller) handleNativeCaptureEvent(ev nativeCaptureEvent) {
	if c.capturePlugin == nil {
		return
	}
	var pngBytes []byte
	if ev.PNGPath != "" {
		if data, err := os.ReadFile(ev.PNGPath); err == nil {
			pngBytes = data
		}
		_ = os.Remove(ev.PNGPath)
	}

	switch ev.Action {
	case "copy":
		if len(pngBytes) > 0 {
			_ = c.capturePlugin.CopyPNGBytesToClipboard(pngBytes)
		}
		c.BannerNotice.Set("")
		c.appendLog(fmt.Sprintf("已复制标注截图至剪贴板 (%d×%d px)", ev.PixelW, ev.PixelH))
	case "save":
		if len(pngBytes) == 0 {
			c.BannerNotice.Set("保存截图失败：未获取到图像数据")
			return
		}
		path, err := c.capturePlugin.SavePNGBytes(pngBytes)
		if err != nil {
			c.BannerNotice.Set("保存截图失败：" + err.Error())
		} else {
			c.BannerNotice.Set("")
			c.appendLog("已保存截图：" + path)
		}
	case "saved_custom":
		c.BannerNotice.Set("")
		c.appendLog("已另存截图：" + ev.Message)
	case "pin":
		if len(pngBytes) == 0 {
			c.BannerNotice.Set("贴图失败：未获取到图像数据")
			return
		}
		title := ev.Title
		if title == "" {
			title = "桌面贴图"
		}
		if _, err := c.capturePlugin.AddPinFromPNG(title, pngBytes, ev.LogicalW, ev.LogicalH, ev.ScreenX, ev.ScreenY, true); err != nil {
			c.BannerNotice.Set("置顶贴图失败：" + err.Error())
		} else {
			c.BannerNotice.Set("")
			c.appendLog(fmt.Sprintf("已置顶贴图「%s」(%d×%d pt)", title, ev.LogicalW, ev.LogicalH))
		}
	case "color_copied":
		c.appendLog("已复制像素色值：" + ev.Message)
	case "error":
		c.BannerNotice.Set(ev.Message)
		c.appendLog("截图提示：" + ev.Message)
		c.CaptureStatus.Set(c.capturePlugin.Status())
	case "cancel":
		c.appendLog("已退出区域截图")
	}
}

func (c *Controller) handleNativePinEvent(ev nativePinEvent) {
	if c.capturePlugin == nil || ev.PinID == "" {
		return
	}
	switch ev.Action {
	case "close":
		c.mu.Lock()
		delete(c.nativePinIDs, ev.PinID)
		c.mu.Unlock()
		c.capturePlugin.RemovePin(ev.PinID)
		c.appendLog("已关闭桌面贴图 " + ev.PinID)
	case "copy":
		c.appendLog("已复制贴图至剪贴板")
	case "save":
		path, err := c.capturePlugin.SavePinByID(ev.PinID)
		if err != nil {
			c.BannerNotice.Set("保存贴图失败：" + err.Error())
		} else {
			c.BannerNotice.Set("")
			c.appendLog("已保存贴图：" + path)
		}
	case "transform":
		c.capturePlugin.SetPinScaleAndOpacity(ev.PinID, ev.ScalePct, ev.OpacityPct)
	}
}

// OpenCaptureOverlayDemo opens a pre-annotated selection & HUD showcase window for inspection/tests.
func (c *Controller) OpenCaptureOverlayDemo() {
	if c.capturePlugin == nil {
		return
	}
	cc := c.CaptureConfig.Get()
	sess := c.CaptureSession
	sess.BaseImage = capture.GeneratePreviewCanvas(712, 414, c.IsDark.Get())
	sess.Stack.Clear()
	sess.DirectPin.Set(false)
	sess.FallbackNotice.Set(false)
	sess.SnapWindowName.Set("窗口吸附")
	sess.Tool.Set(capture.ToolArrow)
	sess.StrokeIndex.Set(1)
	sess.ColorHex.Set(cc.DefaultColor)
	sess.SelX.Set(96)
	sess.SelY.Set(74)
	sess.SelW.Set(712)
	sess.SelH.Set(414)

	// Add sample annotations demonstrating rect, arrow, mosaic, and numbered callouts.
	sess.Stack.Add(capture.Annotation{
		Tool:        capture.ToolRect,
		ColorHex:    "#FF5C72",
		StrokeWidth: 3.5,
		Start:       capture.Point2D{X: 28, Y: 28},
		End:         capture.Point2D{X: 520, Y: 168},
	})
	sess.Stack.Add(capture.Annotation{
		Tool:        capture.ToolArrow,
		ColorHex:    "#FF5C72",
		StrokeWidth: 3.5,
		Start:       capture.Point2D{X: 430, Y: 240},
		End:         capture.Point2D{X: 320, Y: 175},
	})
	sess.Stack.Add(capture.Annotation{
		Tool:        capture.ToolMosaic,
		ColorHex:    "#4CC9FF",
		StrokeWidth: 4.5,
		Start:       capture.Point2D{X: 170, Y: 325},
		End:         capture.Point2D{X: 390, Y: 360},
	})
	sess.Stack.Add(capture.Annotation{
		Tool:     capture.ToolNumber,
		ColorHex: "#FF5C72",
		Start:    capture.Point2D{X: 28, Y: 28},
	})
	sess.Stack.Add(capture.Annotation{
		Tool:     capture.ToolNumber,
		ColorHex: "#4CC9FF",
		Start:    capture.Point2D{X: 416, Y: 342},
	})
	sess.renderPreview()
	sess.Active.Set(true)
	c.openOverlayPanel(true)
}

func (c *Controller) openOverlayPanel(demoSize bool) {
	c.mu.Lock()
	if c.overlayWin != nil && !c.overlayWin.Closed() {
		w := c.overlayWin
		c.mu.Unlock()
		w.Show()
		w.Focus()
		return
	}
	c.mu.Unlock()

	if c.opts.SkipTray {
		return
	}

	opts := desktop.PanelOptions{
		Key:                "tuck-capture-overlay",
		Width:              960,
		Height:             640,
		Transparent:        true,
		NoAnimation:        true,
		ExcludeFromCapture: false,
	}
	if !demoSize {
		mons := desktop.Monitors(c.scope)
		if len(mons) > 0 {
			b := mons[0].Frame
			if b.Size.Width > 0 && b.Size.Height > 0 {
				opts.Frame = desktop.WindowFrame{
					X:      b.Origin.X,
					Y:      b.Origin.Y,
					Width:  b.Size.Width,
					Height: b.Size.Height,
					Move:   true,
				}
			}
		}
	}

	win := desktop.OpenPanel(c.scope, opts, func(cx *core.Scope) core.Node {
		desktop.SetWindowLevel(cx, core.WindowLevelFloating)
		return CaptureOverlayView(cx, c)
	})
	c.mu.Lock()
	c.overlayWin = win
	c.mu.Unlock()
	if win != nil {
		win.Show()
		win.Focus()
	}
}

func (c *Controller) CloseCaptureOverlay() {
	if !c.opts.SkipTray {
		sysbridge.CaptureOverlayClose()
	}
	c.CaptureSession.Active.Set(false)
	c.mu.Lock()
	w := c.overlayWin
	c.overlayWin = nil
	c.mu.Unlock()
	if w != nil {
		w.Close()
	}
}

func (c *Controller) FinishCaptureCopy() {
	if c.capturePlugin == nil {
		return
	}
	img := c.CaptureSession.exportImage()
	if err := c.capturePlugin.CopyImageToClipboard(img); err != nil {
		c.BannerNotice.Set("复制截图失败：" + err.Error())
	} else {
		c.appendLog("已复制标注截图至剪贴板")
	}
	c.CloseCaptureOverlay()
}

func (c *Controller) FinishCaptureSave() {
	if c.capturePlugin == nil {
		return
	}
	img := c.CaptureSession.exportImage()
	path, err := c.capturePlugin.SaveImage(img)
	if err != nil {
		c.BannerNotice.Set("保存截图失败：" + err.Error())
	} else {
		c.appendLog("已保存截图：" + path)
	}
	c.CloseCaptureOverlay()
}

func (c *Controller) FinishCapturePin() {
	img := c.CaptureSession.exportImage()
	c.CloseCaptureOverlay()
	c.PinImage("桌面贴图", img)
}

// =========================================================================
// Capture Selection & Two-Tier Annotation HUD View (matching 12/13 mockups)
// =========================================================================

func CaptureOverlayView(cx *core.Scope, ctrl *Controller) core.Node {
	sess := ctrl.CaptureSession

	// Bind keyboard shortcuts (Esc cancel, Enter copy, P/F3 pin, Cmd+S save, Cmd+Z undo, Cmd+Shift+Z redo)
	cx.OnKey("escape", func() { ctrl.CloseCaptureOverlay() })
	cx.OnKey("return", func() { ctrl.FinishCaptureCopy() })
	cx.OnKey("p", func() { ctrl.FinishCapturePin() })
	cx.OnKey("f3", func() { ctrl.FinishCapturePin() })
	cx.OnKey("cmd+s", func() { ctrl.FinishCaptureSave() })
	cx.OnKey("cmd+z", func() {
		if sess.Stack.Undo() {
			sess.renderPreview()
		}
	})
	cx.OnKey("cmd+shift+z", func() {
		if sess.Stack.Redo() {
			sess.renderPreview()
		}
	})

	hudToolBtn := func(tool capture.ToolKind, label string, icon *core.SVG) core.Node {
		return core.View{
			TestID: "hud-tool-" + string(tool),
			Label:  label,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := sess.Tool.Get() == tool
				var bg core.Color
				var border core.Color
				bw := core.Points(0)
				if active {
					bg = p.SoftFill(p.AccentCyan)
					border = p.SoftBorder(p.AccentCyan)
					bw = 1
				}
				return core.Style{
					Width:          core.Pt(32),
					Height:         core.Pt(32),
					CornerRadius:   8,
					Background:     bg,
					BorderWidth:    bw,
					BorderColor:    border,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
			},
			OnPress: func(core.PressEvent) { sess.Tool.Set(tool) },
			Children: []core.Node{
				lucideIcon(icon, 15, func() core.Color {
					p := paletteFor(ctrl.IsDark.Get())
					if sess.Tool.Get() == tool {
						return p.AccentCyan
					}
					return p.Mid
				}),
			},
		}
	}

	strokeDot := func(idx int, size core.Points) core.Node {
		return core.View{
			TestID: fmt.Sprintf("hud-stroke-%d", idx),
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := sess.StrokeIndex.Get() == idx
				var bg core.Color
				if active {
					bg = p.SoftFill(p.AccentCyan)
				}
				return core.Style{
					Width:          core.Pt(24),
					Height:         core.Pt(24),
					CornerRadius:   12,
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
			},
			OnPress: func(core.PressEvent) { sess.StrokeIndex.Set(idx) },
			Children: []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						col := p.Mid
						if sess.StrokeIndex.Get() == idx {
							col = p.AccentCyan
						}
						return core.Style{Width: core.Pt(size), Height: core.Pt(size), CornerRadius: size / 2, Background: col}
					},
				},
			},
		}
	}

	// QA Fix #4: Same 6-swatch palette as Capture settings page (high contrast in both Dark & Light)
	hudSwatch := func(idx int) core.Node {
		return core.View{
			TestID: fmt.Sprintf("hud-color-%d", idx),
			StyleFunc: func() core.Style {
				dark := ctrl.IsDark.Get()
				p := paletteFor(dark)
				hex := capture.PaletteSwatches(dark)[idx]
				col := parseCoreHex(hex)
				selected := strings.EqualFold(sess.ColorHex.Get(), hex)
				bw := core.Points(1)
				bc := p.Edge
				if selected {
					bw = 2
					bc = p.Text
				}
				return core.Style{
					Width:        core.Pt(18),
					Height:       core.Pt(18),
					CornerRadius: 9,
					Background:   col,
					BorderWidth:  bw,
					BorderColor:  bc,
				}
			},
			OnPress: func(core.PressEvent) {
				hex := capture.PaletteSwatches(ctrl.IsDark.Get())[idx]
				sess.ColorHex.Set(hex)
			},
		}
	}

	// P1 fix: render handles as siblings ABOVE capture-selection-box inside a +12pt padded wrapper
	// so all 8 full 10pt circular handles sit cleanly on top of the dark outer scrim with zero half-clipping.
	handleDotAt := func(xFn, yFn func() core.Points) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Position:     core.Absolute,
					Left:         core.Pt(xFn() - 5),
					Top:          core.Pt(yFn() - 5),
					Width:        core.Pt(10),
					Height:       core.Pt(10),
					CornerRadius: 5,
					Background:   core.RGB(0xFFFFFF),
					BorderWidth:  2,
					BorderColor:  core.RGB(0x4CC9FF),
				}
			},
		}
	}

	return core.View{
		TestID: "capture-overlay-root",
		StyleFunc: func() core.Style {
			bg := core.RGB(0x070B16).Faded(0.50)
			if !ctrl.IsDark.Get() {
				bg = core.RGB(0x12223E).Faded(0.30)
			}
			return core.Style{
				Width:          core.Pct(100),
				Height:         core.Pct(100),
				Background:     bg,
				Direction:      core.Column,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Padding:        core.All(24),
				Gap:            10,
			}
		},
		Children: []core.Node{
			// Selection wrapper containing top-left size pill + 2pt cyan frame + 8 handles + interactive drawing canvas
			vstack(
				core.Style{Gap: 8, AlignItems: core.AlignStart},
				// Top-left size & window-snap pill
				hstackDyn(
					func() core.Style {
						return core.Style{
							Height:       core.Pt(26),
							Padding:      core.Symmetric(0, 10),
							CornerRadius: 8,
							Background:   core.RGB(0x0D1322).Faded(0.90),
							BorderWidth:  1,
							BorderColor:  core.RGB(0x4CC9FF).Faded(0.45),
							Gap:          8,
							AlignItems:   core.AlignCenter,
						}
					},
					core.Text{
						TestID: "hud-size-pill",
						ContentFunc: func() string {
							return fmt.Sprintf("%.0f × %.0f px · %s", sess.SelW.Get(), sess.SelH.Get(), sess.SnapWindowName.Get())
						},
						Style: core.Style{
							FontSize:   11,
							FontWeight: core.FontWeightSemibold,
							FontFamily: "SF Mono, Menlo, monospace",
							Color:      core.RGB(0xF1F6FF),
						},
					},
				),

				// 2pt cyan selection frame + live annotated image + top-z-order 8 handles (P1 fix)
				core.View{
					StyleFunc: func() core.Style {
						return core.Style{
							Width:    core.Pt(core.Points(sess.SelW.Get()) + 12),
							Height:   core.Pt(core.Points(sess.SelH.Get()) + 12),
							Padding:  core.All(6),
							Position: core.Relative,
						}
					},
					Children: []core.Node{
						core.View{
							TestID: "capture-selection-box",
							StyleFunc: func() core.Style {
								return core.Style{
									Width:       core.Pt(core.Points(sess.SelW.Get())),
									Height:      core.Pt(core.Points(sess.SelH.Get())),
									BorderWidth: 2,
									BorderColor: core.RGB(0x4CC9FF),
									Position:    core.Relative,
									Background:  paletteFor(ctrl.IsDark.Get()).WindowBg,
								}
							},
							OnMouseDown: func(ev core.MouseButtonEvent) {
								sess.draggingDraw = true
								sess.dragStart = capture.Point2D{X: float64(ev.Position.X), Y: float64(ev.Position.Y)}
								sess.penPoints = []capture.Point2D{sess.dragStart}
								if sess.Tool.Get() == capture.ToolNumber {
									sess.Stack.Add(capture.Annotation{
										Tool:     capture.ToolNumber,
										ColorHex: sess.ColorHex.Get(),
										Start:    sess.dragStart,
									})
									sess.renderPreview()
									sess.draggingDraw = false
								}
							},
							OnMouseMove: func(ev core.MouseEvent) {
								if !sess.draggingDraw {
									return
								}
								if sess.Tool.Get() == capture.ToolPen {
									sess.penPoints = append(sess.penPoints, capture.Point2D{X: float64(ev.Position.X), Y: float64(ev.Position.Y)})
								}
							},
							OnMouseUp: func(ev core.MouseButtonEvent) {
								if !sess.draggingDraw {
									return
								}
								sess.draggingDraw = false
								endPt := capture.Point2D{X: float64(ev.Position.X), Y: float64(ev.Position.Y)}
								sw := capture.StrokeWidths[min(2, max(0, sess.StrokeIndex.Get()))]
								sess.Stack.Add(capture.Annotation{
									Tool:        sess.Tool.Get(),
									ColorHex:    sess.ColorHex.Get(),
									StrokeWidth: sw,
									Start:       sess.dragStart,
									End:         endPt,
									Points:      sess.penPoints,
									Text:        "标注说明",
								})
								sess.renderPreview()
							},
							Children: []core.Node{
								core.Show{
									When: func() bool { return sess.DrawVersion.Get() >= 0 && len(sess.PreviewPNG.Get()) > 0 },
									Then: func(*core.Scope) core.Node {
										return core.Image{
											Source:     core.ImageSource{Data: sess.PreviewPNG.Get()},
											ResizeMode: core.Cover,
											Style:      core.Style{Width: core.Pct(100), Height: core.Pct(100)},
										}
									},
								},
							},
						},
						// 8 corner & edge control handles rendered cleanly on top with zero outer clipping
						handleDotAt(func() core.Points { return 6 }, func() core.Points { return 6 }),
						handleDotAt(func() core.Points { return 6 + core.Points(sess.SelW.Get())*0.5 }, func() core.Points { return 6 }),
						handleDotAt(func() core.Points { return 6 + core.Points(sess.SelW.Get()) }, func() core.Points { return 6 }),
						handleDotAt(func() core.Points { return 6 }, func() core.Points { return 6 + core.Points(sess.SelH.Get())*0.5 }),
						handleDotAt(func() core.Points { return 6 + core.Points(sess.SelW.Get()) }, func() core.Points { return 6 + core.Points(sess.SelH.Get())*0.5 }),
						handleDotAt(func() core.Points { return 6 }, func() core.Points { return 6 + core.Points(sess.SelH.Get()) }),
						handleDotAt(func() core.Points { return 6 + core.Points(sess.SelW.Get())*0.5 }, func() core.Points { return 6 + core.Points(sess.SelH.Get()) }),
						handleDotAt(func() core.Points { return 6 + core.Points(sess.SelW.Get()) }, func() core.Points { return 6 + core.Points(sess.SelH.Get()) }),
					},
				},

				// Two-tier floating HUD toolbar anchored below the selection
				vstack(
					core.Style{Gap: 8, AlignItems: core.AlignStart, Margin: core.Edges{Top: 4}},
					// Tier 1: Main HUD bar (46pt, rounded 13pt)
					hstackDyn(
						func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{
								Height:       core.Pt(46),
								Padding:      core.Symmetric(0, 10),
								CornerRadius: 13,
								Background:   p.BarBg,
								BorderWidth:  1,
								BorderColor:  p.Edge,
								Gap:          4,
								AlignItems:   core.AlignCenter,
							}
						},
						hudToolBtn(capture.ToolRect, "矩形", lucide.Square()),
						hudToolBtn(capture.ToolEllipse, "椭圆", lucide.Circle()),
						hudToolBtn(capture.ToolArrow, "箭头", lucide.ArrowUpRight()),
						hudToolBtn(capture.ToolPen, "画笔", lucide.Pen()),
						hudToolBtn(capture.ToolMosaic, "马赛克", lucide.Grid2x2()),
						hudToolBtn(capture.ToolText, "文字", lucide.Type()),
						hudToolBtn(capture.ToolNumber, "序号", lucide.CircleDot()),
						core.View{StyleFunc: func() core.Style { return core.Style{Width: core.Pt(1), Height: core.Pt(20), Background: paletteFor(ctrl.IsDark.Get()).Line, Margin: core.Symmetric(0, 4)} }},
						// Undo / Redo
						core.View{
							TestID: "hud-btn-undo",
							Style:  core.Style{Width: core.Pt(30), Height: core.Pt(30), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
							OnPress: func(core.PressEvent) {
								if sess.Stack.Undo() {
									sess.renderPreview()
								}
							},
							Children: []core.Node{lucideIcon(lucide.Undo2(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid })},
						},
						core.View{
							TestID: "hud-btn-redo",
							Style:  core.Style{Width: core.Pt(30), Height: core.Pt(30), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
							OnPress: func(core.PressEvent) {
								if sess.Stack.Redo() {
									sess.renderPreview()
								}
							},
							Children: []core.Node{lucideIcon(lucide.Redo2(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid })},
						},
						core.View{StyleFunc: func() core.Style { return core.Style{Width: core.Pt(1), Height: core.Pt(20), Background: paletteFor(ctrl.IsDark.Get()).Line, Margin: core.Symmetric(0, 4)} }},
						// Pin (lavender accent)
						core.View{
							TestID: "hud-btn-pin",
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								return core.Style{Direction: core.Row, Height: core.Pt(32), Padding: core.Symmetric(0, 11), CornerRadius: 9, Background: p.SoftFill(p.AccentLavender), BorderWidth: 1, BorderColor: p.SoftBorder(p.AccentLavender), Gap: 5, AlignItems: core.AlignCenter}
							},
							OnPress: func(core.PressEvent) { ctrl.FinishCapturePin() },
							Children: []core.Node{
								lucideIcon(lucide.Pin(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentLavender }),
								core.Text{Content: "贴图", StyleFunc: func() core.Style { return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).AccentLavender} }},
							},
						},
						// Save
						core.View{
							TestID: "hud-btn-save",
							StyleFunc: func() core.Style {
								return core.Style{Direction: core.Row, Height: core.Pt(32), Padding: core.Symmetric(0, 10), CornerRadius: 9, Gap: 5, AlignItems: core.AlignCenter}
							},
							OnPress: func(core.PressEvent) { ctrl.FinishCaptureSave() },
							Children: []core.Node{
								lucideIcon(lucide.Download(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
								core.Text{Content: "保存", StyleFunc: func() core.Style { return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Mid} }},
							},
						},
						// Cancel
						core.View{
							TestID:  "hud-btn-cancel",
							Style:   core.Style{Width: core.Pt(30), Height: core.Pt(30), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
							OnPress: func(core.PressEvent) { ctrl.CloseCaptureOverlay() },
							Children: []core.Node{
								lucideIcon(lucide.X(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
							},
						},
						// Copy (primary cyan CTA)
						core.View{
							TestID: "hud-btn-copy",
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								return core.Style{Direction: core.Row, Height: core.Pt(32), Padding: core.Symmetric(0, 13), CornerRadius: 9, Background: p.SaveBg, Gap: 5, AlignItems: core.AlignCenter}
							},
							OnPress: func(core.PressEvent) { ctrl.FinishCaptureCopy() },
							Children: []core.Node{
								lucideIcon(lucide.Check(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).SaveText }),
								core.Text{Content: "复制", StyleFunc: func() core.Style { return core.Style{FontSize: 12, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).SaveText} }},
							},
						},
					),
					// Tier 2: Context stroke & 6-color sub-bar (36pt)
					hstackDyn(
						func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{
								Height:       core.Pt(36),
								Padding:      core.Symmetric(0, 12),
								CornerRadius: 11,
								Background:   p.BarBg,
								BorderWidth:  1,
								BorderColor:  p.Edge,
								Gap:          6,
								AlignItems:   core.AlignCenter,
							}
						},
						strokeDot(0, 5),
						strokeDot(1, 8),
						strokeDot(2, 11),
						core.View{StyleFunc: func() core.Style { return core.Style{Width: core.Pt(1), Height: core.Pt(16), Background: paletteFor(ctrl.IsDark.Get()).Line, Margin: core.Symmetric(0, 4)} }},
						hudSwatch(0), hudSwatch(1), hudSwatch(2), hudSwatch(3), hudSwatch(4), hudSwatch(5),
					),
				),
			),
		},
	}
}

// =========================================================================
// Floating Desktop Pin Window (QA Fix #4: hover action bar adapts to Dark & Light)
// =========================================================================

func (c *Controller) syncPinWindows(st capture.Status) {
	if c.opts.SkipTray {
		return
	}
	want := make(map[string]capture.PinItem, len(st.Pins))
	for _, it := range st.Pins {
		want[it.ID] = it
	}

	c.mu.Lock()
	for id := range c.nativePinIDs {
		if _, ok := want[id]; !ok {
			delete(c.nativePinIDs, id)
			sysbridge.PinClose(id)
		}
	}
	c.mu.Unlock()

	isDark := c.IsDark.Get()
	for _, it := range st.Pins {
		visible := !st.PinsHidden && it.Visible
		c.mu.Lock()
		exists := c.nativePinIDs[it.ID]
		c.mu.Unlock()

		if !exists {
			if len(it.PNGData) == 0 {
				continue
			}
			if err := sysbridge.PinShow(
				it.ID,
				it.Title,
				it.PNGData,
				it.Width,
				it.Height,
				it.ScreenX,
				it.ScreenY,
				it.HasOrigin,
				it.ScalePct,
				it.OpacityPct,
				isDark,
			); err == nil {
				c.mu.Lock()
				c.nativePinIDs[it.ID] = true
				c.mu.Unlock()
				if !visible {
					sysbridge.PinUpdate(it.ID, false, it.ScalePct, it.OpacityPct, isDark)
				}
			}
		} else {
			sysbridge.PinUpdate(it.ID, visible, it.ScalePct, it.OpacityPct, isDark)
		}
	}
}

// FloatingPinView renders a borderless always-on-top Pin window with Dark/Light hover action pill.
func FloatingPinView(cx *core.Scope, ctrl *Controller, pinID string) core.Node {
	hovered := core.NewSignal(cx, true) // visible on launch & hover for clear discoverability
	lastClickAt := time.Time{}

	lookupPin := func() (capture.PinItem, bool) {
		for _, it := range ctrl.CaptureStatus.Get().Pins {
			if it.ID == pinID {
				return it, true
			}
		}
		return capture.PinItem{}, false
	}

	return core.View{
		TestID:  "floating-pin-" + pinID,
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		StyleFunc: func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			it, ok := lookupPin()
			op := float32(1.0)
			if ok && it.OpacityPct > 0 {
				op = float32(it.OpacityPct) / 100.0
			}
			return core.Style{
				Width:        core.Pct(100),
				Height:       core.Pct(100),
				CornerRadius: 14,
				Background:   p.CardBg,
				BorderWidth:  1.5,
				BorderColor:  p.AccentCyan,
				Overflow:     core.Hidden,
				Opacity:      core.Alpha(op),
				Position:     core.Relative,
			}
		},
		OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) },
		OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) },
		OnPress: func(core.PressEvent) {
			now := time.Now()
			if now.Sub(lastClickAt) < 340*time.Millisecond {
				ctrl.RemovePin(pinID)
				return
			}
			lastClickAt = now
		},
		Children: []core.Node{
			// Pinned image content
			core.Show{
				When: func() bool {
					it, ok := lookupPin()
					return ok && len(it.PNGData) > 0
				},
				Then: func(*core.Scope) core.Node {
					it, _ := lookupPin()
					return core.Image{
						Source:     core.ImageSource{Data: it.PNGData},
						ResizeMode: core.Contain,
						Style:      core.Style{Width: core.Pct(100), Height: core.Pct(100)},
					}
				},
			},
			// Top-left title badge (adapts to Dark & Light)
			core.View{
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Position:     core.Absolute,
						Top:          core.Pt(10),
						Left:         core.Pt(10),
						Height:       core.Pt(26),
						Padding:      core.Symmetric(0, 9),
						CornerRadius: 8,
						Background:   p.BarBg.Faded(0.92),
						BorderWidth:  1,
						BorderColor:  p.Edge,
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          6,
					}
				},
				Children: []core.Node{
					brandIconNode(14, ""),
					core.Text{
						ContentFunc: func() string {
							if it, ok := lookupPin(); ok {
								return it.Title
							}
							return "桌面贴图"
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
				},
			},
			// Top-right hover action capsule — QA Fix #4: adapts cleanly to BOTH Dark & Light modes!
			core.Show{
				When: hovered.Get,
				Then: func(*core.Scope) core.Node {
					return hstackDyn(
						func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{
								Position:     core.Absolute,
								Top:          core.Pt(10),
								Right:        core.Pt(10),
								Height:       core.Pt(28),
								Padding:      core.Symmetric(0, 9),
								CornerRadius: 9,
								Background:   p.BarBg.Faded(0.94),
								BorderWidth:  1,
								BorderColor:  p.Edge,
								Gap:          8,
								AlignItems:   core.AlignCenter,
							}
						},
						core.View{
							TestID:  "pin-bar-zoom-" + pinID,
							Style:   core.Style{Direction: core.Row, Gap: 4, AlignItems: core.AlignCenter},
							OnPress: func(core.PressEvent) { ctrl.AdjustPinScale(pinID, 15) },
							Children: []core.Node{
								lucideIcon(lucide.Pin(), 12, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentCyan }),
								core.Text{
									ContentFunc: func() string {
										if it, ok := lookupPin(); ok {
											return fmt.Sprintf("%d%%", it.ScalePct)
										}
										return "100%"
									},
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, FontFamily: "SF Mono, Menlo, monospace", Color: paletteFor(ctrl.IsDark.Get()).AccentCyan}
									},
								},
							},
						},
						core.View{StyleFunc: func() core.Style { return core.Style{Width: core.Pt(1), Height: core.Pt(12), Background: paletteFor(ctrl.IsDark.Get()).Line} }},
						core.View{
							TestID:  "pin-bar-opacity-" + pinID,
							OnPress: func(core.PressEvent) { ctrl.CyclePinOpacity(pinID) },
							Children: []core.Node{
								lucideIcon(lucide.Eye(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
							},
						},
						core.View{
							TestID:  "pin-bar-annotate-" + pinID,
							OnPress: func(core.PressEvent) { ctrl.StartRegionCapture(false) },
							Children: []core.Node{
								lucideIcon(lucide.Pen(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
							},
						},
						core.View{
							TestID:  "pin-bar-copy-" + pinID,
							OnPress: func(core.PressEvent) { ctrl.CopyPin(pinID) },
							Children: []core.Node{
								lucideIcon(lucide.Copy(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
							},
						},
						core.View{
							TestID:  "pin-bar-close-" + pinID,
							OnPress: func(core.PressEvent) { ctrl.RemovePin(pinID) },
							Children: []core.Node{
								lucideIcon(lucide.X(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
							},
						},
					)
				},
			},
		},
	}
}
