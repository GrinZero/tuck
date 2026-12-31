package uiapp

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"github.com/pocketlake/tuck/internal/plugins/menubar"
)

// TuckBarView renders Tuck's independent floating expanded menu bar (Tuck Bar).
// Clean tidal-glass horizontal capsule supporting Dark & Light modes, 3rd-zone toggle,
// click-through to real macOS status items, and graceful fallback without Screen Recording.
func TuckBarView(_ *core.Scope, ctrl *Controller) core.Node {
	tuckBarItems := func() []menubar.LiveMenuItem {
		st := ctrl.MenuBarStatus.Get()
		if len(st.TuckBar.Items) > 0 {
			return st.TuckBar.Items
		}
		if st.TuckBar.ShowAlwaysHidden {
			return st.AlwaysHiddenLiveItems()
		}
		return st.HiddenLiveItems()
	}

	sectionPill := func(showAH bool, label, testID string) core.Node {
		return core.View{
			TestID: testID,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.MenuBarStatus.Get().TuckBar.ShowAlwaysHidden == showAH
				s := core.Style{
					Height:         core.Pt(24),
					Padding:        core.Symmetric(0, 9),
					CornerRadius:   7,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					FlexShrink:     core.Shrink(0),
				}
				if active {
					s.Background = p.SoftFill(p.AccentMint)
					s.BorderWidth = 1
					s.BorderColor = p.SoftBorder(p.AccentMint)
				}
				return s
			},
			OnPress: func(core.PressEvent) {
				ctrl.SetTuckBarShowAlwaysHidden(showAH)
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						active := ctrl.MenuBarStatus.Get().TuckBar.ShowAlwaysHidden == showAH
						col := p.Hint
						w := core.FontWeightMedium
						if active {
							col = p.AccentMint
							w = core.FontWeightSemibold
						}
						return core.Style{FontSize: 11, FontWeight: w, Color: col}
					},
				},
			},
		}
	}

	itemButton := func(itemFn func() menubar.LiveMenuItem) core.Node {
		return core.View{
			TestID: "tuckbar-item-" + itemFn().StableKey(),
			Label:  itemFn().Owner,
			StyleFunc: func() core.Style {
				it := itemFn()
				dark := ctrl.IsDark.Get()
				p := paletteFor(dark)
				busy := ctrl.MenuBarStatus.Get().TuckBar.BusyItemKey == it.StableKey()
				hasImg := len(it.PNGData) > 0
				// Keep menu bar icons (often white template glyphs) razor-sharp in both Dark and Light modes.
				bg := core.RGB(0x21324D)
				border := core.RGB(0x52A8E8).Faded(0.30)
				if !dark {
					if hasImg {
						bg = core.RGB(0x2B7BB8)
						border = core.RGB(0x1C659C).Faded(0.45)
					} else {
						bg = p.WellBg
						border = p.Line
					}
				}
				if busy {
					bg = p.SoftFill(p.AccentCyan)
					border = p.SoftBorder(p.AccentCyan)
				}
				s := core.Style{
					Direction:      core.Row,
					Height:         core.Pt(34),
					Padding:        core.Symmetric(0, 8),
					CornerRadius:   9,
					Background:     bg,
					BorderWidth:    1,
					BorderColor:    border,
					Gap:            6,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					FlexShrink:     core.Shrink(0),
				}
				if hasImg {
					s.MinWidth = core.Pt(core.Points(max(34, it.Width+10)))
				} else {
					s.MinWidth = core.Pt(54)
				}
				return s
			},
			OnPress: func(core.PressEvent) {
				ctrl.TriggerTuckBarItem(itemFn().StableKey())
			},
			Children: []core.Node{
				core.Dynamic(func(*core.Scope) core.Node {
					it := itemFn()
					p := paletteFor(ctrl.IsDark.Get())
					if len(it.PNGData) > 0 {
						return core.Image{
							Source:     core.ImageSource{Data: it.PNGData},
							ResizeMode: core.Contain,
							Style: core.Style{
								Width:  core.Pt(core.Points(max(22, it.Width))),
								Height: core.Pt(24),
							},
						}
					}
					// Graceful fallback without Screen Recording permission: crisp monogram badge + clean title.
					initial := firstDisplayRune(it.Owner)
					return hstack(
						core.Style{Gap: 5, AlignItems: core.AlignCenter},
						core.View{
							Style: core.Style{
								Width:          core.Pt(18),
								Height:         core.Pt(18),
								CornerRadius:   5,
								Background:     p.SoftFill(p.AccentCyan),
								BorderWidth:    1,
								BorderColor:    p.SoftBorder(p.AccentCyan),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							},
							Children: []core.Node{
								core.Text{
									Content: initial,
									Style: core.Style{
										FontSize:   10,
										FontWeight: core.FontWeightBold,
										Color:      p.AccentCyan,
									},
								},
							},
						},
						core.Text{
							Content: truncateLabel(it.Owner, 10),
							Style: core.Style{
								FontSize:   11,
								FontWeight: core.FontWeightMedium,
								Color:      p.Text,
							},
						},
					)
				}),
			},
		}
	}

	return core.View{
		TestID: "tuck-bar-root",
		StyleFunc: func() core.Style {
			dark := ctrl.IsDark.Get()
			p := paletteFor(dark)
			bg := core.RGB(0x161E31)
			border := p.AccentCyan.Faded(0.32)
			if !dark {
				bg = core.RGB(0xF8FBFF)
				border = p.AccentCyan.Faded(0.28)
			}
			return core.Style{
				Direction:      core.Row,
				Height:         core.Pt(52),
				MinWidth:       core.Pt(320),
				Padding:        core.Symmetric(0, 12),
				CornerRadius:   15,
				Background:     bg,
				BorderWidth:    1.2,
				BorderColor:    border,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Gap:            10,
			}
		},
		Children: []core.Node{
			// Leading Tuck identity + section switch (Hidden / Always-Hidden)
			hstack(
				core.Style{Gap: 7, AlignItems: core.AlignCenter, FlexShrink: core.Shrink(0)},
				brandIconNode(20, "tuckbar-brand-icon"),
				core.Show{
					When: func() bool { return ctrl.MenuBarConfig.Get().AlwaysHiddenEnabled },
					Then: func(*core.Scope) core.Node {
						return hstackDyn(
							func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								return core.Style{
									Padding:      core.All(2),
									CornerRadius: 9,
									Background:   p.WellBg,
									BorderWidth:  1,
									BorderColor:  p.Line,
									Gap:          2,
								}
							},
							sectionPill(false, "隐藏", "tuckbar-tab-hidden"),
							sectionPill(true, "深藏", "tuckbar-tab-always-hidden"),
						)
					},
					Else: func(*core.Scope) core.Node {
						return core.Text{
							Content: "隐藏区",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Mid}
							},
						}
					},
				},
			),

			// Hairline divider
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{Width: core.Pt(1), Height: core.Pt(22), Background: paletteFor(ctrl.IsDark.Get()).Line, FlexShrink: core.Shrink(0)}
				},
			},

			// Center: real hidden / always-hidden items strip (or honest empty / conflict state)
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					FlexGrow:       1,
					MinWidth:       core.Pt(0),
					Height:         core.Pt(38),
					AlignItems:     core.AlignCenter,
					Gap:            6,
					Overflow:       core.Hidden,
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return ctrl.MenuBarStatus.Get().ReadOnlyConflict },
						Then: func(*core.Scope) core.Node {
							return core.Text{
								TestID:  "tuckbar-conflict-text",
								Content: "外部菜单栏管理器冲突 · 只读保护中",
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).AccentAmber}
								},
							}
						},
						Else: func(*core.Scope) core.Node {
							return core.Show{
								When: func() bool { return len(tuckBarItems()) > 0 },
								Then: func(*core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter},
										Children: []core.Node{
											core.Each(
												tuckBarItems,
												func(it menubar.LiveMenuItem) string { return it.StableKey() },
												func(_ *core.Scope, itemFn func() menubar.LiveMenuItem, _ func() int) core.Node {
													return itemButton(itemFn)
												},
											),
										},
									}
								},
								Else: func(*core.Scope) core.Node {
									return core.Text{
										TestID: "tuckbar-empty-text",
										ContentFunc: func() string {
											if ctrl.MenuBarStatus.Get().TuckBar.ShowAlwaysHidden {
												return "始终隐藏区暂无图标"
											}
											return "隐藏区暂无图标 · 可在主窗口拖入"
										},
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
										},
									}
								},
							}
						},
					},
				},
			},

			// Trailing controls: ScreenCapture hint pill (if missing) + Settings + Close
			hstack(
				core.Style{Gap: 5, AlignItems: core.AlignCenter, FlexShrink: core.Shrink(0)},
				core.Show{
					When: func() bool {
						st := ctrl.MenuBarStatus.Get()
						return !st.ScreenCaptureAccess && len(tuckBarItems()) > 0
					},
					Then: func(*core.Scope) core.Node {
						return core.View{
							TestID: "tuckbar-fallback-badge",
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								return core.Style{
									Height:         core.Pt(22),
									Padding:        core.Symmetric(0, 7),
									CornerRadius:   6,
									Background:     p.SoftFill(p.AccentAmber),
									BorderWidth:    1,
									BorderColor:    p.SoftBorder(p.AccentAmber),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
								}
							},
							Children: []core.Node{
								core.Text{
									Content: "图标回退",
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 10, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).AccentAmber}
									},
								},
							},
						}
					},
				},
				core.View{
					TestID: "tuckbar-btn-manage",
					Label:  "打开顶栏管理",
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Width:          core.Pt(28),
							Height:         core.Pt(28),
							CornerRadius:   8,
							Background:     p.WellBg,
							BorderWidth:    1,
							BorderColor:    p.Line,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					OnPress: func(core.PressEvent) {
						ctrl.CloseTuckBar()
						ctrl.Navigate(PageMenuBar)
						ctrl.OpenMainWindow()
					},
					Children: []core.Node{
						lucideIcon(lucide.SlidersHorizontal(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					},
				},
				core.View{
					TestID: "tuckbar-btn-close",
					Label:  "收起悬浮栏",
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Width:          core.Pt(28),
							Height:         core.Pt(28),
							CornerRadius:   8,
							Background:     p.WellBg,
							BorderWidth:    1,
							BorderColor:    p.Line,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					OnPress: func(core.PressEvent) { ctrl.CloseTuckBar() },
					Children: []core.Node{
						lucideIcon(lucide.X(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
					},
				},
			),
		},
	}
}

func firstDisplayRune(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return "•"
	}
	for _, r := range trimmed {
		return strings.ToUpper(string(r))
	}
	return "•"
}

func truncateLabel(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	rs := []rune(strings.TrimSpace(s))
	if len(rs) <= maxRunes {
		return string(rs)
	}
	if maxRunes == 1 {
		return string(rs[:1])
	}
	return string(rs[:maxRunes-1]) + "…"
}
