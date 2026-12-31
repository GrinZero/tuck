package uiapp

import (
	"fmt"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/pocketlake/tuck/assets"
	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugins/keepawake"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
	"github.com/pocketlake/tuck/internal/whale3d"
)

var (
	cachedMemMB   atomic.Int64
	cachedMemAtNs atomic.Int64
)

// approxResidentMB reads Go heap bytes via lock-free runtime/metrics (zero STW pause)
// cached for 1s so reactive UI renders never stall the app main thread.
func approxResidentMB() int {
	now := time.Now().UnixNano()
	if last := cachedMemAtNs.Load(); last != 0 && now-last < int64(time.Second) {
		if mb := cachedMemMB.Load(); mb > 0 {
			return int(mb)
		}
	}
	var samples [1]metrics.Sample
	samples[0].Name = "/memory/classes/heap/objects:bytes"
	metrics.Read(samples[:])
	var heapBytes uint64
	if samples[0].Value.Kind() == metrics.KindUint64 {
		heapBytes = samples[0].Value.Uint64()
	}
	mb := max(18, int(heapBytes/(1024*1024))+18)
	cachedMemMB.Store(int64(mb))
	cachedMemAtNs.Store(now)
	return mb
}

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
	maxPx := max(32, int(size*2))
	return core.Image{
		TestID:     testID,
		Source:     core.ImageSource{Data: assets.AppIconUI},
		MaxPixels:  maxPx,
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

// sideButtonsGlyph renders the signature stacked dual-pill icon (20x12 each, 3pt gap).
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
							Width:  core.Pt(11),
							Height: core.Pt(11),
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
					Width:          core.Pt(18),
					Height:         core.Pt(11),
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
		core.Style{Width: core.Pt(20), AlignItems: core.AlignCenter, Gap: 2},
		pill(upActive, true),
		pill(downActive, false),
	)
}

func keycapText(ctrl *Controller, capStr string) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			return core.Style{
				MinWidth:       core.Pt(28),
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
				Content: capStr,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   12,
						FontWeight: core.FontWeightSemibold,
						FontFamily: "SF Mono, Menlo, monospace",
						Color:      paletteFor(ctrl.IsDark.Get()).Mid,
					}
				},
			},
		},
	}
}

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
								col = p.AccentCyan
							} else {
								col = p.AccentMint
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

// =========================================================================
// Main Window Shell: 1040 × 660 pt (54pt TopBar | 88pt Rail + 324pt 3D Stage + 628pt Workspace)
// =========================================================================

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
				renderLeftPluginRail(cx, ctrl),
				renderMiddleWhaleStage(cx, ctrl),
				renderRightWorkspace(cx, ctrl),
			),
			renderPluginHubModal(cx, ctrl),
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
	topPillState := func() (string, core.Color) {
		p := paletteFor(ctrl.IsDark.Get())
		switch ctrl.ActivePage.Get() {
		case PageMenuBar:
			st := ctrl.MenuBarStatus.Get()
			if st.ReadOnlyConflict {
				return "外部管理器冲突 · 只读保护", p.AccentCoral
			}
			if st.Health == menubar.HealthBridgeError {
				return "原生桥加载失败", p.AccentCoral
			}
			if st.Health == menubar.HealthNoPermission {
				return "等待辅助功能授权", p.AccentAmber
			}
			if st.Health == menubar.HealthEntryOffScreen {
				return "顶栏入口离屏", p.AccentAmber
			}
			if st.Enabled && (st.Collapsed || st.ExpandMode == "tuck_bar") {
				return fmt.Sprintf("顶栏已收纳 %d 项", ctrl.MenuBarHiddenCount()+ctrl.MenuBarAlwaysHiddenCount()), p.AccentMint
			}
			return fmt.Sprintf("顶栏全部展开 · %d 项", ctrl.MenuBarVisibleCount()+ctrl.MenuBarHiddenCount()), p.AccentMint
		case PageCapture:
			cnt := ctrl.CaptureStatus.Get().VisiblePinCount()
			if cnt > 0 {
				return fmt.Sprintf("%d 张贴图置顶中", cnt), p.AccentCyan
			}
			return "截图与贴图已就绪", p.AccentCyan
		case PageKeepAwake:
			st := ctrl.KeepAwakeStatus.Get()
			if st.Active {
				return "保持清醒 " + keepawake.FormatShortCountdown(st), p.AccentAmber
			}
			return "防休眠待机中", p.Hint
		case PageSideChord:
			devName := "鼠标侧键"
			if d, ok := ctrl.PrimaryDevice(); ok {
				devName = d.Product
			}
			if ctrl.SideStatus.Get().LiveTapActive {
				return devName + " · 已接管", p.AccentMint
			}
			return devName + " · 仅预览", p.AccentLavender
		case PageStore:
			if item, ok := ctrl.StoreStageFocusListing(); ok {
				return "插件商店 · " + item.Name, storeAccentColor(p, item.AccentKey)
			}
			return fmt.Sprintf("插件商店 · 已装 %d / %d", ctrl.StoreInstalledCount(), ctrl.StoreCatalogCount()), p.AccentCyan
		default:
			return fmt.Sprintf("%d 个原生插件 · 运行中 %d", ctrl.CorePluginCount(), ctrl.RunningPluginCount()), p.AccentMint
		}
	}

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
				Height:      core.Pt(54),
				Width:       core.Pct(100),
				Padding:     core.Edges{Left: leftPad, Right: 20},
				AlignItems:  core.AlignCenter,
				Background:  p.BarBg,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: p.Line,
			}
		},
		Children: []core.Node{
			// 1pt divider after traffic lights
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Width:      core.Pt(1),
						Height:     core.Pt(18),
						Background: paletteFor(ctrl.IsDark.Get()).Line,
						Margin:     core.Edges{Right: 16},
					}
				},
			},
			// Brand icon (28pt) + wordmark (17pt Bold)
			hstack(
				core.Style{Gap: 9, AlignItems: core.AlignCenter},
				brandIconNode(28, "topbar-brand-icon"),
				core.Text{
					TestID:  "brand-title",
					Content: brand.AppName,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 17, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
					},
				},
			),
			// Flexible window drag spacer
			core.View{
				Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
				Style:   core.Style{FlexGrow: 1, Height: core.Pct(100)},
			},
			// Mouse sub-tab switcher shown cleanly when inside Side-Buttons / Mouse DPI
			core.Show{
				When: func() bool {
					pg := ctrl.ActivePage.Get()
					return pg == PageSideChord || pg == PageMouseDPI
				},
				Then: func(*core.Scope) core.Node {
					return renderWorkspaceTabSwitcher(ctrl)
				},
			},
			// Flexible right drag spacer
			core.View{
				Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
				Style:   core.Style{FlexGrow: 1, Height: core.Pct(100)},
			},
			// Right status pill + divider + Sun/Moon + Settings gear
			hstack(
				core.Style{Gap: 12, AlignItems: core.AlignCenter},
				hstackDyn(
					func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Height:       core.Pt(30),
							Padding:      core.Symmetric(0, 13),
							CornerRadius: 15,
							Background:   p.WellBg,
							BorderWidth:  1,
							BorderColor:  p.Line,
							Gap:          8,
							AlignItems:   core.AlignCenter,
						}
					},
					core.View{
						StyleFunc: func() core.Style {
							_, col := topPillState()
							return core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: col}
						},
					},
					core.Text{
						TestID: "topbar-status-pill",
						ContentFunc: func() string {
							txt, _ := topPillState()
							return txt
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Mid}
						},
					},
				),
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
					OnPress: func(core.PressEvent) { ctrl.ToggleAppearance() },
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
							ctrl.ShowPluginHub.Set(false)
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

// renderLeftPluginRail renders the 88pt scrollable plugin rail + fixed bottom "+ 插件" button.
// QA Fix #3: unified rail status dot semantics across all 4 plugins.
func renderLeftPluginRail(_ *core.Scope, ctrl *Controller) core.Node {
	railAccent := func(p Palette, page PageID) core.Color {
		switch page {
		case PageMenuBar:
			return p.AccentMint
		case PageCapture:
			return p.AccentCyan
		case PageKeepAwake:
			return p.AccentAmber
		case PageSideChord:
			return p.AccentLavender
		default:
			return p.AccentCyan
		}
	}

	railItem := func(page PageID, label string, showDot bool, iconBuilder func(selected bool) core.Node) core.Node {
		return core.View{
			TestID: "rail-" + string(page),
			Style: core.Style{
				Width:          core.Pct(100),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Position:       core.Relative,
			},
			OnPress: func(core.PressEvent) { ctrl.Navigate(page) },
			Children: []core.Node{
				// Left edge 3pt semantic accent bar when selected
				core.View{
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						sel := ctrl.ActivePage.Get() == page
						var col core.Color
						if sel {
							col = railAccent(p, page)
						}
						return core.Style{
							Position:     core.Absolute,
							Left:         core.Pt(0),
							Top:          core.Pt(13),
							Width:        core.Pt(3),
							Height:       core.Pt(32),
							CornerRadius: 2,
							Background:   col,
						}
					},
				},
				// 68x58 rounded tile
				core.View{
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						sel := ctrl.ActivePage.Get() == page
						s := core.Style{
							Width:          core.Pt(68),
							Height:         core.Pt(58),
							CornerRadius:   12,
							Direction:      core.Column,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Gap:            4,
						}
						if sel {
							s.Background = p.TabSelBg
							s.BorderWidth = 1
							s.BorderColor = p.Line
						}
						return s
					},
					Children: []core.Node{
						// 34x34 icon well + unified top-right 7pt status dot
						core.View{
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								sel := ctrl.ActivePage.Get() == page
								acc := railAccent(p, page)
								bg := p.WellBg
								var border core.Color
								bw := core.Points(0)
								if sel {
									bg = p.SoftFill(acc)
									border = p.SoftBorder(acc)
									bw = 1
								}
								return core.Style{
									Width:          core.Pt(34),
									Height:         core.Pt(34),
									CornerRadius:   9,
									Background:     bg,
									BorderWidth:    bw,
									BorderColor:    border,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Position:       core.Relative,
								}
							},
							Children: []core.Node{
								core.Show{
									When: func() bool { return ctrl.ActivePage.Get() == page },
									Then: func(*core.Scope) core.Node { return iconBuilder(true) },
									Else: func(*core.Scope) core.Node { return iconBuilder(false) },
								},
								core.Show{
									When: func() bool { return showDot },
									Then: func(*core.Scope) core.Node {
										return core.View{
											TestID: "rail-dot-" + string(page),
											StyleFunc: func() core.Style {
												p := paletteFor(ctrl.IsDark.Get())
												running := ctrl.IsPluginRunning(page)
												col := p.Hint.Faded(0.45)
												if running {
													col = railAccent(p, page)
												}
												return core.Style{
													Position:     core.Absolute,
													Top:          core.Pt(-2),
													Right:        core.Pt(-2),
													Width:        core.Pt(7),
													Height:       core.Pt(7),
													CornerRadius: 4,
													Background:   col,
													BorderWidth:  1,
													BorderColor:  p.RailBg,
												}
											},
										}
									},
								},
							},
						},
						core.Text{
							Content: label,
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								sel := ctrl.ActivePage.Get() == page
								col := p.Hint
								if sel {
									col = p.Text
								}
								return core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: col}
							},
						},
					},
				},
			},
		}
	}

	return vstackDyn(
		func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			return core.Style{
				Width:       core.Pt(88),
				Height:      core.Pct(100),
				Background:  p.RailBg,
				Borders:     core.Edges{Right: 1},
				BorderColor: p.Line,
				Padding:     core.Edges{Top: 12, Bottom: 12},
				AlignItems:  core.AlignCenter,
			}
		},
		// Scrollable top rail list
		ui.ScrollView{
			Style: core.Style{FlexGrow: 1, Width: core.Pct(100)},
			ContentStyle: core.Style{
				Direction:  core.Column,
				AlignItems: core.AlignCenter,
				Gap:        8,
			},
			Children: []core.Node{
				railItem(PageOverview, "总览", false, func(sel bool) core.Node {
					return lucideIcon(lucide.LayoutGrid(), 17, func() core.Color {
						p := paletteFor(ctrl.IsDark.Get())
						if sel {
							return p.AccentCyan
						}
						return p.Mid
					})
				}),
				// Hairline divider between Overview and tool plugins
				core.View{
					StyleFunc: func() core.Style {
						return core.Style{Width: core.Pt(42), Height: core.Pt(1), Background: paletteFor(ctrl.IsDark.Get()).Line, Margin: core.Symmetric(2, 0)}
					},
				},
				railItem(PageMenuBar, "顶栏", true, func(sel bool) core.Node {
					return lucideIcon(lucide.PanelTop(), 17, func() core.Color {
						p := paletteFor(ctrl.IsDark.Get())
						if sel {
							return p.AccentMint
						}
						return p.Mid
					})
				}),
				railItem(PageCapture, "截图", true, func(sel bool) core.Node {
					return lucideIcon(lucide.Scan(), 17, func() core.Color {
						p := paletteFor(ctrl.IsDark.Get())
						if sel {
							return p.AccentCyan
						}
						return p.Mid
					})
				}),
				railItem(PageKeepAwake, "防休眠", true, func(sel bool) core.Node {
					return lucideIcon(lucide.Coffee(), 17, func() core.Color {
						p := paletteFor(ctrl.IsDark.Get())
						if sel {
							return p.AccentAmber
						}
						return p.Mid
					})
				}),
				railItem(PageSideChord, "侧键", true, func(sel bool) core.Node {
					return sideButtonsGlyph(ctrl, true, true)
				}),
				// Dynamically mounted installed Plugin Store modules
				core.Dynamic(func(*core.Scope) core.Node {
					ids := ctrl.InstalledStoreIDs.Get()
					if len(ids) == 0 {
						return core.Group(nil)
					}
					nodes := make([]core.Node, 0, len(ids)+1)
					nodes = append(nodes, core.View{
						StyleFunc: func() core.Style {
							return core.Style{Width: core.Pt(36), Height: core.Pt(1), Background: paletteFor(ctrl.IsDark.Get()).Line, Margin: core.Symmetric(2, 0)}
						},
					})
					for _, pid := range ids {
						id := pid
						listing, ok := ctrl.StoreListingByID(id)
						if !ok {
							continue
						}
						nodes = append(nodes, core.View{
							TestID: "rail-store-" + listing.VisualKind,
							Style: core.Style{
								Width:          core.Pct(100),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Position:       core.Relative,
							},
							OnPress: func(core.PressEvent) { ctrl.OpenStorePluginConfig(id) },
							Children: []core.Node{
								core.View{
									StyleFunc: func() core.Style {
										p := paletteFor(ctrl.IsDark.Get())
										sel := ctrl.ActivePage.Get() == PageStore && ctrl.StoreSelectedID.Get() == id
										var col core.Color
										if sel {
											col = storeAccentColor(p, listing.AccentKey)
										}
										return core.Style{
											Position:     core.Absolute,
											Left:         core.Pt(0),
											Top:          core.Pt(13),
											Width:        core.Pt(3),
											Height:       core.Pt(32),
											CornerRadius: 2,
											Background:   col,
										}
									},
								},
								core.View{
									StyleFunc: func() core.Style {
										p := paletteFor(ctrl.IsDark.Get())
										sel := ctrl.ActivePage.Get() == PageStore && ctrl.StoreSelectedID.Get() == id
										s := core.Style{
											Width:          core.Pt(68),
											Height:         core.Pt(58),
											CornerRadius:   12,
											Direction:      core.Column,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											Gap:            4,
										}
										if sel {
											s.Background = p.TabSelBg
											s.BorderWidth = 1
											s.BorderColor = p.Line
										}
										return s
									},
									Children: []core.Node{
										core.View{
											StyleFunc: func() core.Style {
												p := paletteFor(ctrl.IsDark.Get())
												sel := ctrl.ActivePage.Get() == PageStore && ctrl.StoreSelectedID.Get() == id
												acc := storeAccentColor(p, listing.AccentKey)
												bg := p.WellBg
												var border core.Color
												bw := core.Points(0)
												if sel {
													bg = p.SoftFill(acc)
													border = p.SoftBorder(acc)
													bw = 1
												}
												return core.Style{
													Width:          core.Pt(34),
													Height:         core.Pt(34),
													CornerRadius:   9,
													Background:     bg,
													BorderWidth:    bw,
													BorderColor:    border,
													AlignItems:     core.AlignCenter,
													JustifyContent: core.JustifyCenter,
													Position:       core.Relative,
												}
											},
											Children: []core.Node{
												storePluginIcon(ctrl, listing.VisualKind, 17, func() core.Color {
													p := paletteFor(ctrl.IsDark.Get())
													if ctrl.ActivePage.Get() == PageStore && ctrl.StoreSelectedID.Get() == id {
														return storeAccentColor(p, listing.AccentKey)
													}
													return p.Mid
												}),
												core.View{
													StyleFunc: func() core.Style {
														p := paletteFor(ctrl.IsDark.Get())
														col := p.Hint.Faded(0.45)
														if ctrl.IsStorePluginEnabled(id) {
															col = storeAccentColor(p, listing.AccentKey)
														}
														return core.Style{
															Position:     core.Absolute,
															Top:          core.Pt(-2),
															Right:        core.Pt(-2),
															Width:        core.Pt(7),
															Height:       core.Pt(7),
															CornerRadius: 4,
															Background:   col,
															BorderWidth:  1,
															BorderColor:  p.RailBg,
														}
													},
												},
											},
										},
										core.Text{
											Content: listing.ShortLabel,
											StyleFunc: func() core.Style {
												p := paletteFor(ctrl.IsDark.Get())
												sel := ctrl.ActivePage.Get() == PageStore && ctrl.StoreSelectedID.Get() == id
												col := p.Hint
												if sel {
													col = p.Text
												}
												return core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: col}
											},
										},
									},
								},
							},
						})
					}
					return vstack(core.Style{Width: core.Pct(100), AlignItems: core.AlignCenter, Gap: 8}, nodes...)
				}),
			},
		},
		// Fixed bottom Plugin Store entry ("商店")
		core.View{
			TestID: "btn-open-plugin-hub",
			Label:  "打开插件商店",
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.ActivePage.Get() == PageStore && ctrl.StoreSelectedID.Get() == ""
				bg := p.SoftFill(p.AccentCyan)
				border := p.SoftBorder(p.AccentCyan)
				if active {
					bg = p.TabSelBg
					border = p.AccentCyan
				}
				return core.Style{
					Width:          core.Pt(66),
					Height:         core.Pt(54),
					CornerRadius:   13,
					Background:     bg,
					BorderWidth:    1,
					BorderColor:    border,
					Direction:      core.Column,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Gap:            4,
					Margin:         core.Edges{Top: 8},
				}
			},
			OnPress: func(core.PressEvent) {
				if ctrl.ActivePage.Get() == PageStore && ctrl.StoreSelectedID.Get() == "" {
					ctrl.ClosePluginStore()
				} else {
					ctrl.OpenPluginStore()
				}
			},
			Children: []core.Node{
				lucideIcon(lucide.Sparkles(), 16, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentCyan }),
				core.Text{
					Content: "商店",
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						col := p.Text
						if ctrl.ActivePage.Get() == PageStore && ctrl.StoreSelectedID.Get() == "" {
							col = p.AccentCyan
						}
						return core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: col}
					},
				},
			},
		},
	)
}

// renderMiddleWhaleStage renders the 324pt continuous 3D Tuck Whale stage switching 5 prop sets in-place.
func renderMiddleWhaleStage(cx *core.Scope, ctrl *Controller) core.Node {
	stageHeader := func() (title, subtitle string, dotColor core.Color) {
		p := paletteFor(ctrl.IsDark.Get())
		switch ctrl.ActivePage.Get() {
		case PageMenuBar:
			st := ctrl.MenuBarStatus.Get()
			if st.ReadOnlyConflict {
				return "顶栏收纳", "外部管理器冲突 · 只读保护中", p.AccentCoral
			}
			if st.Enabled && (st.Collapsed || st.ExpandMode == "tuck_bar") {
				ah := ctrl.MenuBarAlwaysHiddenCount()
				if ah > 0 {
					return "顶栏收纳", fmt.Sprintf("已隐藏 %d 项 · 深藏 %d 项", ctrl.MenuBarHiddenCount(), ah), p.AccentMint
				}
				return "顶栏收纳", fmt.Sprintf("已隐藏 %d 个顶栏图标", ctrl.MenuBarHiddenCount()), p.AccentMint
			}
			return "顶栏收纳", "全部顶栏图标已展开", p.AccentMint
		case PageCapture:
			cnt := ctrl.CaptureStatus.Get().VisiblePinCount()
			if cnt > 0 {
				return "截图与贴图", fmt.Sprintf("桌面置顶 %d 张贴图", cnt), p.AccentCyan
			}
			return "截图与贴图", "选区标注 · 桌面置顶", p.AccentCyan
		case PageKeepAwake:
			st := ctrl.KeepAwakeStatus.Get()
			if st.Active {
				return "防休眠", "清醒中 · 剩余 " + keepawake.FormatShortCountdown(st), p.AccentAmber
			}
			return "防休眠", "当前待机 · 跟随系统休眠", p.Hint
		case PageSideChord, PageMouseDPI:
			if ctrl.ActivePage.Get() == PageMouseDPI {
				prod, transport, liveDPI, ok := ctrl.StageDeviceDisplay()
				if ctrl.DPIPermissionDenied.Get() {
					if ok && prod != "" {
						return prod, "缺少输入监控权限", p.AccentAmber
					}
					return "鼠标 DPI", "缺少输入监控权限", p.AccentAmber
				}
				if ok && liveDPI > 0 {
					return prod, fmt.Sprintf("%s · %d DPI", transport, liveDPI), p.AccentMint
				}
				if ok {
					return prod, transport, p.AccentMint
				}
				return prod, transport, p.Hint
			}
			if d, ok := ctrl.PrimaryDevice(); ok {
				return d.Product, FriendlyTransport(d.Transport), p.AccentMint
			}
			return "鼠标侧键", "仍可预览与试按手势", p.Hint
		case PageStore:
			if item, ok := ctrl.StoreStageFocusListing(); ok {
				status := "可一键安装"
				if ctrl.IsStorePluginInstalled(item.ID) {
					if ctrl.IsStorePluginEnabled(item.ID) {
						status = "已启用 · 图形配置实时生效"
					} else {
						status = "已安装 · 随时可启用"
					}
				}
				return item.Name, status, storeAccentColor(p, item.AccentKey)
			}
			return "Tuck 插件商店", fmt.Sprintf("已装 %d / %d 模块 · 图形化直配", ctrl.StoreInstalledCount(), ctrl.StoreCatalogCount()), p.AccentCyan
		default:
			return "Tuck 底座", fmt.Sprintf("%d 个原生插件 · 无沙盒直连", ctrl.CorePluginCount()), p.AccentMint
		}
	}

	// QA Fix #5: Capture page stage footer uses complementary hotkey guide (no duplicate CTA).
	stageFooterText := func() string {
		switch ctrl.ActivePage.Get() {
		case PageMenuBar:
			if ctrl.MenuBarStatus.Get().ReadOnlyConflict {
				return "已撤回 Tuck 占位条，保护顶栏入口不被挤出"
			}
			return "拖动右侧真实图标即可排序或跨三分区迁移"
		case PageCapture:
			cc := ctrl.CaptureConfig.Get()
			return fmt.Sprintf("%s 框选标注 · %s 截屏直贴", formatHotkeyDisplay(cc.RegionHotkey), formatHotkeyDisplay(cc.PinHotkey))
		case PageKeepAwake:
			st := ctrl.KeepAwakeStatus.Get()
			if st.Active {
				if st.AssertionKind == "system_only" {
					return "允许熄屏 · 仅保持系统后台运行"
				}
				return "已阻止屏幕熄屏与系统休眠"
			}
			return "未持有 IOKit 电源断言"
		case PageMouseDPI:
			return "HID++ 2.0 直连读写硬件灵敏度"
		case PageSideChord:
			if g := ctrl.ExpandedGroup.Get(); g != GroupNone {
				return "正在编辑" + GroupTitle(g)
			}
			return "点选一枚侧键，查看它的动作"
		case PageStore:
			if item, ok := ctrl.StoreStageFocusListing(); ok {
				return item.Tagline
			}
			return "悬停卡片或点开插件，实时联动鲸鱼舞台"
		default:
			mb := approxResidentMB()
			return fmt.Sprintf("本地原生运行 · 内存约 %d MB", mb)
		}
	}

	keyHotspot := func(g GroupID, label string, leftPct core.Length, isUp bool) core.Node {
		bit := GroupMask(g)
		return core.View{
			TestID: "stage-key-" + string(g),
			Label:  label,
			Style: core.Style{
				Position:       core.Absolute,
				Left:           leftPct,
				Top:            core.Pct(57.5),
				Width:          core.Pct(34.0),
				Height:         core.Pct(25.0),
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
					core.Style{Gap: 4, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
					core.Show{
						When: func() bool { return (ctrl.Active3DMask() & bit) != 0 },
						Then: func(*core.Scope) core.Node {
							return lucideIcon(lucide.Check(), 13, func() core.Color {
								p := paletteFor(ctrl.IsDark.Get())
								if isUp {
									return p.AccentCyan
								}
								return p.AccentLavender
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
									col = p.AccentCyan
								} else {
									col = p.AccentLavender
								}
							}
							return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: col}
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
				Width:       core.Pt(324),
				Height:      core.Pct(100),
				Background:  p.StageFallbackBg,
				Borders:     core.Edges{Right: 1},
				BorderColor: p.Line,
				Overflow:    core.Hidden,
			}
		},
		Children: []core.Node{
			whale3d.StageView(cx, whale3d.StageProps{
				TestID: "whale-3d-stage",
				IsDark: ctrl.IsDark.Get,
				SceneMode: func() whale3d.SceneMode {
					return ctrl.ActivePage.Get().StageMode()
				},
				StoreAccentKey: ctrl.StoreStageAccentKey,
				KeepAwakeActive: func() bool {
					return ctrl.KeepAwakeStatus.Get().Active
				},
				HoverMask:    ctrl.HoverMask.Get,
				SelectedMask: ctrl.Active3DMask,
				Style:        core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Children: []core.Node{
					// Top title & live status dot (y=28)
					core.View{
						Style: core.Style{
							Position:   core.Absolute,
							Top:        core.Pt(28),
							Left:       core.Pt(0),
							Width:      core.Pct(100),
							Direction:  core.Column,
							AlignItems: core.AlignCenter,
							Gap:        6,
						},
						Children: []core.Node{
							core.Text{
								TestID: "stage-title",
								ContentFunc: func() string {
									t, _, _ := stageHeader()
									return t
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 20, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
								},
							},
							hstack(
								core.Style{Gap: 6, AlignItems: core.AlignCenter},
								core.View{
									StyleFunc: func() core.Style {
										_, _, col := stageHeader()
										return core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: col}
									},
								},
								core.Text{
									TestID: "stage-subtitle",
									ContentFunc: func() string {
										_, s, _ := stageHeader()
										return s
									},
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Mid}
									},
								},
							),
						},
					},
					// SideChord clickable 3D keycap hotspots (only active on PageSideChord)
					core.Show{
						When: func() bool { return ctrl.ActivePage.Get() == PageSideChord },
						Then: func(*core.Scope) core.Node {
							return core.View{
								Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Width: core.Pct(100), Height: core.Pct(100)},
								Children: []core.Node{
									keyHotspot(GroupUp, "上侧键", core.Pct(15.0), true),
									keyHotspot(GroupDown, "下侧键", core.Pct(51.0), false),
								},
							}
						},
					},
					// Bottom guide caption (bottom=26)
					core.View{
						Style: core.Style{
							Position:       core.Absolute,
							Bottom:         core.Pt(26),
							Left:           core.Pt(12),
							Right:          core.Pt(12),
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Gap:            6,
						},
						Children: []core.Node{
							core.Show{
								When: func() bool { return ctrl.ActivePage.Get() == PageKeepAwake },
								Then: func(*core.Scope) core.Node {
									return lucideIcon(lucide.Shield(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid })
								},
								Else: func(*core.Scope) core.Node {
									return core.Show{
										When: func() bool { return ctrl.ActivePage.Get() == PageOverview },
										Then: func(*core.Scope) core.Node {
											return lucideIcon(lucide.Cpu(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid })
										},
										Else: func(*core.Scope) core.Node {
											return lucideIcon(lucide.MousePointerClick(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid })
										},
									}
								},
							},
							core.Text{
								TestID:      "stage-guide-text",
								ContentFunc: stageFooterText,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Mid}
								},
							},
						},
					},
				},
			}),
		},
	}
}

func renderTCCPermissionBanner(ctrl *Controller) core.Node {
	needAX := func() bool {
		return ctrl.Accessibility.Get() == core.PermissionDenied ||
			ctrl.MenuBarStatus.Get().Health == menubar.HealthNoPermission
	}
	needSC := func() bool {
		return !ctrl.ScreenCapture.Get()
	}
	needIM := func() bool {
		if ctrl.ActivePage.Get() == PageMouseDPI {
			return false
		}
		return ctrl.InputMonitoring.Get() == core.PermissionDenied || ctrl.DPIPermissionDenied.Get()
	}

	actionBtn := func(testID, label string, primaryFn func() bool, onPress func()) core.Node {
		return core.View{
			TestID: testID,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				primary := primaryFn()
				bg := p.CardBg
				border := p.Edge
				if primary {
					bg = p.AccentAmber
					border = p.AccentAmber
				}
				return core.Style{
					Direction:      core.Row,
					Height:         core.Pt(32),
					Padding:        core.Symmetric(0, 11),
					CornerRadius:   9,
					Background:     bg,
					BorderWidth:    1,
					BorderColor:    border,
					Gap:            5,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					FlexShrink:     core.Shrink(0),
				}
			},
			OnPress: func(core.PressEvent) { onPress() },
			Children: []core.Node{
				lucideIcon(lucide.ExternalLink(), 12, func() core.Color {
					if primaryFn() {
						return core.RGB(0x0B101B)
					}
					return paletteFor(ctrl.IsDark.Get()).Mid
				}),
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						col := paletteFor(ctrl.IsDark.Get()).Text
						if primaryFn() {
							col = core.RGB(0x0B101B)
						}
						return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: col}
					},
				},
			},
		}
	}

	return core.Show{
		When: func() bool { return needAX() || needSC() || needIM() },
		Then: func(scx *core.Scope) core.Node {
			return vstackDyn(
				func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Width:        core.Pct(100),
						Padding:      core.Symmetric(12, 14),
						CornerRadius: 13,
						Background:   p.SoftFill(p.AccentAmber),
						BorderWidth:  1,
						BorderColor:  p.SoftBorder(p.AccentAmber),
						Margin:       core.Edges{Bottom: 14},
						Gap:          10,
					}
				},
				// Row 1: Crisp status header + single-line missing summary
				hstack(
					core.Style{Gap: 9, AlignItems: core.AlignCenter},
					lucideIcon(lucide.ShieldAlert(), 16, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentAmber }),
					vstack(
						core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
						core.Text{
							TestID:  "tcc-permission-banner",
							Content: "授权系统权限 · 点击自动预填，或将 Tuck.app 直接拖入列表",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
							},
						},
						core.Text{
							TestID: "tcc-permission-banner-detail",
							ContentFunc: func() string {
								var missing []string
								if needAX() {
									missing = append(missing, "「辅助功能」")
								}
								if needSC() {
									missing = append(missing, "「屏幕录制」")
								}
								if needIM() {
									missing = append(missing, "「输入监控」")
								}
								base := "待开启：" + strings.Join(missing, "、")
								if pending := ctrl.MenuBarStatus.Get().PendingReconcileCount; needAX() && pending > 0 {
									return fmt.Sprintf("%s · %d 个已配置隐藏项等待自动收纳", base, pending)
								}
								return base + " · 授权后自动恢复，无需重启"
							},
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 11.5, Color: paletteFor(ctrl.IsDark.Get()).Mid}
							},
						},
					),
				),
				// Row 2: Draggable Tuck.app capsule (left) + direct request/open CTAs (right)
				hstack(
					core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
					renderDraggableAppCapsule(scx, ctrl, draggableCapsuleConfig{
						TestID:  "tcc-drag-app-capsule",
						Hint:    "拖入列表",
						Compact: true,
					}),
					hstack(
						core.Style{Gap: 6, AlignItems: core.AlignCenter, FlexShrink: core.Shrink(0)},
						core.Show{
							When: needAX,
							Then: func(*core.Scope) core.Node {
								return actionBtn("btn-banner-open-accessibility", "辅助功能", func() bool { return true }, ctrl.StartAccessibilityGuide)
							},
						},
						core.Show{
							When: needSC,
							Then: func(*core.Scope) core.Node {
								return actionBtn("btn-banner-open-screen-capture", "屏幕录制", func() bool { return !needAX() }, ctrl.RequestScreenCapturePermission)
							},
						},
						core.Show{
							When: needIM,
							Then: func(*core.Scope) core.Node {
								return actionBtn("btn-banner-open-input-monitoring", "输入监控", func() bool { return !needAX() && !needSC() }, ctrl.OpenInputMonitoringSettings)
							},
						},
					),
				),
			)
		},
	}
}

// renderRightWorkspace routes the 628pt workspace column to the active plugin page.
func renderRightWorkspace(cx *core.Scope, ctrl *Controller) core.Node {
	return ui.ScrollView{
		Style: core.Style{FlexGrow: 1, Height: core.Pct(100)},
		ContentStyle: core.Style{
			Padding: core.Edges{Left: 32, Right: 32, Top: 26, Bottom: 24},
		},
		Children: []core.Node{
			// Optional lightweight notice banner (e.g. conflict or permission message)
			core.Show{
				When: func() bool { return ctrl.BannerNotice.Get() != "" },
				Then: func(*core.Scope) core.Node {
					return hstackDyn(
						func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{
								Padding:        core.Symmetric(9, 13),
								CornerRadius:   10,
								Background:     p.SoftFill(p.AccentAmber),
								BorderWidth:    1,
								BorderColor:    p.SoftBorder(p.AccentAmber),
								Margin:         core.Edges{Bottom: 14},
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Gap:            10,
							}
						},
						core.Text{
							TestID:      "banner-notice-text",
							ContentFunc: ctrl.BannerNotice.Get,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Text, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
							},
						},
						core.View{
							TestID:  "btn-dismiss-banner",
							Style:   core.Style{FlexShrink: core.Shrink(0)},
							OnPress: func(core.PressEvent) { ctrl.DismissBannerNotice() },
							Children: []core.Node{
								lucideIcon(lucide.X(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
							},
						},
					)
				},
			},
			// Prominent TCC permission guidance banner with one-click System Settings jump
			// whenever Accessibility or Screen Recording is missing; auto-dismisses on grant.
			renderTCCPermissionBanner(ctrl),
			// Page router
			core.Show{
				When: func() bool { return ctrl.ActivePage.Get() == PageOverview },
				Then: func(scx *core.Scope) core.Node { return renderOverviewWorkspace(scx, ctrl) },
			},
			core.Show{
				When: func() bool { return ctrl.ActivePage.Get() == PageMenuBar },
				Then: func(scx *core.Scope) core.Node { return renderMenuBarWorkspace(scx, ctrl) },
			},
			core.Show{
				When: func() bool { return ctrl.ActivePage.Get() == PageCapture },
				Then: func(scx *core.Scope) core.Node { return renderCaptureWorkspace(scx, ctrl) },
			},
			core.Show{
				When: func() bool { return ctrl.ActivePage.Get() == PageKeepAwake },
				Then: func(scx *core.Scope) core.Node { return renderKeepAwakeWorkspace(scx, ctrl) },
			},
			core.Show{
				When: func() bool { return ctrl.ActivePage.Get() == PageSideChord },
				Then: func(scx *core.Scope) core.Node { return renderSideChordWorkspace(scx, ctrl) },
			},
			core.Show{
				When: func() bool { return ctrl.ActivePage.Get() == PageMouseDPI },
				Then: func(scx *core.Scope) core.Node { return renderDPIWorkspace(scx, ctrl) },
			},
			core.Show{
				When: func() bool { return ctrl.ActivePage.Get() == PageStore },
				Then: func(scx *core.Scope) core.Node { return renderPluginStoreWorkspace(scx, ctrl) },
			},
		},
	}
}

// =========================================================================
// SideChord Workspace (QA Fix #2: 100% preserved v2 3x2 matrix + inline drawer + trial bar)
// =========================================================================

func renderSideChordWorkspace(cx *core.Scope, ctrl *Controller) core.Node {
	return vstack(
		core.Style{Width: core.Pct(100)},
		// Header: Title + Preview/Takeover segmented control + subtitle
		vstack(
			core.Style{Gap: 10, Margin: core.Edges{Bottom: 16}},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				core.Text{
					TestID:  "workspace-title",
					Content: "鼠标侧键",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 23, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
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
						return "仅预览时，Tuck 不会改变鼠标操作。随时可一键切换接管。"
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
										return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).AccentCyan}
									},
								},
							},
						}
					},
				},
			),
		),
		// Table column headers
		hstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Height:      core.Pt(36),
					Padding:     core.Symmetric(0, 14),
					AlignItems:  core.AlignCenter,
					Borders:     core.Edges{Bottom: 1},
					BorderColor: p.Line,
				}
			},
			core.Text{
				Content: "按键",
				StyleFunc: func() core.Style {
					return core.Style{Width: core.Pt(150), FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Hint}
				},
			},
			core.Text{
				Content: "轻点",
				StyleFunc: func() core.Style {
					return core.Style{Width: core.Pt(156), FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Hint}
				},
			},
			core.Text{
				Content: "长按",
				StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Hint}
				},
			},
		),
		renderGestureRow(cx, ctrl, GroupUp),
		renderGestureRow(cx, ctrl, GroupDown),
		renderGestureRow(cx, ctrl, GroupChord),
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
	)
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
			return p.AccentLavender
		}
		return p.AccentCyan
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
			core.View{
				TestID: "gesture-row-" + string(g),
				Style: core.Style{
					Direction:  core.Row,
					Height:     core.Pt(70),
					Padding:    core.Symmetric(0, 14),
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
					hstack(
						core.Style{Width: core.Pt(150), Gap: 12, AlignItems: core.AlignCenter},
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
					core.View{
						Style: core.Style{Direction: core.Row, Width: core.Pt(156), Gap: 10, AlignItems: core.AlignCenter},
						Children: []core.Node{
							renderDynamicActionCell(ctrl, func() string {
								tap, _ := getSlotExprs()
								return tap
							}, func() bool { return ctrl.ExpandedGroup.Get() == g }, accentColor, "row-tap-"+string(g)),
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, FlexGrow: 1, Gap: 10, AlignItems: core.AlignCenter},
						Children: []core.Node{
							renderDynamicActionCell(ctrl, func() string {
								_, hold := getSlotExprs()
								return hold
							}, func() bool { return ctrl.ExpandedGroup.Get() == g }, accentColor, "row-hold-"+string(g)),
						},
					},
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
			OnPress: func(core.PressEvent) { ctrl.DraftHoldMs.Set(float64(ms)) },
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
				return core.Style{Width: core.Pt(64), FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Mid}
			},
		}
	}

	return vstackDyn(
		func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			return core.Style{
				Margin:      core.Symmetric(0, 15),
				Padding:     core.Edges{Top: 12, Bottom: 14},
				Borders:     core.Edges{Top: 1},
				BorderColor: p.Line,
				Gap:         10,
			}
		},
		hstack(
			core.Style{Gap: 10, AlignItems: core.AlignCenter},
			fieldLabel("轻点"),
			ui.Select[config.SlotKind]{
				TestID:     "drawer-tap-kind",
				Options:    tapKindOpts,
				Value:      ctrl.DraftTapKind.Get,
				OnChange:   ctrl.DraftTapKind.Set,
				Style:      core.Style{Width: core.Pt(154), FlexShrink: core.Shrink(0), AlignSelf: core.AlignCenter},
				PopupStyle: core.Style{Width: core.Pt(162)},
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
						Disabled:    func() bool { return ctrl.DraftTapKind.Get() == config.SlotKindPassthrough },
					},
				},
			},
		),
		hstack(
			core.Style{Gap: 10, AlignItems: core.AlignCenter},
			fieldLabel("长按"),
			ui.Select[config.SlotKind]{
				TestID:     "drawer-hold-kind",
				Options:    holdKindOpts,
				Value:      ctrl.DraftHoldKind.Get,
				OnChange:   ctrl.DraftHoldKind.Set,
				Style:      core.Style{Width: core.Pt(154), FlexShrink: core.Shrink(0), AlignSelf: core.AlignCenter},
				PopupStyle: core.Style{Width: core.Pt(162)},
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
						Disabled:    func() bool { return ctrl.DraftHoldKind.Get() == config.SlotKindPassthrough },
					},
				},
			},
		),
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
				Style:    core.Style{Width: core.Pt(104), FlexShrink: core.Shrink(0)},
			},
		),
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
						Style:    core.Style{Width: core.Pt(108), FlexShrink: core.Shrink(0)},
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
		hstack(
			core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Margin: core.Edges{Top: 6}},
			core.View{
				TestID:  "btn-reset-group",
				Style:   core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter, Padding: core.Symmetric(4, 2)},
				OnPress: func(core.PressEvent) { ctrl.ResetCurrentGroupDraft() },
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
		core.Style{Height: core.Pt(58), Padding: core.Symmetric(0, 14), AlignItems: core.AlignCenter},
		hstack(
			core.Style{Width: core.Pt(150), Gap: 12, AlignItems: core.AlignCenter},
			core.View{
				Style: core.Style{Width: core.Pt(20), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				Children: []core.Node{
					lucideIcon(lucide.Mouse(), 16, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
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
				Margin:         core.Edges{Top: 20},
				Height:         core.Pt(78),
				Padding:        core.Symmetric(0, 18),
				CornerRadius:   14,
				Background:     p.TintBg,
				BorderWidth:    1,
				BorderColor:    p.Line,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Gap:            12,
			}
		},
		hstack(
			core.Style{Gap: 12, AlignItems: core.AlignCenter, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
			lucideIcon(lucide.CirclePlay(), 22, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentCyan }),
			vstack(
				core.Style{Gap: 3, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				core.Text{
					Content: "试按手势",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
					},
				},
				core.Text{
					TestID:      "sim-output",
					ContentFunc: ctrl.SimResultText.Get,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
					},
				},
			),
		),
		ui.Select[string]{
			TestID:      "trial-gesture-select",
			Placeholder: "选择手势",
			Options:     trialOpts,
			Value:       ctrl.SimScenario.Get,
			OnChange:    func(sc string) { ctrl.RunSimulation(sc) },
			Style:       core.Style{Width: core.Pt(138), FlexShrink: core.Shrink(0), AlignSelf: core.AlignCenter},
			PopupStyle:  core.Style{Width: core.Pt(156)},
		},
	)
}
