package uiapp

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/capture"
	"github.com/pocketlake/tuck/internal/plugins/keepawake"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
)

// formatHotkeyKeycaps splits a normalized shortcut string like "f1", "f3", or "cmd+shift+h"
// into display keycap tokens (e.g. ["F1"], ["F3"], ["⌘", "⇧", "H"]).
func formatHotkeyKeycaps(expr string) []string {
	raw := strings.TrimSpace(expr)
	if raw == "" {
		return []string{"F1"}
	}
	parts := strings.Split(raw, "+")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := strings.ToLower(strings.TrimSpace(p))
		if tok == "" {
			continue
		}
		switch tok {
		case "cmd", "command", "meta", "mod", "super":
			out = append(out, "⌘")
		case "shift":
			out = append(out, "⇧")
		case "alt", "opt", "option":
			out = append(out, "⌥")
		case "ctrl", "control":
			out = append(out, "⌃")
		case "enter", "return":
			out = append(out, "↩")
		case "escape", "esc":
			out = append(out, "Esc")
		case "space":
			out = append(out, "Space")
		default:
			out = append(out, strings.ToUpper(tok))
		}
	}
	if len(out) == 0 {
		return []string{strings.ToUpper(raw)}
	}
	return out
}

// formatHotkeyDisplay renders a compact inline label like "F1", "F3", or "⌘⇧H".
func formatHotkeyDisplay(expr string) string {
	return strings.Join(formatHotkeyKeycaps(expr), "")
}

// =========================================================================
// 1. Overview Workspace (2x2 Bento + Unified Semantics Filter + Plugin Hub Banner)
// =========================================================================

func renderOverviewWorkspace(_ *core.Scope, ctrl *Controller) core.Node {
	filterBtn := func(key, labelFnKey string) core.Node {
		return core.View{
			TestID: "overview-filter-" + key,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.OverviewFilter.Get() == key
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
			OnPress: func(core.PressEvent) { ctrl.OverviewFilter.Set(key) },
			Children: []core.Node{
				core.Show{
					When: func() bool { return key == "all" },
					Then: func(*core.Scope) core.Node {
						return lucideIcon(lucide.LayoutGrid(), 13, func() core.Color {
							p := paletteFor(ctrl.IsDark.Get())
							if ctrl.OverviewFilter.Get() == key {
								return p.Text
							}
							return p.Hint
						})
					},
					Else: func(*core.Scope) core.Node {
						return lucideIcon(lucide.Zap(), 13, func() core.Color {
							p := paletteFor(ctrl.IsDark.Get())
							if ctrl.OverviewFilter.Get() == key {
								return p.AccentMint
							}
							return p.Hint
						})
					},
				},
				core.Text{
					TestID: "overview-filter-text-" + key,
					ContentFunc: func() string {
						if labelFnKey == "all" {
							return fmt.Sprintf("全部 (%d)", ctrl.CorePluginCount())
						}
						return fmt.Sprintf("运行中 (%d)", ctrl.RunningPluginCount())
					},
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						active := ctrl.OverviewFilter.Get() == key
						col := p.Hint
						w := core.FontWeightMedium
						if active {
							col = p.Text
							w = core.FontWeightSemibold
						}
						return core.Style{FontSize: 12, FontWeight: w, Color: col}
					},
				},
			},
		}
	}

	bentoCard := func(
		page PageID,
		title string,
		accentFn func(Palette) core.Color,
		iconNode core.Node,
		statusFn func() string,
		checkedFn func() bool,
		onToggle func(bool),
		wellBody core.Node,
		footerHint string,
		footerLink string,
	) core.Node {
		return core.Show{
			When: func() bool {
				if ctrl.OverviewFilter.Get() == "running" {
					return ctrl.IsPluginRunning(page)
				}
				return true
			},
			Then: func(*core.Scope) core.Node {
				return core.View{
					TestID: "overview-card-" + string(page),
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						running := ctrl.IsPluginRunning(page)
						acc := accentFn(p)
						border := p.Line
						if running {
							border = p.SoftBorder(acc)
						}
						return core.Style{
							FlexGrow:     1,
							FlexBasis:    core.Pt(0),
							Padding:      core.All(16),
							CornerRadius: 16,
							Background:   p.CardBg,
							BorderWidth:  1,
							BorderColor:  border,
							Direction:    core.Column,
							Gap:          12,
						}
					},
					Children: []core.Node{
						// Top row: Icon badge + title/status + switch
						hstack(
							core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 10},
							hstack(
								core.Style{Gap: 11, AlignItems: core.AlignCenter, FlexGrow: 1, MinWidth: core.Pt(0)},
								core.View{
									StyleFunc: func() core.Style {
										p := paletteFor(ctrl.IsDark.Get())
										acc := accentFn(p)
										return core.Style{
											Width:          core.Pt(38),
											Height:         core.Pt(38),
											CornerRadius:   10,
											Background:     p.SoftFill(acc),
											BorderWidth:    1,
											BorderColor:    p.SoftBorder(acc),
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											FlexShrink:     core.Shrink(0),
										}
									},
									Children: []core.Node{iconNode},
								},
								vstack(
									core.Style{Gap: 3, MinWidth: core.Pt(0)},
									core.Text{
										Content: title,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 15, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
										},
									},
									hstack(
										core.Style{Gap: 6, AlignItems: core.AlignCenter},
										core.View{
											StyleFunc: func() core.Style {
												p := paletteFor(ctrl.IsDark.Get())
												col := p.Hint
												if ctrl.IsPluginRunning(page) {
													col = accentFn(p)
												}
												return core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: col}
											},
										},
										core.Text{
											TestID:      "overview-status-" + string(page),
											ContentFunc: statusFn,
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
											},
										},
									),
								),
							),
							ui.Switch{
								TestID:   "overview-switch-" + string(page),
								Checked:  checkedFn,
								OnChange: onToggle,
								Label:    title,
							},
						),
						// Embedded quick action well
						core.View{
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								return core.Style{
									Height:         core.Pt(46),
									Padding:        core.Symmetric(0, 12),
									CornerRadius:   10,
									Background:     p.WellBg,
									BorderWidth:    1,
									BorderColor:    p.Line,
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifySpaceBetween,
									Gap:            8,
								}
							},
							Children: []core.Node{wellBody},
						},
						// Card footer link
						hstack(
							core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
							core.Text{
								Content: footerHint,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
								},
							},
							core.View{
								TestID:  "overview-open-" + string(page),
								Style:   core.Style{Direction: core.Row, Gap: 3, AlignItems: core.AlignCenter},
								OnPress: func(core.PressEvent) { ctrl.Navigate(page) },
								Children: []core.Node{
									core.Text{
										Content: footerLink,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Mid}
										},
									},
									lucideIcon(lucide.ChevronRight(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
								},
							},
						),
					},
				}
			},
		}
	}

	smallActionBtn := func(testID, label string, accentFn func(Palette) core.Color, onPress func()) core.Node {
		return core.View{
			TestID: testID,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				bg := p.FieldBg
				border := p.Edge
				if accentFn != nil {
					acc := accentFn(p)
					bg = p.SoftFill(acc)
					border = p.SoftBorder(acc)
				}
				return core.Style{
					Height:         core.Pt(28),
					Padding:        core.Symmetric(0, 11),
					CornerRadius:   7,
					Background:     bg,
					BorderWidth:    1,
					BorderColor:    border,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					FlexShrink:     core.Shrink(0),
				}
			},
			OnPress: func(core.PressEvent) { onPress() },
			Children: []core.Node{
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						col := p.Text
						if accentFn != nil {
							col = accentFn(p)
						}
						return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: col}
					},
				},
			},
		}
	}

	return vstack(
		core.Style{Width: core.Pct(100), Gap: 14},
		// Header row: "我的工具" + All/Running filter
		vstack(
			core.Style{Gap: 8, Margin: core.Edges{Bottom: 2}},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				core.Text{
					TestID:  "workspace-title",
					Content: "我的工具",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 23, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
					},
				},
				hstackDyn(
					func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Padding:      core.All(3),
							CornerRadius: 10,
							Background:   p.WellBg,
							BorderWidth:  1,
							BorderColor:  p.Line,
							Gap:          2,
						}
					},
					filterBtn("all", "all"),
					filterBtn("running", "running"),
				),
			),
			core.Text{
				TestID:  "workspace-subtitle",
				Content: "把高频 Mac 小工具收进一只小鲸鱼里，顶部托盘一键呼出。",
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Hint}
				},
			},
		),

		// Row 1: MenuBar + Capture
		hstack(
			core.Style{Gap: 14, Width: core.Pct(100)},
			bentoCard(
				PageMenuBar,
				"顶栏收纳",
				func(p Palette) core.Color { return p.AccentMint },
				lucideIcon(lucide.PanelTop(), 18, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentMint }),
				func() string {
					mc := ctrl.MenuBarConfig.Get()
					if !mc.Enabled {
						return "已停用"
					}
					if mc.Collapsed {
						return fmt.Sprintf("收纳中 · 隐 %d 显 %d", ctrl.MenuBarHiddenCount(), ctrl.MenuBarVisibleCount())
					}
					return fmt.Sprintf("全部展开 · 共 %d 项", ctrl.MenuBarHiddenCount()+ctrl.MenuBarVisibleCount())
				},
				func() bool { return ctrl.IsPluginRunning(PageMenuBar) },
				ctrl.ToggleMenuBarEnabled,
				hstack(
					core.Style{Width: core.Pct(100), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					core.Text{
						ContentFunc: func() string {
							mc := ctrl.MenuBarConfig.Get()
							if mc.AutoCollapse {
								return fmt.Sprintf("<  %d 秒后自动收起", mc.AutoCollapseSec)
							}
							return "<  手动切换展开"
						},
						StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Mid} },
					},
					smallActionBtn("overview-menubar-toggle", "展开/收起", nil, ctrl.ToggleMenuBarCollapsed),
				),
				"点击 / 悬停顶栏触发",
				"管理图标",
			),
			bentoCard(
				PageCapture,
				"轻量截图与贴图",
				func(p Palette) core.Color { return p.AccentCyan },
				lucideIcon(lucide.Scan(), 18, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentCyan }),
				func() string {
					if !ctrl.CaptureConfig.Get().Enabled {
						return "已停用"
					}
					cnt := ctrl.CaptureStatus.Get().VisiblePinCount()
					if cnt > 0 {
						return fmt.Sprintf("%d 张贴图置顶中", cnt)
					}
					return "快捷键已就绪"
				},
				func() bool { return ctrl.IsPluginRunning(PageCapture) },
				ctrl.ToggleCaptureEnabled,
				hstack(
					core.Style{Width: core.Pct(100), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					hstack(
						core.Style{Gap: 5, AlignItems: core.AlignCenter},
						core.Dynamic(func(*core.Scope) core.Node {
							cc := ctrl.CaptureConfig.Get()
							caps := formatHotkeyKeycaps(cc.RegionHotkey)
							nodes := make([]core.Node, 0, len(caps)+2)
							for _, k := range caps {
								nodes = append(nodes, keycapText(ctrl, k))
							}
							nodes = append(nodes,
								core.Text{
									Content: "/",
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Hint}
									},
								},
							)
							for _, k := range formatHotkeyKeycaps(cc.PinHotkey) {
								nodes = append(nodes, keycapText(ctrl, k))
							}
							return hstack(core.Style{Gap: 4, AlignItems: core.AlignCenter}, nodes...)
						}),
					),
					smallActionBtn("overview-start-capture", "开始截图", func(p Palette) core.Color { return p.AccentCyan }, func() {
						ctrl.StartRegionCapture(false)
					}),
				),
				"选区 · 标注 · 复制 · 贴图",
				"热键与画笔",
			),
		),

		// Row 2: KeepAwake + SideChord
		hstack(
			core.Style{Gap: 14, Width: core.Pct(100)},
			bentoCard(
				PageKeepAwake,
				"防休眠",
				func(p Palette) core.Color { return p.AccentAmber },
				lucideIcon(lucide.Coffee(), 18, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentAmber }),
				func() string {
					if ctrl.KeepAwakeStatus.Get().Active {
						return "保持清醒中"
					}
					return "待机中 · 点击开启"
				},
				func() bool { return ctrl.IsPluginRunning(PageKeepAwake) },
				ctrl.ToggleKeepAwake,
				hstack(
					core.Style{Width: core.Pct(100), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					core.Text{
						TestID: "overview-keepawake-timer",
						ContentFunc: func() string {
							st := ctrl.KeepAwakeStatus.Get()
							if st.Active {
								return keepawake.FormatCountdown(st)
							}
							return "00:00:00"
						},
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							col := p.Hint
							if ctrl.KeepAwakeStatus.Get().Active {
								col = p.AccentAmber
							}
							return core.Style{
								FontSize:   15,
								FontWeight: core.FontWeightBold,
								FontFamily: "SF Mono, Menlo, monospace",
								Color:      col,
							}
						},
					},
					smallActionBtn("overview-keepawake-1h", "+ 1 小时", nil, func() {
						if ctrl.KeepAwakeStatus.Get().Active {
							ctrl.AddKeepAwakeMinutes(60)
						} else {
							ctrl.StartKeepAwakeDuration(60)
						}
					}),
				),
				"电量 < 20% 自动停用",
				"时长与策略",
			),
			bentoCard(
				PageSideChord,
				"鼠标侧键 3×2",
				func(p Palette) core.Color { return p.AccentLavender },
				sideButtonsGlyph(ctrl, true, true),
				func() string {
					dev := "ERGO M575"
					if d, ok := ctrl.PrimaryDevice(); ok {
						dev = d.Product
					}
					if ctrl.SideStatus.Get().LiveTapActive {
						return "已接管 · " + dev
					}
					return "仅预览 · " + dev
				},
				// QA Fix #3: overview switch strictly mirrors active live takeover state!
				func() bool { return ctrl.IsPluginRunning(PageSideChord) },
				func(on bool) { ctrl.ToggleLiveCapture(on) },
				hstack(
					core.Style{Width: core.Pct(100), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					hstack(
						core.Style{Gap: 4, AlignItems: core.AlignCenter},
						keycapBadge(ctrl, KeycapBadgeInfo{IconKind: "return"}),
						keycapText(ctrl, "Fn"),
						keycapBadge(ctrl, KeycapBadgeInfo{IconKind: "delete"}),
					),
					smallActionBtn("overview-sidechord-mode", "切换接管", nil, func() {
						ctrl.ToggleLiveCapture(!ctrl.SideConfig.Get().LiveCapture)
					}),
				),
				"滚轮中键保留系统默认",
				"按键映射",
			),
		),

		// Bottom unified unsandboxed plugin host banner
		hstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Margin:         core.Edges{Top: 6},
					Padding:        core.Symmetric(14, 16),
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
				core.Style{Gap: 12, AlignItems: core.AlignCenter, FlexGrow: 1},
				core.View{
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Width:          core.Pt(36),
							Height:         core.Pt(36),
							CornerRadius:   10,
							Background:     p.SoftFill(p.AccentCyan),
							BorderWidth:    1,
							BorderColor:    p.SoftBorder(p.AccentCyan),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							FlexShrink:     core.Shrink(0),
						}
					},
					Children: []core.Node{
						lucideIcon(lucide.Puzzle(), 18, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentCyan }),
					},
				},
				vstack(
					core.Style{Gap: 2},
					core.Text{
						Content: "统一原生插件底座 · 无沙盒限制",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
					core.Text{
						Content: "开放 macOS 系统 API 与本地文件读写，放入 .dylib 新模块即可热加载。",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
						},
					},
				),
			),
			core.View{
				TestID: "overview-btn-plugins-dir",
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Direction:      core.Row,
						Height:         core.Pt(32),
						Padding:        core.Symmetric(0, 13),
						CornerRadius:   9,
						Background:     p.FieldBg,
						BorderWidth:    1,
						BorderColor:    p.Edge,
						Gap:            7,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						FlexShrink:     core.Shrink(0),
					}
				},
				OnPress: func(core.PressEvent) { ctrl.ShowPluginHub.Set(true) },
				Children: []core.Node{
					lucideIcon(lucide.Folder(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{
						Content: "插件目录",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
				},
			},
		),
	)
}

// =========================================================================
// 2. MenuBar Organizer Workspace
// =========================================================================

func renderMenuBarWorkspace(_ *core.Scope, ctrl *Controller) core.Node {
	modePill := func(collapsed bool, label string, icon *core.SVG) core.Node {
		return core.View{
			TestID: "menubar-mode-" + boolText(collapsed, "collapsed", "expanded"),
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.MenuBarConfig.Get().Collapsed == collapsed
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
			OnPress: func(core.PressEvent) { ctrl.SetMenuBarCollapsed(collapsed) },
			Children: []core.Node{
				lucideIcon(icon, 14, func() core.Color {
					p := paletteFor(ctrl.IsDark.Get())
					if ctrl.MenuBarConfig.Get().Collapsed == collapsed {
						return p.AccentMint
					}
					return p.Hint
				}),
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						active := ctrl.MenuBarConfig.Get().Collapsed == collapsed
						col := p.Hint
						w := core.FontWeightMedium
						if active {
							col = p.Text
							w = core.FontWeightSemibold
						}
						return core.Style{FontSize: 13, FontWeight: w, Color: col}
					},
				},
			},
		}
	}

	// Ice-style authentic macOS menu-bar horizontal glass blue capsule item renderer.
	// Renders the real 2x Retina captured PNG pixels (or SF Symbol / running app icon)
	// in exact macOS menu bar order, with hover highlight & click-to-move across zones.
	liveIconNode := func(item menubar.LiveMenuItem, inHidden bool) core.Node {
		itemW := max(28, item.Width)
		tipText := item.Owner
		if item.Badge != "" && item.Badge != item.Owner {
			tipText = fmt.Sprintf("%s (%s)", item.Owner, item.Badge)
		}
		if item.Immovable && !inHidden {
			tipText += " · 系统固定项"
		} else if inHidden {
			tipText += " · 点击移至常显区"
		} else {
			tipText += " · 点击移至隐藏区"
		}

		return core.View{
			TestID: fmt.Sprintf("menubar-live-item-%d", item.WindowID),
			Label:  tipText,
			Tooltip: core.View{
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Padding:      core.Symmetric(4, 9),
						CornerRadius: 7,
						Background:   p.BarBg,
						BorderWidth:  1,
						BorderColor:  p.Edge,
					}
				},
				Children: []core.Node{
					core.Text{
						Content: tipText,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
				},
			},
			Style: core.Style{
				Width:          core.Pt(core.Points(itemW)),
				Height:         core.Pt(38),
				CornerRadius:   7,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.Shrink(0),
			},
			OnPress: func(core.PressEvent) {
				ctrl.MoveLiveMenuBarItem(item.ID, !inHidden)
			},
			Children: []core.Node{
				core.Show{
					When: func() bool { return len(item.PNGData) > 0 },
					Then: func(*core.Scope) core.Node {
						return core.Image{
							Source:     core.ImageSource{Data: item.PNGData},
							ResizeMode: core.Contain,
							Style: core.Style{
								Width:  core.Pt(core.Points(itemW)),
								Height: core.Pt(36),
							},
						}
					},
					Else: func(*core.Scope) core.Node {
						return core.Text{
							Content: item.Owner,
							Style: core.Style{
								FontSize:   11,
								FontWeight: core.FontWeightMedium,
								Color:      core.RGB(0xFFFFFF),
							},
						}
					},
				},
			},
		}
	}

	hiddenHasOverflow := func() bool {
		items := ctrl.MenuBarStatus.Get().HiddenLiveItems()
		totalW := 26 + 12 // leading separator + inner padding
		for _, it := range items {
			totalW += max(28, it.Width) + 4
		}
		return totalW > 528
	}

	// Translucent macOS menu-bar blue capsule palette matching the Ice reference layout in both Dark & Light.
	barCapsuleBg := func() core.Color {
		if ctrl.IsDark.Get() {
			return core.RGB(0x2876B0)
		}
		return core.RGB(0x2E84C2)
	}
	barCapsuleBorder := func() core.Color {
		if ctrl.IsDark.Get() {
			return core.RGB(0x63BDFB).Faded(0.42)
		}
		return core.RGB(0x1E6CA6).Faded(0.45)
	}

	triggerBtn := func(val, label string) core.Node {
		return core.View{
			TestID: "menubar-trigger-" + val,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.MenuBarConfig.Get().ExpandTrigger == val
				s := core.Style{
					Height:         core.Pt(26),
					Padding:        core.Symmetric(0, 11),
					CornerRadius:   7,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
				if active {
					s.Background = p.TabSelBg
				}
				return s
			},
			OnPress: func(core.PressEvent) { ctrl.SetMenuBarExpandTrigger(val) },
			Children: []core.Node{
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						active := ctrl.MenuBarConfig.Get().ExpandTrigger == val
						col := p.Hint
						if active {
							col = p.Text
						}
						return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: col}
					},
				},
			},
		}
	}

	sepBtn := func(val, label string) core.Node {
		return core.View{
			TestID: "menubar-sep-" + val,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.MenuBarConfig.Get().SeparatorStyle == val
				s := core.Style{
					Height:         core.Pt(26),
					Padding:        core.Symmetric(0, 12),
					CornerRadius:   7,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
				if active {
					s.Background = p.TabSelBg
				}
				return s
			},
			OnPress: func(core.PressEvent) { ctrl.SetMenuBarSeparatorStyle(val) },
			Children: []core.Node{
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						active := ctrl.MenuBarConfig.Get().SeparatorStyle == val
						col := p.Hint
						if active {
							col = p.Text
						}
						return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: col}
					},
				},
			},
		}
	}

	delayOpts := []ui.Option[int]{
		{Value: 3, Label: "3 秒后"},
		{Value: 5, Label: "5 秒后"},
		{Value: 10, Label: "10 秒后"},
		{Value: 15, Label: "15 秒后"},
	}

	return vstack(
		core.Style{Width: core.Pct(100), Gap: 14},
		// Header + Collapsed/Expanded switch + Refresh button
		vstack(
			core.Style{Gap: 8},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				core.Text{
					TestID:  "workspace-title",
					Content: "顶栏收纳",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 23, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
					},
				},
				hstack(
					core.Style{Gap: 8, AlignItems: core.AlignCenter},
					core.View{
						TestID: "btn-menubar-refresh",
						Label:  "刷新本机顶栏图标",
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{
								Width:          core.Pt(32),
								Height:         core.Pt(32),
								CornerRadius:   9,
								Background:     p.WellBg,
								BorderWidth:    1,
								BorderColor:    p.Line,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						OnPress: func(core.PressEvent) { ctrl.RefreshLiveMenuBar() },
						Children: []core.Node{
							lucideIcon(lucide.RefreshCw(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
						},
					},
					hstackDyn(
						func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{Padding: core.All(3), CornerRadius: 10, Background: p.WellBg, BorderWidth: 1, BorderColor: p.Line, Gap: 2}
						},
						modePill(true, "收纳中", lucide.EyeOff()),
						modePill(false, "全部展开", lucide.Eye()),
					),
				),
			),
			core.Text{
				Content: "实时读取本机真实顶部状态栏图标，点击任意图标可在「常显区」与「隐藏区」间切换。",
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Hint}
				},
			},
		),

		// Inline permission guidance if Screen Recording or Accessibility is missing
		core.Show{
			When: func() bool {
				st := ctrl.MenuBarStatus.Get()
				return !st.ScreenCaptureAccess || !st.AccessibilityTrusted
			},
			Then: func(*core.Scope) core.Node {
				return hstackDyn(
					func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Padding:        core.Symmetric(9, 13),
							CornerRadius:   11,
							Background:     p.SoftFill(p.AccentAmber),
							BorderWidth:    1,
							BorderColor:    p.SoftBorder(p.AccentAmber),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Gap:            10,
						}
					},
					core.Text{
						ContentFunc: func() string {
							st := ctrl.MenuBarStatus.Get()
							if !st.ScreenCaptureAccess && !st.AccessibilityTrusted {
								return "需要「录屏」与「辅助功能」权限以截取真实顶栏图标像素并同步移动位置。"
							}
							if !st.ScreenCaptureAccess {
								return "授权「屏幕录制」权限后即可实时显示系统顶栏每个图标的真实像素画面。"
							}
							return "授权「辅助功能」权限后即可识别全部隐藏应用并同步移动系统顶栏图标。"
						},
						StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Text, FlexGrow: 1} },
					},
					core.View{
						OnPress: func(core.PressEvent) {
							st := ctrl.MenuBarStatus.Get()
							if !st.ScreenCaptureAccess {
								ctrl.RequestScreenCapturePermission()
								return
							}
							ctrl.StartAccessibilityGuide()
						},
						Children: []core.Node{
							core.Text{Content: "前往授权", StyleFunc: func() core.Style { return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).AccentAmber} }},
						},
					},
				)
			},
		},

		// Honest notch warning when the separator ‹ is currently hidden behind the MacBook notch.
		core.Show{
			When: func() bool {
				st := ctrl.MenuBarStatus.Get()
				return st.Enabled && st.SeparatorFound && !st.SeparatorOnScreen && st.NotchRightX > 0
			},
			Then: func(*core.Scope) core.Node {
				return hstackDyn(
					func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Padding:      core.Symmetric(8, 13),
							CornerRadius: 11,
							Background:   p.SoftFill(p.AccentAmber),
							BorderWidth:  1,
							BorderColor:  p.SoftBorder(p.AccentAmber),
							AlignItems:   core.AlignCenter,
							Gap:          8,
						}
					},
					core.Text{
						Content: "提示：主屏刘海右侧图标已满，分隔符 ‹ 当前位于刘海左侧。可按住 ⌘ 将 ‹ 拖到刘海右侧，或在下方点击图标将其移入隐藏区。",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Text, FlexGrow: 1}
						},
					},
				)
			},
		},

		// =====================================================================
		// Bar 1: Visible (常显区) — Ice-style macOS Menu Bar Horizontal Glass Capsule
		// =====================================================================
		vstack(
			core.Style{Width: core.Pct(100), Gap: 8},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				hstack(
					core.Style{Gap: 7, AlignItems: core.AlignCenter},
					core.Text{
						Content: "常显区",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 14, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
					core.Text{
						Content: "Visible",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Hint}
						},
					},
				),
				core.Text{
					TestID: "menubar-visible-count",
					ContentFunc: func() string {
						return fmt.Sprintf("%d 个真实图标 · 始终可见", ctrl.MenuBarVisibleCount())
					},
					StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
				},
			),
			core.View{
				TestID: "menubar-capsule-visible",
				StyleFunc: func() core.Style {
					return core.Style{
						Width:          core.Pct(100),
						Height:         core.Pt(56),
						CornerRadius:   15,
						Background:     barCapsuleBg(),
						BorderWidth:    1.2,
						BorderColor:    barCapsuleBorder(),
						Padding:        core.Symmetric(0, 10),
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyEnd,
						Overflow:       core.Hidden,
					}
				},
				Children: []core.Node{
					ui.ScrollView{
						Horizontal: true,
						EdgeColor:  barCapsuleBg,
						Style:      core.Style{FlexGrow: 1, Height: core.Pt(46)},
						ContentStyle: core.Style{
							Direction:      core.Row,
							MinWidth:       core.Pct(100),
							Height:         core.Pt(46),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyEnd,
							Padding:        core.Symmetric(0, 6),
							Gap:            4,
						},
						Children: []core.Node{
							// Leading Ice-style crisp white dot separator (•)
							core.View{
								Style: core.Style{
									Width:          core.Pt(26),
									Height:         core.Pt(38),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									FlexShrink:     core.Shrink(0),
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{
											Width:        core.Pt(7),
											Height:       core.Pt(7),
											CornerRadius: 4,
											Background:   core.RGB(0xFFFFFF).Faded(0.95),
										},
									},
								},
							},
							core.Each(
								func() []menubar.LiveMenuItem { return ctrl.MenuBarStatus.Get().VisibleLiveItems() },
								func(it menubar.LiveMenuItem) string { return "vis-" + it.ID },
								func(_ *core.Scope, itemFn func() menubar.LiveMenuItem, _ func() int) core.Node {
									return liveIconNode(itemFn(), false)
								},
							),
						},
					},
				},
			},
		),

		// =====================================================================
		// Bar 2: Hidden (隐藏区) — Ice-style macOS Menu Bar Horizontal Glass Capsule + Thin Scrollbar
		// =====================================================================
		vstack(
			core.Style{Width: core.Pct(100), Gap: 8},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				hstack(
					core.Style{Gap: 7, AlignItems: core.AlignCenter},
					core.Text{
						Content: "隐藏区",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 14, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
					core.Text{
						Content: "Hidden",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Hint}
						},
					},
				),
				core.Text{
					TestID: "menubar-hidden-count",
					ContentFunc: func() string {
						if note := ctrl.MenuBarStatus.Get().LastActionNote; note != "" {
							return note
						}
						return fmt.Sprintf("%d 个真实图标 · 自动收纳", ctrl.MenuBarHiddenCount())
					},
					StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
				},
			),
			core.View{
				TestID: "menubar-capsule-hidden",
				StyleFunc: func() core.Style {
					overflow := hiddenHasOverflow()
					h := core.Pt(56)
					pad := core.Symmetric(0, 10)
					just := core.JustifyCenter
					if overflow {
						h = core.Pt(62)
						pad = core.Edges{Left: 10, Right: 10, Top: 4, Bottom: 5}
						just = core.JustifySpaceBetween
					}
					return core.Style{
						Width:          core.Pct(100),
						Height:         h,
						CornerRadius:   15,
						Background:     barCapsuleBg(),
						BorderWidth:    1.2,
						BorderColor:    barCapsuleBorder(),
						Padding:        pad,
						Direction:      core.Column,
						JustifyContent: just,
						Overflow:       core.Hidden,
					}
				},
				Children: []core.Node{
					ui.ScrollView{
						Horizontal: true,
						EdgeColor:  barCapsuleBg,
						Style:      core.Style{Width: core.Pct(100), Height: core.Pt(46)},
						ContentStyle: core.Style{
							Direction:      core.Row,
							MinWidth:       core.Pct(100),
							Height:         core.Pt(46),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyEnd,
							Padding:        core.Symmetric(0, 6),
							Gap:            4,
						},
						Children: []core.Node{
							// Leading separator chevron (< / ••• / ⋖) matching Ice Hidden bar
							core.View{
								TestID: "menubar-hidden-sep",
								Style: core.Style{
									Width:          core.Pt(26),
									Height:         core.Pt(38),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									FlexShrink:     core.Shrink(0),
								},
								OnPress: func(core.PressEvent) { ctrl.ToggleMenuBarCollapsed() },
								Children: []core.Node{
									core.Show{
										When: func() bool { return ctrl.MenuBarConfig.Get().SeparatorStyle == "chevron" },
										Then: func(*core.Scope) core.Node {
											return lucideIcon(lucide.ChevronLeft(), 14, func() core.Color { return core.RGB(0xFFFFFF).Faded(0.94) })
										},
										Else: func(*core.Scope) core.Node {
											return core.Text{
												ContentFunc: func() string {
													if ctrl.MenuBarConfig.Get().SeparatorStyle == "dots" {
														return "•••"
													}
													return "⋖"
												},
												Style: core.Style{FontSize: 12, FontWeight: core.FontWeightBold, Color: core.RGB(0xFFFFFF).Faded(0.94)},
											}
										},
									},
								},
							},
							core.Each(
								func() []menubar.LiveMenuItem { return ctrl.MenuBarStatus.Get().HiddenLiveItems() },
								func(it menubar.LiveMenuItem) string { return "hid-" + it.ID },
								func(_ *core.Scope, itemFn func() menubar.LiveMenuItem, _ func() int) core.Node {
									return liveIconNode(itemFn(), true)
								},
							),
						},
					},
					// Only show the slim horizontal scrollbar when hidden icons exceed capsule width
					core.Show{
						When: hiddenHasOverflow,
						Then: func(*core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Width:          core.Pct(100),
									Height:         core.Pt(5),
									CornerRadius:   3,
									Background:     core.RGB(0xFFFFFF).Faded(0.10),
									Direction:      core.Row,
									JustifyContent: core.JustifyEnd,
									AlignItems:     core.AlignCenter,
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{
											Width:        core.Pt(82),
											Height:       core.Pt(5),
											CornerRadius: 3,
											Background:   core.RGB(0xFFFFFF).Faded(0.62),
										},
									},
								},
							}
						},
					},
				},
			},
		),

		// 3 settings rows
		vstack(
			core.Style{Width: core.Pct(100)},
			// Row 1: Expand trigger
			hstackDyn(
				func() core.Style {
					return core.Style{Height: core.Pt(48), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Borders: core.Edges{Bottom: 1}, BorderColor: paletteFor(ctrl.IsDark.Get()).Line}
				},
				hstack(
					core.Style{Gap: 9, AlignItems: core.AlignCenter},
					lucideIcon(lucide.MousePointer2(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{Content: "展开触发方式", StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
				),
				hstackDyn(
					func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{Padding: core.All(3), CornerRadius: 9, Background: p.WellBg, BorderWidth: 1, BorderColor: p.Line, Gap: 2}
					},
					triggerBtn("click", "点击展开"),
					triggerBtn("hover", "悬停展开"),
					triggerBtn("scroll", "滚轮展开"),
				),
			),
			// Row 2: Auto collapse
			hstackDyn(
				func() core.Style {
					return core.Style{Height: core.Pt(48), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Borders: core.Edges{Bottom: 1}, BorderColor: paletteFor(ctrl.IsDark.Get()).Line}
				},
				hstack(
					core.Style{Gap: 9, AlignItems: core.AlignCenter},
					lucideIcon(lucide.Clock(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{Content: "移开鼠标后自动重新收起", StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
				),
				hstack(
					core.Style{Gap: 10, AlignItems: core.AlignCenter},
					ui.Select[int]{
						TestID:     "menubar-autocollapse-sec",
						Options:    delayOpts,
						Value:      func() int { return ctrl.MenuBarConfig.Get().AutoCollapseSec },
						OnChange:   func(sec int) { ctrl.SetMenuBarAutoCollapse(ctrl.MenuBarConfig.Get().AutoCollapse, sec) },
						Style:      core.Style{Width: core.Pt(96), AlignSelf: core.AlignCenter},
						PopupStyle: core.Style{Width: core.Pt(106)},
					},
					ui.Switch{
						TestID:   "menubar-autocollapse-switch",
						Checked:  func() bool { return ctrl.MenuBarConfig.Get().AutoCollapse },
						OnChange: func(on bool) { ctrl.SetMenuBarAutoCollapse(on, ctrl.MenuBarConfig.Get().AutoCollapseSec) },
						Label:    "自动收起",
					},
				),
			),
			// Row 3: Separator style
			hstack(
				core.Style{Height: core.Pt(48), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				hstack(
					core.Style{Gap: 9, AlignItems: core.AlignCenter},
					lucideIcon(lucide.Sparkles(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{Content: "顶栏分隔符样式", StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
				),
				hstackDyn(
					func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{Padding: core.All(3), CornerRadius: 9, Background: p.WellBg, BorderWidth: 1, BorderColor: p.Line, Gap: 2}
					},
					sepBtn("chevron", "<"),
					sepBtn("dots", "•••"),
					sepBtn("whale", "鲸尾"),
				),
			),
		),
	)
}

// =========================================================================
// 3. Lightweight Capture & Pin Workspace (QA Fix #4 + #5)
// =========================================================================

func renderCaptureWorkspace(_ *core.Scope, ctrl *Controller) core.Node {
	hotkeyRow := func(testID string, icon *core.SVG, accentFn func(Palette) core.Color, title, desc string, hotkeyFn func() string, onPress func()) core.Node {
		return core.View{
			TestID: testID,
			StyleFunc: func() core.Style {
				return core.Style{
					Direction:      core.Row,
					Height:         core.Pt(58),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    paletteFor(ctrl.IsDark.Get()).Line,
				}
			},
			OnPress: func(core.PressEvent) {
				if onPress != nil {
					onPress()
				}
			},
			Children: []core.Node{
				hstack(
					core.Style{Gap: 12, AlignItems: core.AlignCenter},
					core.View{
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							acc := accentFn(p)
							return core.Style{
								Width:          core.Pt(34),
								Height:         core.Pt(34),
								CornerRadius:   9,
								Background:     p.SoftFill(acc),
								BorderWidth:    1,
								BorderColor:    p.SoftBorder(acc),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{lucideIcon(icon, 16, func() core.Color { return accentFn(paletteFor(ctrl.IsDark.Get())) })},
					},
					vstack(
						core.Style{Gap: 2},
						core.Text{Content: title, StyleFunc: func() core.Style { return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
						core.Text{Content: desc, StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint} }},
					),
				),
				core.Dynamic(func(*core.Scope) core.Node {
					keys := formatHotkeyKeycaps(hotkeyFn())
					caps := make([]core.Node, 0, len(keys))
					for _, k := range keys {
						caps = append(caps, keycapText(ctrl, k))
					}
					return hstack(core.Style{Gap: 5, AlignItems: core.AlignCenter}, caps...)
				}),
			},
		}
	}

	toolBtn := func(tool, label string, icon *core.SVG) core.Node {
		return core.View{
			TestID: "capture-tool-" + tool,
			Label:  label,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.CaptureConfig.Get().DefaultTool == tool
				bg := p.WellBg
				border := p.Line
				if active {
					bg = p.SoftFill(p.AccentCyan)
					border = p.SoftBorder(p.AccentCyan)
				}
				return core.Style{
					Width:          core.Pt(34),
					Height:         core.Pt(34),
					CornerRadius:   9,
					Background:     bg,
					BorderWidth:    1,
					BorderColor:    border,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
			},
			OnPress: func(core.PressEvent) {
				ctrl.UpdateCaptureConfig(func(cc *config.CaptureConfig) { cc.DefaultTool = tool }, "已切换默认标注工具")
			},
			Children: []core.Node{
				lucideIcon(icon, 15, func() core.Color {
					p := paletteFor(ctrl.IsDark.Get())
					if ctrl.CaptureConfig.Get().DefaultTool == tool {
						return p.AccentCyan
					}
					return p.Mid
				}),
			},
		}
	}

	// QA Fix #4: 6 color swatches identical to HUD (6th swatch has subtle gray border in Dark and deep charcoal in Light)
	swatchDot := func(idx int) core.Node {
		return core.View{
			TestID: fmt.Sprintf("capture-swatch-%d", idx),
			StyleFunc: func() core.Style {
				dark := ctrl.IsDark.Get()
				p := paletteFor(dark)
				hex := capture.PaletteSwatches(dark)[idx]
				col := parseCoreHex(hex)
				selected := strings.EqualFold(ctrl.CaptureConfig.Get().DefaultColor, hex)
				bw := core.Points(1)
				bc := p.Edge
				if selected {
					bw = 2
					bc = p.Text
				}
				return core.Style{
					Width:        core.Pt(20),
					Height:       core.Pt(20),
					CornerRadius: 10,
					Background:   col,
					BorderWidth:  bw,
					BorderColor:  bc,
				}
			},
			OnPress: func(core.PressEvent) {
				hex := capture.PaletteSwatches(ctrl.IsDark.Get())[idx]
				ctrl.UpdateCaptureConfig(func(cc *config.CaptureConfig) { cc.DefaultColor = hex }, "已更新默认标注颜色")
			},
		}
	}

	formatBtn := func(fmtKey, label string) core.Node {
		return core.View{
			TestID: "capture-format-" + fmtKey,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.CaptureConfig.Get().SaveFormat == fmtKey
				s := core.Style{
					Height:         core.Pt(26),
					Padding:        core.Symmetric(0, 12),
					CornerRadius:   7,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
				if active {
					s.Background = p.TabSelBg
				}
				return s
			},
			OnPress: func(core.PressEvent) {
				ctrl.UpdateCaptureConfig(func(cc *config.CaptureConfig) { cc.SaveFormat = fmtKey }, "已切换截图格式为 "+label)
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						col := p.Hint
						if ctrl.CaptureConfig.Get().SaveFormat == fmtKey {
							col = p.Text
						}
						return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: col}
					},
				},
			},
		}
	}

	return vstack(
		core.Style{Width: core.Pct(100), Gap: 14},
		// Header + Primary CTA
		vstack(
			core.Style{Gap: 8},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				core.Text{
					TestID:  "workspace-title",
					Content: "截图与贴图",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 23, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
					},
				},
				core.View{
					TestID: "btn-start-region-capture",
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Direction:      core.Row,
							Height:         core.Pt(34),
							Padding:        core.Symmetric(0, 16),
							CornerRadius:   10,
							Background:     p.SaveBg,
							Gap:            7,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					OnPress: func(core.PressEvent) { ctrl.StartRegionCapture(false) },
					Children: []core.Node{
						lucideIcon(lucide.Scan(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).SaveText }),
						core.Text{
							Content: "开始区域截图",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).SaveText}
							},
						},
					},
				},
			),
			core.Text{
				Content: "轻量极速：框选、画标注、一键复制保存，或直接钉在桌面对照参考。",
				StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
			},
			core.Show{
				When: func() bool { return !ctrl.CaptureStatus.Get().ScreenCaptureAccess },
				Then: func(*core.Scope) core.Node {
					return hstackDyn(
						func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{
								Padding:        core.Symmetric(9, 12),
								CornerRadius:   10,
								Background:     p.SoftFill(p.AccentAmber),
								BorderWidth:    1,
								BorderColor:    p.SoftBorder(p.AccentAmber),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Gap:            10,
							}
						},
						core.Text{
							Content: "尚未授予 macOS「屏幕录制」权限，开启后可瞬时冻结屏幕并精准框选。",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Text}
							},
						},
						core.View{
							TestID: "btn-grant-screen-capture",
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								return core.Style{
									Height:         core.Pt(26),
									Padding:        core.Symmetric(0, 10),
									CornerRadius:   7,
									Background:     p.AccentAmber,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
								}
							},
							OnPress: func(core.PressEvent) { ctrl.RequestScreenCapturePermission() },
							Children: []core.Node{
								core.Text{
									Content: "前往授权",
									Style:   core.Style{FontSize: 11, FontWeight: core.FontWeightBold, Color: core.RGB(0x0B101B)},
								},
							},
						},
					)
				},
			},
		),

		// 3 Hotkey rows (default F1 Region Capture, F3 Direct Pin, ⌘⇧H Toggle All Pins)
		vstack(
			core.Style{Width: core.Pct(100)},
			hotkeyRow("capture-hotkey-region", lucide.Scan(), func(p Palette) core.Color { return p.AccentCyan }, "区域截图与标注", "自动吸附窗口边界，选完弹出悬浮标注栏", func() string { return ctrl.CaptureConfig.Get().RegionHotkey }, func() { ctrl.StartRegionCapture(false) }),
			hotkeyRow("capture-hotkey-pin", lucide.Pin(), func(p Palette) core.Color { return p.AccentLavender }, "截屏并直接贴图（Pin）", "松手即浮于所有窗口之上，滚轮缩放、双击关闭", func() string { return ctrl.CaptureConfig.Get().PinHotkey }, func() { ctrl.StartRegionCapture(true) }),
			hotkeyRow("capture-hotkey-toggle", lucide.Layers(), func(p Palette) core.Color { return p.AccentMint }, "显示 / 隐藏全部贴图", "一键清场桌面，再次按下原地恢复", func() string { return ctrl.CaptureConfig.Get().TogglePinsHotkey }, ctrl.ToggleAllPins),
		),

		// Default annotation toolbar card
		vstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Padding:      core.All(14),
					CornerRadius: 14,
					Background:   p.CardBg,
					BorderWidth:  1,
					BorderColor:  p.Line,
					Gap:          12,
				}
			},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				core.Text{Content: "默认标注工具栏", StyleFunc: func() core.Style { return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
				core.Text{Content: "矩形 · 椭圆 · 箭头 · 画笔 · 马赛克 · 文字 · 序号", StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Hint} }},
			),
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				hstack(
					core.Style{Gap: 6, AlignItems: core.AlignCenter},
					toolBtn("rect", "矩形", lucide.Square()),
					toolBtn("ellipse", "椭圆", lucide.Circle()),
					toolBtn("arrow", "箭头", lucide.ArrowUpRight()),
					toolBtn("pen", "画笔", lucide.Pen()),
					toolBtn("mosaic", "马赛克", lucide.Grid2x2()),
					toolBtn("text", "文字", lucide.Type()),
					toolBtn("number", "序号", lucide.CircleDot()),
				),
				hstack(
					core.Style{Gap: 7, AlignItems: core.AlignCenter},
					swatchDot(0), swatchDot(1), swatchDot(2), swatchDot(3), swatchDot(4), swatchDot(5),
				),
			),
		),

		// Save directory & format row
		hstackDyn(
			func() core.Style {
				return core.Style{Height: core.Pt(46), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Borders: core.Edges{Bottom: 1}, BorderColor: paletteFor(ctrl.IsDark.Get()).Line}
			},
			hstack(
				core.Style{Gap: 9, AlignItems: core.AlignCenter},
				lucideIcon(lucide.Folder(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
				core.Text{Content: "保存目录与格式", StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
			),
			hstack(
				core.Style{Gap: 10, AlignItems: core.AlignCenter},
				core.View{
					OnPress: func(core.PressEvent) { ctrl.RevealScreenshotsDir() },
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string {
								dir := ctrl.CaptureConfig.Get().SaveDir
								if idx := strings.Index(dir, "/Desktop/"); idx >= 0 {
									return "~" + dir[idx:]
								}
								return filepath.Base(dir)
							},
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12, FontFamily: "SF Mono, Menlo, monospace", Color: paletteFor(ctrl.IsDark.Get()).Hint}
							},
						},
					},
				},
				hstackDyn(
					func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{Padding: core.All(3), CornerRadius: 9, Background: p.WellBg, BorderWidth: 1, BorderColor: p.Line, Gap: 2}
					},
					formatBtn("png", "PNG"),
					formatBtn("jpg", "JPG"),
				),
			),
		),

		// Active desktop pins section
		vstack(
			core.Style{Gap: 10, Width: core.Pct(100)},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				core.Text{
					TestID: "capture-pins-heading",
					ContentFunc: func() string {
						return fmt.Sprintf("当前桌面贴图（%d）", len(ctrl.CaptureStatus.Get().Pins))
					},
					StyleFunc: func() core.Style { return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Mid} },
				},
				core.View{
					TestID:  "btn-demo-pin",
					OnPress: func(core.PressEvent) { ctrl.OpenSamplePin("Tuck v3 色板参考") },
					Children: []core.Node{
						core.Text{
							Content: "+ 新建示例贴图",
							StyleFunc: func() core.Style { return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).AccentCyan} },
						},
					},
				},
			),
			core.Show{
				When: func() bool { return len(ctrl.CaptureStatus.Get().Pins) == 0 },
				Then: func(*core.Scope) core.Node {
					return hstackDyn(
						func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{
								Padding:        core.Symmetric(14, 16),
								CornerRadius:   12,
								Background:     p.WellBg,
								BorderWidth:    1,
								BorderColor:    p.Line,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
							}
						},
						core.Text{
							ContentFunc: func() string {
								return fmt.Sprintf("当前暂无置顶贴图，按 %s 或点击上方「开始区域截图」后选「贴图」即可钉在桌面。", formatHotkeyDisplay(ctrl.CaptureConfig.Get().PinHotkey))
							},
							StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
						},
					)
				},
				Else: func(*core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10},
						Children: []core.Node{
							core.Each(
								func() []capture.PinItem { return ctrl.CaptureStatus.Get().Pins },
								func(it capture.PinItem) string { return it.ID },
								func(_ *core.Scope, itemFn func() capture.PinItem, _ func() int) core.Node {
									item := itemFn()
									return hstackDyn(
										func() core.Style {
											p := paletteFor(ctrl.IsDark.Get())
											return core.Style{
												Width:          core.Pt(274),
												Padding:        core.All(10),
												CornerRadius:   12,
												Background:     p.CardBg,
												BorderWidth:    1,
												BorderColor:    p.Line,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifySpaceBetween,
												Gap:            10,
											}
										},
										hstack(
											core.Style{Gap: 10, AlignItems: core.AlignCenter, FlexGrow: 1, MinWidth: core.Pt(0)},
											core.View{
												StyleFunc: func() core.Style {
													p := paletteFor(ctrl.IsDark.Get())
													return core.Style{
														Width:          core.Pt(38),
														Height:         core.Pt(32),
														CornerRadius:   8,
														Background:     p.SoftFill(p.AccentLavender),
														BorderWidth:    1,
														BorderColor:    p.SoftBorder(p.AccentLavender),
														AlignItems:     core.AlignCenter,
														JustifyContent: core.JustifyCenter,
													}
												},
												Children: []core.Node{lucideIcon(lucide.Pin(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentLavender })},
											},
											vstack(
												core.Style{Gap: 2, MinWidth: core.Pt(0)},
												core.Text{Content: item.Title, StyleFunc: func() core.Style { return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
												core.Text{
													ContentFunc: func() string {
														it := itemFn()
														return fmt.Sprintf("%d×%d · %d%% · %s", it.Width, it.Height, it.ScalePct, boolText(it.Visible, "置顶", "已隐藏"))
													},
													StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
												},
											),
										),
										hstack(
											core.Style{Gap: 8, AlignItems: core.AlignCenter},
											core.View{
												TestID:  "pin-toggle-" + item.ID,
												OnPress: func(core.PressEvent) { ctrl.TogglePinVisible(item.ID) },
												Children: []core.Node{
													lucideIcon(lucide.Eye(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
												},
											},
											core.View{
												TestID:  "pin-copy-" + item.ID,
												OnPress: func(core.PressEvent) { ctrl.CopyPin(item.ID) },
												Children: []core.Node{
													lucideIcon(lucide.Copy(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
												},
											},
											core.View{
												TestID:  "pin-remove-" + item.ID,
												OnPress: func(core.PressEvent) { ctrl.RemovePin(item.ID) },
												Children: []core.Node{
													lucideIcon(lucide.X(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
												},
											},
										),
									)
								},
							),
						},
					}
				},
			},
		),
	)
}

// =========================================================================
// 4. KeepAwake Workspace (QA Fix #1: includes LidClosePolicy + strict release)
// =========================================================================

func renderKeepAwakeWorkspace(_ *core.Scope, ctrl *Controller) core.Node {
	presetTile := func(minutes int, label string, isIndef bool) core.Node {
		return core.View{
			TestID: fmt.Sprintf("keepawake-preset-%d", minutes),
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				kc := ctrl.KeepAwakeConfig.Get()
				st := ctrl.KeepAwakeStatus.Get()
				active := (st.Active && ((isIndef && st.Indefinite) || (!isIndef && !st.Indefinite && kc.DefaultDurationMin == minutes))) ||
					(!st.Active && kc.DefaultDurationMin == minutes)
				bg := p.CardBg
				border := p.Line
				if active {
					bg = p.SoftFill(p.AccentAmber)
					border = p.SoftBorder(p.AccentAmber)
				}
				return core.Style{
					FlexGrow:       1,
					FlexBasis:      core.Pt(0),
					Height:         core.Pt(42),
					CornerRadius:   11,
					Background:     bg,
					BorderWidth:    1,
					BorderColor:    border,
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Gap:            7,
				}
			},
			OnPress: func(core.PressEvent) { ctrl.StartKeepAwakeDuration(minutes) },
			Children: []core.Node{
				core.Show{
					When: func() bool { return isIndef },
					Then: func(*core.Scope) core.Node {
						return lucideIcon(lucide.Zap(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentAmber })
					},
					Else: func(*core.Scope) core.Node {
						return lucideIcon(lucide.Clock(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid })
					},
				},
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						kc := ctrl.KeepAwakeConfig.Get()
						col := p.Text
						if kc.DefaultDurationMin == minutes && ctrl.KeepAwakeStatus.Get().Active {
							col = p.AccentAmber
						}
						return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: col}
					},
				},
			},
		}
	}

	batteryThresholdOpts := []ui.Option[int]{
		{Value: 10, Label: "低于 10%"},
		{Value: 15, Label: "低于 15%"},
		{Value: 20, Label: "低于 20%"},
		{Value: 30, Label: "低于 30%"},
	}

	// QA Fix #1: Lid close policy options
	lidPolicyOpts := []ui.Option[string]{
		{Value: "system_default", Label: "跟随系统（合盖休眠）"},
		{Value: "ac_only", Label: "仅外接电源合盖保持"},
		{Value: "keep_background", Label: "合盖保持后台清醒"},
	}

	return vstack(
		core.Style{Width: core.Pct(100), Gap: 14},
		// Header + Master Toggle
		vstack(
			core.Style{Gap: 8},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				core.Text{
					TestID:  "workspace-title",
					Content: "防休眠",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 23, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
					},
				},
				hstack(
					core.Style{Gap: 10, AlignItems: core.AlignCenter},
					core.Text{
						Content: "保持清醒",
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							col := p.Mid
							if ctrl.KeepAwakeStatus.Get().Active {
								col = p.AccentAmber
							}
							return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: col}
						},
					},
					ui.Switch{
						TestID:   "keepawake-master-switch",
						Checked:  func() bool { return ctrl.KeepAwakeStatus.Get().Active },
						OnChange: ctrl.ToggleKeepAwake,
						Label:    "保持清醒",
					},
				),
			),
			core.Text{
				Content: "融入原生 KeepYouAwake 能力，调用 IOKit 电源断言，停止或退出时严格释放。",
				StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
			},
		),

		// Big countdown hero card
		vstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				border := p.Line
				if ctrl.KeepAwakeStatus.Get().Active {
					border = p.SoftBorder(p.AccentAmber)
				}
				return core.Style{
					Padding:      core.All(18),
					CornerRadius: 16,
					Background:   p.CardBg,
					BorderWidth:  1,
					BorderColor:  border,
					Gap:          12,
				}
			},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				vstack(
					core.Style{Gap: 4},
					core.Text{Content: "剩余保持清醒时间", StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint} }},
					core.Text{
						TestID: "keepawake-countdown-display",
						ContentFunc: func() string {
							return keepawake.FormatCountdown(ctrl.KeepAwakeStatus.Get())
						},
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							col := p.Mid
							if ctrl.KeepAwakeStatus.Get().Active {
								col = p.Text
							}
							return core.Style{FontSize: 28, FontWeight: core.FontWeightBold, FontFamily: "SF Mono, Menlo, monospace", Color: col}
						},
					},
				),
				hstackDyn(
					func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						acc := p.Hint
						if ctrl.KeepAwakeStatus.Get().Active {
							acc = p.AccentAmber
						}
						return core.Style{
							Height:       core.Pt(30),
							Padding:      core.Symmetric(0, 12),
							CornerRadius: 15,
							Background:   p.SoftFill(acc),
							BorderWidth:  1,
							BorderColor:  p.SoftBorder(acc),
							Gap:          6,
							AlignItems:   core.AlignCenter,
						}
					},
					lucideIcon(lucide.Coffee(), 14, func() core.Color {
						p := paletteFor(ctrl.IsDark.Get())
						if ctrl.KeepAwakeStatus.Get().Active {
							return p.AccentAmber
						}
						return p.Hint
					}),
					core.Text{
						TestID: "keepawake-assertion-badge",
						ContentFunc: func() string {
							st := ctrl.KeepAwakeStatus.Get()
							if !st.Active {
								return "未持有电源断言"
							}
							if st.AssertionKind == "system_only" {
								return "仅系统防休眠（允许熄屏）"
							}
							return "显示器 + 系统防休眠"
						},
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							col := p.Hint
							if ctrl.KeepAwakeStatus.Get().Active {
								col = p.AccentAmber
							}
							return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: col}
						},
					},
				),
			),
			// Progress bar
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Width:        core.Pct(100),
						Height:       core.Pt(6),
						CornerRadius: 3,
						Background:   paletteFor(ctrl.IsDark.Get()).WellBg,
						Overflow:     core.Hidden,
					}
				},
				Children: []core.Node{
					core.View{
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							prog := ctrl.KeepAwakeStatus.Get().Progress
							if prog < 0 {
								prog = 0
							}
							if prog > 1 {
								prog = 1
							}
							return core.Style{
								Width:        core.Pct(float32(prog * 100)),
								Height:       core.Pct(100),
								CornerRadius: 3,
								Background:   p.AccentAmber,
							}
						},
					},
				},
			},
			// Footer inside hero card
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				core.Text{
					TestID: "keepawake-restore-hint",
					ContentFunc: func() string {
						st := ctrl.KeepAwakeStatus.Get()
						if !st.Active {
							if st.LastMessage != "" {
								return st.LastMessage
							}
							return "点击下方时长或右上角开关即可立即防休眠"
						}
						if st.Indefinite {
							return "将持续保持清醒，直到你手动关闭或电量过低"
						}
						return fmt.Sprintf("预计 %s 自动恢复系统休眠策略", st.EndsAt.Format("15:04"))
					},
					StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
				},
				hstack(
					core.Style{Gap: 8, AlignItems: core.AlignCenter},
					core.View{
						TestID: "btn-keepawake-add15",
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{Height: core.Pt(28), Padding: core.Symmetric(0, 12), CornerRadius: 8, Background: p.FieldBg, BorderWidth: 1, BorderColor: p.Edge, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
						},
						OnPress: func(core.PressEvent) { ctrl.AddKeepAwakeMinutes(15) },
						Children: []core.Node{
							core.Text{Content: "+ 15 分钟", StyleFunc: func() core.Style { return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
						},
					},
					// P2 fix: visually disabled and non-interactive when KeepAwake is standby (00:00:00).
					core.View{
						TestID: "btn-keepawake-stop",
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							active := ctrl.KeepAwakeStatus.Get().Active
							if !active {
								return core.Style{
									Height:         core.Pt(28),
									Padding:        core.Symmetric(0, 12),
									CornerRadius:   8,
									Background:     p.WellBg,
									BorderWidth:    1,
									BorderColor:    p.Line,
									Opacity:        core.Alpha(0.42),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
								}
							}
							return core.Style{
								Height:         core.Pt(28),
								Padding:        core.Symmetric(0, 12),
								CornerRadius:   8,
								Background:     p.SoftFill(p.AccentCoral),
								BorderWidth:    1,
								BorderColor:    p.SoftBorder(p.AccentCoral),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						OnPress: func(core.PressEvent) {
							if ctrl.KeepAwakeStatus.Get().Active {
								ctrl.StopKeepAwake()
							}
						},
						Children: []core.Node{
							core.Text{
								Content: "立即停止",
								StyleFunc: func() core.Style {
									p := paletteFor(ctrl.IsDark.Get())
									col := p.Hint
									if ctrl.KeepAwakeStatus.Get().Active {
										col = p.AccentCoral
									}
									return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: col}
								},
							},
						},
					},
				),
			),
		),

		// 6 quick duration tiles (2 rows x 3 cols)
		vstack(
			core.Style{Gap: 8, Width: core.Pct(100)},
			core.Text{Content: "快速定时", StyleFunc: func() core.Style { return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Mid} }},
			hstack(core.Style{Gap: 10, Width: core.Pct(100)}, presetTile(15, "15 分钟", false), presetTile(30, "30 分钟", false), presetTile(60, "1 小时", false)),
			hstack(core.Style{Gap: 10, Width: core.Pct(100)}, presetTile(120, "2 小时", false), presetTile(300, "5 小时", false), presetTile(0, "直到手动关闭 ∞", true)),
		),

		// 4 smart guards (QA Fix #1: includes 合盖策略!)
		vstack(
			core.Style{Width: core.Pct(100)},
			// Guard 1: Low battery disable
			hstackDyn(
				func() core.Style {
					return core.Style{Height: core.Pt(46), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Borders: core.Edges{Bottom: 1}, BorderColor: paletteFor(ctrl.IsDark.Get()).Line}
				},
				hstack(
					core.Style{Gap: 9, AlignItems: core.AlignCenter},
					lucideIcon(lucide.Battery(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{Content: "电池电量过低时自动停用", StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
				),
				hstack(
					core.Style{Gap: 10, AlignItems: core.AlignCenter},
					ui.Select[int]{
						TestID:     "keepawake-battery-threshold",
						Options:    batteryThresholdOpts,
						Value:      func() int { return ctrl.KeepAwakeConfig.Get().LowBatteryThreshold },
						OnChange:   func(v int) { ctrl.UpdateKeepAwakeConfig(func(k *config.KeepAwakeConfig) { k.LowBatteryThreshold = v }, "已更新低电量停用阈值") },
						Style:      core.Style{Width: core.Pt(106), AlignSelf: core.AlignCenter},
						PopupStyle: core.Style{Width: core.Pt(114)},
					},
					ui.Switch{
						TestID:   "keepawake-lowbat-switch",
						Checked:  func() bool { return ctrl.KeepAwakeConfig.Get().LowBatteryDisable },
						OnChange: func(on bool) { ctrl.UpdateKeepAwakeConfig(func(k *config.KeepAwakeConfig) { k.LowBatteryDisable = on }, "已更新低电量保护") },
						Label:    "低电量保护",
					},
				),
			),
			// Guard 2: Allow display sleep
			hstackDyn(
				func() core.Style {
					return core.Style{Height: core.Pt(46), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Borders: core.Edges{Bottom: 1}, BorderColor: paletteFor(ctrl.IsDark.Get()).Line}
				},
				hstack(
					core.Style{Gap: 9, AlignItems: core.AlignCenter},
					lucideIcon(lucide.Monitor(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{Content: "允许关闭显示器（仅保持后台运行）", StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
				),
				ui.Switch{
					TestID:   "keepawake-allow-display-sleep",
					Checked:  func() bool { return ctrl.KeepAwakeConfig.Get().AllowDisplaySleep },
					OnChange: func(on bool) { ctrl.UpdateKeepAwakeConfig(func(k *config.KeepAwakeConfig) { k.AllowDisplaySleep = on }, "已更新熄屏策略") },
					Label:    "允许熄屏",
				},
			),
			// Guard 3: Auto enable on AC
			hstackDyn(
				func() core.Style {
					return core.Style{Height: core.Pt(46), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Borders: core.Edges{Bottom: 1}, BorderColor: paletteFor(ctrl.IsDark.Get()).Line}
				},
				hstack(
					core.Style{Gap: 9, AlignItems: core.AlignCenter},
					lucideIcon(lucide.Zap(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{Content: "接入外接电源时自动保持清醒", StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
				),
				ui.Switch{
					TestID:   "keepawake-auto-ac",
					Checked:  func() bool { return ctrl.KeepAwakeConfig.Get().AutoEnableOnAC },
					OnChange: func(on bool) { ctrl.UpdateKeepAwakeConfig(func(k *config.KeepAwakeConfig) { k.AutoEnableOnAC = on }, "已更新外接电源自动开启") },
					Label:    "外接电源自动开启",
				},
			),
			// Guard 4 (QA Fix #1): Lid Close Policy
			hstack(
				core.Style{Height: core.Pt(46), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				hstack(
					core.Style{Gap: 9, AlignItems: core.AlignCenter},
					lucideIcon(lucide.Laptop(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{Content: "合盖策略", StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
				),
				ui.Select[string]{
					TestID:     "keepawake-lid-policy",
					Options:    lidPolicyOpts,
					Value:      func() string { return ctrl.KeepAwakeConfig.Get().LidClosePolicy },
					OnChange:   func(v string) { ctrl.UpdateKeepAwakeConfig(func(k *config.KeepAwakeConfig) { k.LidClosePolicy = v }, "已更新合盖策略") },
					Style:      core.Style{Width: core.Pt(188), AlignSelf: core.AlignCenter},
					PopupStyle: core.Style{Width: core.Pt(196)},
				},
			),
		),
	)
}

// =========================================================================
// 5. Menu Bar Tray Popover (344 × 432 pt, QA Fix #3 top alignment & semantic colors)
// =========================================================================

func TrayPanelView(_ *core.Scope, ctrl *Controller, openMain func(), quitApp func()) core.Node {
	presetCell := func(minutes int, label string) core.Node {
		return core.View{
			TestID: fmt.Sprintf("tray-ka-%d", minutes),
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				kc := ctrl.KeepAwakeConfig.Get()
				active := ctrl.KeepAwakeStatus.Get().Active && kc.DefaultDurationMin == minutes
				s := core.Style{
					FlexGrow:       1,
					FlexBasis:      core.Pt(0),
					Height:         core.Pt(26),
					CornerRadius:   7,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
				if active {
					s.Background = p.SoftFill(p.AccentAmber)
					s.BorderWidth = 1
					s.BorderColor = p.SoftBorder(p.AccentAmber)
				}
				return s
			},
			OnPress: func(core.PressEvent) { ctrl.StartKeepAwakeDuration(minutes) },
			Children: []core.Node{
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						active := ctrl.KeepAwakeStatus.Get().Active && ctrl.KeepAwakeConfig.Get().DefaultDurationMin == minutes
						col := p.Mid
						w := core.FontWeightMedium
						if active {
							col = p.AccentAmber
							w = core.FontWeightBold
						}
						return core.Style{FontSize: 12, FontWeight: w, FontFamily: "SF Mono, Menlo, monospace", Color: col}
					},
				},
			},
		}
	}

	return vstackDyn(
		func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			return core.Style{
				FlexGrow:   1,
				Width:      core.Pct(100),
				Height:     core.Pct(100),
				Padding:    core.Edges{Left: 16, Right: 16, Top: 8, Bottom: 8},
				Background: p.BarBg,
				Gap:        10,
			}
		},
		// 1. Top bar (44pt) — QA Fix #3: crisp horizontal alignment & unified badge
		hstackDyn(
			func() core.Style {
				return core.Style{
					Height:         core.Pt(44),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
				}
			},
			hstack(
				core.Style{Gap: 8, AlignItems: core.AlignCenter},
				brandIconNode(24, "tray-brand-icon"),
				core.Text{
					TestID:  "tray-brand-title",
					Content: brand.AppName,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 16, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
					},
				},
				core.View{
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Height:         core.Pt(20),
							Padding:        core.Symmetric(0, 8),
							CornerRadius:   10,
							Background:     p.WellBg,
							BorderWidth:    1,
							BorderColor:    p.Line,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return fmt.Sprintf("%d 工具", ctrl.CorePluginCount()) },
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 11, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Hint}
							},
						},
					},
				},
			),
			hstack(
				core.Style{Gap: 6, AlignItems: core.AlignCenter},
				core.View{
					TestID: "tray-btn-theme",
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{Width: core.Pt(28), Height: core.Pt(28), CornerRadius: 8, Background: p.FieldBg, BorderWidth: 1, BorderColor: p.Line, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
					},
					OnPress: func(core.PressEvent) { ctrl.ToggleAppearance() },
					Children: []core.Node{
						core.Show{
							When: ctrl.IsDark.Get,
							Then: func(*core.Scope) core.Node { return lucideIcon(lucide.Sun(), 14, func() core.Color { return paletteFor(true).Mid }) },
							Else: func(*core.Scope) core.Node { return lucideIcon(lucide.Moon(), 14, func() core.Color { return paletteFor(false).Mid }) },
						},
					},
				},
				core.View{
					TestID: "tray-btn-expand-main",
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{Width: core.Pt(28), Height: core.Pt(28), CornerRadius: 8, Background: p.FieldBg, BorderWidth: 1, BorderColor: p.Line, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
					},
					OnPress: func(core.PressEvent) {
						if openMain != nil {
							openMain()
						}
					},
					Children: []core.Node{
						lucideIcon(lucide.ArrowUpRight(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					},
				},
			),
		),

		// 2. Dual quick-action tiles: Capture (cyan) + KeepAwake (amber)
		hstack(
			core.Style{Gap: 10, Width: core.Pct(100)},
			// Left tile: Region Capture
			core.View{
				TestID: "tray-tile-capture",
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						FlexGrow:       1,
						FlexBasis:      core.Pt(0),
						Height:         core.Pt(92),
						Padding:        core.All(12),
						CornerRadius:   14,
						Background:     p.SoftFill(p.AccentCyan),
						BorderWidth:    1,
						BorderColor:    p.SoftBorder(p.AccentCyan),
						Direction:      core.Column,
						JustifyContent: core.JustifySpaceBetween,
					}
				},
				OnPress: func(core.PressEvent) { ctrl.StartRegionCapture(false) },
				Children: []core.Node{
					hstack(
						core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						lucideIcon(lucide.Scan(), 18, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentCyan }),
						core.View{
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								return core.Style{Padding: core.Symmetric(2, 6), CornerRadius: 5, Background: p.KeyBg, BorderWidth: 1, BorderColor: p.Edge}
							},
							Children: []core.Node{
								core.Text{
									TestID: "tray-capture-hotkey",
									ContentFunc: func() string {
										return formatHotkeyDisplay(ctrl.CaptureConfig.Get().RegionHotkey)
									},
									StyleFunc: func() core.Style { return core.Style{FontSize: 10, FontWeight: core.FontWeightSemibold, FontFamily: "SF Mono, Menlo, monospace", Color: paletteFor(ctrl.IsDark.Get()).Mid} },
								},
							},
						},
					),
					vstack(
						core.Style{Gap: 2},
						core.Text{Content: "区域截图", StyleFunc: func() core.Style { return core.Style{FontSize: 14, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
						core.Text{
							ContentFunc: func() string {
								cnt := ctrl.CaptureStatus.Get().VisiblePinCount()
								if cnt > 0 {
									return fmt.Sprintf("%d 张贴图置顶中", cnt)
								}
								return "标注 · 复制 · 贴图"
							},
							StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
						},
					),
				},
			},
			// Right tile: KeepAwake
			core.View{
				TestID: "tray-tile-keepawake",
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					active := ctrl.KeepAwakeStatus.Get().Active
					bg := p.CardBg
					border := p.Line
					if active {
						bg = p.SoftFill(p.AccentAmber)
						border = p.SoftBorder(p.AccentAmber)
					}
					return core.Style{
						FlexGrow:       1,
						FlexBasis:      core.Pt(0),
						Height:         core.Pt(92),
						Padding:        core.All(12),
						CornerRadius:   14,
						Background:     bg,
						BorderWidth:    1,
						BorderColor:    border,
						Direction:      core.Column,
						JustifyContent: core.JustifySpaceBetween,
					}
				},
				OnPress: func(core.PressEvent) { ctrl.ToggleKeepAwake(!ctrl.KeepAwakeStatus.Get().Active) },
				Children: []core.Node{
					hstack(
						core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						lucideIcon(lucide.Coffee(), 18, func() core.Color {
							p := paletteFor(ctrl.IsDark.Get())
							if ctrl.KeepAwakeStatus.Get().Active {
								return p.AccentAmber
							}
							return p.Mid
						}),
						core.View{
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								col := p.Hint.Faded(0.4)
								if ctrl.KeepAwakeStatus.Get().Active {
									col = p.AccentAmber
								}
								return core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, Background: col}
							},
						},
					),
					vstack(
						core.Style{Gap: 2},
						core.Text{Content: "保持清醒", StyleFunc: func() core.Style { return core.Style{FontSize: 14, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
						core.Text{
							TestID: "tray-keepawake-sub",
							ContentFunc: func() string {
								st := ctrl.KeepAwakeStatus.Get()
								if st.Active {
									return "剩余 " + keepawake.FormatShortCountdown(st)
								}
								return "点击立即开启"
							},
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								col := p.Hint
								if ctrl.KeepAwakeStatus.Get().Active {
									col = p.AccentAmber
								}
								return core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, FontFamily: "SF Mono, Menlo, monospace", Color: col}
							},
						},
					),
				},
			},
		),

		// 3. KeepAwake 5-preset duration bar
		hstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Padding:      core.All(4),
					CornerRadius: 10,
					Background:   p.WellBg,
					BorderWidth:  1,
					BorderColor:  p.Line,
					Gap:          3,
				}
			},
			presetCell(30, "30m"),
			presetCell(60, "1h"),
			presetCell(120, "2h"),
			presetCell(300, "5h"),
			presetCell(0, "∞"),
		),

		// 4. MenuBar organizer row
		hstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Height:         core.Pt(56),
					Padding:        core.Symmetric(0, 12),
					CornerRadius:   12,
					Background:     p.CardBg,
					BorderWidth:    1,
					BorderColor:    p.Line,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
				}
			},
			hstack(
				core.Style{Gap: 10, AlignItems: core.AlignCenter},
				core.View{
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{Width: core.Pt(30), Height: core.Pt(30), CornerRadius: 8, Background: p.SoftFill(p.AccentMint), BorderWidth: 1, BorderColor: p.SoftBorder(p.AccentMint), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
					},
					Children: []core.Node{lucideIcon(lucide.PanelTop(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentMint })},
				},
				vstack(
					core.Style{Gap: 1},
					core.Text{Content: "顶栏收纳区", StyleFunc: func() core.Style { return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
					core.Text{
						ContentFunc: func() string {
							mc := ctrl.MenuBarConfig.Get()
							if mc.Collapsed {
								return fmt.Sprintf("已隐藏 %d 个图标", ctrl.MenuBarHiddenCount())
							}
							return "全部图标已展开"
						},
						StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
					},
				),
			),
			core.View{
				TestID: "tray-btn-menubar-toggle",
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{Height: core.Pt(28), Padding: core.Symmetric(0, 12), CornerRadius: 8, Background: p.SoftFill(p.AccentMint), BorderWidth: 1, BorderColor: p.SoftBorder(p.AccentMint), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
				},
				OnPress: func(core.PressEvent) { ctrl.ToggleMenuBarCollapsed() },
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							return boolText(ctrl.MenuBarConfig.Get().Collapsed, "展开", "收起")
						},
						StyleFunc: func() core.Style { return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).AccentMint} },
					},
				},
			},
		),

		// 5. Mouse Side-Button card
		vstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Padding:      core.All(12),
					CornerRadius: 12,
					Background:   p.CardBg,
					BorderWidth:  1,
					BorderColor:  p.Line,
					Gap:          10,
				}
			},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				hstack(
					core.Style{Gap: 9, AlignItems: core.AlignCenter},
					sideButtonsGlyph(ctrl, true, true),
					core.Text{Content: "鼠标侧键", StyleFunc: func() core.Style { return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
				),
				hstack(
					core.Style{Gap: 6, AlignItems: core.AlignCenter},
					core.View{StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						_, ok := ctrl.PrimaryDevice()
						col := p.Hint
						if ok {
							col = p.AccentMint
						}
						return core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: col}
					}},
					core.Text{
						TestID: "tray-device-name",
						ContentFunc: func() string {
							if d, ok := ctrl.PrimaryDevice(); ok {
								return d.Product
							}
							return "未检测到鼠标"
						},
						StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Mid} },
					},
				),
			),
			modeSegmentedControl(ctrl, true, "tray-mode-"),
		),

		// 6. Footer bar (38pt)
		hstackDyn(
			func() core.Style {
				return core.Style{
					Height:         core.Pt(38),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Borders:        core.Edges{Top: 1},
					BorderColor:    paletteFor(ctrl.IsDark.Get()).Line,
				}
			},
			core.View{
				TestID:  "tray-open-settings",
				Style:   core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter, FlexGrow: 1, Height: core.Pct(100)},
				OnPress: func(core.PressEvent) {
					if openMain != nil {
						openMain()
					}
				},
				Children: []core.Node{
					lucideIcon(lucide.Settings(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{
						Content: "打开 Tuck 主窗口",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Mid}
						},
					},
				},
			},
			hstack(
				core.Style{Gap: 10, AlignItems: core.AlignCenter},
				lucideIcon(lucide.ChevronRight(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
				core.View{StyleFunc: func() core.Style { return core.Style{Width: core.Pt(1), Height: core.Pt(14), Background: paletteFor(ctrl.IsDark.Get()).Line} }},
				core.View{
					TestID:  "tray-btn-quit",
					Style:   core.Style{Width: core.Pt(26), Height: core.Pt(26), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
					OnPress: func(core.PressEvent) {
						if quitApp != nil {
							quitApp()
						}
					},
					Children: []core.Node{
						lucideIcon(lucide.Power(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
					},
				},
			),
		),
	)
}

// =========================================================================
// 6. Plugin Hub Sheet ("+ 插件") & Advanced Diagnostics Sheet
// =========================================================================

func renderPluginHubModal(_ *core.Scope, ctrl *Controller) core.Node {
	capBadge := func(label string) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{Padding: core.Symmetric(3, 8), CornerRadius: 6, Background: p.SoftFill(p.AccentCyan), BorderWidth: 1, BorderColor: p.SoftBorder(p.AccentCyan)}
			},
			Children: []core.Node{
				core.Text{Content: label, StyleFunc: func() core.Style { return core.Style{FontSize: 11, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).AccentCyan} }},
			},
		}
	}

	return core.Show{
		When: ctrl.ShowPluginHub.Get,
		Then: func(*core.Scope) core.Node {
			return core.View{
				TestID: "plugin-hub-modal",
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Position:     core.Absolute,
						Left:         core.Pt(98),
						Bottom:       core.Pt(18),
						Width:        core.Pt(420),
						Padding:      core.All(16),
						CornerRadius: 16,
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
						core.Text{Content: "统一原生插件底座（无沙盒）", StyleFunc: func() core.Style { return core.Style{FontSize: 14, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
						core.View{
							TestID:  "btn-close-plugin-hub",
							OnPress: func(core.PressEvent) { ctrl.ShowPluginHub.Set(false) },
							Children: []core.Node{core.Text{Content: "完成", StyleFunc: func() core.Style { return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).AccentCyan} }}},
						},
					),
					hstack(
						core.Style{Gap: 6, Wrap: core.Wrap},
						capBadge("macOS 系统 API"),
						capBadge("本地文件直连"),
						capBadge("托盘组件"),
						capBadge("3D 舞台扩展"),
					),
					core.View{
						Style: core.Style{Direction: core.Column, Gap: 6},
						Children: []core.Node{
							core.Each(
								ctrl.Plugins.Get,
								func(s plugin.Snapshot) string { return s.ID },
								func(_ *core.Scope, snapFn func() plugin.Snapshot, _ func() int) core.Node {
									snap := snapFn()
									trackLabel := "内置原生"
									if snap.Track == plugin.TrackNativeExt {
										trackLabel = ".dylib 扩展"
									}
									return hstackDyn(
										func() core.Style {
											p := paletteFor(ctrl.IsDark.Get())
											return core.Style{Padding: core.Symmetric(8, 10), CornerRadius: 9, Background: p.WellBg, BorderWidth: 1, BorderColor: p.Line, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}
										},
										vstack(
											core.Style{Gap: 1},
											core.Text{Content: snap.Name, StyleFunc: func() core.Style { return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
											core.Text{Content: snap.ID, StyleFunc: func() core.Style { return core.Style{FontSize: 11, FontFamily: "SF Mono, Menlo, monospace", Color: paletteFor(ctrl.IsDark.Get()).Hint} }},
										),
										core.Text{
											Content: fmt.Sprintf("%s · v%s", trackLabel, snap.Version),
											StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Mid} },
										},
									)
								},
							),
						},
					},
					core.Text{
						Content: "外部扩展目录：" + brand.UserPluginsDir(),
						StyleFunc: func() core.Style { return core.Style{FontSize: 11, FontFamily: "SF Mono, Menlo, monospace", Color: paletteFor(ctrl.IsDark.Get()).Hint} },
					},
					hstack(
						core.Style{Gap: 8},
						core.View{
							TestID: "btn-open-plugins-dir",
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								return core.Style{FlexGrow: 1, Height: core.Pt(32), CornerRadius: 8, Background: p.FieldBg, BorderWidth: 1, BorderColor: p.Edge, Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
							},
							OnPress: func(core.PressEvent) { ctrl.OpenUserPluginsDir() },
							Children: []core.Node{
								lucideIcon(lucide.Folder(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
								core.Text{Content: "打开插件目录", StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
							},
						},
						core.View{
							TestID: "btn-rescan-plugins",
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								return core.Style{FlexGrow: 1, Height: core.Pt(32), CornerRadius: 8, Background: p.SaveBg, Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
							},
							OnPress: func(core.PressEvent) { ctrl.RescanExternalPlugins() },
							Children: []core.Node{
								lucideIcon(lucide.RefreshCw(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).SaveText }),
								core.Text{Content: "刷新插件目录", StyleFunc: func() core.Style { return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).SaveText} }},
							},
						},
					),
				},
			}
		},
	}
}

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
						Top:          core.Pt(50),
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
						core.Text{Content: "全局设置与诊断", StyleFunc: func() core.Style { return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
						core.View{
							TestID:  "btn-close-advanced",
							OnPress: func(core.PressEvent) { ctrl.ShowSettings.Set(false) },
							Children: []core.Node{core.Text{Content: "完成", StyleFunc: func() core.Style { return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).AccentCyan} }}},
						},
					),
					vstack(
						core.Style{Gap: 6},
						core.Text{Content: "外观主题", StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Mid} }},
						hstackDyn(
							func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								return core.Style{Padding: core.All(3), CornerRadius: 9, Background: p.WellBg, BorderWidth: 1, BorderColor: p.Line, Gap: 2}
							},
							appearanceBtn("跟随系统", core.AppearanceSystem, "system"),
							appearanceBtn("晴雪浅色", core.AppearanceLight, "light"),
							appearanceBtn("深海深色", core.AppearanceDark, "dark"),
						),
					),
					hstack(
						core.Style{Gap: 8},
						core.View{
							TestID: "btn-adv-accessibility",
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								return core.Style{FlexGrow: 1, Height: core.Pt(30), CornerRadius: 8, Background: p.FieldBg, BorderWidth: 1, BorderColor: p.Edge, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
							},
							OnPress: func(core.PressEvent) { ctrl.StartAccessibilityGuide() },
							Children: []core.Node{core.Text{Content: "辅助功能引导", StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Text} }}},
						},
						core.View{
							TestID: "btn-adv-input-monitoring",
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								return core.Style{FlexGrow: 1, Height: core.Pt(30), CornerRadius: 8, Background: p.FieldBg, BorderWidth: 1, BorderColor: p.Edge, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
							},
							OnPress: func(core.PressEvent) { ctrl.OpenInputMonitoringSettings() },
							Children: []core.Node{core.Text{Content: "输入监控设置", StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Text} }}},
						},
					),
					core.View{
						TestID: "btn-adv-reveal-config",
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{Width: core.Pct(100), Height: core.Pt(30), CornerRadius: 8, Background: p.FieldBg, BorderWidth: 1, BorderColor: p.Edge, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
						},
						OnPress: func(core.PressEvent) { ctrl.RevealConfigInFinder() },
						Children: []core.Node{core.Text{Content: "定位配置文件", StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Text} }}},
					},
					core.Text{
						ContentFunc: func() string {
							id := ctrl.EffectiveAppIdentity()
							bid := id.BundleID
							if bid == "" {
								bid = brand.BundleID + "（开发进程）"
							}
							return fmt.Sprintf("应用身份：%s v%s · %s", id.BundleName, brand.Version, bid)
						},
						StyleFunc: func() core.Style { return core.Style{FontSize: 11, FontFamily: "SF Mono, Menlo, monospace", Color: paletteFor(ctrl.IsDark.Get()).Mid} },
					},
					core.Text{
						ContentFunc: ctrl.ConfigReloadNote.Get,
						StyleFunc:   func() core.Style { return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
					},
				},
			}
		},
	}
}

func parseCoreHex(hex string) core.Color {
	c := capture.ParseHexColor(hex)
	return core.RGB(uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B))
}
