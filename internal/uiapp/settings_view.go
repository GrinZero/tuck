package uiapp

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/GrinZero/tuck/assets"
	"github.com/GrinZero/tuck/internal/brand"
	"github.com/GrinZero/tuck/internal/config"
	"github.com/GrinZero/tuck/internal/whale3d"
)

func vstack(style core.Style, children ...core.Node) core.Node {
	style.Direction = core.Column
	return core.View{Style: style, Children: children}
}

func vstackDyn(styleFunc func() core.Style, children ...core.Node) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Column},
		StyleFunc: func() core.Style {
			s := styleFunc()
			s.Direction = core.Column
			return s
		},
		Children: children,
	}
}

func hstack(style core.Style, children ...core.Node) core.Node {
	style.Direction = core.Row
	return core.View{Style: style, Children: children}
}

func hstackDyn(styleFunc func() core.Style, children ...core.Node) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row},
		StyleFunc: func() core.Style {
			s := styleFunc()
			s.Direction = core.Row
			return s
		},
		Children: children,
	}
}

func brandIconNode(size core.Points, testID string) core.Node {
	return core.Image{
		TestID:     testID,
		Source:     core.ImageSource{Data: assets.AppIconPNG},
		ResizeMode: core.Contain,
		Style: core.Style{
			Width:  core.Pt(size),
			Height: core.Pt(size),
		},
	}
}

func lucideIcon(svg *core.SVG, size core.Points, colorFn func() core.Color) core.Node {
	return core.Icon{
		SVG: svg,
		StyleFunc: func() core.Style {
			return core.Style{
				Width:  core.Pt(size),
				Height: core.Pt(size),
				Color:  colorFn(),
			}
		},
	}
}

// sideButtonsGlyph renders the signature stacked dual-pill icon (20x12 each, 3pt gap):
// active buttons fill with cyan (up) or lavender (down) and an inverted chevron;
// inactive buttons stay outlined.
func sideButtonsGlyph(ctrl *Controller, upActive, downActive bool) core.Node {
	pill := func(active bool, isUp bool) core.Node {
		svg := lucide.ChevronDown()
		if isUp {
			svg = lucide.ChevronUp()
		}
		var children []core.Node
		if active {
			children = []core.Node{
				core.Icon{
					SVG: svg,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Width:  core.Pt(12),
							Height: core.Pt(12),
							Color:  p.WindowBg,
						}
					},
				},
			}
		}
		return core.View{
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				s := core.Style{
					Width:          core.Pt(20),
					Height:         core.Pt(12),
					CornerRadius:   4,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
				if active {
					if isUp {
						s.Background = p.UpIcon
					} else {
						s.Background = p.DownIcon
					}
				} else {
					s.BorderWidth = 1
					s.BorderColor = p.Edge
				}
				return s
			},
			Children: children,
		}
	}
	return vstack(
		core.Style{Width: core.Pt(22), AlignItems: core.AlignCenter, Gap: 3},
		pill(upActive, true),
		pill(downActive, false),
	)
}

// keycapBadge renders the tactile rounded keycap chip (min 36x26, bottom 2pt bevel).
func keycapBadge(ctrl *Controller, info KeycapBadgeInfo) core.Node {
	var inner core.Node
	switch info.IconKind {
	case "return":
		inner = lucideIcon(lucide.CornerDownLeft(), 14, func() core.Color {
			return paletteFor(ctrl.IsDark.Get()).Mid
		})
	case "delete":
		inner = lucideIcon(lucide.Delete(), 14, func() core.Color {
			return paletteFor(ctrl.IsDark.Get()).Mid
		})
	default:
		inner = core.Text{
			Content: info.CapText,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					FontSize:   13,
					FontWeight: core.FontWeightMedium,
					Color:      p.Mid,
				}
			},
		}
	}
	return core.View{
		StyleFunc: func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			return core.Style{
				MinWidth:       core.Pt(36),
				Height:         core.Pt(26),
				Padding:        core.Symmetric(0, 8),
				CornerRadius:   7,
				Background:     p.KeyBg,
				Borders:        core.Edges{Top: 1, Right: 1, Bottom: 2, Left: 1},
				BorderColor:    p.Edge,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			}
		},
		Children: []core.Node{inner},
	}
}

// modeSegmentedControl renders the pill segmented switch ("仅预览" / "接管侧键").
func modeSegmentedControl(ctrl *Controller, fullWidth bool, testPrefix string) core.Node {
	segment := func(isLive bool, label string, icon *core.SVG) core.Node {
		return core.View{
			TestID: testPrefix + boolText(isLive, "live", "preview"),
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.SideConfig.Get().LiveCapture == isLive
				s := core.Style{
					Direction:      core.Row,
					Height:         core.Pt(28),
					Padding:        core.Symmetric(0, 12),
					CornerRadius:   7,
					Gap:            6,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
				if fullWidth {
					s.FlexGrow = 1
					s.FlexBasis = core.Pt(0)
				}
				if active {
					s.Background = p.TabSelBg
				}
				return s
			},
			OnPress: func(core.PressEvent) {
				ctrl.ToggleLiveCapture(isLive)
			},
			Children: []core.Node{
				core.Icon{
					SVG: icon,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						active := ctrl.SideConfig.Get().LiveCapture == isLive
						col := p.Hint
						if active {
							if !isLive {
								col = p.Blue
							} else {
								col = p.Connected
							}
						}
						return core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: col}
					},
				},
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						active := ctrl.SideConfig.Get().LiveCapture == isLive
						col := p.Hint
						weight := core.FontWeightMedium
						if active {
							col = p.Text
							weight = core.FontWeightSemibold
						}
						return core.Style{FontSize: 13, FontWeight: weight, Color: col}
					},
				},
			},
		}
	}

	return core.View{
		StyleFunc: func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			s := core.Style{
				Direction:    core.Row,
				Padding:      core.All(3),
				CornerRadius: 10,
				Background:   p.WellBg,
				BorderWidth:  1,
				BorderColor:  p.Line,
				Gap:          2,
				AlignItems:   core.AlignCenter,
			}
			if fullWidth {
				s.Width = core.Pct(100)
			}
			return s
		},
		Children: []core.Node{
			segment(false, "仅预览", lucide.Eye()),
			segment(true, "接管侧键", lucide.MousePointer2()),
		},
	}
}

// TrayPanelView renders the v2 320x246 dark/light menu bar popover (no GPU).
func TrayPanelView(cx *core.Scope, ctrl *Controller, openSettings func()) core.Node {
	return vstackDyn(
		func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			return core.Style{
				FlexGrow:   1,
				Width:      core.Pct(100),
				Height:     core.Pct(100),
				Padding:    core.Symmetric(0, 18),
				Background: p.BarBg,
			}
		},
		// 1. Brand & connected mouse row (58pt)
		hstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Height:         core.Pt(58),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    p.Line,
				}
			},
			hstack(
				core.Style{Gap: 8, AlignItems: core.AlignCenter},
				brandIconNode(26, "tray-brand-icon"),
				core.Text{
					TestID:  "tray-brand-title",
					Content: brand.AppName,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 17, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
					},
				},
			),
			hstack(
				core.Style{Gap: 6, AlignItems: core.AlignCenter},
				core.View{
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						_, ok := ctrl.PrimaryDevice()
						col := p.Hint
						if ok {
							col = p.Connected
						}
						return core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: col}
					},
				},
				core.Text{
					TestID: "tray-device-name",
					ContentFunc: func() string {
						if d, ok := ctrl.PrimaryDevice(); ok {
							return d.Product
						}
						return "未检测到鼠标"
					},
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Mid}
					},
				},
			),
		),
		// 2. Side-button plugin toggle row (54pt)
		hstack(
			core.Style{Height: core.Pt(54), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
			hstack(
				core.Style{Gap: 10, AlignItems: core.AlignCenter},
				sideButtonsGlyph(ctrl, true, true),
				core.Text{
					Content: "鼠标侧键",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
					},
				},
			),
			ui.Switch{
				TestID:   "tray-switch-enabled",
				Checked:  func() bool { return ctrl.SideConfig.Get().Enabled },
				OnChange: ctrl.ToggleSideChordEnabled,
				Label:    "启用鼠标侧键",
			},
		),
		// 3. Preview / Takeover segmented control (34pt)
		modeSegmentedControl(ctrl, true, "tray-mode-"),
		// 4. Plain status description (42pt)
		core.View{
			Style: core.Style{Height: core.Pt(42), JustifyContent: core.JustifyCenter},
			Children: []core.Node{
				core.Text{
					TestID: "tray-status-desc",
					ContentFunc: func() string {
						if ctrl.opts.ConflictStatus.Detected {
							return "检测到已有同类输入工具运行，已保持仅预览。"
						}
						if ctrl.SideStatus.Get().LiveTapActive {
							return "已接管鼠标侧键，随时可切回仅预览。"
						}
						if ctrl.SideConfig.Get().LiveCapture {
							return "需要开启辅助功能权限后才能接管侧键。"
						}
						return "仅预览时，Tuck 不会改变鼠标操作。"
					},
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Hint}
					},
				},
			},
		},
		// 5. Compact Mouse DPI quick row (54pt)
		hstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Height:         core.Pt(54),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Borders:        core.Edges{Top: 1},
					BorderColor:    p.Line,
				}
			},
			hstack(
				core.Style{Gap: 9, AlignItems: core.AlignCenter},
				lucideIcon(lucide.Gauge(), 16, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Blue }),
				core.Text{
					Content: "鼠标 DPI",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
					},
				},
			),
			core.Dynamic(func(*core.Scope) core.Node {
				dev, ok := ctrl.SelectedDPIDevice()
				if !ok || !dev.HIDPPSupported {
					return core.Text{
						Content: "未检测到",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
						},
					}
				}
				stepBtn := func(svg *core.SVG, delta int, id string) core.Node {
					return core.View{
						TestID: id,
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{
								Width:          core.Pt(26),
								Height:         core.Pt(26),
								CornerRadius:   7,
								Background:     p.WellBg,
								BorderWidth:    1,
								BorderColor:    p.Line,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						OnPress: func(core.PressEvent) {
							ctrl.StepSelectedDPI(delta)
						},
						Children: []core.Node{
							lucideIcon(svg, 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
						},
					}
				}
				return hstack(
					core.Style{Gap: 8, AlignItems: core.AlignCenter},
					stepBtn(lucide.Minus(), -1, "tray-dpi-minus"),
					core.Text{
						TestID:  "tray-dpi-value",
						Content: fmt.Sprintf("%d DPI", dev.CurrentDPI),
						StyleFunc: func() core.Style {
							return core.Style{MinWidth: core.Pt(62), TextAlign: core.TextAlignCenter, FontSize: 13, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
					stepBtn(lucide.Plus(), 1, "tray-dpi-plus"),
				)
			}),
		),
		// 6. Open settings footer row (48pt)
		core.View{
			TestID: "tray-open-settings",
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Direction:      core.Row,
					Height:         core.Pt(48),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Borders:        core.Edges{Top: 1},
					BorderColor:    p.Line,
				}
			},
			OnPress: func(core.PressEvent) {
				if openSettings != nil {
					openSettings()
				}
			},
			Children: []core.Node{
				hstack(
					core.Style{Gap: 10, AlignItems: core.AlignCenter},
					lucideIcon(lucide.Settings(), 16, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{
						Content: "打开设置",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Mid}
						},
					},
				),
				lucideIcon(lucide.ChevronRight(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
			},
		},
	)
}

// SettingsRootView renders the complete Tuck v2 980x650 spatial main window.
func SettingsRootView(cx *core.Scope, ctrl *Controller) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			return core.Style{
				Direction:  core.Column,
				FlexGrow:   1,
				Width:      core.Pct(100),
				Height:     core.Pct(100),
				Background: p.WindowBg,
			}
		},
		Children: []core.Node{
			renderTopBar(cx, ctrl),
			hstack(
				core.Style{FlexGrow: 1, Width: core.Pct(100)},
				renderLeftWhaleStage(cx, ctrl),
				core.Show{
					When: func() bool { return ctrl.ActiveTab.Get() == TabMouseDPI },
					Then: func(rcx *core.Scope) core.Node {
						return renderDPIWorkspace(rcx, ctrl)
					},
					Else: func(rcx *core.Scope) core.Node {
						return renderRightWorkspace(rcx, ctrl)
					},
				},
			),
			renderToolboxPopover(cx, ctrl),
			renderAdvancedSettingsSheet(cx, ctrl),
		},
	}
}

// renderWorkspaceTabSwitcher renders the compact centered top-bar pill switcher
// ("鼠标侧键" | "鼠标 DPI") with WindowDragOff so clicks never drag the window.
func renderWorkspaceTabSwitcher(ctrl *Controller) core.Node {
	tabBtn := func(tab WorkspaceTab, label string, icon *core.SVG, testID string) core.Node {
		return core.View{
			TestID:  testID,
			Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.ActiveTab.Get() == tab
				s := core.Style{
					Direction:      core.Row,
					Height:         core.Pt(28),
					Padding:        core.Symmetric(0, 12),
					CornerRadius:   7,
					Gap:            6,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
				if active {
					s.Background = p.TabSelBg
				}
				return s
			},
			OnPress: func(core.PressEvent) {
				ctrl.SetActiveTab(tab)
			},
			Children: []core.Node{
				core.Icon{
					SVG: icon,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						col := p.Hint
						if ctrl.ActiveTab.Get() == tab {
							col = p.Blue
						}
						return core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: col}
					},
				},
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						col := p.Hint
						w := core.FontWeightMedium
						if ctrl.ActiveTab.Get() == tab {
							col = p.Text
							w = core.FontWeightSemibold
						}
						return core.Style{FontSize: 13, FontWeight: w, Color: col}
					},
				},
			},
		}
	}

	return core.View{
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		StyleFunc: func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			return core.Style{
				Direction:    core.Row,
				Padding:      core.All(3),
				CornerRadius: 10,
				Background:   p.WellBg,
				BorderWidth:  1,
				BorderColor:  p.Line,
				Gap:          2,
				AlignItems:   core.AlignCenter,
			}
		},
		Children: []core.Node{
			tabBtn(TabSideChord, "鼠标侧键", lucide.MousePointer2(), "tab-side-chord"),
			tabBtn(TabMouseDPI, "鼠标 DPI", lucide.Gauge(), "tab-mouse-dpi"),
		},
	}
}

func renderTopBar(cx *core.Scope, ctrl *Controller) core.Node {
	return core.View{
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		StyleFunc: func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			tb := desktop.TitleBar(cx)
			leftPad := tb.Left
			if leftPad < 74 {
				leftPad = 78
			}
			return core.Style{
				Direction:   core.Row,
				Height:      core.Pt(58),
				Width:       core.Pct(100),
				Padding:     core.Edges{Left: leftPad, Right: 22},
				AlignItems:  core.AlignCenter,
				Background:  p.BarBg,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: p.Line,
			}
		},
		Children: []core.Node{
			// Separator after macOS traffic lights
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Width:      core.Pt(1),
						Height:     core.Pt(18),
						Background: paletteFor(ctrl.IsDark.Get()).Line,
						Margin:     core.Edges{Right: 18},
					}
				},
			},
			// Brand icon + wordmark
			hstack(
				core.Style{Gap: 8, AlignItems: core.AlignCenter},
				brandIconNode(34, "topbar-brand-icon"),
				core.Text{
					TestID:  "brand-title",
					Content: brand.AppName,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 19, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
					},
				},
			),
			// Flexible left drag spacer
			core.View{
				Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
				Style:   core.Style{FlexGrow: 1, Height: core.Pct(100)},
			},
			// Centered workspace pill switcher: Side-Buttons | Mouse DPI
			renderWorkspaceTabSwitcher(ctrl),
			// Flexible right drag spacer
			core.View{
				Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
				Style:   core.Style{FlexGrow: 1, Height: core.Pct(100)},
			},
			// Right utility actions: Toolbox menu | Theme toggle | Settings gear
			hstack(
				core.Style{Gap: 14, AlignItems: core.AlignCenter},
				core.View{
					TestID: "btn-toolbox-menu",
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						s := core.Style{
							Direction:    core.Row,
							Gap:          7,
							Padding:      core.Symmetric(6, 10),
							CornerRadius: 8,
							AlignItems:   core.AlignCenter,
						}
						if ctrl.ShowToolbox.Get() {
							s.Background = p.FieldBg
						}
						return s
					},
					OnPress: func(core.PressEvent) {
						next := !ctrl.ShowToolbox.Get()
						ctrl.ShowToolbox.Set(next)
						if next {
							ctrl.ShowSettings.Set(false)
						}
					},
					Children: []core.Node{
						lucideIcon(lucide.LayoutGrid(), 16, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
						core.Text{
							Content: "工具箱",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Mid}
							},
						},
						lucideIcon(lucide.ChevronDown(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
					},
				},
				core.View{
					StyleFunc: func() core.Style {
						return core.Style{Width: core.Pt(1), Height: core.Pt(18), Background: paletteFor(ctrl.IsDark.Get()).Line}
					},
				},
				core.View{
					TestID: "btn-toggle-appearance",
					Label:  "切换深浅外观",
					StyleFunc: func() core.Style {
						return core.Style{
							Width:          core.Pt(30),
							Height:         core.Pt(30),
							CornerRadius:   8,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					OnPress: func(core.PressEvent) {
						ctrl.ToggleAppearance()
					},
					Children: []core.Node{
						core.Show{
							When: ctrl.IsDark.Get,
							Then: func(*core.Scope) core.Node {
								return lucideIcon(lucide.Sun(), 17, func() core.Color { return paletteFor(true).Mid })
							},
							Else: func(*core.Scope) core.Node {
								return lucideIcon(lucide.Moon(), 17, func() core.Color { return paletteFor(false).Mid })
							},
						},
					},
				},
				core.View{
					TestID: "btn-open-advanced-settings",
					Label:  "打开设置与高级诊断",
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						s := core.Style{
							Width:          core.Pt(30),
							Height:         core.Pt(30),
							CornerRadius:   8,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
						if ctrl.ShowSettings.Get() {
							s.Background = p.FieldBg
						}
						return s
					},
					OnPress: func(core.PressEvent) {
						next := !ctrl.ShowSettings.Get()
						ctrl.ShowSettings.Set(next)
						if next {
							ctrl.ShowToolbox.Set(false)
						}
					},
					Children: []core.Node{
						lucideIcon(lucide.Settings(), 17, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					},
				},
			),
		},
	}
}

func renderLeftWhaleStage(cx *core.Scope, ctrl *Controller) core.Node {
	// Overlay interactive UI placed over the seamless full-column Metal 3D surface.
	keyHotspot := func(g GroupID, label string, leftPct core.Length, isUp bool) core.Node {
		bit := GroupMask(g)
		return core.View{
			TestID: "stage-key-" + string(g),
			Label:  label,
			Style: core.Style{
				Position:       core.Absolute,
				Left:           leftPct,
				Top:            core.Pct(59.0),
				Width:          core.Pct(29.8),
				Height:         core.Pct(24.5),
				Direction:      core.Column,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyEnd,
				Padding:        core.Edges{Bottom: 2},
			},
			OnMouseEnter: func(core.MouseEvent) { ctrl.HoverMask.Set(bit) },
			OnMouseLeave: func(core.MouseEvent) {
				if ctrl.HoverMask.Get() == bit {
					ctrl.HoverMask.Set(0)
				}
			},
			OnPress: func(core.PressEvent) { ctrl.ToggleExpandGroup(g) },
			Children: []core.Node{
				hstack(
					core.Style{Gap: 5, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
					core.Show{
						When: func() bool {
							return (ctrl.Active3DMask() & bit) != 0
						},
						Then: func(*core.Scope) core.Node {
							return lucideIcon(lucide.Check(), 14, func() core.Color {
								p := paletteFor(ctrl.IsDark.Get())
								if isUp {
									return p.Blue
								}
								return p.Purple
							})
						},
					},
					core.Text{
						TestID:  "stage-label-" + string(g),
						Content: label,
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							active := (ctrl.Active3DMask()&bit) != 0 || (ctrl.HoverMask.Get()&bit) != 0
							col := p.Mid
							if active {
								if isUp {
									col = p.Blue
								} else {
									col = p.Purple
								}
							}
							return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: col}
						},
					},
				),
			},
		}
	}

	return core.View{
		StyleFunc: func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			return core.Style{
				Width:      core.Pt(388),
				Height:     core.Pct(100),
				Background: p.StageFallbackBg,
				Overflow:   core.Hidden,
			}
		},
		Children: []core.Node{
			whale3d.StageView(cx, whale3d.StageProps{
				TestID:       "whale-3d-stage",
				IsDark:       ctrl.IsDark.Get,
				HoverMask:    ctrl.HoverMask.Get,
				SelectedMask: ctrl.Active3DMask,
				Style: core.Style{
					Width:  core.Pct(100),
					Height: core.Pct(100),
				},
				Children: []core.Node{
					// Device name & connection indicator at top (y=36)
					core.View{
						Style: core.Style{
							Position:   core.Absolute,
							Top:        core.Pt(34),
							Left:       core.Pt(0),
							Width:      core.Pct(100),
							Direction:  core.Column,
							AlignItems: core.AlignCenter,
							Gap:        6,
						},
						Children: []core.Node{
							core.Text{
								TestID: "stage-device-name",
								ContentFunc: func() string {
									prod, _, _, _ := ctrl.StageDeviceDisplay()
									return prod
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 21, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
								},
							},
							core.View{
								TestID: "stage-device-status-pill",
								Style:  core.Style{Direction: core.Row, Gap: 7, AlignItems: core.AlignCenter},
								OnPress: func(core.PressEvent) {
									if ctrl.ActiveTab.Get() == TabSideChord {
										ctrl.SetActiveTab(TabMouseDPI)
									}
								},
								Children: []core.Node{
									core.View{
										StyleFunc: func() core.Style {
											p := paletteFor(ctrl.IsDark.Get())
											_, _, _, ok := ctrl.StageDeviceDisplay()
											col := p.Hint
											if ok {
												col = p.Connected
											}
											return core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: col}
										},
									},
									core.Text{
										TestID: "stage-device-status",
										ContentFunc: func() string {
											_, transport, liveDPI, ok := ctrl.StageDeviceDisplay()
											if !ok {
												return transport
											}
											if liveDPI > 0 {
												return fmt.Sprintf("%s · %d DPI", transport, liveDPI)
											}
											return transport
										},
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Mid}
										},
									},
								},
							},
						},
					},
					// Clickable hotspots aligned over the 3D keycaps + bottom labels
					keyHotspot(GroupUp, "上侧键", core.Pct(18.5), true),
					keyHotspot(GroupDown, "下侧键", core.Pct(51.7), false),
					// Bottom guide caption (bottom: 34)
					core.View{
						Style: core.Style{
							Position:       core.Absolute,
							Bottom:         core.Pt(32),
							Left:           core.Pt(0),
							Width:          core.Pct(100),
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Gap:            6,
						},
						Children: []core.Node{
							core.Show{
								When: func() bool { return ctrl.ActiveTab.Get() == TabMouseDPI },
								Then: func(*core.Scope) core.Node {
									return lucideIcon(lucide.Gauge(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid })
								},
								Else: func(*core.Scope) core.Node {
									return lucideIcon(lucide.MousePointerClick(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid })
								},
							},
							core.Text{
								TestID: "stage-guide-text",
								ContentFunc: func() string {
									if ctrl.ActiveTab.Get() == TabMouseDPI {
										return "HID++ 2.0 直连读写硬件灵敏度"
									}
									if g := ctrl.ExpandedGroup.Get(); g != GroupNone {
										return "正在编辑" + GroupTitle(g)
									}
									return "点选一枚侧键，查看它的动作"
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Mid}
								},
							},
						},
					},
				},
			}),
		},
	}
}

func renderRightWorkspace(cx *core.Scope, ctrl *Controller) core.Node {
	return ui.ScrollView{
		Style: core.Style{FlexGrow: 1, Height: core.Pct(100)},
		ContentStyle: core.Style{
			Padding: core.Edges{Left: 36, Right: 36, Top: 28, Bottom: 24},
		},
		Children: []core.Node{
			// Header: Title + Preview/Takeover segmented control + subtitle
			vstack(
				core.Style{Gap: 10, Margin: core.Edges{Bottom: 18}},
				hstack(
					core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					core.Text{
						TestID:  "workspace-title",
						Content: "鼠标侧键",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 24, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
					modeSegmentedControl(ctrl, false, "main-mode-"),
				),
				hstack(
					core.Style{Gap: 10, AlignItems: core.AlignCenter},
					core.Text{
						TestID: "workspace-subtitle",
						ContentFunc: func() string {
							if g := ctrl.ExpandedGroup.Get(); g != GroupNone {
								ms := int(ctrl.DraftHoldMs.Get() + 0.5)
								return fmt.Sprintf("按住%s满 %d 毫秒后触发长按动作。", GroupTitle(g), ms)
							}
							if ctrl.opts.ConflictStatus.Detected {
								return "检测到已有同类输入工具运行，已自动保持仅预览模式。"
							}
							if ctrl.SideStatus.Get().LiveTapActive {
								return "已接管鼠标侧键，修改并保存后将立即生效。"
							}
							if ctrl.SideConfig.Get().LiveCapture {
								return "需要开启辅助功能权限后才能接管侧键。"
							}
							return "仅预览时，Tuck 不会改变鼠标操作。"
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Hint}
						},
					},
					core.Show{
						When: func() bool {
							return ctrl.SideConfig.Get().LiveCapture && ctrl.Accessibility.Get() != core.PermissionGranted
						},
						Then: func(*core.Scope) core.Node {
							return core.View{
								TestID:  "link-open-accessibility",
								OnPress: func(core.PressEvent) { ctrl.StartAccessibilityGuide() },
								Children: []core.Node{
									core.Text{
										Content: "打开辅助功能设置",
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Blue}
										},
									},
								},
							}
						},
					},
				),
			),

			// Table column headers (39pt)
			hstackDyn(
				func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Height:      core.Pt(38),
						Padding:     core.Symmetric(0, 16),
						AlignItems:  core.AlignCenter,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Line,
					}
				},
				core.Text{
					Content: "按键",
					StyleFunc: func() core.Style {
						return core.Style{Width: core.Pt(155), FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Hint}
					},
				},
				core.Text{
					Content: "轻点",
					StyleFunc: func() core.Style {
						return core.Style{Width: core.Pt(148), FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Hint}
					},
				},
				core.Text{
					Content: "长按",
					StyleFunc: func() core.Style {
						return core.Style{FlexGrow: 1, FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Hint}
					},
				},
			),

			// 3 gesture group rows with inline expandable spatial drawer
			renderGestureRow(cx, ctrl, GroupUp),
			renderGestureRow(cx, ctrl, GroupDown),
			renderGestureRow(cx, ctrl, GroupChord),

			// Middle button locked row + Trial bar (hidden while editing a group to preserve spatial focus)
			core.Show{
				When: func() bool { return ctrl.ExpandedGroup.Get() == GroupNone },
				Then: func(*core.Scope) core.Node {
					return vstack(
						core.Style{Width: core.Pct(100)},
						renderMiddleLockedRow(ctrl),
						renderTrialBar(cx, ctrl),
					)
				},
			},
		},
	}
}

func renderGestureRow(cx *core.Scope, ctrl *Controller, g GroupID) core.Node {
	upLit := g == GroupUp || g == GroupChord
	downLit := g == GroupDown || g == GroupChord
	mask := GroupMask(g)

	getSlotExprs := func() (string, string) {
		sc := ctrl.SideConfig.Get()
		switch g {
		case GroupUp:
			return sc.Slots.UpTap, sc.Slots.UpHold
		case GroupDown:
			return sc.Slots.DownTap, sc.Slots.DownHold
		default:
			return sc.Slots.ChordTap, sc.Slots.ChordHold
		}
	}

	accentColor := func(p Palette) core.Color {
		if g == GroupDown {
			return p.Purple
		}
		return p.Blue
	}

	return core.View{
		TestID: "gesture-group-" + string(g),
		StyleFunc: func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			expanded := ctrl.ExpandedGroup.Get() == g
			if expanded {
				return core.Style{
					Direction:    core.Column,
					Background:   p.TintBg,
					CornerRadius: 14,
					BorderWidth:  1,
					BorderColor:  p.Ring,
					Margin:       core.Edges{Top: 6, Bottom: 6},
				}
			}
			return core.Style{
				Direction:   core.Column,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: p.Line,
			}
		},
		Children: []core.Node{
			// Summary row (74pt)
			core.View{
				TestID: "gesture-row-" + string(g),
				Style: core.Style{
					Direction:  core.Row,
					Height:     core.Pt(74),
					Padding:    core.Symmetric(0, 16),
					AlignItems: core.AlignCenter,
				},
				OnMouseEnter: func(core.MouseEvent) { ctrl.HoverMask.Set(mask) },
				OnMouseLeave: func(core.MouseEvent) {
					if ctrl.HoverMask.Get() == mask {
						ctrl.HoverMask.Set(0)
					}
				},
				OnPress: func(core.PressEvent) { ctrl.ToggleExpandGroup(g) },
				Children: []core.Node{
					// Col 1: dual-pill icon + group title (155pt)
					hstack(
						core.Style{Width: core.Pt(155), Gap: 13, AlignItems: core.AlignCenter},
						sideButtonsGlyph(ctrl, upLit, downLit),
						core.Text{
							Content: GroupTitle(g),
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								col := p.Text
								if ctrl.ExpandedGroup.Get() == g {
									col = accentColor(p)
								}
								return core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: col}
							},
						},
					),
					// Col 2: Tap action keycap + label (148pt)
					core.View{
						Style: core.Style{Direction: core.Row, Width: core.Pt(148), Gap: 10, AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.Show{
								When: func() bool { return true },
								Then: func(*core.Scope) core.Node {
									return renderDynamicActionCell(ctrl, func() string {
										tap, _ := getSlotExprs()
										return tap
									}, func() bool { return ctrl.ExpandedGroup.Get() == g }, accentColor, "row-tap-"+string(g))
								},
							},
						},
					},
					// Col 3: Hold action keycap + label (flex)
					core.View{
						Style: core.Style{Direction: core.Row, FlexGrow: 1, Gap: 10, AlignItems: core.AlignCenter},
						Children: []core.Node{
							renderDynamicActionCell(ctrl, func() string {
								_, hold := getSlotExprs()
								return hold
							}, func() bool { return ctrl.ExpandedGroup.Get() == g }, accentColor, "row-hold-"+string(g)),
						},
					},
					// Col 4: Chevron indicator (20pt)
					core.View{
						Style: core.Style{Width: core.Pt(20), AlignItems: core.AlignEnd, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							core.Show{
								When: func() bool { return ctrl.ExpandedGroup.Get() == g },
								Then: func(*core.Scope) core.Node {
									return lucideIcon(lucide.ChevronDown(), 16, func() core.Color { return accentColor(paletteFor(ctrl.IsDark.Get())) })
								},
								Else: func(*core.Scope) core.Node {
									return lucideIcon(lucide.ChevronRight(), 16, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint })
								},
							},
						},
					},
				},
			},
			// Inline L2 editor drawer (renders only when this group is expanded)
			core.Show{
				When: func() bool { return ctrl.ExpandedGroup.Get() == g },
				Then: func(dcx *core.Scope) core.Node {
					return renderInlineEditorDrawer(dcx, ctrl, g)
				},
			},
		},
	}
}

func renderDynamicActionCell(ctrl *Controller, exprFn func() string, isExpanded func() bool, accent func(Palette) core.Color, testID string) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, Gap: 10, AlignItems: core.AlignCenter},
		Children: []core.Node{
			core.Show{
				When: func() bool { return DescribeSlotAction(exprFn()).IconKind == "return" },
				Then: func(*core.Scope) core.Node { return keycapBadge(ctrl, KeycapBadgeInfo{IconKind: "return"}) },
				Else: func(*core.Scope) core.Node {
					return core.Show{
						When: func() bool { return DescribeSlotAction(exprFn()).IconKind == "delete" },
						Then: func(*core.Scope) core.Node { return keycapBadge(ctrl, KeycapBadgeInfo{IconKind: "delete"}) },
						Else: func(*core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := paletteFor(ctrl.IsDark.Get())
									return core.Style{
										MinWidth:       core.Pt(36),
										Height:         core.Pt(26),
										Padding:        core.Symmetric(0, 8),
										CornerRadius:   7,
										Background:     p.KeyBg,
										Borders:        core.Edges{Top: 1, Right: 1, Bottom: 2, Left: 1},
										BorderColor:    p.Edge,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
								},
								Children: []core.Node{
									core.Text{
										TestID: testID + "-cap",
										ContentFunc: func() string {
											return DescribeSlotAction(exprFn()).CapText
										},
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Mid}
										},
									},
								},
							}
						},
					}
				},
			},
			core.Show{
				When: func() bool { return DescribeSlotAction(exprFn()).Label != "" },
				Then: func(*core.Scope) core.Node {
					return core.Text{
						TestID: testID,
						ContentFunc: func() string {
							return DescribeSlotAction(exprFn()).Label
						},
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							col := p.Text
							if isExpanded() {
								col = accent(p)
							}
							return core.Style{FontSize: 14, Color: col}
						},
					}
				},
			},
		},
	}
}

func renderInlineEditorDrawer(_ *core.Scope, ctrl *Controller, g GroupID) core.Node {
	presets := HoldPresetsFor(g)

	tapKindOpts := []ui.Option[config.SlotKind]{
		{Value: config.SlotKindKey, Label: "单键或组合键"},
		{Value: config.SlotKindPassthrough, Label: "不发送按键"},
	}
	holdKindOpts := []ui.Option[config.SlotKind]{
		{Value: config.SlotKindKey, Label: "单键或组合键"},
		{Value: config.SlotKindHold, Label: "按住修饰键"},
		{Value: config.SlotKindRepeat, Label: "连续按键"},
		{Value: config.SlotKindPassthrough, Label: "不发送按键"},
	}

	presetBtn := func(label string, ms int, idSuffix string) core.Node {
		return core.View{
			TestID: "preset-" + idSuffix,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				cur := int(ctrl.DraftHoldMs.Get() + 0.5)
				active := cur == ms
				s := core.Style{
					FlexGrow:       1,
					FlexBasis:      core.Pt(0),
					Height:         core.Pt(26),
					CornerRadius:   6,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
				if active {
					s.Background = p.TabSelBg
				}
				return s
			},
			OnPress: func(core.PressEvent) {
				ctrl.DraftHoldMs.Set(float64(ms))
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						cur := int(ctrl.DraftHoldMs.Get() + 0.5)
						col := p.Hint
						w := core.FontWeightMedium
						if cur == ms {
							col = p.Text
							w = core.FontWeightSemibold
						}
						return core.Style{FontSize: 13, FontWeight: w, Color: col}
					},
				},
			},
		}
	}

	fieldLabel := func(text string) core.Node {
		return core.Text{
			Content: text,
			StyleFunc: func() core.Style {
				return core.Style{Width: core.Pt(66), FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Mid}
			},
		}
	}

	return vstackDyn(
		func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			return core.Style{
				Margin:      core.Symmetric(0, 17),
				Padding:     core.Edges{Top: 13, Bottom: 15},
				Borders:     core.Edges{Top: 1},
				BorderColor: p.Line,
				Gap:         10,
			}
		},
		// Row 1: Tap binding
		hstack(
			core.Style{Gap: 10, AlignItems: core.AlignCenter},
			fieldLabel("轻点"),
			ui.Select[config.SlotKind]{
				TestID:     "drawer-tap-kind",
				Options:    tapKindOpts,
				Value:      ctrl.DraftTapKind.Get,
				OnChange:   ctrl.DraftTapKind.Set,
				Style:      core.Style{Width: core.Pt(156), FlexShrink: core.Shrink(0), AlignSelf: core.AlignCenter},
				PopupStyle: core.Style{Width: core.Pt(164)},
			},
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				Children: []core.Node{
					ui.Input{
						TestID:      "drawer-tap-key",
						Placeholder: "return / delete / f1 / cmd+c",
						Value:       ctrl.DraftTapKey.Get,
						OnChange:    ctrl.DraftTapKey.Set,
						Style:       core.Style{Width: core.Pct(100)},
						Disabled: func() bool {
							return ctrl.DraftTapKind.Get() == config.SlotKindPassthrough
						},
					},
				},
			},
		),
		// Row 2: Hold binding
		hstack(
			core.Style{Gap: 10, AlignItems: core.AlignCenter},
			fieldLabel("长按"),
			ui.Select[config.SlotKind]{
				TestID:     "drawer-hold-kind",
				Options:    holdKindOpts,
				Value:      ctrl.DraftHoldKind.Get,
				OnChange:   ctrl.DraftHoldKind.Set,
				Style:      core.Style{Width: core.Pt(156), FlexShrink: core.Shrink(0), AlignSelf: core.AlignCenter},
				PopupStyle: core.Style{Width: core.Pt(164)},
			},
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				Children: []core.Node{
					ui.Input{
						TestID:      "drawer-hold-key",
						Placeholder: "fn / delete / escape / shift",
						Value:       ctrl.DraftHoldKey.Get,
						OnChange:    ctrl.DraftHoldKey.Set,
						Style:       core.Style{Width: core.Pct(100)},
						Disabled: func() bool {
							return ctrl.DraftHoldKind.Get() == config.SlotKindPassthrough
						},
					},
				},
			},
		),
		// Row 3: Hold tactile preset + ms fine-tune
		hstack(
			core.Style{Gap: 10, AlignItems: core.AlignCenter},
			fieldLabel("长按手感"),
			hstackDyn(
				func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						FlexGrow:     1,
						FlexShrink:   core.Shrink(1),
						MinWidth:     core.Pt(0),
						Padding:      core.All(3),
						CornerRadius: 8,
						Background:   p.WellBg,
						BorderWidth:  1,
						BorderColor:  p.Line,
						Gap:          2,
					}
				},
				presetBtn("轻快", presets.Fast, "fast"),
				presetBtn("标准", presets.Standard, "standard"),
				presetBtn("防误触", presets.Safe, "safe"),
			),
			ui.NumberInput{
				TestID:   "drawer-hold-ms",
				Value:    ctrl.DraftHoldMs.Get,
				OnChange: ctrl.DraftHoldMs.Set,
				Min:      float64(presets.Min),
				Max:      float64(presets.Max),
				Step:     5,
				Format:   func(v float64) string { return fmt.Sprintf("%.0f ms", v) },
				Style:    core.Style{Width: core.Pt(108), FlexShrink: core.Shrink(0)},
			},
		),
		// Optional Row 4: Repeat interval (only shown when hold kind == repeat)
		core.Show{
			When: func() bool { return ctrl.DraftHoldKind.Get() == config.SlotKindRepeat },
			Then: func(*core.Scope) core.Node {
				return hstack(
					core.Style{Gap: 10, AlignItems: core.AlignCenter},
					fieldLabel("连发间隔"),
					ui.NumberInput{
						TestID:   "drawer-repeat-ms",
						Value:    ctrl.DraftRepeatMs.Get,
						OnChange: ctrl.DraftRepeatMs.Set,
						Min:      20,
						Max:      500,
						Step:     5,
						Format:   func(v float64) string { return fmt.Sprintf("%.0f ms", v) },
						Style:    core.Style{Width: core.Pt(112), FlexShrink: core.Shrink(0)},
					},
					core.Text{
						ContentFunc: func() string {
							ms := ctrl.DraftRepeatMs.Get()
							if ms < 20 {
								ms = 20
							}
							return fmt.Sprintf("约 %.0f 次 / 秒", 1000.0/ms)
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
						},
					},
				)
			},
		},
		// Footer actions: Restore default | Cancel | Save
		hstack(
			core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Margin: core.Edges{Top: 6}},
			core.View{
				TestID: "btn-reset-group",
				Style:  core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter, Padding: core.Symmetric(4, 2)},
				OnPress: func(core.PressEvent) {
					ctrl.ResetCurrentGroupDraft()
				},
				Children: []core.Node{
					lucideIcon(lucide.RotateCcw(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{
						Content: "恢复本组默认",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Mid}
						},
					},
				},
			},
			hstack(
				core.Style{Gap: 14, AlignItems: core.AlignCenter},
				core.View{
					TestID:  "btn-cancel-edit",
					Style:   core.Style{Padding: core.Symmetric(6, 6)},
					OnPress: func(core.PressEvent) { ctrl.CancelEdit() },
					Children: []core.Node{
						core.Text{
							Content: "取消",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Mid}
							},
						},
					},
				},
				core.View{
					TestID: "btn-save-group",
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Height:         core.Pt(31),
							Padding:        core.Symmetric(0, 18),
							CornerRadius:   8,
							Background:     p.SaveBg,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					OnPress: func(core.PressEvent) { ctrl.SaveCurrentGroupDraft() },
					Children: []core.Node{
						core.Text{
							Content: "保存",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).SaveText}
							},
						},
					},
				},
			),
		),
	)
}

func renderMiddleLockedRow(ctrl *Controller) core.Node {
	return hstack(
		core.Style{Height: core.Pt(62), Padding: core.Symmetric(0, 16), AlignItems: core.AlignCenter},
		hstack(
			core.Style{Width: core.Pt(155), Gap: 13, AlignItems: core.AlignCenter},
			core.View{
				Style: core.Style{Width: core.Pt(22), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				Children: []core.Node{
					lucideIcon(lucide.Mouse(), 17, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
				},
			},
			core.Text{
				Content: "滚轮中键",
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 14, Color: paletteFor(ctrl.IsDark.Get()).Mid}
				},
			},
		),
		core.Text{
			TestID:  "middle-locked-text",
			Content: "保留系统默认操作",
			StyleFunc: func() core.Style {
				return core.Style{FlexGrow: 1, FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Hint}
			},
		},
		core.View{
			Style: core.Style{Width: core.Pt(20), AlignItems: core.AlignEnd, JustifyContent: core.JustifyCenter},
			Children: []core.Node{
				lucideIcon(lucide.LockKeyhole(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
			},
		},
	)
}

func renderTrialBar(_ *core.Scope, ctrl *Controller) core.Node {
	trialOpts := []ui.Option[string]{
		{Value: "up_tap", Label: "上侧键轻点"},
		{Value: "up_hold", Label: "上侧键长按"},
		{Value: "down_tap", Label: "下侧键轻点"},
		{Value: "down_hold", Label: "下侧键长按"},
		{Value: "chord_tap", Label: "双键同点"},
		{Value: "chord_hold", Label: "双键同按"},
		{Value: "middle_click", Label: "滚轮中键"},
	}

	return hstackDyn(
		func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			return core.Style{
				Margin:         core.Edges{Top: 26},
				Height:         core.Pt(83),
				Padding:        core.Symmetric(0, 18),
				CornerRadius:   14,
				Background:     p.TintBg,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Gap:            13,
			}
		},
		hstack(
			core.Style{Gap: 13, AlignItems: core.AlignCenter, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
			lucideIcon(lucide.CirclePlay(), 24, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Blue }),
			vstack(
				core.Style{Gap: 3, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				core.Text{
					Content: "试按手势",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
					},
				},
				core.Text{
					TestID:      "sim-output",
					ContentFunc: ctrl.SimResultText.Get,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Hint}
					},
				},
			),
		),
		ui.Select[string]{
			TestID:      "trial-gesture-select",
			Placeholder: "选择手势",
			Options:     trialOpts,
			Value:       ctrl.SimScenario.Get,
			OnChange: func(sc string) {
				ctrl.RunSimulation(sc)
			},
			Style:      core.Style{Width: core.Pt(140), FlexShrink: core.Shrink(0), AlignSelf: core.AlignCenter},
			PopupStyle: core.Style{Width: core.Pt(156)},
		},
	)
}

func renderToolboxPopover(_ *core.Scope, ctrl *Controller) core.Node {
	return core.Show{
		When: ctrl.ShowToolbox.Get,
		Then: func(*core.Scope) core.Node {
			return core.View{
				TestID: "toolbox-popover",
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Position:     core.Absolute,
						Top:          core.Pt(52),
						Right:        core.Pt(96),
						Width:        core.Pt(236),
						Padding:      core.All(12),
						CornerRadius: 12,
						Background:   p.BarBg,
						BorderWidth:  1,
						BorderColor:  p.Edge,
						Direction:    core.Column,
						Gap:          10,
					}
				},
				Children: []core.Node{
					core.Text{
						Content: "已安装工具",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Hint}
						},
					},
					hstack(
						core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						core.View{
							TestID:  "toolbox-item-side-chord",
							Style:   core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter},
							OnPress: func(core.PressEvent) { ctrl.SetActiveTab(TabSideChord) },
							Children: []core.Node{
								sideButtonsGlyph(ctrl, true, true),
								core.Text{
									Content: "鼠标侧键",
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
									},
								},
							},
						},
						ui.Switch{
							TestID:   "toolbox-switch-side",
							Checked:  func() bool { return ctrl.SideConfig.Get().Enabled },
							OnChange: ctrl.ToggleSideChordEnabled,
							Label:    "启用鼠标侧键",
						},
					),
					core.View{
						TestID:  "toolbox-item-mouse-dpi",
						Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(2, 0)},
						OnPress: func(core.PressEvent) { ctrl.SetActiveTab(TabMouseDPI) },
						Children: []core.Node{
							hstack(
								core.Style{Gap: 8, AlignItems: core.AlignCenter},
								core.View{
									Style: core.Style{Width: core.Pt(22), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
									Children: []core.Node{
										lucideIcon(lucide.Gauge(), 16, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Blue }),
									},
								},
								core.Text{
									Content: "鼠标 DPI",
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
									},
								},
							),
							core.Text{
								ContentFunc: func() string {
									if d, ok := ctrl.SelectedDPIDevice(); ok && d.HIDPPSupported && d.CurrentDPI > 0 {
										return fmt.Sprintf("%d DPI", d.CurrentDPI)
									}
									return "HID++ 2.0"
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Blue}
								},
							},
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{Height: core.Pt(1), Background: paletteFor(ctrl.IsDark.Get()).Line}
						},
					},
					hstack(
						core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						core.Text{
							Content: "扩展工具（TSX）",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
							},
						},
						ui.Badge{Text: "即将支持", Variant: ui.BadgeNeutral},
					),
				},
			}
		},
	}
}

// renderAdvancedSettingsSheet houses L3 diagnostics (Accessibility guide,
// appearance choice, read-only HID refresh, config file reveal/reload, activity log).
func renderAdvancedSettingsSheet(_ *core.Scope, ctrl *Controller) core.Node {
	appearanceBtn := func(label string, a core.Appearance, id string) core.Node {
		return core.View{
			TestID: "appearance-" + id,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.Appearance.Get() == a
				s := core.Style{
					FlexGrow:       1,
					FlexBasis:      core.Pt(0),
					Height:         core.Pt(28),
					CornerRadius:   7,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
				if active {
					s.Background = p.TabSelBg
				}
				return s
			},
			OnPress: func(core.PressEvent) { ctrl.SetAppearance(a) },
			Children: []core.Node{
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						col := p.Hint
						if ctrl.Appearance.Get() == a {
							col = p.Text
						}
						return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: col}
					},
				},
			},
		}
	}

	return core.Show{
		When: ctrl.ShowSettings.Get,
		Then: func(*core.Scope) core.Node {
			return core.View{
				TestID: "advanced-settings-sheet",
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Position:     core.Absolute,
						Top:          core.Pt(52),
						Right:        core.Pt(20),
						Width:        core.Pt(360),
						Padding:      core.All(16),
						CornerRadius: 14,
						Background:   p.BarBg,
						BorderWidth:  1,
						BorderColor:  p.Edge,
						Direction:    core.Column,
						Gap:          12,
					}
				},
				Children: []core.Node{
					hstack(
						core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						core.Text{
							Content: "设置与诊断",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
							},
						},
						core.View{
							TestID:  "btn-close-advanced",
							OnPress: func(core.PressEvent) { ctrl.ShowSettings.Set(false) },
							Children: []core.Node{
								core.Text{
									Content: "完成",
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Blue}
									},
								},
							},
						},
					),
					// Appearance selector
					vstack(
						core.Style{Gap: 6},
						core.Text{
							Content: "外观",
							StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Mid} },
						},
						hstackDyn(
							func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								return core.Style{Padding: core.All(3), CornerRadius: 9, Background: p.WellBg, BorderWidth: 1, BorderColor: p.Line, Gap: 2}
							},
							appearanceBtn("跟随系统", core.AppearanceSystem, "system"),
							appearanceBtn("浅色", core.AppearanceLight, "light"),
							appearanceBtn("深色", core.AppearanceDark, "dark"),
						),
					),
					// Accessibility permission guide
					hstack(
						core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						vstack(
							core.Style{Gap: 2},
							core.Text{
								Content: "辅助功能权限",
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
								},
							},
							core.Text{
								ContentFunc: func() string {
									if ctrl.Accessibility.Get() == core.PermissionGranted {
										return "已授权，可随时接管侧键"
									}
									return "尚未授权，仅支持预览模式"
								},
								StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
							},
						),
						ui.Button{
							TestID:  "btn-guide-accessibility",
							Text:    "打开辅助功能设置",
							Variant: ui.ButtonSecondary,
							OnPress: ctrl.StartAccessibilityGuide,
						},
					),
					// Config & device probe actions
					hstack(
						core.Style{Gap: 8},
						ui.Button{TestID: "btn-probe-devices", Text: "刷新外设探测", Variant: ui.ButtonSecondary, OnPress: ctrl.ProbeDevices},
						ui.Button{TestID: "btn-reload-config", Text: "重载配置", Variant: ui.ButtonSecondary, OnPress: ctrl.ReloadConfigFromDisk},
						ui.Button{TestID: "btn-reveal-config", Text: "定位配置", Variant: ui.ButtonOutline, OnPress: ctrl.RevealConfigInFinder},
					),
					// Diagnostics summary (HID read-only + frontmost + recent log)
					vstackDyn(
						func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{Padding: core.All(10), CornerRadius: 10, Background: p.WellBg, Gap: 6}
						},
						core.Text{
							ContentFunc: func() string {
								if d, ok := ctrl.SelectedDPIDevice(); ok && d.HIDPPSupported {
									return fmt.Sprintf("外设：%s（%s · VID %s / PID %s · 当前 %d DPI）",
										d.Product, d.Transport, d.VendorIDHex, d.ProductIDHex, d.CurrentDPI)
								}
								if d, ok := ctrl.PrimaryDevice(); ok {
									return fmt.Sprintf("外设：%s（%s · VID %s / PID %s · 侧键探测只读）",
										d.Product, d.Transport, d.VendorIDHex, d.ProductIDHex)
								}
								return "外设：未检测到外部鼠标"
							},
							StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Mid} },
						},
						core.Text{
							ContentFunc: ctrl.ConfigReloadNote.Get,
							StyleFunc:   func() core.Style { return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
						},
						core.Text{
							TestID: "activity-log-text",
							ContentFunc: func() string {
								lines := ctrl.ActivityLog.Get()
								if len(lines) == 0 {
									return "活动记录：暂无"
								}
								return strings.Join(lines[:min(len(lines), 4)], "\n")
							},
							StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
						},
					),
				},
			}
		},
	}
}
