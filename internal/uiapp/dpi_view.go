package uiapp

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// renderDPIWorkspace renders the restrained, Dark/Light native Mouse DPI
// workspace (HID++ 2.0) in the right 592pt column of Tuck's main window.
func renderDPIWorkspace(cx *core.Scope, ctrl *Controller) core.Node {
	return ui.ScrollView{
		Style: core.Style{FlexGrow: 1, Height: core.Pct(100)},
		ContentStyle: core.Style{
			Padding: core.Edges{Left: 36, Right: 36, Top: 28, Bottom: 24},
		},
		Children: []core.Node{
			// 1. Header: Title + Refresh action + self-explanatory status subtitle
			vstack(
				core.Style{Gap: 10, Margin: core.Edges{Bottom: 18}},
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
						if ctrl.DPIErrorNote.Get() != "" {
							col = p.Warn
						}
						return core.Style{FontSize: 13, Color: col}
					},
				},
			),

			// 2. Detected Logitech HID++ 2.0 device selector strip
			renderDPIDeviceStrip(cx, ctrl),

			// 3. Main DPI control body (when a DPI-capable mouse is selected) or empty state
			core.Dynamic(func(dcx *core.Scope) core.Node {
				dev, ok := ctrl.SelectedDPIDevice()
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
						Height:         core.Pt(46),
						Padding:        core.Symmetric(0, 14),
						CornerRadius:   11,
						Gap:            10,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						BorderWidth:    1,
					}
					if selected {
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
						lucideIcon(lucide.Mouse(), 16, func() core.Color {
							p := paletteFor(ctrl.IsDark.Get())
							if selected {
								return p.Blue
							}
							return p.Hint
						}),
						core.Text{
							Content: dev.Product,
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								col := p.Mid
								w := core.FontWeightMedium
								if selected {
									col = p.Text
									w = core.FontWeightSemibold
								}
								return core.Style{FontSize: 13, FontWeight: w, Color: col}
							},
						},
					),
					core.Text{
						ContentFunc: func() string {
							if dev.HIDPPSupported && dev.CurrentDPI > 0 {
								return fmt.Sprintf("%d DPI", dev.CurrentDPI)
							}
							return "未就绪"
						},
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							col := p.Hint
							if selected && dev.HIDPPSupported {
								col = p.Blue
							}
							return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: col}
						},
					},
				},
			})
		}

		return hstack(
			core.Style{Gap: 10, Margin: core.Edges{Bottom: 16}},
			chips...,
		)
	})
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

	return vstack(
		core.Style{Width: core.Pct(100), Gap: 18},

		// Hero DPI readout + native Slider surface (matches renderTrialBar's borderless TintBg language)
		vstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Padding:      core.Edges{Top: 20, Bottom: 18, Left: 22, Right: 22},
					CornerRadius: 14,
					Background:   p.TintBg,
					Gap:          14,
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

		// Startup preference row (subtle hairline divider, matches renderMiddleLockedRow)
		hstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Height:         core.Pt(56),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Borders:        core.Edges{Top: 1, Bottom: 1},
					BorderColor:    p.Line,
				}
			},
			hstack(
				core.Style{Gap: 10, AlignItems: core.AlignCenter},
				lucideIcon(lucide.Cpu(), 16, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
				vstack(
					core.Style{Gap: 2},
					core.Text{
						Content: "启动时自动应用上次档位",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 14, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
					core.Text{
						Content: "默认关闭，开启后在重启 Tuck 时自动恢复常用 DPI",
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
				Label:    "启动时自动应用上次档位",
			},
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
							return "写入当前档位"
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
				Content: fmt.Sprintf("%s · %s · HID++ 2.0 (0x2201) · %s",
					dev.Product, FriendlyTransport(dev.Transport), FormatDPIRange(dev)),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
				},
			},
		),
	)
}
