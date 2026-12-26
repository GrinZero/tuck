package uiapp

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"macos-toolkit/internal/brand"
	"macos-toolkit/internal/config"
	"macos-toolkit/internal/plugin"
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

// TrayIconView draws a crisp minimal geometric icon in the macOS menu bar
// that adapts automatically to light/dark menu bar appearance.
func TrayIconView(cx *core.Scope, ctrl *Controller) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			fg := core.RGB(0x1C1C1E)
			if cx.Dark() {
				fg = core.RGB(0xF5F5F7)
			}
			st := ctrl.SideStatus.Get()
			border := fg
			if st.LiveTapActive {
				border = core.RGB(0x34C759)
			}
			return core.Style{
				Width:          core.Pt(18),
				Height:         core.Pt(18),
				CornerRadius:   5,
				BorderWidth:    1.5,
				BorderColor:    border,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			}
		},
		Children: []core.Node{
			core.Text{
				Content: "⌘",
				StyleFunc: func() core.Style {
					fg := core.RGB(0x1C1C1E)
					if cx.Dark() {
						fg = core.RGB(0xF5F5F7)
					}
					return core.Style{
						FontSize:   11,
						FontWeight: core.FontWeightSemibold,
						Color:      fg,
					}
				},
			},
		},
	}
}

// TrayPanelView renders the lightweight menu bar popover shown on primary tray click.
func TrayPanelView(cx *core.Scope, ctrl *Controller, openSettings func()) core.Node {
	colors := ui.ColorsOf(cx)
	return vstackDyn(
		func() core.Style {
			return core.Style{
				FlexGrow:   1,
				Width:      core.Pct(100),
				Height:     core.Pct(100),
				Padding:    core.All(14),
				Gap:        10,
				Background: colors.Surface(),
			}
		},
		hstack(
			core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
			hstack(
				core.Style{Gap: 8, AlignItems: core.AlignCenter},
				core.View{
					StyleFunc: func() core.Style {
						return core.Style{
							Width:          core.Pt(24),
							Height:         core.Pt(24),
							CornerRadius:   6,
							Background:     colors.AccentFill(),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					Children: []core.Node{
						core.Text{
							Content: "TK",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 10, FontWeight: core.FontWeightBold, Color: colors.OnAccent()}
							},
						},
					},
				},
				core.Text{
					Content: brand.AppName,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: colors.Text()}
					},
				},
			),
			ui.Badge{
				TextFunc: func() string {
					if ctrl.SideStatus.Get().LiveTapActive {
						return "实时生效"
					}
					return "安全隔离"
				},
				VariantFunc: func() ui.BadgeVariant {
					if ctrl.SideStatus.Get().LiveTapActive {
						return ui.BadgeSuccess
					}
					return ui.BadgeWarn
				},
			},
		),
		vstackDyn(
			func() core.Style {
				return core.Style{
					Padding:      core.All(10),
					CornerRadius: 9,
					Background:   colors.Inset(),
					BorderWidth:  1,
					BorderColor:  colors.Border(),
					Gap:          8,
				}
			},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				core.Text{
					Content: "1 号插件 · 双侧键 3×2",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: colors.Text()}
					},
				},
				ui.Switch{
					Checked:  func() bool { return ctrl.SideConfig.Get().Enabled },
					OnChange: ctrl.ToggleSideChordEnabled,
					Label:    "启用 1 号插件",
				},
			),
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				core.Text{
					Content: "实时侧键拦截 (CGEventTap)",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: colors.Muted()}
					},
				},
				ui.Switch{
					Checked:  func() bool { return ctrl.SideConfig.Get().LiveCapture },
					Disabled: func() bool { return !ctrl.SideConfig.Get().Enabled },
					OnChange: ctrl.ToggleLiveCapture,
					Label:    "实时拦截",
				},
			),
		),
		core.Text{
			ContentFunc: func() string {
				if ctrl.opts.LegacyStatus.Detected {
					return fmt.Sprintf("检测到线上守护 PID %d · 已自动避让", ctrl.opts.LegacyStatus.PID)
				}
				return "滚轮中键 btn2 100% 物理直通 · HID 只读"
			},
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 11, Color: colors.Muted()}
			},
		},
		hstack(
			core.Style{Gap: 8},
			core.View{
				Style: core.Style{FlexGrow: 1},
				Children: []core.Node{
					ui.Button{
						Text:    "打开工具箱设置…",
						Variant: ui.ButtonPrimary,
						OnPress: openSettings,
					},
				},
			},
			ui.Button{
				Text:    "权限引导",
				Variant: ui.ButtonSecondary,
				OnPress: ctrl.StartAccessibilityGuide,
			},
		),
	)
}

// SettingsRootView renders the complete macOS Toolkit settings window.
func SettingsRootView(cx *core.Scope, ctrl *Controller) core.Node {
	colors := ui.ColorsOf(cx)
	return hstackDyn(
		func() core.Style {
			return core.Style{
				FlexGrow:   1,
				Width:      core.Pct(100),
				Height:     core.Pct(100),
				Background: colors.Background(),
			}
		},
		renderSidebar(cx, ctrl),
		core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Width:      core.Pt(1),
					Height:     core.Pct(100),
					Background: colors.Border(),
				}
			},
		},
		renderMainContent(cx, ctrl),
	)
}

func renderSidebar(cx *core.Scope, ctrl *Controller) core.Node {
	colors := ui.ColorsOf(cx)
	return vstackDyn(
		func() core.Style {
			return core.Style{
				Width:      core.Pt(256),
				Height:     core.Pct(100),
				Padding:    core.All(16),
				Gap:        16,
				Background: colors.Surface(),
			}
		},
		// Placeholder brand header
		hstack(
			core.Style{Gap: 10, AlignItems: core.AlignCenter},
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Width:          core.Pt(32),
						Height:         core.Pt(32),
						CornerRadius:   8,
						Background:     colors.AccentFill(),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				Children: []core.Node{
					core.Text{
						Content: "TK",
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   13,
								FontWeight: core.FontWeightBold,
								Color:      colors.OnAccent(),
							}
						},
					},
				},
			},
			vstack(
				core.Style{Gap: 2, FlexGrow: 1},
				hstack(
					core.Style{Gap: 6, AlignItems: core.AlignCenter},
					core.Text{
						TestID:  "brand-title",
						Content: brand.AppName,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: colors.Text()}
						},
					},
					ui.Badge{Text: "MVP", Variant: ui.BadgeAccent},
				),
				core.Text{
					Content: "NSGo 插件制菜单栏工具箱 · MIT",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 11, Color: colors.Muted()}
					},
				},
			),
		),

		// Plugin list section
		vstack(
			core.Style{Gap: 8, FlexGrow: 1},
			core.Text{
				Content: "已发现插件",
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: colors.Muted()}
				},
			},
			core.Each(ctrl.Plugins.Get, func(p plugin.Snapshot) string { return p.ID },
				func(_ *core.Scope, item func() plugin.Snapshot, _ func() int) core.Node {
					p := item()
					return core.View{
						TestID: "sidebar-plugin-" + p.ID,
						StyleFunc: func() core.Style {
							selected := ctrl.SelectedPluginID.Get() == p.ID
							bg := colors.Inset()
							border := colors.Border()
							if selected {
								bg = colors.Raised()
								border = colors.Accent()
							}
							return core.Style{
								Direction:    core.Column,
								Padding:      core.All(10),
								CornerRadius: 10,
								Background:   bg,
								BorderWidth:  1,
								BorderColor:  border,
								Gap:          4,
							}
						},
						OnPress: func(core.PressEvent) {
							ctrl.SelectedPluginID.Set(p.ID)
						},
						Children: []core.Node{
							hstack(
								core.Style{Gap: 6, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
								core.Text{
									ContentFunc: func() string { return item().Name },
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: colors.Text()}
									},
								},
								ui.Badge{
									TextFunc: func() string {
										if item().Enabled {
											return "已启用"
										}
										return "已停用"
									},
									VariantFunc: func() ui.BadgeVariant {
										if item().Enabled {
											return ui.BadgeSuccess
										}
										return ui.BadgeNeutral
									},
								},
							),
							hstack(
								core.Style{Gap: 6, AlignItems: core.AlignCenter},
								ui.Badge{Text: string(p.Track), Variant: ui.BadgeAccent},
								core.Text{
									Content: "v" + p.Version,
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 11, Color: colors.Muted()}
									},
								},
							),
						},
					}
				},
			),
			// Phase-2 nsgo-tsx track slot preview
			core.View{
				TestID: "sidebar-track-tsx",
				StyleFunc: func() core.Style {
					return core.Style{
						Direction:    core.Column,
						Padding:      core.All(10),
						CornerRadius: 10,
						Background:   colors.Inset(),
						BorderWidth:  1,
						BorderColor:  colors.Line(),
						Gap:          4,
					}
				},
				Children: []core.Node{
					hstack(
						core.Style{Gap: 6, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						core.Text{
							Content: "TSX 沙盒插件轨",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: colors.Muted()}
							},
						},
						ui.Badge{Text: "Phase 2", Variant: ui.BadgeNeutral},
					),
					core.Text{
						Content: "nsgo-tsx 签名沙盒接口已预留",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11, Color: colors.Faint()}
						},
					},
				},
			},
		),

		// Host system awareness cards (Accessibility + FrontmostApp)
		vstackDyn(
			func() core.Style {
				return core.Style{
					Padding:      core.All(10),
					CornerRadius: 10,
					Background:   colors.Inset(),
					BorderWidth:  1,
					BorderColor:  colors.Border(),
					Gap:          8,
				}
			},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				core.Text{
					Content: "辅助功能权限",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: colors.Text()}
					},
				},
				ui.Badge{
					TestID: "accessibility-badge",
					TextFunc: func() string {
						if ctrl.Accessibility.Get() == core.PermissionGranted {
							return "已授权"
						}
						return "未授权"
					},
					VariantFunc: func() ui.BadgeVariant {
						if ctrl.Accessibility.Get() == core.PermissionGranted {
							return ui.BadgeSuccess
						}
						return ui.BadgeWarn
					},
				},
			),
			ui.Button{
				TestID:  "btn-guide-accessibility",
				Text:    "打开权限引导",
				Variant: ui.ButtonSecondary,
				OnPress: ctrl.StartAccessibilityGuide,
			},
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{Height: core.Pt(1), Background: colors.Line()}
				},
			},
			vstack(
				core.Style{Gap: 2},
				core.Text{
					Content: "前台应用感知 (FrontmostApp)",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 11, FontWeight: core.FontWeightMedium, Color: colors.Muted()}
					},
				},
				core.Text{
					TestID: "frontmost-app-name",
					ContentFunc: func() string {
						fm := ctrl.Frontmost.Get()
						if fm.Name == "" && fm.BundleID == "" {
							return "等待检测…"
						}
						if fm.BundleID != "" && fm.BundleID != fm.Name {
							return fmt.Sprintf("%s (%s)", fm.Name, fm.BundleID)
						}
						return fm.Name
					},
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 11, Color: colors.Text()}
					},
				},
			),
		),
	)
}

func renderMainContent(cx *core.Scope, ctrl *Controller) core.Node {
	colors := ui.ColorsOf(cx)
	return ui.ScrollView{
		Style: core.Style{FlexGrow: 1, Height: core.Pct(100)},
		ContentStyle: core.Style{
			Padding: core.All(20),
			Gap:     16,
		},
		Children: []core.Node{
			renderHeaderCard(cx, ctrl, colors),
			renderLegacyIsolationBanner(cx, ctrl, colors),
			renderSlotMatrixCard(cx, ctrl, colors),
			renderSimulatorCard(cx, ctrl, colors),
			renderHardwareProbeCard(cx, ctrl, colors),
			renderActivityCard(cx, ctrl, colors),
		},
	}
}

func renderHeaderCard(_ *core.Scope, ctrl *Controller, colors ui.Colors) core.Node {
	return vstackDyn(
		func() core.Style {
			return core.Style{
				Padding:      core.All(16),
				CornerRadius: 12,
				Background:   colors.Surface(),
				BorderWidth:  1,
				BorderColor:  colors.Border(),
				Gap:          12,
			}
		},
		hstack(
			core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
			vstack(
				core.Style{Gap: 4, FlexGrow: 1},
				hstack(
					core.Style{Gap: 8, AlignItems: core.AlignCenter},
					core.Text{
						TestID:  "plugin-header-title",
						Content: "1 号原生插件 · 双侧键 3×2 和弦引擎",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 16, FontWeight: core.FontWeightBold, Color: colors.Text()}
						},
					},
					ui.Badge{Text: "nativeext · .dylib", Variant: ui.BadgeAccent},
					ui.Badge{
						TestID:  "middle-passthrough-badge",
						Text:    "中键 btn2 100% 物理直通",
						Variant: ui.BadgeSuccess,
					},
				),
				core.Text{
					Content: "通过 purego.Dlopen + 版本化 C ABI v1 动态加载，支持 6 槽自定义映射、JSON 配置热重载与只读 IOKit HID 探测。",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: colors.Muted()}
					},
				},
			),
		),
		hstack(
			core.Style{Gap: 16, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
			hstack(
				core.Style{Gap: 18, AlignItems: core.AlignCenter},
				hstack(
					core.Style{Gap: 8, AlignItems: core.AlignCenter},
					ui.Switch{
						TestID: "switch-plugin-enabled",
						Checked: func() bool {
							return ctrl.SideConfig.Get().Enabled
						},
						OnChange: ctrl.ToggleSideChordEnabled,
						Label:    "启用插件",
					},
					core.Text{
						Content: "启用插件",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: colors.Text()}
						},
					},
				),
				hstack(
					core.Style{Gap: 8, AlignItems: core.AlignCenter},
					ui.Switch{
						TestID: "switch-live-capture",
						Checked: func() bool {
							return ctrl.SideConfig.Get().LiveCapture
						},
						Disabled: func() bool {
							return !ctrl.SideConfig.Get().Enabled
						},
						OnChange: ctrl.ToggleLiveCapture,
						Label:    "实时侧键拦截",
					},
					core.Text{
						ContentFunc: func() string {
							st := ctrl.SideStatus.Get()
							if st.LiveTapActive {
								return "实时拦截 (CGEventTap 生效中)"
							}
							if ctrl.SideConfig.Get().LiveCapture {
								return "实时拦截 (待权限/未挂载)"
							}
							return "安全隔离模式 (不抢占线上鼠标)"
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: colors.Text()}
						},
					},
				),
			),
			hstack(
				core.Style{Gap: 8},
				ui.Button{
					TestID:  "btn-reload-config",
					Text:    "重载 JSON",
					Variant: ui.ButtonSecondary,
					OnPress: ctrl.ReloadConfigFromDisk,
				},
				ui.Button{
					TestID:  "btn-reveal-config",
					Text:    "定位 config.json",
					Variant: ui.ButtonOutline,
					OnPress: ctrl.RevealConfigInFinder,
				},
			),
		),
		core.Show{
			When: func() bool {
				return ctrl.BannerNotice.Get() != "" || ctrl.SideStatus.Get().LastError != ""
			},
			Then: func(*core.Scope) core.Node {
				return core.Text{
					TestID: "plugin-error-banner",
					ContentFunc: func() string {
						if n := ctrl.BannerNotice.Get(); n != "" {
							return "提示：" + n
						}
						return "插件提示：" + ctrl.SideStatus.Get().LastError
					},
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: colors.Warn()}
					},
				}
			},
		},
	)
}

func renderLegacyIsolationBanner(_ *core.Scope, ctrl *Controller, colors ui.Colors) core.Node {
	return core.Show{
		When: func() bool { return ctrl.opts.LegacyStatus.Detected },
		Then: func(*core.Scope) core.Node {
			return hstackDyn(
				func() core.Style {
					return core.Style{
						Padding:      core.Symmetric(10, 14),
						CornerRadius: 10,
						Background:   colors.Inset(),
						BorderWidth:  1,
						BorderColor:  colors.Warn(),
						AlignItems:   core.AlignCenter,
						Gap:          10,
					}
				},
				ui.Badge{Text: "线上守护避让", Variant: ui.BadgeWarn},
				core.Text{
					TestID: "legacy-helper-notice",
					Content: fmt.Sprintf(
						"检测到现有侧键进程 PID %d（%s）正在服役。本工具箱使用独立锁 %s，默认处于安全隔离模式，绝不抢占或中断线上使用。",
						ctrl.opts.LegacyStatus.PID, brand.LegacyHelperLockPath, brand.LockFilePath,
					),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: colors.Text(), FlexGrow: 1}
					},
				},
			)
		},
	}
}

type slotMeta struct {
	key      string
	gesture  string
	subtitle string
}

func renderSlotMatrixCard(cx *core.Scope, ctrl *Controller, colors ui.Colors) core.Node {
	rows := [][2]slotMeta{
		{
			{key: "up_tap", gesture: "▲ 上侧键 · 轻点", subtitle: "默认：Enter (return)"},
			{key: "up_hold", gesture: "▲ 上侧键 · 长按", subtitle: "默认：按住 Fn (hold:fn)"},
		},
		{
			{key: "down_tap", gesture: "▼ 下侧键 · 轻点", subtitle: "默认：Delete (delete)"},
			{key: "down_hold", gesture: "▼ 下侧键 · 长按", subtitle: "默认：22ch/s 连删 (repeat:delete)"},
		},
		{
			{key: "chord_tap", gesture: "▲+▼ 双键 · 同点", subtitle: "默认：F1 (f1)"},
			{key: "chord_hold", gesture: "▲+▼ 双键 · 同按", subtitle: "默认：ESC (escape)"},
		},
	}

	kindOptions := []ui.Option[config.SlotKind]{
		{Value: config.SlotKindKey, Label: "单键 / 组合键"},
		{Value: config.SlotKindHold, Label: "按住作修饰键 (hold:)"},
		{Value: config.SlotKindRepeat, Label: "按住连发 (repeat:)"},
		{Value: config.SlotKindPassthrough, Label: "物理放行 (passthrough)"},
	}

	renderSlotTile := func(meta slotMeta) core.Node {
		kindSig := ctrl.SlotKindSignals[meta.key]
		keySig := ctrl.SlotKeySignals[meta.key]
		return vstackDyn(
			func() core.Style {
				return core.Style{
					FlexGrow:     1,
					FlexBasis:    core.Pt(0),
					Padding:      core.All(12),
					CornerRadius: 10,
					Background:   colors.Inset(),
					BorderWidth:  1,
					BorderColor:  colors.Border(),
					Gap:          8,
				}
			},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
				vstack(
					core.Style{Gap: 2},
					core.Text{
						Content: meta.gesture,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: colors.Text()}
						},
					},
					core.Text{
						Content: meta.subtitle,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11, Color: colors.Muted()}
						},
					},
				),
				core.View{
					StyleFunc: func() core.Style {
						return core.Style{
							Padding:      core.Symmetric(3, 8),
							CornerRadius: 6,
							Background:   colors.Surface(),
							BorderWidth:  1,
							BorderColor:  colors.Border(),
						}
					},
					Children: []core.Node{
						core.Text{
							TestID: "slot-preview-" + meta.key,
							ContentFunc: func() string {
								return config.FormatSlotSpec(config.SlotSpec{
									Kind: kindSig.Get(),
									Key:  keySig.Get(),
								})
							},
							StyleFunc: func() core.Style {
								return core.Style{
									FontSize:   11,
									FontWeight: core.FontWeightMedium,
									Color:      colors.Code(),
								}
							},
						},
					},
				},
			),
			vstack(
				core.Style{Gap: 6},
				core.View{
					Style: core.Style{Width: core.Pct(100)},
					Children: []core.Node{
						ui.Select[config.SlotKind]{
							TestID:   "slot-kind-" + meta.key,
							Options:  kindOptions,
							Value:    kindSig.Get,
							OnChange: kindSig.Set,
						},
					},
				},
				core.View{
					Style: core.Style{Width: core.Pct(100)},
					Children: []core.Node{
						ui.Input{
							TestID:      "slot-key-" + meta.key,
							Placeholder: "按键或组合键，如 return / cmd+c / fn",
							Value:       keySig.Get,
							OnChange:    keySig.Set,
							Disabled: func() bool {
								return kindSig.Get() == config.SlotKindPassthrough
							},
						},
					},
				},
			),
		)
	}

	return vstackDyn(
		func() core.Style {
			return core.Style{
				Padding:      core.All(16),
				CornerRadius: 12,
				Background:   colors.Surface(),
				BorderWidth:  1,
				BorderColor:  colors.Border(),
				Gap:          12,
			}
		},
		vstack(
			core.Style{Gap: 2},
			core.Text{
				Content: "6 槽可视化和弦映射 (3×2)",
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: colors.Text()}
				},
			},
			core.Text{
				Content: "支持普通键 / 组合键（如 cmd+c）、hold: 修饰键、repeat: 连发与 passthrough 放行，保存后通过 config.json 热生效。",
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12, Color: colors.Muted()}
				},
			},
		),
		hstack(core.Style{Gap: 10}, renderSlotTile(rows[0][0]), renderSlotTile(rows[0][1])),
		hstack(core.Style{Gap: 10}, renderSlotTile(rows[1][0]), renderSlotTile(rows[1][1])),
		hstack(core.Style{Gap: 10}, renderSlotTile(rows[2][0]), renderSlotTile(rows[2][1])),

		// Timing parameters row
		hstack(
			core.Style{Gap: 10, AlignItems: core.AlignEnd},
			renderTimingInput(cx, colors, "▲ 长按阈值 (ms)", "input-up-hold-ms", ctrl.UpHoldMsText),
			renderTimingInput(cx, colors, "▼ 长按阈值 (ms)", "input-down-hold-ms", ctrl.DownHoldMsText),
			renderTimingInput(cx, colors, "连发间隔 (ms)", "input-repeat-ms", ctrl.RepeatMsText),
			renderTimingInput(cx, colors, "和弦长按 (ms)", "input-chord-hold-ms", ctrl.ChordHoldMsText),
		),

		// Save & reset action bar
		hstack(
			core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 10},
			core.Text{
				TestID:      "config-reload-note",
				ContentFunc: ctrl.ConfigReloadNote.Get,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 11, Color: colors.Muted(), FlexGrow: 1}
				},
			},
			hstack(
				core.Style{Gap: 8},
				ui.Button{
					TestID:  "btn-reset-defaults",
					Text:    "恢复默认预设",
					Variant: ui.ButtonSecondary,
					OnPress: ctrl.ResetDefaultPreset,
				},
				ui.Button{
					TestID:  "btn-save-config",
					Text:    "保存并热生效",
					Variant: ui.ButtonPrimary,
					OnPress: ctrl.SaveDraftConfig,
				},
			),
		),
	)
}

func renderTimingInput(_ *core.Scope, colors ui.Colors, label, testID string, sig *core.Signal[string]) core.Node {
	return vstack(
		core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 4},
		core.Text{
			Content: label,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 11, Color: colors.Muted()}
			},
		},
		ui.Input{
			TestID:   testID,
			Value:    sig.Get,
			OnChange: sig.Set,
		},
	)
}

func renderSimulatorCard(_ *core.Scope, ctrl *Controller, colors ui.Colors) core.Node {
	type simBtn struct {
		id       string
		label    string
		scenario string
	}
	buttons := []simBtn{
		{id: "sim-up-tap", label: "▲ 轻点", scenario: "up_tap"},
		{id: "sim-up-hold", label: "▲ 长按", scenario: "up_hold"},
		{id: "sim-down-tap", label: "▼ 轻点", scenario: "down_tap"},
		{id: "sim-down-hold", label: "▼ 连删", scenario: "down_hold"},
		{id: "sim-chord-tap", label: "▲+▼ 同点", scenario: "chord_tap"},
		{id: "sim-chord-hold", label: "▲+▼ 同按", scenario: "chord_hold"},
		{id: "sim-middle", label: "中键 btn2", scenario: "middle_click"},
	}

	btnNodes := make([]core.Node, 0, len(buttons))
	for _, b := range buttons {
		sc := b.scenario
		btnNodes = append(btnNodes, ui.Button{
			TestID:  b.id,
			Text:    b.label,
			Variant: ui.ButtonSecondary,
			OnPress: func() { ctrl.RunSimulation(sc) },
		})
	}

	return vstackDyn(
		func() core.Style {
			return core.Style{
				Padding:      core.All(16),
				CornerRadius: 12,
				Background:   colors.Surface(),
				BorderWidth:  1,
				BorderColor:  colors.Border(),
				Gap:          10,
			}
		},
		hstack(
			core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
			core.Text{
				Content: "3×2 状态机隔离验证台 (Dry-Run)",
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: colors.Text()}
				},
			},
			ui.Badge{Text: "直接调用 .dylib · 不发系统按键", Variant: ui.BadgeNeutral},
		),
		hstack(core.Style{Gap: 6}, btnNodes...),
		core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Padding:      core.Symmetric(8, 12),
					CornerRadius: 8,
					Background:   colors.Inset(),
					BorderWidth:  1,
					BorderColor:  colors.Line(),
				}
			},
			Children: []core.Node{
				core.Text{
					TestID:      "sim-output",
					ContentFunc: ctrl.SimOutput.Get,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: colors.Text()}
					},
				},
			},
		},
	)
}

func renderHardwareProbeCard(_ *core.Scope, ctrl *Controller, colors ui.Colors) core.Node {
	return vstackDyn(
		func() core.Style {
			return core.Style{
				Padding:      core.All(16),
				CornerRadius: 12,
				Background:   colors.Surface(),
				BorderWidth:  1,
				BorderColor:  colors.Border(),
				Gap:          10,
			}
		},
		hstack(
			core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
			hstack(
				core.Style{Gap: 8, AlignItems: core.AlignCenter},
				core.Text{
					Content: "只读 IOKit HID 外设探测",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: colors.Text()}
					},
				},
				ui.Badge{Text: "只读 · 不改硬件 DPI", Variant: ui.BadgeSuccess},
			),
			ui.Button{
				TestID:  "btn-probe-devices",
				Text:    "重新探测",
				Variant: ui.ButtonSecondary,
				OnPress: ctrl.ProbeDevices,
			},
		),
		core.Show{
			When: func() bool { return len(ctrl.Devices.Get()) == 0 },
			Then: func(*core.Scope) core.Node {
				return core.Text{
					TestID:  "hid-empty-text",
					Content: "当前未检测到外部鼠标或罗技 HID 外设（内置触控板已自动过滤）。",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: colors.Muted()}
					},
				}
			},
			Else: func(*core.Scope) core.Node {
				return vstack(
					core.Style{Gap: 6},
					core.Each(ctrl.Devices.Get,
						func(d HIDDevice) string { return d.VendorIDHex + ":" + d.ProductIDHex + ":" + d.Product },
						func(_ *core.Scope, item func() HIDDevice, _ func() int) core.Node {
							d := item()
							bat := ""
							if d.BatteryPercent != nil {
								bat = fmt.Sprintf(" · 电量 %d%%", *d.BatteryPercent)
							}
							return hstackDyn(
								func() core.Style {
									return core.Style{
										Padding:        core.Symmetric(8, 12),
										CornerRadius:   8,
										Background:     colors.Inset(),
										BorderWidth:    1,
										BorderColor:    colors.Line(),
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
									}
								},
								vstack(
									core.Style{Gap: 2},
									hstack(
										core.Style{Gap: 6, AlignItems: core.AlignCenter},
										core.Text{
											Content: d.Product,
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: colors.Text()}
											},
										},
										core.Show{
											When: func() bool { return d.IsM575 },
											Then: func(*core.Scope) core.Node {
												return ui.Badge{Text: "ERGO M575", Variant: ui.BadgeAccent}
											},
										},
									),
									core.Text{
										Content: fmt.Sprintf("%s · VID %s / PID %s · %s%s", d.Manufacturer, d.VendorIDHex, d.ProductIDHex, d.Transport, bat),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 11, Color: colors.Muted()}
										},
									},
								),
								ui.Badge{Text: "只读", Variant: ui.BadgeNeutral},
							)
						},
					),
				)
			},
		},
	)
}

func renderActivityCard(_ *core.Scope, ctrl *Controller, colors ui.Colors) core.Node {
	return vstackDyn(
		func() core.Style {
			return core.Style{
				Padding:      core.All(14),
				CornerRadius: 12,
				Background:   colors.Surface(),
				BorderWidth:  1,
				BorderColor:  colors.Border(),
				Gap:          8,
			}
		},
		hstack(
			core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
			core.Text{
				Content: "运行事件与热重载日志",
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: colors.Text()}
				},
			},
			core.Text{
				ContentFunc: func() string {
					st := ctrl.SideStatus.Get()
					return fmt.Sprintf("拦截 %d · 动作 %d · 中键放行 %d", st.InterceptedCount, st.ActionCount, st.MiddlePassthroughCount)
				},
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 11, Color: colors.Muted()}
				},
			},
		),
		core.Text{
			TestID: "activity-log-text",
			ContentFunc: func() string {
				lines := ctrl.ActivityLog.Get()
				if len(lines) == 0 {
					return "暂无事件日志。"
				}
				return strings.Join(lines[:min(len(lines), 6)], "\n")
			},
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 11, Color: colors.Muted()}
			},
		},
	)
}
