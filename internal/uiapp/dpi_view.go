package uiapp

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/pocketlake/tuck/internal/brand"
)

// renderDPIWorkspace renders the restrained, Dark/Light native Mouse DPI
// workspace (HID++ 2.0) in the right 592pt column of Tuck's main window.
func renderDPIWorkspace(cx *core.Scope, ctrl *Controller) core.Node {
	return ui.ScrollView{
		Style: core.Style{FlexGrow: 1, Height: core.Pct(100)},
		ContentStyle: core.Style{
			Padding: core.Edges{Left: 36, Right: 36, Top: 24, Bottom: 22},
		},
		Children: []core.Node{
			// 1. Header: Title + Refresh action + self-explanatory status subtitle
			vstack(
				core.Style{Gap: 8, Margin: core.Edges{Bottom: 14}},
				hstack(
					core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					core.Text{
						TestID:  "dpi-workspace-title",
						Content: "鼠标 DPI",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 24, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
					core.View{
						TestID: "btn-dpi-refresh",
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							s := core.Style{
								Direction:    core.Row,
								Height:       core.Pt(32),
								Padding:      core.Symmetric(0, 12),
								CornerRadius: 9,
								Background:   p.WellBg,
								BorderWidth:  1,
								BorderColor:  p.Line,
								Gap:          6,
								AlignItems:   core.AlignCenter,
							}
							if ctrl.DPIBusy.Get() {
								s.Opacity = core.Alpha(0.55)
							}
							return s
						},
						OnPress: func(core.PressEvent) {
							ctrl.RefreshDPIDevices()
						},
						Children: []core.Node{
							lucideIcon(lucide.RefreshCw(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
							core.Text{
								ContentFunc: func() string {
									if ctrl.DPIBusy.Get() {
										return "读取中…"
									}
									if ctrl.DPIPermissionDenied.Get() {
										return "重新检测"
									}
									return "重新读取"
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Mid}
								},
							},
						},
					},
				),
				core.Text{
					TestID: "dpi-workspace-subtitle",
					ContentFunc: func() string {
						if errMsg := ctrl.DPIErrorNote.Get(); errMsg != "" {
							return errMsg
						}
						return ctrl.DPIStatusNote.Get()
					},
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						col := p.Hint
						if ctrl.DPIErrorNote.Get() != "" || ctrl.DPIPermissionDenied.Get() {
							col = p.Warn
						}
						return core.Style{FontSize: 13, Color: col}
					},
				},
			),

			// 2. Detected Logitech HID++ 2.0 device selector strip
			renderDPIDeviceStrip(cx, ctrl),

			// 3. Main DPI control body, TCC permission guidance card, or empty state
			core.Dynamic(func(dcx *core.Scope) core.Node {
				dev, ok := ctrl.SelectedDPIDevice()
				if ctrl.DPIPermissionDenied.Get() && (!ok || !dev.HIDPPSupported) {
					return renderDPIPermissionDeniedCard(ctrl, ok, dev)
				}
				if !ok || !dev.HIDPPSupported {
					return renderDPIEmptyState(ctrl, ok, dev)
				}
				return renderDPIControlsBody(dcx, ctrl, dev)
			}),
		},
	}
}

func renderDPIDeviceStrip(_ *core.Scope, ctrl *Controller) core.Node {
	return core.Dynamic(func(*core.Scope) core.Node {
		devs := ctrl.DPIDevices.Get()
		if len(devs) == 0 {
			return core.Group(nil)
		}
		selKey := ctrl.SelectedDPIKey.Get()
		if selKey == "" {
			selKey = devs[0].DeviceKey
		}

		chips := make([]core.Node, 0, len(devs))
		for i, d := range devs {
			dev := d
			selected := dev.DeviceKey == selKey
			chips = append(chips, core.View{
				TestID: fmt.Sprintf("dpi-device-pill-%d", i),
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					s := core.Style{
						Direction:      core.Row,
						FlexGrow:       1,
						FlexBasis:      core.Pt(0),
						Height:         core.Pt(44),
						Padding:        core.Symmetric(0, 14),
						CornerRadius:   11,
						Gap:            10,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						BorderWidth:    1,
					}
					if dev.PermissionDenied {
						s.Background = p.SoftFill(p.AccentAmber)
						s.BorderColor = p.SoftBorder(p.AccentAmber)
					} else if selected {
						s.Background = p.TintBg
						s.BorderColor = p.Ring
					} else {
						s.Background = p.WellBg
						s.BorderColor = p.Line
					}
					return s
				},
				OnPress: func(core.PressEvent) {
					ctrl.SelectDPIDevice(dev.DeviceKey)
				},
				Children: []core.Node{
					hstack(
						core.Style{Gap: 9, AlignItems: core.AlignCenter},
						func() core.Node {
							if dev.PermissionDenied {
								return lucideIcon(lucide.ShieldAlert(), 16, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentAmber })
							}
							return lucideIcon(lucide.Mouse(), 16, func() core.Color {
								p := paletteFor(ctrl.IsDark.Get())
								if selected {
									return p.Blue
								}
								return p.Hint
							})
						}(),
						core.Text{
							Content: dev.Product,
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								col := p.Mid
								w := core.FontWeightMedium
								if selected || dev.PermissionDenied {
									col = p.Text
									w = core.FontWeightSemibold
								}
								return core.Style{FontSize: 13, FontWeight: w, Color: col}
							},
						},
					),
					core.Text{
						ContentFunc: func() string {
							if dev.PermissionDenied {
								return "需输入监控权限"
							}
							if dev.HIDPPSupported && dev.CurrentDPI > 0 {
								return fmt.Sprintf("%d DPI", dev.CurrentDPI)
							}
							return "未就绪"
						},
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							col := p.Hint
							if dev.PermissionDenied {
								col = p.AccentAmber
							} else if selected && dev.HIDPPSupported {
								col = p.Blue
							}
							return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: col}
						},
					},
				},
			})
		}

		return hstack(
			core.Style{Gap: 10, Margin: core.Edges{Bottom: 14}},
			chips...,
		)
	})
}

func renderDPIPermissionDeniedCard(ctrl *Controller, hasDevice bool, dev DPIDevice) core.Node {
	id := ctrl.EffectiveAppIdentity()
	ioRet := ctrl.DPIPermissionIOReturn.Get()
	codeTag := "ListenEvent 未授权"
	if ioRet != "" {
		codeTag = fmt.Sprintf("TCC 拒绝 · %s", ioRet)
	}

	desc := "macOS 拒绝了 Tuck 打开罗技 HID++ 2.0 硬件通道（IOHIDDeviceOpen 被系统输入监控拦截）。请在「系统设置 → 隐私与安全性 → 输入监控」中允许当前 Tuck，完成后点击「重新检测」。"
	if hasDevice && dev.Product != "" {
		desc = fmt.Sprintf("已检测到 %s（%s），但 macOS 拒绝了 Tuck 打开 HID++ 2.0 硬件通道。请在「系统设置 → 隐私与安全性 → 输入监控」中允许当前 Tuck，完成后点击「重新检测」。",
			dev.Product, FriendlyTransport(dev.Transport))
	}

	bundleLabel := id.BundleID
	if bundleLabel == "" {
		bundleLabel = fmt.Sprintf("未打包开发进程（预期 %s）", brand.BundleID)
	}
	signBadge := "已签名"
	switch id.SigningMode {
	case "adhoc":
		signBadge = "Ad-hoc 签名"
	case "unsigned":
		signBadge = "未签名"
	}
	appPath := id.BundlePath
	if !id.IsBundledApp && id.ExecutablePath != "" {
		appPath = id.ExecutablePath
	}

	return vstackDyn(
		func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			return core.Style{
				Width:        core.Pct(100),
				Padding:      core.All(22),
				CornerRadius: 14,
				Background:   p.CardBg,
				BorderWidth:  1,
				BorderColor:  p.SoftBorder(p.AccentAmber),
				Gap:          15,
			}
		},
		// 1. Icon + Title + TCC code tag
		hstack(
			core.Style{Gap: 12, AlignItems: core.AlignCenter},
			core.View{
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Width:          core.Pt(38),
						Height:         core.Pt(38),
						CornerRadius:   10,
						Background:     p.SoftFill(p.AccentAmber),
						BorderWidth:    1,
						BorderColor:    p.SoftBorder(p.AccentAmber),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				Children: []core.Node{
					lucideIcon(lucide.ShieldAlert(), 19, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentAmber }),
				},
			},
			vstack(
				core.Style{Gap: 4, FlexGrow: 1},
				hstack(
					core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
					core.Text{
						TestID:  "dpi-permission-title",
						Content: "需要「输入监控」权限",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 16, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{
								Padding:      core.Symmetric(3, 8),
								CornerRadius: 6,
								Background:   p.SoftFill(p.AccentAmber),
								BorderWidth:  1,
								BorderColor:  p.SoftBorder(p.AccentAmber),
							}
						},
						Children: []core.Node{
							core.Text{
								TestID:  "dpi-permission-code",
								Content: codeTag,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   11,
										FontWeight: core.FontWeightSemibold,
										FontFamily: "SF Mono, Menlo, monospace",
										Color:      paletteFor(ctrl.IsDark.Get()).AccentAmber,
									}
								},
							},
						},
					},
				),
				core.Text{
					Content: "隐私与安全性 → 输入监控（Input Monitoring）",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
					},
				},
			),
		),

		// 2. Concise explanation
		core.Text{
			TestID:  "dpi-permission-desc",
			Content: desc,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Mid}
			},
		},

		// 3. Running App Identity Card (Bundle ID + Path + Signing)
		vstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Padding:      core.Symmetric(11, 14),
					CornerRadius: 10,
					Background:   p.WellBg,
					BorderWidth:  1,
					BorderColor:  p.Line,
					Gap:          6,
				}
			},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
				hstack(
					core.Style{Gap: 7, AlignItems: core.AlignCenter},
					lucideIcon(lucide.AppWindowMac(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Blue }),
					core.Text{
						Content: fmt.Sprintf("%s v%s", id.BundleName, brand.Version),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
					core.Text{
						TestID:  "dpi-app-bundle-id",
						Content: bundleLabel,
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							col := p.Blue
							if id.BundleID == "" {
								col = p.Warn
							}
							return core.Style{FontSize: 11, FontFamily: "SF Mono, Menlo, monospace", Color: col}
						},
					},
				),
				core.View{
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Padding:      core.Symmetric(2, 7),
							CornerRadius: 5,
							Background:   p.KeyBg,
							BorderWidth:  1,
							BorderColor:  p.Line,
						}
					},
					Children: []core.Node{
						core.Text{
							Content: signBadge,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Hint}
							},
						},
					},
				},
			),
			core.Show{
				When: func() bool { return appPath != "" },
				Then: func(*core.Scope) core.Node {
					return core.Text{
						TestID:  "dpi-app-path",
						Content: appPath,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11, FontFamily: "SF Mono, Menlo, monospace", Color: paletteFor(ctrl.IsDark.Get()).Hint}
						},
					}
				},
			},
			core.Text{
				Content: "说明：v0.3.1 起包标识为 dev.pocketlake.tuck（0.3.0 旧版为 dev.grinzero.tuck）。若升级或本地重打包后仍被拦截，请移除旧条目再重新勾选。",
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Hint}
				},
			},
		),

		// 4. Primary & Secondary Actions
		hstack(
			core.Style{Gap: 10, AlignItems: core.AlignCenter},
			core.View{
				TestID: "btn-dpi-open-input-monitoring",
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Direction:      core.Row,
						Height:         core.Pt(36),
						Padding:        core.Symmetric(0, 16),
						CornerRadius:   9,
						Background:     p.SaveBg,
						Gap:            7,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				OnPress: func(core.PressEvent) {
					ctrl.OpenInputMonitoringSettings()
				},
				Children: []core.Node{
					lucideIcon(lucide.ExternalLink(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).SaveText }),
					core.Text{
						Content: "打开输入监控设置",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).SaveText}
						},
					},
				},
			},
			core.View{
				TestID: "btn-dpi-recheck",
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					s := core.Style{
						Direction:      core.Row,
						Height:         core.Pt(36),
						Padding:        core.Symmetric(0, 14),
						CornerRadius:   9,
						Background:     p.WellBg,
						BorderWidth:    1,
						BorderColor:    p.Line,
						Gap:            6,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
					if ctrl.DPIBusy.Get() {
						s.Opacity = core.Alpha(0.55)
					}
					return s
				},
				OnPress: func(core.PressEvent) {
					ctrl.RefreshDPIDevices()
				},
				Children: []core.Node{
					lucideIcon(lucide.RefreshCw(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{
						Content: "重新检测",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
				},
			},
		),
	)
}

func renderDPIEmptyState(ctrl *Controller, hasDevice bool, dev DPIDevice) core.Node {
	title := "未检测到支持 HID++ 2.0 的罗技鼠标"
	desc := "确认 ERGO M575 / Pebble 等罗技蓝牙鼠标已连接，轻移鼠标唤醒后点击右上角「重新读取」。"
	if hasDevice {
		title = fmt.Sprintf("已检测到 %s，但暂未读取到 DPI", dev.Product)
		desc = "鼠标可能处于浅休眠状态，请轻移鼠标唤醒后再点「重新读取」。"
	}
	return vstackDyn(
		func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			return core.Style{
				Padding:        core.All(28),
				CornerRadius:   14,
				Background:     p.TintBg,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            10,
			}
		},
		lucideIcon(lucide.Radio(), 26, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Blue }),
		core.Text{
			TestID:  "dpi-empty-title",
			Content: title,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
			},
		},
		core.Text{
			Content: desc,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Hint}
			},
		},
	)
}

func renderDPIControlsBody(_ *core.Scope, ctrl *Controller, dev DPIDevice) core.Node {
	presets := DPIPresetsFor(dev)
	minVal := float64(dev.MinDPI)
	maxVal := float64(dev.MaxDPI)
	if maxVal <= minVal {
		minVal, maxVal = 100, 2000
	}
	stepVal := float64(dev.Step)
	if stepVal <= 0 {
		stepVal = 50
	}

	presetChip := func(dpi int) core.Node {
		return core.View{
			TestID: fmt.Sprintf("dpi-preset-%d", dpi),
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				curDraft := int(ctrl.DraftDPI.Get() + 0.5)
				active := curDraft == dpi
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
			OnPress: func(core.PressEvent) {
				ctrl.ApplyPresetDPI(dpi)
			},
			Children: []core.Node{
				core.Text{
					Content: fmt.Sprintf("%d", dpi),
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						curDraft := int(ctrl.DraftDPI.Get() + 0.5)
						col := p.Hint
						w := core.FontWeightMedium
						if curDraft == dpi {
							col = p.Text
							w = core.FontWeightSemibold
						}
						return core.Style{FontSize: 13, FontWeight: w, Color: col}
					},
				},
			},
		}
	}

	presetNodes := make([]core.Node, 0, len(presets))
	for _, pDPI := range presets {
		presetNodes = append(presetNodes, presetChip(pDPI))
	}

	persistenceTag := "断电易失"
	if dev.OnboardProfilesSupported {
		persistenceTag = "支持板载 0x8100"
	}

	return vstack(
		core.Style{Width: core.Pct(100), Gap: 15},

		// Hero DPI readout + native Slider surface
		vstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Padding:      core.Edges{Top: 18, Bottom: 16, Left: 20, Right: 20},
					CornerRadius: 14,
					Background:   p.TintBg,
					Gap:          12,
				}
			},
			// Big DPI number + sync status pill
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				hstack(
					core.Style{Gap: 8, AlignItems: core.AlignEnd},
					core.Text{
						TestID: "dpi-value-readout",
						ContentFunc: func() string {
							return fmt.Sprintf("%d", int(ctrl.DraftDPI.Get()+0.5))
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 34, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
					core.Text{
						Content: "DPI",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Mid, Margin: core.Edges{Bottom: 5}}
						},
					},
				),
				hstack(
					core.Style{Gap: 6, AlignItems: core.AlignCenter},
					core.Show{
						When: func() bool {
							return int(ctrl.DraftDPI.Get()+0.5) == dev.CurrentDPI
						},
						Then: func(*core.Scope) core.Node {
							return lucideIcon(lucide.CircleCheck(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Connected })
						},
						Else: func(*core.Scope) core.Node {
							return lucideIcon(lucide.SlidersHorizontal(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Blue })
						},
					},
					core.Text{
						TestID: "dpi-sync-status",
						ContentFunc: func() string {
							draft := int(ctrl.DraftDPI.Get() + 0.5)
							if draft == dev.CurrentDPI {
								return "硬件已生效"
							}
							return fmt.Sprintf("当前硬件 %d DPI", dev.CurrentDPI)
						},
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							draft := int(ctrl.DraftDPI.Get() + 0.5)
							col := p.Blue
							if draft == dev.CurrentDPI {
								col = p.Connected
							}
							return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: col}
						},
					},
				),
			),

			// Native NSGo Slider bound to exact hardware min / max / step
			ui.Slider{
				TestID:   "dpi-slider",
				Label:    "鼠标 DPI 滑块",
				Min:      minVal,
				Max:      maxVal,
				Step:     stepVal,
				Value:    ctrl.DraftDPI.Get,
				Disabled: ctrl.DPIBusy.Get,
				OnChange: func(v float64) {
					snapped := SnapDPIFor(dev, int(v+0.5))
					ctrl.DraftDPI.Set(float64(snapped))
				},
				Style: core.Style{Width: core.Pct(100)},
			},

			// Clean range scale labels (Min / Default / Max)
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				core.Text{
					Content: fmt.Sprintf("%d DPI", dev.MinDPI),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
					},
				},
				core.Show{
					When: func() bool { return dev.DefaultDPI > 0 },
					Then: func(*core.Scope) core.Node {
						return core.Text{
							Content: fmt.Sprintf("出厂默认 %d DPI", dev.DefaultDPI),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
							},
						}
					},
				},
				core.Text{
					Content: fmt.Sprintf("%d DPI", dev.MaxDPI),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
					},
				},
			),
		),

		// Quick preset pills + exact numeric fine-tune input
		hstack(
			core.Style{Gap: 12, AlignItems: core.AlignCenter},
			core.Text{
				Content: "快捷档位",
				StyleFunc: func() core.Style {
					return core.Style{Width: core.Pt(62), FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Mid}
				},
			},
			hstackDyn(
				func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						FlexGrow:     1,
						FlexShrink:   core.Shrink(1),
						MinWidth:     core.Pt(0),
						Padding:      core.All(3),
						CornerRadius: 9,
						Background:   p.WellBg,
						BorderWidth:  1,
						BorderColor:  p.Line,
						Gap:          2,
					}
				},
				presetNodes...,
			),
			ui.NumberInput{
				TestID:   "dpi-number-input",
				Value:    ctrl.DraftDPI.Get,
				Disabled: ctrl.DPIBusy.Get,
				OnChange: func(v float64) {
					snapped := SnapDPIFor(dev, int(v+0.5))
					ctrl.DraftDPI.Set(float64(snapped))
				},
				Min:    minVal,
				Max:    maxVal,
				Step:   stepVal,
				Format: func(v float64) string { return fmt.Sprintf("%.0f DPI", v) },
				Parse: func(s string) (float64, bool) {
					cleaned := strings.TrimSpace(strings.ReplaceAll(strings.ToLower(s), "dpi", ""))
					v, err := strconv.ParseFloat(cleaned, 64)
					return v, err == nil
				},
				Style: core.Style{Width: core.Pt(118), FlexShrink: core.Shrink(0)},
			},
		),

		// Auto-restore & persistence preferences (restrained 2-row hairline group)
		vstack(
			core.Style{Width: core.Pct(100), Gap: 0},
			// Row 1: Reconnect & Wake auto-restore
			hstackDyn(
				func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Height:         core.Pt(54),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Borders:        core.Edges{Top: 1},
						BorderColor:    p.Line,
						Gap:            12,
					}
				},
				hstack(
					core.Style{Gap: 10, AlignItems: core.AlignCenter, FlexGrow: 1},
					lucideIcon(lucide.BluetoothConnected(), 16, func() core.Color {
						p := paletteFor(ctrl.IsDark.Get())
						if ctrl.DPIConfig.Get().AutoRestoreOnReconnect {
							return p.Blue
						}
						return p.Mid
					}),
					vstack(
						core.Style{Gap: 2, FlexGrow: 1},
						hstack(
							core.Style{Gap: 8, AlignItems: core.AlignCenter},
							core.Text{
								Content: "蓝牙重连与唤醒自动恢复",
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
								},
							},
							core.View{
								StyleFunc: func() core.Style {
									p := paletteFor(ctrl.IsDark.Get())
									_, saved := ctrl.SavedTargetDPI(dev)
									if saved {
										return core.Style{
											Padding:      core.Symmetric(2, 7),
											CornerRadius: 6,
											Background:   p.SoftFill(p.AccentMint),
											BorderWidth:  1,
											BorderColor:  p.SoftBorder(p.AccentMint),
										}
									}
									return core.Style{
										Padding:      core.Symmetric(2, 7),
										CornerRadius: 6,
										Background:   p.WellBg,
										BorderWidth:  1,
										BorderColor:  p.Line,
									}
								},
								Children: []core.Node{
									core.Text{
										TestID: "dpi-saved-target-badge",
										ContentFunc: func() string {
											if target, ok := ctrl.SavedTargetDPI(dev); ok {
												return fmt.Sprintf("目标 %d DPI", target)
											}
											return "写入后自动记忆"
										},
										StyleFunc: func() core.Style {
											p := paletteFor(ctrl.IsDark.Get())
											if _, ok := ctrl.SavedTargetDPI(dev); ok {
												return core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: p.AccentMint}
											}
											return core.Style{FontSize: 11, Color: p.Hint}
										},
									},
								},
							},
						),
						core.Text{
							Content: "断连重连或休眠唤醒后自动重放已保存档位，并执行硬件回读确认",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
							},
						},
					),
				),
				ui.Switch{
					TestID:   "dpi-switch-auto-restore",
					Checked:  func() bool { return ctrl.DPIConfig.Get().AutoRestoreOnReconnect },
					OnChange: ctrl.ToggleDPIAutoRestore,
					Label:    "蓝牙重连与唤醒自动恢复",
				},
			),
			// Row 2: Launch auto-apply
			hstackDyn(
				func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Height:         core.Pt(50),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Borders:        core.Edges{Top: 1, Bottom: 1},
						BorderColor:    p.Line,
						Gap:            12,
					}
				},
				hstack(
					core.Style{Gap: 10, AlignItems: core.AlignCenter, FlexGrow: 1},
					lucideIcon(lucide.Cpu(), 16, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					vstack(
						core.Style{Gap: 2, FlexGrow: 1},
						core.Text{
							Content: "启动 Tuck 时自动应用已保存档位",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
							},
						},
						core.Text{
							Content: "仅对已手动保存过目标 DPI 的鼠标生效，不会误改未配置设备",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
							},
						},
					),
				),
				ui.Switch{
					TestID:   "dpi-switch-auto-apply",
					Checked:  func() bool { return ctrl.DPIConfig.Get().AutoApplyOnLaunch },
					OnChange: ctrl.ToggleDPIAutoApply,
					Label:    "启动 Tuck 时自动应用已保存档位",
				},
			),
		),

		// Footer actions: Restore hardware default | Apply to mouse
		hstack(
			core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
			core.View{
				TestID: "btn-dpi-reset-default",
				Style:  core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter, Padding: core.Symmetric(6, 2)},
				OnPress: func(core.PressEvent) {
					ctrl.ResetSelectedDPIDefault()
				},
				Children: []core.Node{
					lucideIcon(lucide.RotateCcw(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{
						Content: func() string {
							if dev.DefaultDPI > 0 {
								return fmt.Sprintf("恢复出厂（%d DPI）", dev.DefaultDPI)
							}
							return "恢复默认档位"
						}(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Mid}
						},
					},
				},
			},
			core.View{
				TestID: "btn-dpi-apply",
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					dirty := int(ctrl.DraftDPI.Get()+0.5) != dev.CurrentDPI
					s := core.Style{
						Direction:      core.Row,
						Height:         core.Pt(34),
						Padding:        core.Symmetric(0, 20),
						CornerRadius:   9,
						Gap:            7,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
					if dirty {
						s.Background = p.SaveBg
					} else {
						s.Background = p.TabSelBg
						s.BorderWidth = 1
						s.BorderColor = p.Edge
					}
					if ctrl.DPIBusy.Get() {
						s.Opacity = core.Alpha(0.55)
					}
					return s
				},
				OnPress: func(core.PressEvent) {
					ctrl.ApplyDraftDPI()
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							draft := int(ctrl.DraftDPI.Get() + 0.5)
							if ctrl.DPIBusy.Get() {
								return "写入中…"
							}
							if draft != dev.CurrentDPI {
								return fmt.Sprintf("应用 %d DPI", draft)
							}
							return "写入并保存档位"
						},
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							dirty := int(ctrl.DraftDPI.Get()+0.5) != dev.CurrentDPI
							col := p.Text
							if dirty {
								col = p.SaveText
							}
							return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: col}
						},
					},
				},
			},
		),

		// Restrained hardware spec footer line
		hstack(
			core.Style{Gap: 6, AlignItems: core.AlignCenter},
			lucideIcon(lucide.Gauge(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
			core.Text{
				TestID: "dpi-hardware-meta",
				Content: fmt.Sprintf("%s · HID++ 2.0 (0x2201) · %s · %s",
					dev.Product, FormatDPIRange(dev), persistenceTag),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
				},
			},
		),
	)
}
