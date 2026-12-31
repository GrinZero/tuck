package uiapp

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/plugins/capture"
	"github.com/pocketlake/tuck/internal/sysbridge"
)

// DraggableAppPath resolves the local macOS .app bundle path (preferred) or executable path
// that users can drag directly into System Settings -> Privacy & Security lists.
func (c *Controller) DraggableAppPath() string {
	if p := strings.TrimSpace(c.opts.AppBundlePath); p != "" {
		return p
	}
	if p := strings.TrimSpace(sysbridge.AppBundlePath()); p != "" && fileExists(p) {
		return p
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		if appPath := enclosingAppBundlePath(exe); appPath != "" && fileExists(appPath) {
			return appPath
		}
	}
	if id := c.DPIAppIdentity.Get(); strings.HasSuffix(id.BundlePath, ".app") && fileExists(id.BundlePath) {
		return id.BundlePath
	}
	if fileExists(brand.DefaultApplicationsPath) {
		return brand.DefaultApplicationsPath
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		return filepath.Clean(exe)
	}
	return brand.DefaultApplicationsPath
}

// DraggableAppName returns the clean display name for the draggable app capsule (e.g. "Tuck.app").
func (c *Controller) DraggableAppName() string {
	p := c.DraggableAppPath()
	if strings.HasSuffix(p, ".app") {
		return filepath.Base(p)
	}
	return brand.AppName + ".app"
}

// RevealAppInFinder reveals the resolved Tuck.app bundle in Finder as an accessible click fallback
// alongside dragging the app capsule into System Settings.
func (c *Controller) RevealAppInFinder() {
	path := c.DraggableAppPath()
	if path == "" {
		return
	}
	c.appendLog("已在访达中定位 " + path)
	if c.opts.AppRevealer != nil {
		c.opts.AppRevealer(path)
		return
	}
	if c.opts.SkipTray {
		return
	}
	_ = exec.Command("open", "-R", path).Start()
}

// RequestAndGuidePermission performs the automatic two-step macOS TCC authorization flow:
//  1. Invoke the native macOS Request API first so macOS prefills Tuck.app into the target list
//     (AXIsProcessTrustedWithOptions(Prompt=YES), CGRequestScreenCaptureAccess, IOHIDRequestAccess).
//  2. Open the exact System Settings privacy pane with desktop.GuidePermission (docking a
//     non-activating floating drag bar underneath System Settings) and auto-recover on grant.
func (c *Controller) RequestAndGuidePermission(perm core.Permission) {
	label := permissionDisplayName(perm)
	appPath := c.DraggableAppPath()
	alreadyGranted := c.isPermissionCurrentlyGranted(perm)

	if !alreadyGranted {
		c.appendLog(fmt.Sprintf("正在请求「%s」原生系统授权以预填 %s", label, c.DraggableAppName()))
		if c.invokeNativePermissionRequest(perm) {
			c.applyPermissionStatusUpdate(perm, core.PermissionGranted)
			c.BannerNotice.Set("")
			c.appendLog(fmt.Sprintf("「%s」权限已就绪", label))
			return
		}
	}

	guideOpts := desktop.GuideOptions{
		App:  appPath,
		Name: brand.AppName,
	}
	onDone := func(st core.PermissionStatus) {
		if c.closed.Load() {
			return
		}
		c.applyPermissionStatusUpdate(perm, st)
		c.appendLog(fmt.Sprintf("「%s」权限状态更新：%s", label, st.String()))
	}

	if c.opts.PermissionGuider != nil {
		if stop, handled := c.opts.PermissionGuider(perm, guideOpts, onDone); handled {
			c.replaceActiveGuide(stop)
			c.appendLog(fmt.Sprintf("已打开「%s」权限引导", label))
			return
		}
	}
	if c.opts.SkipTray {
		return
	}

	if alreadyGranted {
		c.appendLog(fmt.Sprintf("正在打开「系统设置 → 隐私与安全性 → %s」", label))
		c.openPermissionSettingsOnly(perm)
		return
	}

	c.appendLog(fmt.Sprintf("已打开「%s」系统设置与拖拽浮窗", label))
	stop := desktop.GuidePermission(c.scope, perm, guideOpts, onDone)
	c.replaceActiveGuide(stop)
}

func (c *Controller) replaceActiveGuide(next func()) {
	if c.stopGuide != nil {
		c.stopGuide()
		c.stopGuide = nil
	}
	c.stopGuide = next
}

func (c *Controller) isPermissionCurrentlyGranted(perm core.Permission) bool {
	switch perm {
	case core.PermissionAccessibility:
		return c.Accessibility.Get().Allowed()
	case core.PermissionScreenRecording:
		return c.ScreenCapture.Get()
	case core.PermissionInputMonitoring:
		return c.InputMonitoring.Get().Allowed() && !c.DPIPermissionDenied.Get()
	default:
		return false
	}
}

func (c *Controller) invokeNativePermissionRequest(perm core.Permission) bool {
	if c.opts.PermissionRequester != nil {
		if granted, handled := c.opts.PermissionRequester(perm); handled {
			return granted
		}
	}
	if c.opts.SkipTray {
		return false
	}
	switch perm {
	case core.PermissionAccessibility:
		return sysbridge.RequestAccessibilityAccess()
	case core.PermissionScreenRecording:
		return capture.RequestScreenCapturePermission()
	case core.PermissionInputMonitoring:
		return sysbridge.RequestInputMonitoringAccess()
	default:
		return false
	}
}

func (c *Controller) applyPermissionStatusUpdate(perm core.Permission, st core.PermissionStatus) {
	switch perm {
	case core.PermissionAccessibility:
		c.handleAccessibilityStatus(st)
	case core.PermissionScreenRecording:
		c.handleScreenCaptureStatus(st.Allowed())
	case core.PermissionInputMonitoring:
		c.handleInputMonitoringStatus(st)
	}
}

func (c *Controller) openPermissionSettingsOnly(perm core.Permission) {
	fallbackURL := permissionSettingsURL(perm)
	if c.scope != nil {
		c.scope.OpenPermissionSettings(perm, func(opened bool) {
			if !opened && fallbackURL != "" {
				_ = exec.Command("open", fallbackURL).Start()
			}
		})
		return
	}
	if fallbackURL != "" {
		_ = exec.Command("open", fallbackURL).Start()
	}
}

func permissionDisplayName(perm core.Permission) string {
	switch perm {
	case core.PermissionAccessibility:
		return "辅助功能"
	case core.PermissionScreenRecording:
		return "屏幕录制"
	case core.PermissionInputMonitoring:
		return "输入监控"
	default:
		return string(perm)
	}
}

func permissionSettingsURL(perm core.Permission) string {
	switch perm {
	case core.PermissionAccessibility:
		return "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"
	case core.PermissionScreenRecording:
		return "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"
	case core.PermissionInputMonitoring:
		return "x-apple.systempreferences:com.apple.preference.security?Privacy_ListenEvent"
	default:
		return ""
	}
}

func enclosingAppBundlePath(exePath string) string {
	cur := filepath.Clean(exePath)
	for {
		if strings.HasSuffix(cur, ".app") {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

func fileExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

type draggableCapsuleConfig struct {
	TestID    string
	Hint      string
	FullWidth bool
	Compact   bool
}

// renderDraggableAppCapsule renders Tuck's signature tactile draggable app icon pill.
// Dragging starts a native AppKit NSDraggingSession carrying Tuck.app as a file URL;
// clicking provides an accessible Reveal-in-Finder fallback.
func renderDraggableAppCapsule(cx *core.Scope, ctrl *Controller, cfg draggableCapsuleConfig) core.Node {
	hovered := core.NewSignal(cx, false)
	hint := cfg.Hint
	if hint == "" {
		hint = "拖入列表"
	}
	height := core.Pt(32)
	iconSize := core.Points(18)
	padH := core.Points(10)
	if !cfg.Compact {
		height = core.Pt(36)
		iconSize = core.Points(20)
		padH = core.Points(11)
	}

	return core.View{
		TestID:        cfg.TestID,
		Label:         fmt.Sprintf("拖入 %s 到系统设置权限列表", ctrl.DraggableAppName()),
		Hint:          "按住拖动到系统设置权限列表，或点击在访达中定位",
		PanActivation: core.PanActivation{ActiveOffsetX: 3, ActiveOffsetY: 3},
		Desktop: core.DesktopViewProps{
			WindowDrag: core.WindowDragOff,
			DragFiles: func() []string {
				p := ctrl.DraggableAppPath()
				if p == "" {
					return nil
				}
				return []string{p}
			},
			OnDragFilesEnd: func(op core.DragOperation) {
				if op != core.DragCancelled {
					ctrl.appendLog("已拖出 " + ctrl.DraggableAppName() + "，正在刷新系统权限状态")
					ctrl.RefreshPermissions()
				}
			},
		},
		Tooltip: core.Text{
			Content: "按住拖入「系统设置」权限列表（也可点击在访达中定位）",
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 11.5, Color: paletteFor(ctrl.IsDark.Get()).Text}
			},
		},
		StyleFunc: func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			hov := hovered.Get()
			bg := p.CardBg
			border := p.Edge
			if hov {
				bg = p.SoftFill(p.AccentCyan)
				border = p.SoftBorder(p.AccentCyan)
			}
			s := core.Style{
				Direction:      core.Row,
				Height:         height,
				Padding:        core.Symmetric(0, padH),
				CornerRadius:   9,
				Background:     bg,
				BorderWidth:    1,
				BorderColor:    border,
				Gap:            10,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				FlexShrink:     core.Shrink(0),
				Cursor:         core.CursorGrab,
			}
			if cfg.FullWidth {
				s.Width = core.Pct(100)
			}
			return s
		},
		OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) },
		OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) },
		OnPress: func(core.PressEvent) {
			ctrl.RevealAppInFinder()
		},
		Children: []core.Node{
			hstack(
				core.Style{Gap: 6, AlignItems: core.AlignCenter},
				lucideIcon(lucide.GripVertical(), 13, func() core.Color {
					p := paletteFor(ctrl.IsDark.Get())
					if hovered.Get() {
						return p.AccentCyan
					}
					return p.Hint
				}),
				brandIconNode(iconSize, ""),
				core.Text{
					ContentFunc: ctrl.DraggableAppName,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   12,
							FontWeight: core.FontWeightSemibold,
							Color:      paletteFor(ctrl.IsDark.Get()).Text,
						}
					},
				},
			),
			core.Text{
				Content: hint,
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					col := p.Hint
					if hovered.Get() {
						col = p.AccentCyan
					}
					return core.Style{
						FontSize:   11,
						FontWeight: core.FontWeightMedium,
						Color:      col,
					}
				},
			},
		},
	}
}
