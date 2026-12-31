package uiapp

import (
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/keepawake"
)

func storeAccentColor(p Palette, key string) core.Color {
	switch key {
	case "mint":
		return p.AccentMint
	case "amber":
		return p.AccentAmber
	case "lavender":
		return p.AccentLavender
	case "coral":
		return p.AccentCoral
	default:
		return p.AccentCyan
	}
}

func storePluginIcon(ctrl *Controller, visualKind string, size core.Points, colFn func() core.Color) core.Node {
	switch visualKind {
	case "menubar":
		return lucideIcon(lucide.PanelTop(), size, colFn)
	case "capture":
		return lucideIcon(lucide.Scan(), size, colFn)
	case "keepawake":
		return lucideIcon(lucide.Coffee(), size, colFn)
	case "sidechord":
		return sideButtonsGlyph(ctrl, true, true)
	case "mousedpi":
		return lucideIcon(lucide.Gauge(), size, colFn)
	case "focus_tide":
		return lucideIcon(lucide.Timer(), size, colFn)
	case "warm_tide":
		return lucideIcon(lucide.Sun(), size, colFn)
	case "quick_paste":
		return lucideIcon(lucide.ClipboardCheck(), size, colFn)
	default:
		return lucideIcon(lucide.Puzzle(), size, colFn)
	}
}

func formatMMSS(totalSec int) string {
	if totalSec < 0 {
		totalSec = 0
	}
	m := totalSec / 60
	s := totalSec % 60
	return fmt.Sprintf("%02d:%02d", m, s)
}

func kelvinWarmColor(k float64) core.Color {
	// Smoothly interpolate from 2700K deep sunset amber to 6500K crisp sky cyan.
	t := (k - 2700.0) / (6500.0 - 2700.0)
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	r := uint32(math.Round(255.0*(1-t) + 120.0*t))
	g := uint32(math.Round(152.0*(1-t) + 216.0*t))
	b := uint32(math.Round(84.0*(1-t) + 255.0*t))
	return core.RGB((r << 16) | (g << 8) | b)
}

// =========================================================================
// Graphical Plugin Store Workspace (Full-Canvas Browse + Live Config Studio)
// =========================================================================

func renderPluginStoreWorkspace(cx *core.Scope, ctrl *Controller) core.Node {
	return core.View{
		TestID: "plugin-hub-modal",
		Style:  core.Style{Width: core.Pct(100), Direction: core.Column},
		Children: []core.Node{
			core.Dynamic(func(dcx *core.Scope) core.Node {
				selID := ctrl.StoreSelectedID.Get()
				if selID != "" {
					if listing, ok := ctrl.StoreListingByID(selID); ok {
						return renderStoreConfigStudio(dcx, ctrl, listing)
					}
				}
				return renderStoreCatalogView(dcx, ctrl)
			}),
		},
	}
}

// =========================================================================
// 1. Store Catalog View (Header + Search/Categories + Featured Hero + Graphical Cards)
// =========================================================================

func renderStoreCatalogView(cx *core.Scope, ctrl *Controller) core.Node {
	tabBtn := func(key, label string, countFn func() int) core.Node {
		return core.View{
			TestID: "store-tab-" + key,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.StoreTab.Get() == key
				s := core.Style{
					Direction:      core.Row,
					Height:         core.Pt(28),
					Padding:        core.Symmetric(0, 12),
					CornerRadius:   7,
					Gap:            5,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
				if active {
					s.Background = p.TabSelBg
				}
				return s
			},
			OnPress: func(core.PressEvent) { ctrl.StoreTab.Set(key) },
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string {
						if countFn != nil {
							return fmt.Sprintf("%s (%d)", label, countFn())
						}
						return label
					},
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						active := ctrl.StoreTab.Get() == key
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

	catChip := func(cat plugin.StoreCategory) core.Node {
		return core.View{
			TestID: "store-cat-" + string(cat),
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.StoreCategory.Get() == cat
				bg := p.WellBg
				border := p.Line
				if active {
					bg = p.SoftFill(p.AccentCyan)
					border = p.SoftBorder(p.AccentCyan)
				}
				return core.Style{
					Height:         core.Pt(28),
					Padding:        core.Symmetric(0, 11),
					CornerRadius:   14,
					Background:     bg,
					BorderWidth:    1,
					BorderColor:    border,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
			},
			OnPress: func(core.PressEvent) { ctrl.StoreCategory.Set(cat) },
			Children: []core.Node{
				core.Text{
					Content: plugin.StoreCategoryLabel(cat),
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						active := ctrl.StoreCategory.Get() == cat
						col := p.Mid
						w := core.FontWeightMedium
						if active {
							col = p.AccentCyan
							w = core.FontWeightSemibold
						}
						return core.Style{FontSize: 12, FontWeight: w, Color: col}
					},
				},
			},
		}
	}

	return vstack(
		core.Style{Width: core.Pct(100), Gap: 14},

		// 1. Header Row: Title + Discover/Installed Switcher + Return Button
		vstack(
			core.Style{Gap: 6},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 10},
				hstack(
					core.Style{Gap: 9, AlignItems: core.AlignCenter},
					core.Text{
						TestID:  "workspace-title",
						Content: "插件商店",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 23, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{
								Height:         core.Pt(22),
								Padding:        core.Symmetric(0, 8),
								CornerRadius:   11,
								Background:     p.SoftFill(p.AccentCyan),
								BorderWidth:    1,
								BorderColor:    p.SoftBorder(p.AccentCyan),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									return fmt.Sprintf("已装 %d / %d", ctrl.StoreInstalledCount(), ctrl.StoreCatalogCount())
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).AccentCyan}
								},
							},
						},
					},
				),
				hstack(
					core.Style{Gap: 8, AlignItems: core.AlignCenter},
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
						tabBtn("discover", "探索", nil),
						tabBtn("installed", "已安装", ctrl.StoreInstalledCount),
					),
					core.View{
						TestID: "btn-close-plugin-hub",
						Label:  "返回总览",
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{
								Width:          core.Pt(30),
								Height:         core.Pt(30),
								CornerRadius:   8,
								Background:     p.WellBg,
								BorderWidth:    1,
								BorderColor:    p.Line,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						OnPress: func(core.PressEvent) { ctrl.ClosePluginStore() },
						Children: []core.Node{
							lucideIcon(lucide.X(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
						},
					},
				),
			),
			core.Text{
				TestID:  "workspace-subtitle",
				Content: "挑选趁手的原生插件模块，一键安装并在图形化工作台中实时微调配置。",
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12.5, Color: paletteFor(ctrl.IsDark.Get()).Hint}
				},
			},
		),

		// 2. Search bar + Category pill strip
		vstack(
			core.Style{Gap: 10, Width: core.Pct(100)},
			hstackDyn(
				func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Width:        core.Pct(100),
						Height:       core.Pt(36),
						Padding:      core.Symmetric(0, 11),
						CornerRadius: 10,
						Background:   p.FieldBg,
						BorderWidth:  1,
						BorderColor:  p.Line,
						Gap:          8,
						AlignItems:   core.AlignCenter,
					}
				},
				lucideIcon(lucide.Search(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{
						ui.Input{
							TestID:      "store-search-input",
							Placeholder: "搜索插件名称、场景或能力（如 专注、色温、剪贴板、DPI）…",
							Value:       ctrl.StoreQuery.Get,
							OnChange:    ctrl.StoreQuery.Set,
							Style: core.Style{
								Width:       core.Pct(100),
								Height:      core.Pt(26),
								Background:  core.Color(0),
								BorderWidth: 0,
								BorderColor: core.Color(0),
							},
						},
					},
				},
				core.Show{
					When: func() bool { return strings.TrimSpace(ctrl.StoreQuery.Get()) != "" },
					Then: func(*core.Scope) core.Node {
						return core.View{
							TestID:  "store-search-clear",
							OnPress: func(core.PressEvent) { ctrl.StoreQuery.Set("") },
							Style:   core.Style{Width: core.Pt(22), Height: core.Pt(22), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
							Children: []core.Node{
								lucideIcon(lucide.X(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
							},
						}
					},
				},
			),
			hstack(
				core.Style{Gap: 7, AlignItems: core.AlignCenter, Wrap: core.Wrap},
				catChip(plugin.CategoryAll),
				catChip(plugin.CategoryDesktop),
				catChip(plugin.CategoryVisual),
				catChip(plugin.CategoryFocus),
				catChip(plugin.CategoryInput),
			),
		),

		// Optional crisp action toast
		renderStoreToastBanner(ctrl),

		// 3. Featured Spotlight Banner (shown on Discover + All + empty search)
		core.Show{
			When: func() bool {
				return ctrl.StoreTab.Get() == "discover" &&
					ctrl.StoreCategory.Get() == plugin.CategoryAll &&
					strings.TrimSpace(ctrl.StoreQuery.Get()) == ""
			},
			Then: func(scx *core.Scope) core.Node {
				if feat, ok := ctrl.StoreListingByID(brand.FocusTidePluginID); ok {
					return renderStoreHeroBanner(scx, ctrl, feat)
				}
				return core.Group(nil)
			},
		},

		// 4. Graphical 2-Column Plugin Grid
		core.Dynamic(func(gcx *core.Scope) core.Node {
			items := ctrl.FilteredStoreListings()
			showHero := ctrl.StoreTab.Get() == "discover" &&
				ctrl.StoreCategory.Get() == plugin.CategoryAll &&
				strings.TrimSpace(ctrl.StoreQuery.Get()) == ""
			if showHero {
				filtered := make([]plugin.StorePluginListing, 0, len(items))
				for _, it := range items {
					if it.ID == brand.FocusTidePluginID {
						continue
					}
					filtered = append(filtered, it)
				}
				items = filtered
			}
			if len(items) == 0 {
				return vstackDyn(
					func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Width:          core.Pct(100),
							Padding:        core.Symmetric(28, 16),
							CornerRadius:   14,
							Background:     p.WellBg,
							BorderWidth:    1,
							BorderColor:    p.Line,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Gap:            8,
						}
					},
					lucideIcon(lucide.Compass(), 22, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
					core.Text{
						TestID:  "store-empty-state",
						Content: "未找到匹配的插件模块",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
					core.View{
						TestID: "store-reset-filters",
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							return core.Style{
								Height:         core.Pt(28),
								Padding:        core.Symmetric(0, 12),
								CornerRadius:   8,
								Background:     p.FieldBg,
								BorderWidth:    1,
								BorderColor:    p.Edge,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						OnPress: func(core.PressEvent) {
							ctrl.StoreQuery.Set("")
							ctrl.StoreCategory.Set(plugin.CategoryAll)
							ctrl.StoreTab.Set("discover")
						},
						Children: []core.Node{
							core.Text{
								Content: "查看全部插件",
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
								},
							},
						},
					},
				)
			}

			rows := make([]core.Node, 0, (len(items)+1)/2)
			for i := 0; i < len(items); i += 2 {
				left := renderStorePluginCard(gcx, ctrl, items[i])
				var right core.Node
				if i+1 < len(items) {
					right = renderStorePluginCard(gcx, ctrl, items[i+1])
				} else {
					right = core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)}}
				}
				rows = append(rows, hstack(
					core.Style{Width: core.Pct(100), Gap: 13, AlignItems: core.AlignStretch},
					left,
					right,
				))
			}
			return vstack(core.Style{Width: core.Pct(100), Gap: 13}, rows...)
		}),

		// 5. Compact Local Native .dylib Extensions Strip
		renderLocalExtensionsFooter(ctrl),
	)
}

func renderStoreToastBanner(ctrl *Controller) core.Node {
	return core.Show{
		When: func() bool { return ctrl.StoreToast.Get() != "" },
		Then: func(*core.Scope) core.Node {
			return hstackDyn(
				func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Width:          core.Pct(100),
						Padding:        core.Symmetric(8, 12),
						CornerRadius:   10,
						Background:     p.SoftFill(p.AccentMint),
						BorderWidth:    1,
						BorderColor:    p.SoftBorder(p.AccentMint),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Gap:            8,
					}
				},
				hstack(
					core.Style{Gap: 7, AlignItems: core.AlignCenter, FlexGrow: 1},
					lucideIcon(lucide.Check(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentMint }),
					core.Text{
						TestID:      "store-toast-text",
						ContentFunc: ctrl.StoreToast.Get,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
				),
				core.View{
					OnPress: func(core.PressEvent) { ctrl.StoreToast.Set("") },
					Children: []core.Node{
						lucideIcon(lucide.X(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					},
				},
			)
		},
	}
}

func renderStoreHeroBanner(_ *core.Scope, ctrl *Controller, item plugin.StorePluginListing) core.Node {
	return core.View{
		TestID: "store-hero-featured",
		StyleFunc: func() core.Style {
			dark := ctrl.IsDark.Get()
			p := paletteFor(dark)
			acc := storeAccentColor(p, item.AccentKey)
			gStart := acc.Faded(0.20)
			gEnd := p.AccentCyan.Faded(0.08)
			if !dark {
				gStart = acc.Faded(0.14)
				gEnd = p.AccentCyan.Faded(0.07)
			}
			return core.Style{
				Width:          core.Pct(100),
				Padding:        core.All(14),
				CornerRadius:   16,
				Background:     p.CardBg,
				Gradients:      []core.Gradient{core.LinearGradient(125, gStart, gEnd)},
				BorderWidth:    1,
				BorderColor:    p.SoftBorder(acc),
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Gap:            14,
			}
		},
		OnMouseEnter: func(core.MouseEvent) { ctrl.StoreHoverID.Set(item.ID) },
		OnMouseLeave: func(core.MouseEvent) {
			if ctrl.StoreHoverID.Get() == item.ID {
				ctrl.StoreHoverID.Set("")
			}
		},
		Children: []core.Node{
			// Left bespoke graphical miniature artwork
			core.View{
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Width:          core.Pt(156),
						Height:         core.Pt(86),
						CornerRadius:   12,
						Background:     p.WellBg.Faded(0.75),
						BorderWidth:    1,
						BorderColor:    p.SoftBorder(storeAccentColor(p, item.AccentKey)),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						FlexShrink:     core.Shrink(0),
						Overflow:       core.Hidden,
					}
				},
				Children: []core.Node{
					renderPluginGraphicArtwork(ctrl, item, false),
				},
			},
			// Right editorial spotlight info + direct install/configure actions
			vstack(
				core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 6},
				hstack(
					core.Style{Gap: 6, AlignItems: core.AlignCenter},
					core.View{
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							acc := storeAccentColor(p, item.AccentKey)
							return core.Style{
								Padding:      core.Symmetric(2, 7),
								CornerRadius: 6,
								Background:   p.SoftFill(acc),
								BorderWidth:  1,
								BorderColor:  p.SoftBorder(acc),
							}
						},
						Children: []core.Node{
							core.Text{
								Content: "精选推荐",
								StyleFunc: func() core.Style {
									p := paletteFor(ctrl.IsDark.Get())
									return core.Style{FontSize: 10.5, FontWeight: core.FontWeightSemibold, Color: storeAccentColor(p, item.AccentKey)}
								},
							},
						},
					},
					core.Text{
						Content: item.Name,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 16, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
				),
				core.Text{
					Content: item.Tagline + "，支持预设节律、色环定制与防休眠自动联动。",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Mid}
					},
				},
				hstack(
					core.Style{Gap: 8, Margin: core.Edges{Top: 2}, AlignItems: core.AlignCenter},
					core.Show{
						When: func() bool { return ctrl.IsStorePluginInstalled(item.ID) },
						Then: func(*core.Scope) core.Node {
							return core.View{
								TestID: "store-configure-" + item.VisualKind,
								StyleFunc: func() core.Style {
									p := paletteFor(ctrl.IsDark.Get())
									return core.Style{
										Direction:      core.Row,
										Height:         core.Pt(30),
										Padding:        core.Symmetric(0, 14),
										CornerRadius:   8,
										Background:     p.SaveBg,
										Gap:            6,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
								},
								OnPress: func(core.PressEvent) { ctrl.OpenStorePluginConfig(item.ID) },
								Children: []core.Node{
									lucideIcon(lucide.SlidersHorizontal(), 12, func() core.Color { return paletteFor(ctrl.IsDark.Get()).SaveText }),
									core.Text{
										Content: "打开图形配置",
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).SaveText}
										},
									},
								},
							}
						},
						Else: func(*core.Scope) core.Node {
							return core.View{
								TestID: "store-install-" + item.VisualKind,
								StyleFunc: func() core.Style {
									p := paletteFor(ctrl.IsDark.Get())
									return core.Style{
										Direction:      core.Row,
										Height:         core.Pt(30),
										Padding:        core.Symmetric(0, 14),
										CornerRadius:   8,
										Background:     p.SaveBg,
										Gap:            6,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
								},
								OnPress: func(core.PressEvent) { ctrl.InstallStorePlugin(item.ID) },
								Children: []core.Node{
									lucideIcon(lucide.Plus(), 12, func() core.Color { return paletteFor(ctrl.IsDark.Get()).SaveText }),
									core.Text{
										Content: "一键安装",
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).SaveText}
										},
									},
								},
							}
						},
					},
					core.Show{
						When: func() bool { return !ctrl.IsStorePluginInstalled(item.ID) },
						Then: func(*core.Scope) core.Node {
							return core.View{
								TestID: "store-hero-preview-btn",
								StyleFunc: func() core.Style {
									p := paletteFor(ctrl.IsDark.Get())
									return core.Style{
										Height:         core.Pt(30),
										Padding:        core.Symmetric(0, 12),
										CornerRadius:   8,
										Background:     p.FieldBg,
										BorderWidth:    1,
										BorderColor:    p.Edge,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
								},
								OnPress: func(core.PressEvent) { ctrl.OpenStorePluginConfig(item.ID) },
								Children: []core.Node{
									core.Text{
										Content: "预览配置",
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
										},
									},
								},
							}
						},
					},
				),
			),
		},
	}
}

func renderStorePluginCard(_ *core.Scope, ctrl *Controller, item plugin.StorePluginListing) core.Node {
	cardID := strings.ReplaceAll(item.ID, ".", "-")
	return core.View{
		TestID: "store-card-" + item.VisualKind,
		StyleFunc: func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			acc := storeAccentColor(p, item.AccentKey)
			hovered := ctrl.StoreHoverID.Get() == item.ID
			installed := ctrl.IsStorePluginInstalled(item.ID)
			enabled := ctrl.IsStorePluginEnabled(item.ID)
			border := p.Line
			if hovered {
				border = acc.Faded(0.75)
			} else if installed && enabled {
				border = p.SoftBorder(acc)
			}
			return core.Style{
				FlexGrow:     1,
				FlexBasis:    core.Pt(0),
				CornerRadius: 15,
				Background:   p.CardBg,
				BorderWidth:  1,
				BorderColor:  border,
				Direction:    core.Column,
				Overflow:     core.Hidden,
			}
		},
		OnMouseEnter: func(core.MouseEvent) { ctrl.StoreHoverID.Set(item.ID) },
		OnMouseLeave: func(core.MouseEvent) {
			if ctrl.StoreHoverID.Get() == item.ID {
				ctrl.StoreHoverID.Set("")
			}
		},
		Children: []core.Node{
			// Top Graphical Mini-Stage (clickable -> opens Config Studio)
			core.View{
				TestID: "store-card-art-" + item.VisualKind,
				StyleFunc: func() core.Style {
					dark := ctrl.IsDark.Get()
					p := paletteFor(dark)
					acc := storeAccentColor(p, item.AccentKey)
					topA := acc.Faded(0.20)
					botA := acc.Faded(0.03)
					if !dark {
						topA = acc.Faded(0.14)
						botA = acc.Faded(0.02)
					}
					return core.Style{
						Width:          core.Pct(100),
						Height:         core.Pt(94),
						Padding:        core.Edges{Top: 18, Left: 10, Right: 10, Bottom: 6},
						Background:     p.WellBg,
						Gradients:      []core.Gradient{core.LinearGradient(140, topA, botA)},
						Borders:        core.Edges{Bottom: 1},
						BorderColor:    p.Line,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Position:       core.Relative,
						Overflow:       core.Hidden,
					}
				},
				OnPress: func(core.PressEvent) { ctrl.OpenStorePluginConfig(item.ID) },
				Children: []core.Node{
					renderPluginGraphicArtwork(ctrl, item, false),
					// Corner semantic status badge
					core.View{
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							acc := storeAccentColor(p, item.AccentKey)
							installed := ctrl.IsStorePluginInstalled(item.ID)
							enabled := ctrl.IsStorePluginEnabled(item.ID)
							bg := p.BarBg.Faded(0.88)
							border := p.Line
							if installed && enabled {
								border = p.SoftBorder(acc)
							}
							return core.Style{
								Position:     core.Absolute,
								Top:          core.Pt(8),
								Right:        core.Pt(8),
								Direction:    core.Row,
								Gap:          5,
								Padding:      core.Symmetric(2, 7),
								CornerRadius: 10,
								Background:   bg,
								BorderWidth:  1,
								BorderColor:  border,
								AlignItems:   core.AlignCenter,
							}
						},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									p := paletteFor(ctrl.IsDark.Get())
									col := p.Hint
									if ctrl.IsStorePluginInstalled(item.ID) {
										if ctrl.IsStorePluginEnabled(item.ID) {
											col = storeAccentColor(p, item.AccentKey)
										}
									} else {
										col = p.AccentCyan
									}
									return core.Style{Width: core.Pt(5.5), Height: core.Pt(5.5), CornerRadius: 3, Background: col}
								},
							},
							core.Text{
								TestID: "store-status-" + item.VisualKind,
								ContentFunc: func() string {
									if !ctrl.IsStorePluginInstalled(item.ID) {
										return "可安装"
									}
									if ctrl.IsStorePluginEnabled(item.ID) {
										return "已启用"
									}
									return "已安装"
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 10.5, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Mid}
								},
							},
						},
					},
				},
			},
			// Bottom crisp info + controls
			vstack(
				core.Style{Padding: core.All(13), Gap: 9, FlexGrow: 1, JustifyContent: core.JustifySpaceBetween},
				vstack(
					core.Style{Gap: 4},
					hstack(
						core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
						core.Text{
							Content: item.Name,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 14.5, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
							},
						},
						core.Text{
							Content: plugin.StoreCategoryLabel(item.Category),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 10.5, Color: paletteFor(ctrl.IsDark.Get()).Hint}
							},
						},
					),
					core.Text{
						Content: item.Tagline,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11.5, Color: paletteFor(ctrl.IsDark.Get()).Hint, NumberOfLines: 1}
						},
					},
				),
				hstack(
					core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
					core.Show{
						When: func() bool { return ctrl.IsStorePluginInstalled(item.ID) },
						Then: func(*core.Scope) core.Node {
							return hstack(
								core.Style{Width: core.Pct(100), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
								ui.Switch{
									TestID: "store-switch-" + item.VisualKind,
									Checked: func() bool {
										return ctrl.IsStorePluginEnabled(item.ID)
									},
									OnChange: func(on bool) {
										ctrl.SetStorePluginEnabled(item.ID, on)
									},
									Label: item.Name,
								},
								core.View{
									TestID: "store-configure-" + item.VisualKind,
									StyleFunc: func() core.Style {
										p := paletteFor(ctrl.IsDark.Get())
										acc := storeAccentColor(p, item.AccentKey)
										return core.Style{
											Direction:      core.Row,
											Height:         core.Pt(28),
											Padding:        core.Symmetric(0, 11),
											CornerRadius:   8,
											Background:     p.SoftFill(acc),
											BorderWidth:    1,
											BorderColor:    p.SoftBorder(acc),
											Gap:            5,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
										}
									},
									OnPress: func(core.PressEvent) { ctrl.OpenStorePluginConfig(item.ID) },
									Children: []core.Node{
										lucideIcon(lucide.SlidersHorizontal(), 12, func() core.Color {
											return storeAccentColor(paletteFor(ctrl.IsDark.Get()), item.AccentKey)
										}),
										core.Text{
											Content: "图形配置",
											StyleFunc: func() core.Style {
												return core.Style{
													FontSize:   11.5,
													FontWeight: core.FontWeightSemibold,
													Color:      storeAccentColor(paletteFor(ctrl.IsDark.Get()), item.AccentKey),
												}
											},
										},
									},
								},
							)
						},
						Else: func(*core.Scope) core.Node {
							return hstack(
								core.Style{Width: core.Pct(100), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
								core.View{
									TestID: "store-preview-" + item.VisualKind,
									Style:  core.Style{Padding: core.Symmetric(4, 2)},
									OnPress: func(core.PressEvent) {
										ctrl.OpenStorePluginConfig(item.ID)
									},
									Children: []core.Node{
										core.Text{
											Content: "预览参数 ›",
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Mid}
											},
										},
									},
								},
								core.View{
									TestID: "store-install-" + item.VisualKind,
									Label:  "安装 " + cardID,
									StyleFunc: func() core.Style {
										p := paletteFor(ctrl.IsDark.Get())
										return core.Style{
											Direction:      core.Row,
											Height:         core.Pt(28),
											Padding:        core.Symmetric(0, 12),
											CornerRadius:   8,
											Background:     p.SaveBg,
											Gap:            5,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
										}
									},
									OnPress: func(core.PressEvent) { ctrl.InstallStorePlugin(item.ID) },
									Children: []core.Node{
										lucideIcon(lucide.Plus(), 12, func() core.Color { return paletteFor(ctrl.IsDark.Get()).SaveText }),
										core.Text{
											Content: "安装",
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 11.5, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).SaveText}
											},
										},
									},
								},
							)
						},
					},
				),
			),
		},
	}
}

func renderLocalExtensionsFooter(ctrl *Controller) core.Node {
	return hstackDyn(
		func() core.Style {
			p := paletteFor(ctrl.IsDark.Get())
			return core.Style{
				Margin:         core.Edges{Top: 2},
				Padding:        core.Symmetric(11, 14),
				CornerRadius:   13,
				Background:     p.WellBg,
				BorderWidth:    1,
				BorderColor:    p.Line,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Gap:            10,
			}
		},
		hstack(
			core.Style{Gap: 9, AlignItems: core.AlignCenter, FlexGrow: 1, MinWidth: core.Pt(0)},
			lucideIcon(lucide.Puzzle(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentCyan }),
			vstack(
				core.Style{Gap: 1, MinWidth: core.Pt(0)},
				core.Text{
					Content: "本地原生 .dylib 扩展热加载",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
					},
				},
				core.Text{
					Content: brand.UserPluginsDir(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 10.5, FontFamily: "SF Mono, Menlo, monospace", Color: paletteFor(ctrl.IsDark.Get()).Hint, NumberOfLines: 1}
					},
				},
			),
		),
		hstack(
			core.Style{Gap: 7, AlignItems: core.AlignCenter, FlexShrink: core.Shrink(0)},
			core.View{
				TestID: "btn-open-plugins-dir",
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Direction:      core.Row,
						Height:         core.Pt(28),
						Padding:        core.Symmetric(0, 10),
						CornerRadius:   8,
						Background:     p.FieldBg,
						BorderWidth:    1,
						BorderColor:    p.Edge,
						Gap:            5,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				OnPress: func(core.PressEvent) { ctrl.OpenUserPluginsDir() },
				Children: []core.Node{
					lucideIcon(lucide.Folder(), 12, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{
						Content: "目录",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
				},
			},
			core.View{
				TestID: "btn-rescan-plugins",
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Direction:      core.Row,
						Height:         core.Pt(28),
						Padding:        core.Symmetric(0, 10),
						CornerRadius:   8,
						Background:     p.SoftFill(p.AccentCyan),
						BorderWidth:    1,
						BorderColor:    p.SoftBorder(p.AccentCyan),
						Gap:            5,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				OnPress: func(core.PressEvent) {
					ctrl.RescanExternalPlugins()
					ctrl.StoreToast.Set("已刷新本地原生插件目录")
				},
				Children: []core.Node{
					lucideIcon(lucide.RefreshCw(), 12, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentCyan }),
					core.Text{
						Content: "扫描",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11.5, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).AccentCyan}
						},
					},
				},
			},
		),
	)
}

// =========================================================================
// 2. Bespoke Graphical Mini-Stage & Expanded Live Preview Artwork
// =========================================================================

func renderPluginGraphicArtwork(ctrl *Controller, item plugin.StorePluginListing, expanded bool) core.Node {
	switch item.VisualKind {
	case "focus_tide":
		return renderArtworkFocusTide(ctrl, item, expanded)
	case "warm_tide":
		return renderArtworkWarmTide(ctrl, item, expanded)
	case "quick_paste":
		return renderArtworkQuickPaste(ctrl, item, expanded)
	case "menubar":
		return renderArtworkMenuBar(ctrl, expanded)
	case "capture":
		return renderArtworkCapture(ctrl, expanded)
	case "keepawake":
		return renderArtworkKeepAwake(ctrl, expanded)
	case "sidechord":
		return renderArtworkSideChord(ctrl, expanded)
	case "mousedpi":
		return renderArtworkMouseDPI(ctrl, expanded)
	default:
		return hstack(
			core.Style{Gap: 10, AlignItems: core.AlignCenter},
			core.View{
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Width:          core.Pt(42),
						Height:         core.Pt(42),
						CornerRadius:   12,
						Background:     p.SoftFill(p.AccentCyan),
						BorderWidth:    1,
						BorderColor:    p.SoftBorder(p.AccentCyan),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				Children: []core.Node{
					lucideIcon(lucide.Puzzle(), 20, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentCyan }),
				},
			},
			core.Text{
				Content: ".dylib 原生模块",
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Mid}
				},
			},
		)
	}
}

func renderArtworkFocusTide(ctrl *Controller, item plugin.StorePluginListing, expanded bool) core.Node {
	accentFn := func() core.Color {
		hex := ctrl.StoreFieldString(item.ID, "accent_color")
		if hex != "" {
			return parseCoreHex(hex)
		}
		return paletteFor(ctrl.IsDark.Get()).AccentAmber
	}
	timerTextFn := func() string {
		st := ctrl.FocusTideStatus.Get()
		if ctrl.IsStorePluginInstalled(item.ID) && (st.Running || st.Phase != "idle") {
			return formatMMSS(st.RemainingSec)
		}
		mins := int(ctrl.StoreFieldFloat(item.ID, "focus_minutes") + 0.5)
		if mins <= 0 {
			mins = 25
		}
		return fmt.Sprintf("%02d:00", mins)
	}
	modeLabelFn := func() string {
		switch ctrl.StoreFieldString(item.ID, "rhythm_mode") {
		case "flow":
			return "深度心流"
		case "countdown":
			return "单次倒数"
		default:
			return "循环番茄"
		}
	}

	if !expanded {
		return hstack(
			core.Style{Gap: 10, AlignItems: core.AlignCenter},
			// Concentric glowing tidal ring
			core.View{
				StyleFunc: func() core.Style {
					acc := accentFn()
					return core.Style{
						Width:          core.Pt(46),
						Height:         core.Pt(46),
						CornerRadius:   23,
						Background:     acc.Faded(0.14),
						BorderWidth:    2,
						BorderColor:    acc.Faded(0.75),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				Children: []core.Node{
					core.View{
						StyleFunc: func() core.Style {
							acc := accentFn()
							return core.Style{
								Width:          core.Pt(26),
								Height:         core.Pt(26),
								CornerRadius:   13,
								Background:     acc.Faded(0.28),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							lucideIcon(lucide.Timer(), 14, accentFn),
						},
					},
				},
			},
			vstack(
				core.Style{Gap: 3},
				core.Text{
					ContentFunc: timerTextFn,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   18,
							FontWeight: core.FontWeightBold,
							FontFamily: "SF Mono, Menlo, monospace",
							Color:      paletteFor(ctrl.IsDark.Get()).Text,
						}
					},
				},
				core.Text{
					ContentFunc: modeLabelFn,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 10.5, FontWeight: core.FontWeightMedium, Color: accentFn()}
					},
				},
			),
		)
	}

	// Expanded Live Interactive Focus Stage
	return hstack(
		core.Style{Width: core.Pct(100), Padding: core.Symmetric(0, 18), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 16},
		hstack(
			core.Style{Gap: 14, AlignItems: core.AlignCenter},
			core.View{
				StyleFunc: func() core.Style {
					acc := accentFn()
					return core.Style{
						Width:          core.Pt(68),
						Height:         core.Pt(68),
						CornerRadius:   34,
						Background:     acc.Faded(0.14),
						BorderWidth:    2.5,
						BorderColor:    acc,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				Children: []core.Node{
					core.View{
						StyleFunc: func() core.Style {
							acc := accentFn()
							return core.Style{
								Width:          core.Pt(44),
								Height:         core.Pt(44),
								CornerRadius:   22,
								Background:     acc.Faded(0.24),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{lucideIcon(lucide.Timer(), 20, accentFn)},
					},
				},
			},
			vstack(
				core.Style{Gap: 4},
				core.Text{
					TestID:      "focus-tide-live-timer",
					ContentFunc: timerTextFn,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   28,
							FontWeight: core.FontWeightBold,
							FontFamily: "SF Mono, Menlo, monospace",
							Color:      paletteFor(ctrl.IsDark.Get()).Text,
						}
					},
				},
				core.Text{
					TestID: "focus-tide-live-meta",
					ContentFunc: func() string {
						st := ctrl.FocusTideStatus.Get()
						brk := int(ctrl.StoreFieldFloat(item.ID, "break_minutes") + 0.5)
						if brk <= 0 {
							brk = 5
						}
						stateStr := "就绪"
						if st.Running {
							stateStr = "计时运行中"
						}
						return fmt.Sprintf("%s · 休息 %d 分钟 · %s", modeLabelFn(), brk, stateStr)
					},
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Mid}
					},
				},
			),
		),
		hstack(
			core.Style{Gap: 8, AlignItems: core.AlignCenter},
			core.View{
				TestID: "btn-focus-tide-toggle",
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					acc := accentFn()
					bg := acc
					if ctrl.FocusTideStatus.Get().Running {
						bg = p.FieldBg
					}
					return core.Style{
						Direction:      core.Row,
						Height:         core.Pt(34),
						Padding:        core.Symmetric(0, 14),
						CornerRadius:   9,
						Background:     bg,
						BorderWidth:    1,
						BorderColor:    acc,
						Gap:            6,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				OnPress: func(core.PressEvent) {
					if ctrl.FocusTideStatus.Get().Running {
						ctrl.PauseFocusTide()
					} else {
						ctrl.StartFocusTide()
					}
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							if ctrl.FocusTideStatus.Get().Running {
								return "暂停专注"
							}
							return "开始专注"
						},
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							col := core.RGB(0x0B101B)
							if ctrl.FocusTideStatus.Get().Running {
								col = p.Text
							}
							return core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, Color: col}
						},
					},
				},
			},
			core.View{
				TestID: "btn-focus-tide-reset",
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Width:          core.Pt(34),
						Height:         core.Pt(34),
						CornerRadius:   9,
						Background:     p.FieldBg,
						BorderWidth:    1,
						BorderColor:    p.Edge,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				OnPress: func(core.PressEvent) { ctrl.ResetFocusTide() },
				Children: []core.Node{
					lucideIcon(lucide.RotateCcw(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
				},
			},
		),
	)
}

func renderArtworkWarmTide(ctrl *Controller, item plugin.StorePluginListing, expanded bool) core.Node {
	kelvinFn := func() float64 {
		k := ctrl.StoreFieldFloat(item.ID, "color_temp_k")
		if k < 2700 {
			return 4200
		}
		return k
	}
	intensityFn := func() int {
		v := int(ctrl.StoreFieldFloat(item.ID, "intensity_pct") + 0.5)
		if v <= 0 {
			return 45
		}
		return v
	}

	barW := core.Points(180)
	if expanded {
		barW = 280
	}

	return vstack(
		core.Style{
			Width:          core.Pct(100),
			Padding:        core.Symmetric(0, 18),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            9,
		},
		hstack(
			core.Style{Gap: 10, AlignItems: core.AlignCenter},
			core.View{
				StyleFunc: func() core.Style {
					col := kelvinWarmColor(kelvinFn())
					sz := core.Points(28)
					if expanded {
						sz = 38
					}
					return core.Style{
						Width:          core.Pt(sz),
						Height:         core.Pt(sz),
						CornerRadius:   sz / 2,
						Background:     col,
						BorderWidth:    2,
						BorderColor:    core.RGB(0xFFFFFF).Faded(0.45),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				Children: []core.Node{
					lucideIcon(lucide.Sun(), 15, func() core.Color { return core.RGB(0x131929) }),
				},
			},
			vstack(
				core.Style{Gap: 1},
				core.Text{
					TestID: "warm-tide-live-kelvin",
					ContentFunc: func() string {
						return fmt.Sprintf("%.0f K", kelvinFn())
					},
					StyleFunc: func() core.Style {
						sz := core.Points(16)
						if expanded {
							sz = 22
						}
						return core.Style{
							FontSize:   sz,
							FontWeight: core.FontWeightBold,
							FontFamily: "SF Mono, Menlo, monospace",
							Color:      paletteFor(ctrl.IsDark.Get()).Text,
						}
					},
				},
				core.Show{
					When: func() bool { return expanded },
					Then: func(*core.Scope) core.Node {
						return core.Text{
							ContentFunc: func() string {
								sch := "日落自动"
								switch ctrl.StoreFieldString(item.ID, "schedule") {
								case "always":
									sch = "全天柔和"
								case "manual":
									sch = "手动切换"
								}
								return fmt.Sprintf("暖潮强度 %d%% · %s", intensityFn(), sch)
							},
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 11.5, Color: paletteFor(ctrl.IsDark.Get()).Mid}
							},
						}
					},
				},
			),
		),
		// Kelvin Spectrum Visual Gradient Bar with live position orb
		core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Width:        core.Pt(barW),
					Height:       core.Pt(10),
					CornerRadius: 5,
					Gradients:    []core.Gradient{core.LinearGradient(90, core.RGB(0xFF8A4C), core.RGB(0xFFD08A), core.RGB(0x72D6FF))},
					Position:     core.Relative,
				}
			},
			Children: []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						t := (kelvinFn() - 2700.0) / (6500.0 - 2700.0)
						if t < 0 {
							t = 0
						}
						if t > 1 {
							t = 1
						}
						left := core.Points(t*float64(barW-14) + 1)
						return core.Style{
							Position:     core.Absolute,
							Left:         core.Pt(left),
							Top:          core.Pt(-2),
							Width:        core.Pt(14),
							Height:       core.Pt(14),
							CornerRadius: 7,
							Background:   core.RGB(0xFFFFFF),
							BorderWidth:  2,
							BorderColor:  kelvinWarmColor(kelvinFn()),
						}
					},
				},
			},
		},
	)
}

func renderArtworkQuickPaste(ctrl *Controller, item plugin.StorePluginListing, expanded bool) core.Node {
	return hstack(
		core.Style{Gap: 12, AlignItems: core.AlignCenter},
		// Layered mini clipboard cards
		vstack(
			core.Style{Gap: 4},
			hstackDyn(
				func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Width:        core.Pt(126),
						Height:       core.Pt(24),
						Padding:      core.Symmetric(0, 8),
						CornerRadius: 7,
						Background:   p.CardBg,
						BorderWidth:  1,
						BorderColor:  p.SoftBorder(p.AccentCoral),
						AlignItems:   core.AlignCenter,
						Gap:          6,
					}
				},
				core.View{StyleFunc: func() core.Style { return core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: paletteFor(ctrl.IsDark.Get()).AccentCoral} }},
				core.Text{
					ContentFunc: func() string {
						if ctrl.StoreFieldBool(item.ID, "strip_format") {
							return "已净化纯文本"
						}
						return "保留原始格式"
					},
					StyleFunc: func() core.Style { return core.Style{FontSize: 10.5, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text} },
				},
			),
			hstackDyn(
				func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Width:        core.Pt(112),
						Height:       core.Pt(20),
						Padding:      core.Symmetric(0, 8),
						CornerRadius: 6,
						Background:   p.BarBg.Faded(0.85),
						BorderWidth:  1,
						BorderColor:  p.Line,
						AlignItems:   core.AlignCenter,
					}
				},
				core.Text{
					ContentFunc: func() string {
						lim := int(ctrl.StoreFieldFloat(item.ID, "history_limit") + 0.5)
						if lim <= 0 {
							lim = 40
						}
						return fmt.Sprintf("历史栈上限 %d 条", lim)
					},
					StyleFunc: func() core.Style { return core.Style{FontSize: 10, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
				},
			),
		),
		core.Dynamic(func(*core.Scope) core.Node {
			hk := ctrl.StoreFieldString(item.ID, "hotkey")
			if hk == "" {
				hk = "cmd+shift+v"
			}
			caps := formatHotkeyKeycaps(hk)
			nodes := make([]core.Node, 0, len(caps))
			for _, capStr := range caps {
				nodes = append(nodes, keycapText(ctrl, capStr))
			}
			return hstack(core.Style{Gap: 3, AlignItems: core.AlignCenter}, nodes...)
		}),
	)
}

func renderArtworkMenuBar(ctrl *Controller, expanded bool) core.Node {
	sepTextFn := func() string {
		switch ctrl.MenuBarConfig.Get().SeparatorStyle {
		case "chevron":
			return "‹"
		case "dots":
			return "••"
		default:
			return "🐋"
		}
	}
	dot := func(dim bool, accent bool) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				col := p.Text.Faded(0.85)
				if dim {
					col = p.Hint.Faded(0.35)
				} else if accent {
					col = p.AccentMint
				}
				return core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: col}
			},
		}
	}
	return vstack(
		core.Style{Gap: 8, AlignItems: core.AlignCenter},
		hstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				w := core.Points(184)
				if expanded {
					w = 290
				}
				return core.Style{
					Width:          core.Pt(w),
					Height:         core.Pt(30),
					Padding:        core.Symmetric(0, 12),
					CornerRadius:   15,
					Background:     p.BarBg,
					BorderWidth:    1,
					BorderColor:    p.SoftBorder(p.AccentMint),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
				}
			},
			hstack(core.Style{Gap: 6, AlignItems: core.AlignCenter}, dot(true, false), dot(true, false), dot(true, false)),
			core.View{
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Height:         core.Pt(20),
						Padding:        core.Symmetric(0, 8),
						CornerRadius:   10,
						Background:     p.SoftFill(p.AccentMint),
						BorderWidth:    1,
						BorderColor:    p.SoftBorder(p.AccentMint),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return ctrl.MenuBarConfig.Get().SeparatorStyle == "whale" },
						Then: func(*core.Scope) core.Node {
							return lucideIcon(lucide.PanelTop(), 12, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentMint })
						},
						Else: func(*core.Scope) core.Node {
							return core.Text{
								ContentFunc: sepTextFn,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 11, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).AccentMint}
								},
							}
						},
					},
				},
			},
			hstack(core.Style{Gap: 6, AlignItems: core.AlignCenter}, dot(false, true), dot(false, false), dot(false, false)),
		),
		core.Show{
			When: func() bool { return expanded },
			Then: func(*core.Scope) core.Node {
				return core.Text{
					ContentFunc: func() string {
						mc := ctrl.MenuBarConfig.Get()
						mode := "独立悬浮栏 Tuck Bar"
						if mc.ExpandMode == "inline" {
							mode = "原栏展开"
						}
						return fmt.Sprintf("%s · 自动收起 %d 秒", mode, mc.AutoCollapseSec)
					},
					StyleFunc: func() core.Style { return core.Style{FontSize: 11.5, Color: paletteFor(ctrl.IsDark.Get()).Mid} },
				}
			},
		},
	)
}

func renderArtworkCapture(ctrl *Controller, expanded bool) core.Node {
	return hstack(
		core.Style{Gap: 12, AlignItems: core.AlignCenter},
		// Cyan viewfinder card
		core.View{
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Width:          core.Pt(92),
					Height:         core.Pt(50),
					CornerRadius:   10,
					Background:     p.SoftFill(p.AccentCyan),
					BorderWidth:    1.5,
					BorderColor:    p.AccentCyan,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Direction:      core.Row,
					Gap:            7,
				}
			},
			Children: []core.Node{
				lucideIcon(lucide.Scan(), 18, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentCyan }),
				core.View{
					StyleFunc: func() core.Style {
						hex := ctrl.CaptureConfig.Get().DefaultColor
						return core.Style{
							Width:        core.Pt(12),
							Height:       core.Pt(12),
							CornerRadius: 6,
							Background:   parseCoreHex(hex),
							BorderWidth:  1.5,
							BorderColor:  core.RGB(0xFFFFFF),
						}
					},
				},
			},
		},
		vstack(
			core.Style{Gap: 4},
			core.Dynamic(func(*core.Scope) core.Node {
				cc := ctrl.CaptureConfig.Get()
				caps := formatHotkeyKeycaps(cc.RegionHotkey)
				nodes := make([]core.Node, 0, len(caps))
				for _, k := range caps {
					nodes = append(nodes, keycapText(ctrl, k))
				}
				return hstack(core.Style{Gap: 4, AlignItems: core.AlignCenter}, nodes...)
			}),
			core.Text{
				ContentFunc: func() string {
					cc := ctrl.CaptureConfig.Get()
					return strings.ToUpper(cc.SaveFormat) + " · " + cc.DefaultTool
				},
				StyleFunc: func() core.Style { return core.Style{FontSize: 10.5, Color: paletteFor(ctrl.IsDark.Get()).Mid} },
			},
		),
	)
}

func renderArtworkKeepAwake(ctrl *Controller, expanded bool) core.Node {
	return hstack(
		core.Style{Gap: 12, AlignItems: core.AlignCenter},
		core.View{
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Width:          core.Pt(44),
					Height:         core.Pt(44),
					CornerRadius:   22,
					Background:     p.SoftFill(p.AccentAmber),
					BorderWidth:    1.5,
					BorderColor:    p.SoftBorder(p.AccentAmber),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
			},
			Children: []core.Node{lucideIcon(lucide.Coffee(), 19, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentAmber })},
		},
		vstack(
			core.Style{Gap: 2},
			core.Text{
				ContentFunc: func() string {
					st := ctrl.KeepAwakeStatus.Get()
					if st.Active {
						return keepawake.FormatCountdown(st)
					}
					d := ctrl.KeepAwakeConfig.Get().DefaultDurationMin
					if d == 0 {
						return "∞ 持续"
					}
					return fmt.Sprintf("%02d:00:00", d/60)
				},
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   17,
						FontWeight: core.FontWeightBold,
						FontFamily: "SF Mono, Menlo, monospace",
						Color:      paletteFor(ctrl.IsDark.Get()).Text,
					}
				},
			},
			core.Text{
				ContentFunc: func() string {
					kc := ctrl.KeepAwakeConfig.Get()
					return fmt.Sprintf("低电 < %d%% 保护", kc.LowBatteryThreshold)
				},
				StyleFunc: func() core.Style { return core.Style{FontSize: 10.5, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
			},
		),
	)
}

func renderArtworkSideChord(ctrl *Controller, expanded bool) core.Node {
	return hstack(
		core.Style{Gap: 12, AlignItems: core.AlignCenter},
		sideButtonsGlyph(ctrl, true, true),
		vstack(
			core.Style{Gap: 4},
			hstack(
				core.Style{Gap: 4, AlignItems: core.AlignCenter},
				keycapBadge(ctrl, KeycapBadgeInfo{IconKind: "return"}),
				keycapText(ctrl, "Fn"),
				keycapBadge(ctrl, KeycapBadgeInfo{IconKind: "delete"}),
			),
			core.Text{
				ContentFunc: func() string {
					sc := ctrl.SideConfig.Get()
					return fmt.Sprintf("长按 %dms / %dms", sc.UpHoldMs, sc.DownHoldMs)
				},
				StyleFunc: func() core.Style { return core.Style{FontSize: 10.5, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
			},
		),
	)
}

func renderArtworkMouseDPI(ctrl *Controller, expanded bool) core.Node {
	return hstack(
		core.Style{Gap: 12, AlignItems: core.AlignCenter},
		core.View{
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Width:          core.Pt(42),
					Height:         core.Pt(42),
					CornerRadius:   12,
					Background:     p.SoftFill(p.AccentLavender),
					BorderWidth:    1.5,
					BorderColor:    p.SoftBorder(p.AccentLavender),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
			},
			Children: []core.Node{lucideIcon(lucide.Gauge(), 19, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentLavender })},
		},
		vstack(
			core.Style{Gap: 3},
			core.Text{
				ContentFunc: func() string {
					if d, ok := ctrl.SelectedDPIDevice(); ok && d.CurrentDPI > 0 {
						return fmt.Sprintf("%d DPI", d.CurrentDPI)
					}
					return "HID++ 2.0"
				},
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 16, FontWeight: core.FontWeightBold, FontFamily: "SF Mono, Menlo, monospace", Color: paletteFor(ctrl.IsDark.Get()).Text}
				},
			},
			core.Text{
				ContentFunc: func() string {
					md := ctrl.DPIConfig.Get()
					if md.AutoRestoreOnReconnect {
						return "重连自动恢复 · 已开启"
					}
					return "手动调节模式"
				},
				StyleFunc: func() core.Style { return core.Style{FontSize: 10.5, Color: paletteFor(ctrl.IsDark.Get()).Hint} },
			},
		),
	)
}

// =========================================================================
// 3. In-Place Graphical Config Studio (Presets + Declarative Controls + Progressive Disclosure)
// =========================================================================

func renderStoreConfigStudio(cx *core.Scope, ctrl *Controller, item plugin.StorePluginListing) core.Node {
	return vstack(
		core.Style{Width: core.Pct(100), Gap: 14},

		// 1. Top Breadcrumb & Lifecycle Action Header
		hstack(
			core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 10},
			hstack(
				core.Style{Gap: 8, AlignItems: core.AlignCenter},
				core.View{
					TestID: "btn-store-back",
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Direction:      core.Row,
							Height:         core.Pt(30),
							Padding:        core.Symmetric(0, 10),
							CornerRadius:   8,
							Background:     p.WellBg,
							BorderWidth:    1,
							BorderColor:    p.Line,
							Gap:            5,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					OnPress: func(core.PressEvent) { ctrl.BackToStoreGrid() },
					Children: []core.Node{
						lucideIcon(lucide.ArrowLeft(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
						core.Text{
							Content: "插件商店",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Mid}
							},
						},
					},
				},
				core.Text{
					TestID:  "store-config-title",
					Content: item.Name,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 20, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
					},
				},
				core.View{
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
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
							Content: "v" + item.Version,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 10.5, FontFamily: "SF Mono, Menlo, monospace", Color: paletteFor(ctrl.IsDark.Get()).Hint}
							},
						},
					},
				},
			),
			hstack(
				core.Style{Gap: 8, AlignItems: core.AlignCenter},
				core.Show{
					When: func() bool { return ctrl.IsStorePluginInstalled(item.ID) },
					Then: func(*core.Scope) core.Node {
						return hstack(
							core.Style{Gap: 8, AlignItems: core.AlignCenter},
							ui.Switch{
								TestID: "store-config-enable-switch",
								Checked: func() bool {
									return ctrl.IsStorePluginEnabled(item.ID)
								},
								OnChange: func(on bool) {
									ctrl.SetStorePluginEnabled(item.ID, on)
								},
								Label: item.Name,
							},
							core.Show{
								When: func() bool { return !item.CoreBuiltin },
								Then: func(*core.Scope) core.Node {
									return core.View{
										TestID: "btn-store-uninstall",
										StyleFunc: func() core.Style {
											p := paletteFor(ctrl.IsDark.Get())
											return core.Style{
												Height:         core.Pt(28),
												Padding:        core.Symmetric(0, 10),
												CornerRadius:   8,
												Background:     p.SoftFill(p.AccentCoral),
												BorderWidth:    1,
												BorderColor:    p.SoftBorder(p.AccentCoral),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
											}
										},
										OnPress: func(core.PressEvent) { ctrl.UninstallStorePlugin(item.ID) },
										Children: []core.Node{
											core.Text{
												Content: "卸载",
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).AccentCoral}
												},
											},
										},
									}
								},
							},
						)
					},
					Else: func(*core.Scope) core.Node {
						return core.View{
							TestID: "btn-store-detail-install",
							StyleFunc: func() core.Style {
								p := paletteFor(ctrl.IsDark.Get())
								return core.Style{
									Direction:      core.Row,
									Height:         core.Pt(30),
									Padding:        core.Symmetric(0, 14),
									CornerRadius:   8,
									Background:     p.SaveBg,
									Gap:            5,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
								}
							},
							OnPress: func(core.PressEvent) { ctrl.InstallStorePlugin(item.ID) },
							Children: []core.Node{
								lucideIcon(lucide.Plus(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).SaveText }),
								core.Text{
									Content: "安装插件",
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).SaveText}
									},
								},
							},
						}
					},
				},
			),
		),

		renderStoreToastBanner(ctrl),

		// 2. Expanded Live Graphical Preview Stage
		core.View{
			TestID: "store-live-preview-stage",
			StyleFunc: func() core.Style {
				dark := ctrl.IsDark.Get()
				p := paletteFor(dark)
				acc := storeAccentColor(p, item.AccentKey)
				g1 := acc.Faded(0.20)
				g2 := acc.Faded(0.04)
				if !dark {
					g1 = acc.Faded(0.14)
					g2 = acc.Faded(0.02)
				}
				return core.Style{
					Width:          core.Pct(100),
					Height:         core.Pt(118),
					CornerRadius:   16,
					Background:     p.WellBg,
					Gradients:      []core.Gradient{core.LinearGradient(135, g1, g2)},
					BorderWidth:    1,
					BorderColor:    p.SoftBorder(acc),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Overflow:       core.Hidden,
				}
			},
			Children: []core.Node{
				renderPluginGraphicArtwork(ctrl, item, true),
			},
		},

		// 3. One-Click Presets Row + Reset Defaults
		core.Show{
			When: func() bool { return len(item.Presets) > 0 },
			Then: func(*core.Scope) core.Node {
				presetNodes := make([]core.Node, 0, len(item.Presets))
				for _, pr := range item.Presets {
					preset := pr
					presetNodes = append(presetNodes, core.View{
						TestID: "store-preset-" + preset.ID,
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							acc := storeAccentColor(p, item.AccentKey)
							return core.Style{
								Height:         core.Pt(30),
								Padding:        core.Symmetric(0, 12),
								CornerRadius:   9,
								Background:     p.CardBg,
								BorderWidth:    1,
								BorderColor:    p.SoftBorder(acc),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						OnPress: func(core.PressEvent) { ctrl.ApplyStorePreset(item.ID, preset.ID) },
						Children: []core.Node{
							core.Text{
								Content: preset.Label,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
								},
							},
						},
					})
				}
				return hstack(
					core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
					hstack(
						core.Style{Gap: 7, AlignItems: core.AlignCenter, Wrap: core.Wrap, FlexGrow: 1},
						core.Text{
							Content: "快捷预设",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Hint}
							},
						},
						hstack(core.Style{Gap: 7, Wrap: core.Wrap}, presetNodes...),
					),
					core.View{
						TestID: "btn-store-reset-defaults",
						Style:  core.Style{Direction: core.Row, Gap: 4, AlignItems: core.AlignCenter, Padding: core.Symmetric(4, 4)},
						OnPress: func(core.PressEvent) {
							ctrl.ResetStorePluginDefaults(item.ID)
						},
						Children: []core.Node{
							lucideIcon(lucide.RotateCcw(), 12, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint }),
							core.Text{
								Content: "恢复默认",
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 11.5, Color: paletteFor(ctrl.IsDark.Get()).Hint}
								},
							},
						},
					},
				)
			},
		},

		// 4. Structured Declarative Config Sections (Core always visible; Advanced progressive disclosure)
		renderStoreConfigSections(cx, ctrl, item),

		// 5. Bottom Real-Time Persistence Strip + Optional Jump to Dedicated Workspace
		hstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Padding:        core.Symmetric(10, 14),
					CornerRadius:   12,
					Background:     p.WellBg,
					BorderWidth:    1,
					BorderColor:    p.Line,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            10,
				}
			},
			hstack(
				core.Style{Gap: 7, AlignItems: core.AlignCenter},
				core.View{
					StyleFunc: func() core.Style {
						return core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: paletteFor(ctrl.IsDark.Get()).AccentMint}
					},
				},
				core.Text{
					Content: "所有修改实时生效并自动持久化至 config.json",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 11.5, Color: paletteFor(ctrl.IsDark.Get()).Mid}
					},
				},
			),
			core.Show{
				When: func() bool { return item.DedicatedPage != "" },
				Then: func(*core.Scope) core.Node {
					return core.View{
						TestID: "btn-store-open-dedicated",
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							acc := storeAccentColor(p, item.AccentKey)
							return core.Style{
								Direction:      core.Row,
								Height:         core.Pt(26),
								Padding:        core.Symmetric(0, 10),
								CornerRadius:   7,
								Background:     p.SoftFill(acc),
								BorderWidth:    1,
								BorderColor:    p.SoftBorder(acc),
								Gap:            4,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						OnPress: func(core.PressEvent) {
							ctrl.Navigate(PageID(item.DedicatedPage))
						},
						Children: []core.Node{
							core.Text{
								Content: "专属工作区",
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 11.5, FontWeight: core.FontWeightSemibold, Color: storeAccentColor(paletteFor(ctrl.IsDark.Get()), item.AccentKey)}
								},
							},
							lucideIcon(lucide.ChevronRight(), 12, func() core.Color { return storeAccentColor(paletteFor(ctrl.IsDark.Get()), item.AccentKey) }),
						},
					}
				},
			},
		),
	)
}

func renderStoreConfigSections(cx *core.Scope, ctrl *Controller, item plugin.StorePluginListing) core.Node {
	if len(item.Sections) == 0 {
		return vstackDyn(
			func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				return core.Style{
					Padding:      core.All(16),
					CornerRadius: 14,
					Background:   p.CardBg,
					BorderWidth:  1,
					BorderColor:  p.Line,
					Gap:          6,
				}
			},
			core.Text{
				Content: item.Summary,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Mid}
				},
			},
		)
	}

	nodes := make([]core.Node, 0, len(item.Sections))
	for _, sec := range item.Sections {
		section := sec
		if section.CollapsedByDefault {
			nodes = append(nodes, vstackDyn(
				func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Width:        core.Pct(100),
						CornerRadius: 14,
						Background:   p.CardBg,
						BorderWidth:  1,
						BorderColor:  p.Line,
						Overflow:     core.Hidden,
					}
				},
				core.View{
					TestID: "store-advanced-toggle",
					Style: core.Style{
						Direction:      core.Row,
						Height:         core.Pt(44),
						Padding:        core.Symmetric(0, 16),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
					},
					OnPress: func(core.PressEvent) {
						ctrl.StoreAdvancedOpen.Set(!ctrl.StoreAdvancedOpen.Get())
					},
					Children: []core.Node{
						hstack(
							core.Style{Gap: 8, AlignItems: core.AlignCenter},
							lucideIcon(lucide.SlidersHorizontal(), 14, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
							core.Text{
								Content: fmt.Sprintf("%s（%d 项）", section.Title, len(section.Fields)),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
								},
							},
						),
						core.Show{
							When: ctrl.StoreAdvancedOpen.Get,
							Then: func(*core.Scope) core.Node {
								return lucideIcon(lucide.ChevronDown(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid })
							},
							Else: func(*core.Scope) core.Node {
								return lucideIcon(lucide.ChevronRight(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Hint })
							},
						},
					},
				},
				core.Show{
					When: ctrl.StoreAdvancedOpen.Get,
					Then: func(scx *core.Scope) core.Node {
						return vstackDyn(
							func() core.Style {
								return core.Style{
									Padding:     core.Edges{Left: 16, Right: 16, Bottom: 8},
									Borders:     core.Edges{Top: 1},
									BorderColor: paletteFor(ctrl.IsDark.Get()).Line,
								}
							},
							renderStoreFieldList(scx, ctrl, item, section.Fields)...,
						)
					},
				},
			))
		} else {
			nodes = append(nodes, vstackDyn(
				func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Width:        core.Pct(100),
						Padding:      core.Edges{Left: 16, Right: 16, Top: 12, Bottom: 6},
						CornerRadius: 14,
						Background:   p.CardBg,
						BorderWidth:  1,
						BorderColor:  p.Line,
					}
				},
				core.Text{
					Content: section.Title,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   11.5,
							FontWeight: core.FontWeightSemibold,
							Color:      paletteFor(ctrl.IsDark.Get()).Hint,
							Margin:     core.Edges{Bottom: 4},
						}
					},
				},
				vstack(core.Style{Width: core.Pct(100)}, renderStoreFieldList(cx, ctrl, item, section.Fields)...),
			))
		}
	}
	return vstack(core.Style{Width: core.Pct(100), Gap: 12}, nodes...)
}

func renderStoreFieldList(_ *core.Scope, ctrl *Controller, item plugin.StorePluginListing, fields []plugin.ConfigField) []core.Node {
	rows := make([]core.Node, 0, len(fields))
	for idx, f := range fields {
		field := f
		isLast := idx == len(fields)-1
		rows = append(rows, renderStoreConfigField(ctrl, item, field, isLast))
	}
	return rows
}

func renderStoreConfigField(ctrl *Controller, item plugin.StorePluginListing, field plugin.ConfigField, isLast bool) core.Node {
	rowBorder := func() core.Style {
		s := core.Style{
			Width:   core.Pct(100),
			Padding: core.Symmetric(11, 0),
		}
		if !isLast {
			s.Borders = core.Edges{Bottom: 1}
			s.BorderColor = paletteFor(ctrl.IsDark.Get()).Line
		}
		return s
	}

	labelBlock := vstack(
		core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
		core.Text{
			Content: field.Label,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
			},
		},
		core.Show{
			When: func() bool { return field.Hint != "" },
			Then: func(*core.Scope) core.Node {
				return core.Text{
					Content: field.Hint,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 11.5, Color: paletteFor(ctrl.IsDark.Get()).Hint}
					},
				}
			},
		},
	)

	switch field.Kind {
	case plugin.FieldToggle:
		return hstackDyn(
			func() core.Style {
				s := rowBorder()
				s.AlignItems = core.AlignCenter
				s.JustifyContent = core.JustifySpaceBetween
				s.Gap = 12
				return s
			},
			labelBlock,
			ui.Switch{
				TestID:   "store-toggle-" + field.Key,
				Checked:  func() bool { return ctrl.StoreFieldBool(item.ID, field.Key) },
				OnChange: func(on bool) { ctrl.SetStoreFieldValue(item.ID, field.Key, on) },
				Label:    field.Label,
			},
		)

	case plugin.FieldSegment:
		segNodes := make([]core.Node, 0, len(field.Options))
		for _, opt := range field.Options {
			o := opt
			segNodes = append(segNodes, core.View{
				TestID: "store-seg-" + field.Key + "-" + o.Value,
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					active := ctrl.StoreFieldString(item.ID, field.Key) == o.Value
					s := core.Style{
						Height:         core.Pt(26),
						Padding:        core.Symmetric(0, 10),
						CornerRadius:   7,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
					if active {
						s.Background = p.TabSelBg
					}
					return s
				},
				OnPress: func(core.PressEvent) { ctrl.SetStoreFieldValue(item.ID, field.Key, o.Value) },
				Children: []core.Node{
					core.Text{
						Content: o.Label,
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							active := ctrl.StoreFieldString(item.ID, field.Key) == o.Value
							col := p.Hint
							w := core.FontWeightMedium
							if active {
								col = p.Text
								w = core.FontWeightSemibold
							}
							return core.Style{FontSize: 11.5, FontWeight: w, Color: col}
						},
					},
				},
			})
		}
		return hstackDyn(
			func() core.Style {
				s := rowBorder()
				s.AlignItems = core.AlignCenter
				s.JustifyContent = core.JustifySpaceBetween
				s.Gap = 12
				return s
			},
			labelBlock,
			hstackDyn(
				func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Padding:      core.All(3),
						CornerRadius: 9,
						Background:   p.WellBg,
						BorderWidth:  1,
						BorderColor:  p.Line,
						Gap:          2,
						FlexShrink:   core.Shrink(0),
					}
				},
				segNodes...,
			),
		)

	case plugin.FieldSwatch:
		dots := make([]core.Node, 0, len(field.Options))
		for idx, opt := range field.Options {
			o := opt
			i := idx
			dots = append(dots, core.View{
				TestID: fmt.Sprintf("store-swatch-%s-%d", field.Key, i),
				Label:  o.Label,
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					cur := ctrl.StoreFieldString(item.ID, field.Key)
					selected := strings.EqualFold(cur, o.Value)
					bw := core.Points(1)
					bc := p.Edge
					if selected {
						bw = 2.5
						bc = p.Text
					}
					return core.Style{
						Width:        core.Pt(22),
						Height:       core.Pt(22),
						CornerRadius: 11,
						Background:   parseCoreHex(o.Color),
						BorderWidth:  bw,
						BorderColor:  bc,
					}
				},
				OnPress: func(core.PressEvent) { ctrl.SetStoreFieldValue(item.ID, field.Key, o.Value) },
			})
		}
		return hstackDyn(
			func() core.Style {
				s := rowBorder()
				s.AlignItems = core.AlignCenter
				s.JustifyContent = core.JustifySpaceBetween
				s.Gap = 12
				return s
			},
			labelBlock,
			hstack(core.Style{Gap: 8, AlignItems: core.AlignCenter, FlexShrink: core.Shrink(0)}, dots...),
		)

	case plugin.FieldHotkey:
		hkNodes := make([]core.Node, 0, len(field.Options))
		for _, opt := range field.Options {
			o := opt
			hkNodes = append(hkNodes, core.View{
				TestID: "store-hotkey-" + field.Key + "-" + strings.ReplaceAll(o.Value, "+", "-"),
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					acc := storeAccentColor(p, item.AccentKey)
					active := strings.EqualFold(ctrl.StoreFieldString(item.ID, field.Key), o.Value)
					bg := p.KeyBg
					border := p.Edge
					if active {
						bg = p.SoftFill(acc)
						border = acc
					}
					return core.Style{
						Height:         core.Pt(28),
						Padding:        core.Symmetric(0, 10),
						CornerRadius:   7,
						Background:     bg,
						Borders:        core.Edges{Top: 1, Right: 1, Bottom: 2, Left: 1},
						BorderColor:    border,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				OnPress: func(core.PressEvent) { ctrl.SetStoreFieldValue(item.ID, field.Key, o.Value) },
				Children: []core.Node{
					core.Text{
						Content: o.Label,
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							active := strings.EqualFold(ctrl.StoreFieldString(item.ID, field.Key), o.Value)
							col := p.Mid
							if active {
								col = storeAccentColor(p, item.AccentKey)
							}
							return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, FontFamily: "SF Mono, Menlo, monospace", Color: col}
						},
					},
				},
			})
		}
		return hstackDyn(
			func() core.Style {
				s := rowBorder()
				s.AlignItems = core.AlignCenter
				s.JustifyContent = core.JustifySpaceBetween
				s.Gap = 12
				return s
			},
			labelBlock,
			hstack(core.Style{Gap: 6, AlignItems: core.AlignCenter, FlexShrink: core.Shrink(0)}, hkNodes...),
		)

	default: // FieldSlider
		chips := make([]core.Node, 0, len(field.Presets))
		for _, pv := range field.Presets {
			val := pv
			chips = append(chips, core.View{
				TestID: fmt.Sprintf("store-chip-%s-%.0f", field.Key, val),
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					acc := storeAccentColor(p, item.AccentKey)
					cur := ctrl.StoreFieldFloat(item.ID, field.Key)
					active := math.Abs(cur-val) < 0.5
					bg := p.WellBg
					border := p.Line
					if active {
						bg = p.SoftFill(acc)
						border = p.SoftBorder(acc)
					}
					return core.Style{
						Height:         core.Pt(22),
						Padding:        core.Symmetric(0, 8),
						CornerRadius:   6,
						Background:     bg,
						BorderWidth:    1,
						BorderColor:    border,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				OnPress: func(core.PressEvent) { ctrl.SetStoreFieldValue(item.ID, field.Key, val) },
				Children: []core.Node{
					core.Text{
						Content: fmt.Sprintf("%.0f%s", val, field.Unit),
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							cur := ctrl.StoreFieldFloat(item.ID, field.Key)
							col := p.Hint
							if math.Abs(cur-val) < 0.5 {
								col = storeAccentColor(p, item.AccentKey)
							}
							return core.Style{FontSize: 10.5, FontWeight: core.FontWeightMedium, Color: col}
						},
					},
				},
			})
		}

		return vstackDyn(
			func() core.Style {
				s := rowBorder()
				s.Gap = 8
				return s
			},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 10},
				labelBlock,
				core.View{
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						acc := storeAccentColor(p, item.AccentKey)
						return core.Style{
							Height:         core.Pt(24),
							Padding:        core.Symmetric(0, 9),
							CornerRadius:   7,
							Background:     p.SoftFill(acc),
							BorderWidth:    1,
							BorderColor:    p.SoftBorder(acc),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					Children: []core.Node{
						core.Text{
							TestID: "store-value-" + field.Key,
							ContentFunc: func() string {
								v := ctrl.StoreFieldFloat(item.ID, field.Key)
								if field.Key == "default_duration_min" && v < 1 {
									return "无限 ∞"
								}
								return fmt.Sprintf("%.0f %s", v, field.Unit)
							},
							StyleFunc: func() core.Style {
								return core.Style{
									FontSize:   12,
									FontWeight: core.FontWeightBold,
									FontFamily: "SF Mono, Menlo, monospace",
									Color:      storeAccentColor(paletteFor(ctrl.IsDark.Get()), item.AccentKey),
								}
							},
						},
					},
				},
			),
			hstack(
				core.Style{Gap: 10, AlignItems: core.AlignCenter, Width: core.Pct(100)},
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{
						ui.Slider{
							TestID:   "store-slider-" + field.Key,
							Value:    func() float64 { return ctrl.StoreFieldFloat(item.ID, field.Key) },
							OnChange: func(v float64) { ctrl.SetStoreFieldValue(item.ID, field.Key, v) },
							Min:      field.Min,
							Max:      field.Max,
							Step:     field.Step,
							Label:    field.Label,
							Style:    core.Style{Width: core.Pct(100)},
						},
					},
				},
				core.Show{
					When: func() bool { return len(chips) > 0 },
					Then: func(*core.Scope) core.Node {
						return hstack(core.Style{Gap: 5, AlignItems: core.AlignCenter, FlexShrink: core.Shrink(0)}, chips...)
					},
				},
			),
		)
	}
}
