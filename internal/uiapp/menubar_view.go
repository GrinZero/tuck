package uiapp

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/pocketlake/tuck/internal/plugins/menubar"
)

type menuBarDragPayload struct {
	ItemKey    string
	WindowID   uint32
	Owner      string
	SourceZone menubar.Section
}

type menuBarDragHover struct {
	Active       bool
	TargetZone   menubar.Section
	AnchorKey    string
	InsertBefore bool
}

// renderMenuBarWorkspace renders Tuck's upgraded Three-Zone (Visible / Hidden / Always-Hidden)
// 60fps native drag-and-drop organizer with Tuck Bar controls, truthful health/conflict banners,
// real scroll-bound indicator, and reactive same-ID item updates.
func renderMenuBarWorkspace(cx *core.Scope, ctrl *Controller) core.Node {
	dragSourceKey := core.NewSignal(cx, "")
	dragHover := core.NewSignal(cx, menuBarDragHover{})
	lastDropAt := core.NewSignal(cx, time.Time{})
	lastDragActivityAt := core.NewSignal(cx, time.Time{})

	// Real bound horizontal scroll state for Hidden capsule scrollbar.
	hidScrollOffset := core.NewSignal(cx, core.Points(0))
	hidScrollContent := core.NewSignal(cx, core.Points(0))
	hidScrollViewport := core.NewSignal(cx, core.Points(0))

	clearDragUI := func() {
		dragSourceKey.Set("")
		dragHover.Set(menuBarDragHover{})
		ctrl.SetMenuBarUIDragActive(false)
	}

	scheduleDragCancelCleanup := func() {
		time.AfterFunc(240*time.Millisecond, func() {
			if cx == nil || cx.Disposed() {
				return
			}
			cx.Post(func() {
				if cx.Disposed() {
					return
				}
				if dragSourceKey.Get() != "" && !dragHover.Get().Active && time.Since(lastDragActivityAt.Get()) >= 200*time.Millisecond {
					clearDragUI()
				}
			})
		})
	}

	isNoOpDrop := func(payload menuBarDragPayload, zone menubar.Section, anchorKey string, anchorWID uint32, before bool) bool {
		if payload.ItemKey == "" {
			return true
		}
		if (anchorKey != "" && payload.ItemKey == anchorKey) || (anchorWID != 0 && payload.WindowID == anchorWID) {
			return true
		}
		if payload.SourceZone != zone {
			return false
		}
		// Dropped on the same section capsule without targeting a specific neighbor -> no-op.
		if anchorKey == "" && anchorWID == 0 {
			return true
		}
		st := ctrl.MenuBarStatus.Get()
		var list []menubar.LiveMenuItem
		switch zone {
		case menubar.SectionHidden:
			list = st.HiddenLiveItems()
		case menubar.SectionAlwaysHidden:
			list = st.AlwaysHiddenLiveItems()
		default:
			list = st.VisibleLiveItems()
		}
		srcIdx, ancIdx := -1, -1
		for i, it := range list {
			if srcIdx < 0 && ((payload.WindowID != 0 && it.WindowID == payload.WindowID) || it.StableKey() == payload.ItemKey) {
				srcIdx = i
			}
			if ancIdx < 0 && ((anchorWID != 0 && it.WindowID == anchorWID) || (anchorKey != "" && it.StableKey() == anchorKey)) {
				ancIdx = i
			}
		}
		if srcIdx >= 0 && ancIdx >= 0 {
			if before && srcIdx == ancIdx-1 {
				return true
			}
			if !before && srcIdx == ancIdx+1 {
				return true
			}
		}
		return false
	}

	commitDrop := func(payload menuBarDragPayload, zone menubar.Section, anchorKey string, anchorWID uint32, before bool) {
		now := time.Now()
		lastDropAt.Set(now)
		lastDragActivityAt.Set(now)
		clearDragUI()
		if isNoOpDrop(payload, zone, anchorKey, anchorWID, before) {
			return
		}
		if ctrl.IsMenuBarMoveInFlight() {
			return
		}
		ctrl.ExecuteMenuBarMoveIntent(menubar.MoveIntent{
			ItemKey:        payload.ItemKey,
			WindowID:       payload.WindowID,
			TargetSection:  zone,
			AnchorKey:      anchorKey,
			AnchorWindowID: anchorWID,
			InsertBefore:   before,
			Generation:     ctrl.MenuBarStatus.Get().Generation,
			Source:         "drag",
		})
	}

	// Tidal-glass capsule styling tailored for both Dark & Light modes (zero harsh borders).
	capsuleSurface := func(zone menubar.Section, isDragOver bool) (bg, border core.Color) {
		dark := ctrl.IsDark.Get()
		p := paletteFor(dark)
		switch zone {
		case menubar.SectionAlwaysHidden:
			if dark {
				bg = core.RGB(0x1B253A)
				border = p.AccentLavender.Faded(0.32)
			} else {
				bg = core.RGB(0xEDF3FB)
				border = p.AccentLavender.Faded(0.35)
			}
		case menubar.SectionHidden:
			if dark {
				bg = core.RGB(0x1E466E)
				border = p.AccentCyan.Faded(0.38)
			} else {
				bg = core.RGB(0x2B7BB8)
				border = core.RGB(0x1C659C).Faded(0.45)
			}
		default: // SectionVisible
			if dark {
				bg = core.RGB(0x246598)
				border = core.RGB(0x63BDFB).Faded(0.42)
			} else {
				bg = core.RGB(0x2E84C2)
				border = core.RGB(0x1E6CA6).Faded(0.45)
			}
		}
		if isDragOver {
			border = p.AccentMint
		}
		return bg, border
	}

	capsuleInk := func(zone menubar.Section) core.Color {
		if zone == menubar.SectionAlwaysHidden && !ctrl.IsDark.Get() {
			return paletteFor(false).Text
		}
		return core.RGB(0xFFFFFF)
	}

	modePill := func(mode, label string, icon *core.SVG) core.Node {
		return core.View{
			TestID: "menubar-expandmode-" + mode,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.MenuBarConfig.Get().ExpandMode == mode
				s := core.Style{
					Direction:      core.Row,
					Height:         core.Pt(28),
					Padding:        core.Symmetric(0, 11),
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
			OnPress: func(core.PressEvent) { ctrl.SetMenuBarExpandMode(mode) },
			Children: []core.Node{
				lucideIcon(icon, 13, func() core.Color {
					p := paletteFor(ctrl.IsDark.Get())
					if ctrl.MenuBarConfig.Get().ExpandMode == mode {
						return p.AccentMint
					}
					return p.Hint
				}),
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						active := ctrl.MenuBarConfig.Get().ExpandMode == mode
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

	// Reactive 60fps draggable item chip: reads itemFn() reactively inside closures so
	// same-ID icon/badge updates always propagate cleanly without remounting the drag source!
	liveIconNode := func(itemFn func() menubar.LiveMenuItem, zone menubar.Section) core.Node {
		initial := itemFn()
		key := initial.StableKey()
		canDragItem := !initial.Immovable && !ctrl.MenuBarStatus.Get().ReadOnlyConflict

		var dragVal any
		var preview core.Node
		if canDragItem {
			dragVal = menuBarDragPayload{
				ItemKey:    key,
				WindowID:   initial.WindowID,
				Owner:      initial.Owner,
				SourceZone: zone,
			}
			preview = core.View{
				StyleFunc: func() core.Style {
					p := paletteFor(ctrl.IsDark.Get())
					return core.Style{
						Direction:      core.Row,
						Height:         core.Pt(34),
						Padding:        core.Symmetric(0, 10),
						CornerRadius:   10,
						Background:     p.BarBg.Faded(0.95),
						BorderWidth:    1.2,
						BorderColor:    p.AccentMint,
						Gap:            6,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				Children: []core.Node{
					core.Dynamic(func(*core.Scope) core.Node {
						cur := itemFn()
						if len(cur.PNGData) > 0 {
							return core.Image{
								Source:     core.ImageSource{Data: cur.PNGData},
								ResizeMode: core.Contain,
								Style:      core.Style{Width: core.Pt(22), Height: core.Pt(22)},
							}
						}
						return lucideIcon(lucide.GripVertical(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentMint })
					}),
					core.Text{
						ContentFunc: func() string { return truncateLabel(itemFn().Owner, 14) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
				},
			}
		}

		tipFunc := func() string {
			it := itemFn()
			t := it.Owner
			if it.Badge != "" && it.Badge != it.Owner {
				t = fmt.Sprintf("%s (%s)", it.Owner, it.Badge)
			}
			if ctrl.MenuBarStatus.Get().ReadOnlyConflict {
				return t + " · 只读冲突保护中"
			}
			if it.Immovable {
				return t + " · 系统固定项（不可拖出常显区）"
			}
			return t + " · 拖动排序 / 跨区，轻点快速迁移"
		}

		insertionLine := func(showBefore bool) core.Node {
			return core.Show{
				When: func() bool {
					h := dragHover.Get()
					return h.Active && h.TargetZone == zone && h.AnchorKey == key && h.InsertBefore == showBefore
				},
				Then: func(*core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:        core.Pt(3),
								Height:       core.Pt(28),
								CornerRadius: 2,
								Background:   paletteFor(ctrl.IsDark.Get()).AccentMint,
								Margin:       core.Symmetric(0, 2),
								FlexShrink:   core.Shrink(0),
							}
						},
					}
				},
			}
		}

		return core.View{
			TestID:      fmt.Sprintf("menubar-live-item-%d", initial.WindowID),
			Label:       initial.Owner,
			DragValue:   dragVal,
			DragPreview: preview,
			CanDrop: func(v any) bool {
				p, ok := v.(menuBarDragPayload)
				return ok && p.ItemKey != "" && !ctrl.MenuBarStatus.Get().ReadOnlyConflict
			},
			OnDragEnter: func(ev core.DragEvent) {
				ctrl.SetMenuBarUIDragActive(true)
				lastDragActivityAt.Set(time.Now())
				if p, ok := ev.Value.(menuBarDragPayload); ok {
					dragSourceKey.Set(p.ItemKey)
				}
				before := ev.Position.X < ev.Size.Width/2
				dragHover.Set(menuBarDragHover{Active: true, TargetZone: zone, AnchorKey: key, InsertBefore: before})
			},
			OnDragOver: func(ev core.DragEvent) {
				ctrl.SetMenuBarUIDragActive(true)
				lastDragActivityAt.Set(time.Now())
				before := ev.Position.X < ev.Size.Width/2
				cur := dragHover.Get()
				if !cur.Active || cur.TargetZone != zone || cur.AnchorKey != key || cur.InsertBefore != before {
					dragHover.Set(menuBarDragHover{Active: true, TargetZone: zone, AnchorKey: key, InsertBefore: before})
				}
			},
			OnDragLeave: func(core.DragEvent) {
				lastDragActivityAt.Set(time.Now())
				cur := dragHover.Get()
				if cur.AnchorKey == key {
					dragHover.Set(menuBarDragHover{})
					ctrl.SetMenuBarUIDragActive(false)
				}
				scheduleDragCancelCleanup()
			},
			OnDrop: func(ev core.DragEvent) {
				if p, ok := ev.Value.(menuBarDragPayload); ok {
					before := ev.Position.X < ev.Size.Width/2
					commitDrop(p, zone, key, itemFn().WindowID, before)
				} else {
					lastDragActivityAt.Set(time.Now())
					clearDragUI()
				}
			},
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
						ContentFunc: tipFunc,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
				},
			},
			StyleFunc: func() core.Style {
				it := itemFn()
				itemW := max(30, it.Width)
				h := dragHover.Get()
				isSource := dragSourceKey.Get() == key
				shiftLeft := core.Points(0)
				shiftRight := core.Points(0)
				if h.Active && h.TargetZone == zone && h.AnchorKey == key {
					if h.InsertBefore {
						shiftLeft = 5
					} else {
						shiftRight = 5
					}
				}
				opacity := float32(1.0)
				if isSource {
					opacity = 0.38
				}
				return core.Style{
					Direction:      core.Row,
					MinWidth:       core.Pt(core.Points(itemW)),
					Height:         core.Pt(38),
					CornerRadius:   8,
					Margin:         core.Edges{Left: shiftLeft, Right: shiftRight},
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					FlexShrink:     core.Shrink(0),
					Opacity:        core.Alpha(opacity),
				}
			},
			OnPress: func(core.PressEvent) {
				// Prevent accidental click-move immediately after any drag gesture or while a move is running.
				if time.Since(lastDropAt.Get()) < 350*time.Millisecond ||
					time.Since(lastDragActivityAt.Get()) < 350*time.Millisecond ||
					ctrl.IsMenuBarMoveInFlight() {
					return
				}
				// Auto-recover from a cancelled drag that left dragSourceKey set outside drop zones.
				if dragSourceKey.Get() != "" {
					clearDragUI()
				}
				it := itemFn()
				if it.Immovable || ctrl.MenuBarStatus.Get().ReadOnlyConflict {
					return
				}
				nextSection := menubar.SectionHidden
				if zone == menubar.SectionHidden {
					nextSection = menubar.SectionVisible
				} else if zone == menubar.SectionAlwaysHidden {
					nextSection = menubar.SectionHidden
				}
				ctrl.ExecuteMenuBarMoveIntent(menubar.MoveIntent{
					ItemKey:       it.StableKey(),
					WindowID:      it.WindowID,
					TargetSection: nextSection,
					Generation:    ctrl.MenuBarStatus.Get().Generation,
					Source:        "click",
				})
			},
			Children: []core.Node{
				insertionLine(true),
				core.Dynamic(func(*core.Scope) core.Node {
					it := itemFn()
					itemW := max(28, it.Width)
					ink := capsuleInk(zone)
					var glyph core.Node
					if len(it.PNGData) > 0 {
						glyph = core.Image{
							Source:     core.ImageSource{Data: it.PNGData},
							ResizeMode: core.Contain,
							Style:      core.Style{Width: core.Pt(core.Points(itemW)), Height: core.Pt(34)},
						}
					} else {
						glyph = core.View{
							Style: core.Style{
								Padding:        core.Symmetric(3, 7),
								CornerRadius:   6,
								Background:     ink.Faded(0.14),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							},
							Children: []core.Node{
								core.Text{
									Content: truncateLabel(it.Owner, 8),
									Style:   core.Style{FontSize: 11, FontWeight: core.FontWeightMedium, Color: ink},
								},
							},
						}
					}
					if !it.Immovable {
						return glyph
					}
					return core.View{
						Style: core.Style{Position: core.Relative, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							glyph,
							core.View{
								Style: core.Style{
									Position: core.Absolute,
									Right:    core.Pt(1),
									Bottom:   core.Pt(2),
								},
								Children: []core.Node{
									lucideIcon(lucide.Lock(), 8, func() core.Color { return ink.Faded(0.75) }),
								},
							},
						},
					}
				}),
				insertionLine(false),
			},
		}
	}

	sectionCapsule := func(
		zone menubar.Section,
		title, engTitle, testID, countTestID string,
		itemsFn func() []menubar.LiveMenuItem,
		subtitleFn func() string,
		leadingNode core.Node,
		emptyHint string,
		bindScrollbar bool,
	) core.Node {
		return vstack(
			core.Style{Width: core.Pct(100), Gap: 6},
			hstack(
				core.Style{Width: core.Pct(100), Gap: 12, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Overflow: core.Hidden},
				hstack(
					core.Style{Gap: 7, AlignItems: core.AlignCenter, FlexShrink: core.Shrink(0)},
					core.Text{
						Content: title,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
						},
					},
					core.Text{
						Content: engTitle,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Hint}
						},
					},
				),
				core.View{
					Style: core.Style{
						Direction:      core.Row,
						FlexShrink:     core.Shrink(1),
						MinWidth:       core.Pt(0),
						Overflow:       core.Hidden,
						JustifyContent: core.JustifyEnd,
						AlignItems:     core.AlignCenter,
					},
					Children: []core.Node{
						core.Text{
							TestID:        countTestID,
							ContentFunc:   subtitleFn,
							MaxLines:      1,
							EllipsizeMode: core.EllipsizeTail,
							StyleFunc: func() core.Style {
								return core.Style{
									FontSize:   11,
									Color:      paletteFor(ctrl.IsDark.Get()).Hint,
									FlexShrink: core.Shrink(1),
									MinWidth:   core.Pt(0),
								}
							},
						},
					},
				},
			),
			core.View{
				TestID: testID,
				CanDrop: func(v any) bool {
					p, ok := v.(menuBarDragPayload)
					return ok && p.ItemKey != "" && !ctrl.MenuBarStatus.Get().ReadOnlyConflict
				},
				OnDragEnter: func(ev core.DragEvent) {
					ctrl.SetMenuBarUIDragActive(true)
					lastDragActivityAt.Set(time.Now())
					if p, ok := ev.Value.(menuBarDragPayload); ok {
						dragSourceKey.Set(p.ItemKey)
					}
					dragHover.Set(menuBarDragHover{Active: true, TargetZone: zone})
				},
				OnDragOver: func(core.DragEvent) {
					ctrl.SetMenuBarUIDragActive(true)
					lastDragActivityAt.Set(time.Now())
					cur := dragHover.Get()
					if !cur.Active || cur.TargetZone != zone {
						dragHover.Set(menuBarDragHover{Active: true, TargetZone: zone})
					}
				},
				OnDragLeave: func(core.DragEvent) {
					lastDragActivityAt.Set(time.Now())
					cur := dragHover.Get()
					if cur.TargetZone == zone && cur.AnchorKey == "" {
						dragHover.Set(menuBarDragHover{})
						ctrl.SetMenuBarUIDragActive(false)
					}
					scheduleDragCancelCleanup()
				},
				OnDrop: func(ev core.DragEvent) {
					if p, ok := ev.Value.(menuBarDragPayload); ok {
						commitDrop(p, zone, "", 0, false)
					} else {
						lastDragActivityAt.Set(time.Now())
						clearDragUI()
					}
				},
				StyleFunc: func() core.Style {
					h := dragHover.Get()
					isOver := h.Active && h.TargetZone == zone
					bg, border := capsuleSurface(zone, isOver)
					showBar := bindScrollbar && hidScrollContent.Get() > hidScrollViewport.Get()+4
					height := core.Pt(52)
					pad := core.Symmetric(0, 10)
					if showBar {
						height = core.Pt(58)
						pad = core.Edges{Left: 10, Right: 10, Top: 4, Bottom: 4}
					}
					return core.Style{
						Width:          core.Pct(100),
						Height:         height,
						CornerRadius:   14,
						Background:     bg,
						BorderWidth:    1.2,
						BorderColor:    border,
						Padding:        pad,
						Direction:      core.Column,
						JustifyContent: core.JustifyCenter,
						Overflow:       core.Hidden,
					}
				},
				Children: []core.Node{
					ui.ScrollView{
						Horizontal: true,
						EdgeColor: func() core.Color {
							bg, _ := capsuleSurface(zone, false)
							return bg
						},
						OnScroll: func(ev core.ScrollEvent) {
							if bindScrollbar {
								hidScrollOffset.Set(ev.Offset.X)
								hidScrollContent.Set(ev.ContentSize.Width)
								hidScrollViewport.Set(ev.Size.Width)
							}
						},
						Style: core.Style{Width: core.Pct(100), Height: core.Pt(42)},
						ContentStyle: core.Style{
							Direction:      core.Row,
							MinWidth:       core.Pct(100),
							Height:         core.Pt(42),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyEnd,
							Padding:        core.Symmetric(0, 4),
							Gap:            4,
						},
						Children: []core.Node{
							leadingNode,
							core.Show{
								When: func() bool { return len(itemsFn()) > 0 },
								Then: func(*core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, Gap: 4, AlignItems: core.AlignCenter},
										Children: []core.Node{
											core.Each(
												itemsFn,
												func(it menubar.LiveMenuItem) string { return it.StableKey() },
												func(_ *core.Scope, itemFn func() menubar.LiveMenuItem, _ func() int) core.Node {
													return liveIconNode(itemFn, zone)
												},
											),
										},
									}
								},
								Else: func(*core.Scope) core.Node {
									return core.View{
										Style: core.Style{
											FlexGrow:       1,
											Height:         core.Pt(34),
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
										},
										Children: []core.Node{
											core.Text{
												Content: emptyHint,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 12, Color: capsuleInk(zone).Faded(0.72)}
												},
											},
										},
									}
								},
							},
						},
					},
					// Real data-bound horizontal scrollbar thumb (tracks actual scroll offset & viewport ratio).
					core.Show{
						When: func() bool {
							return bindScrollbar && hidScrollContent.Get() > hidScrollViewport.Get()+4
						},
						Then: func(*core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Width:        core.Pct(100),
									Height:       core.Pt(4),
									CornerRadius: 2,
									Background:   core.RGB(0xFFFFFF).Faded(0.14),
									Position:     core.Relative,
									Overflow:     core.Hidden,
								},
								Children: []core.Node{
									core.View{
										StyleFunc: func() core.Style {
											cw := float64(hidScrollContent.Get())
											vw := float64(hidScrollViewport.Get())
											ox := float64(hidScrollOffset.Get())
											if cw <= vw || vw <= 0 {
												return core.Style{Width: core.Pct(100), Height: core.Pt(4)}
											}
											ratio := vw / cw
											if ratio < 0.16 {
												ratio = 0.16
											}
											maxOff := cw - vw
											prog := 0.0
											if maxOff > 0 {
												prog = ox / maxOff
												if prog < 0 {
													prog = 0
												}
												if prog > 1 {
													prog = 1
												}
											}
											thumbPct := ratio * 100.0
											leftPct := prog * (100.0 - thumbPct)
											return core.Style{
												Position:     core.Absolute,
												Left:         core.Pct(float32(leftPct)),
												Width:        core.Pct(float32(thumbPct)),
												Height:       core.Pt(4),
												CornerRadius: 2,
												Background:   core.RGB(0xFFFFFF).Faded(0.68),
											}
										},
									},
								},
							}
						},
					},
				},
			},
		)
	}

	triggerBtn := func(val, label string) core.Node {
		return core.View{
			TestID: "menubar-trigger-" + val,
			StyleFunc: func() core.Style {
				p := paletteFor(ctrl.IsDark.Get())
				active := ctrl.MenuBarConfig.Get().ExpandTrigger == val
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
			OnPress: func(core.PressEvent) { ctrl.SetMenuBarExpandTrigger(val) },
			Children: []core.Node{
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						col := p.Hint
						if ctrl.MenuBarConfig.Get().ExpandTrigger == val {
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
			OnPress: func(core.PressEvent) { ctrl.SetMenuBarSeparatorStyle(val) },
			Children: []core.Node{
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						col := p.Hint
						if ctrl.MenuBarConfig.Get().SeparatorStyle == val {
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
		core.Style{Width: core.Pct(100), Gap: 12},

		// Header: Title + Refresh + Collapse/TuckBar quick action
		vstack(
			core.Style{Gap: 6},
			hstack(
				core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				core.Text{
					TestID:  "workspace-title",
					Content: "顶栏收纳",
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 22, FontWeight: core.FontWeightBold, Color: paletteFor(ctrl.IsDark.Get()).Text}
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
						OnPress: func(core.PressEvent) { ctrl.RefreshLiveMenuBar() },
						Children: []core.Node{
							lucideIcon(lucide.RefreshCw(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
						},
					},
					core.View{
						TestID: "menubar-mode-expanded",
						StyleFunc: func() core.Style {
							p := paletteFor(ctrl.IsDark.Get())
							open := ctrl.MenuBarStatus.Get().TuckBar.Open || !ctrl.MenuBarConfig.Get().Collapsed
							bg := p.WellBg
							border := p.Line
							if open {
								bg = p.SoftFill(p.AccentMint)
								border = p.SoftBorder(p.AccentMint)
							}
							return core.Style{
								Direction:      core.Row,
								Height:         core.Pt(30),
								Padding:        core.Symmetric(0, 11),
								CornerRadius:   9,
								Background:     bg,
								BorderWidth:    1,
								BorderColor:    border,
								Gap:            6,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						OnPress: func(core.PressEvent) {
							if ctrl.MenuBarConfig.Get().ExpandMode == "tuck_bar" {
								ctrl.ToggleTuckBar()
								return
							}
							ctrl.ToggleMenuBarCollapsed()
						},
						Children: []core.Node{
							lucideIcon(lucide.Sparkles(), 13, func() core.Color { return paletteFor(ctrl.IsDark.Get()).AccentMint }),
							core.Text{
								ContentFunc: func() string {
									if ctrl.MenuBarConfig.Get().ExpandMode == "tuck_bar" {
										if ctrl.MenuBarStatus.Get().TuckBar.Open {
											return "收起悬浮栏"
										}
										return "打开悬浮栏"
									}
									return boolText(ctrl.MenuBarConfig.Get().Collapsed, "展开隐藏图标", "收起隐藏图标")
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).Text}
								},
							},
						},
					},
				),
			),
			core.Text{
				Content: "直接拖动图标即可同区排序或跨「常显 / 隐藏 / 始终隐藏」三分区迁移；系统固定项已锁定防误移。",
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12, Color: paletteFor(ctrl.IsDark.Get()).Hint}
				},
			},
		),

		// Truthful Health Banner (Manager Conflict Read-Only / Bridge Error / Entry Off-Screen / Permission / No Data)
		core.Show{
			When: func() bool {
				h := ctrl.MenuBarStatus.Get().Health
				return h != "" && h != menubar.HealthRunning && h != menubar.HealthDisabled
			},
			Then: func(*core.Scope) core.Node {
				return hstackDyn(
					func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						h := ctrl.MenuBarStatus.Get().Health
						acc := p.AccentAmber
						if h == menubar.HealthManagerConflict || h == menubar.HealthBridgeError {
							acc = p.AccentCoral
						}
						return core.Style{
							Padding:        core.Symmetric(9, 13),
							CornerRadius:   11,
							Background:     p.SoftFill(acc),
							BorderWidth:    1,
							BorderColor:    p.SoftBorder(acc),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Gap:            10,
						}
					},
					hstack(
						core.Style{Gap: 9, AlignItems: core.AlignCenter, FlexGrow: 1, MinWidth: core.Pt(0)},
						core.Dynamic(func(*core.Scope) core.Node {
							p := paletteFor(ctrl.IsDark.Get())
							h := ctrl.MenuBarStatus.Get().Health
							if h == menubar.HealthManagerConflict || h == menubar.HealthBridgeError {
								return lucideIcon(lucide.ShieldAlert(), 15, func() core.Color { return p.AccentCoral })
							}
							return lucideIcon(lucide.Info(), 15, func() core.Color { return p.AccentAmber })
						}),
						core.Text{
							TestID: "menubar-health-banner",
							ContentFunc: func() string {
								st := ctrl.MenuBarStatus.Get()
								if st.HealthMessage != "" {
									return st.HealthMessage
								}
								return string(st.Health)
							},
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: paletteFor(ctrl.IsDark.Get()).Text, FlexGrow: 1}
							},
						},
					),
					core.Show{
						When: func() bool { return ctrl.MenuBarStatus.Get().Health == menubar.HealthNoPermission },
						Then: func(*core.Scope) core.Node {
							return core.View{
								TestID:  "menubar-btn-grant-permission",
								OnPress: func(core.PressEvent) { ctrl.StartAccessibilityGuide() },
								Children: []core.Node{
									core.Text{
										Content: "前往授权",
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).AccentAmber}
										},
									},
								},
							}
						},
					},
				)
			},
		},

		// Optional Screen Recording subtle banner when Accessibility is granted but Screen Capture is missing
		core.Show{
			When: func() bool {
				st := ctrl.MenuBarStatus.Get()
				return st.Health == menubar.HealthRunning && !st.ScreenCaptureAccess
			},
			Then: func(*core.Scope) core.Node {
				return hstackDyn(
					func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Padding:        core.Symmetric(7, 12),
							CornerRadius:   10,
							Background:     p.SoftFill(p.AccentCyan),
							BorderWidth:    1,
							BorderColor:    p.SoftBorder(p.AccentCyan),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Gap:            8,
						}
					},
					core.Text{
						Content: "未开启「屏幕录制」：已使用应用图标与标题回退显示；授权后可呈现真实 2x 顶栏像素。",
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Text, FlexGrow: 1}
						},
					},
					core.View{
						OnPress: func(core.PressEvent) { ctrl.RequestScreenCapturePermission() },
						Children: []core.Node{
							core.Text{Content: "授权录屏", StyleFunc: func() core.Style { return core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: paletteFor(ctrl.IsDark.Get()).AccentCyan} }},
						},
					},
				)
			},
		},

		// Unmatched saved config items hint (e.g. app not currently running or legacy volatile placeholder key)
		core.Show{
			When: func() bool {
				st := ctrl.MenuBarStatus.Get()
				return st.Health == menubar.HealthRunning && len(st.UnmatchedConfigItems) > 0
			},
			Then: func(*core.Scope) core.Node {
				return hstackDyn(
					func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{
							Padding:        core.Symmetric(7, 12),
							CornerRadius:   10,
							Background:     p.SoftFill(p.AccentAmber),
							BorderWidth:    1,
							BorderColor:    p.SoftBorder(p.AccentAmber),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Gap:            8,
						}
					},
					core.Text{
						TestID: "menubar-unmatched-banner",
						ContentFunc: func() string {
							items := ctrl.MenuBarStatus.Get().UnmatchedConfigItems
							if len(items) == 0 {
								return ""
							}
							var notRunning []string
							var unstable []string
							for _, u := range items {
								if u.Reason == "unstable_positional_key" {
									unstable = append(unstable, u.Key)
								} else {
									notRunning = append(notRunning, u.Key)
								}
							}
							var parts []string
							if len(notRunning) > 0 {
								shown := notRunning
								suffix := ""
								if len(shown) > 4 {
									shown = shown[:4]
									suffix = fmt.Sprintf(" 等 %d 项", len(notRunning))
								}
								parts = append(parts, fmt.Sprintf("有 %d 项暂未在顶栏出现：%s%s（应用启动后将自动恢复）", len(notRunning), strings.Join(shown, "、"), suffix))
							}
							if len(unstable) > 0 {
								shown := unstable
								suffix := ""
								if len(shown) > 3 {
									shown = shown[:3]
									suffix = fmt.Sprintf(" 等 %d 项", len(unstable))
								}
								parts = append(parts, fmt.Sprintf("有 %d 项易变系统占位键已跳过：%s%s（不会自动恢复，请重新拖动确认）", len(unstable), strings.Join(shown, "、"), suffix))
							}
							return "已保存配置中" + strings.Join(parts, "；")
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11, Color: paletteFor(ctrl.IsDark.Get()).Text, FlexGrow: 1}
						},
					},
				)
			},
		},

		// =====================================================================
		// Bar 1: Visible (常显区)
		// =====================================================================
		sectionCapsule(
			menubar.SectionVisible,
			"常显区",
			"Visible",
			"menubar-capsule-visible",
			"menubar-visible-count",
			func() []menubar.LiveMenuItem { return ctrl.MenuBarStatus.Get().VisibleLiveItems() },
			func() string { return fmt.Sprintf("%d 个真实图标 · 始终可见", ctrl.MenuBarVisibleCount()) },
			core.View{
				Style: core.Style{Width: core.Pt(22), Height: core.Pt(34), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.Shrink(0)},
				Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: core.RGB(0xFFFFFF).Faded(0.92)}},
				},
			},
			"拖动任意图标到此处保持常显",
			false,
		),

		// =====================================================================
		// Bar 2: Hidden (隐藏区) + real bound horizontal scrollbar
		// =====================================================================
		sectionCapsule(
			menubar.SectionHidden,
			"隐藏区",
			"Hidden",
			"menubar-capsule-hidden",
			"menubar-hidden-count",
			func() []menubar.LiveMenuItem { return ctrl.MenuBarStatus.Get().HiddenLiveItems() },
			func() string {
				return fmt.Sprintf("%d 个真实图标 · 收纳隐藏", ctrl.MenuBarHiddenCount())
			},
			core.View{
				TestID: "menubar-hidden-sep",
				Style:  core.Style{Width: core.Pt(24), Height: core.Pt(34), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.Shrink(0)},
				OnPress: func(core.PressEvent) {
					if ctrl.MenuBarConfig.Get().ExpandMode == "tuck_bar" {
						ctrl.ToggleTuckBar()
					} else {
						ctrl.ToggleMenuBarCollapsed()
					}
				},
				Children: []core.Node{
					lucideIcon(lucide.ChevronLeft(), 14, func() core.Color { return core.RGB(0xFFFFFF).Faded(0.92) }),
				},
			},
			"拖动图标到此处收纳 · 通过悬浮栏或顶栏一键展开",
			true,
		),

		// =====================================================================
		// Bar 3: Always-Hidden (始终隐藏区 — Third Section)
		// =====================================================================
		core.Show{
			When: func() bool { return ctrl.MenuBarConfig.Get().AlwaysHiddenEnabled },
			Then: func(*core.Scope) core.Node {
				return sectionCapsule(
					menubar.SectionAlwaysHidden,
					"始终隐藏区",
					"Always-Hidden",
					"menubar-capsule-always-hidden",
					"menubar-always-hidden-count",
					func() []menubar.LiveMenuItem { return ctrl.MenuBarStatus.Get().AlwaysHiddenLiveItems() },
					func() string {
						return fmt.Sprintf("%d 个深度隐藏图标 · 仅在需要时切换查看", ctrl.MenuBarAlwaysHiddenCount())
					},
					core.View{
						TestID: "menubar-always-hidden-sep",
						Label:  "切换始终隐藏区展开/收起",
						Style:  core.Style{Width: core.Pt(24), Height: core.Pt(34), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.Shrink(0)},
						OnPress: func(core.PressEvent) {
							ctrl.ToggleMenuBarAlwaysHiddenCollapsed()
						},
						Children: []core.Node{
							core.Dynamic(func(*core.Scope) core.Node {
								st := ctrl.MenuBarStatus.Get()
								icon := lucide.EyeOff()
								if !st.AlwaysHiddenCollapsed || (st.TuckBar.Open && st.TuckBar.ShowAlwaysHidden) {
									icon = lucide.Eye()
								}
								return lucideIcon(icon, 13, func() core.Color {
									return paletteFor(ctrl.IsDark.Get()).AccentLavender
								})
							}),
						},
					},
					"将极少使用的后台图标拖入此处深度隐藏",
					false,
				)
			},
		},

		// =====================================================================
		// Compact Settings Rows (Expand Mode / Trigger / Auto-Collapse / 3rd Zone / Style)
		// =====================================================================
		vstack(
			core.Style{Width: core.Pct(100)},
			// Row 1: Expand Mode (Tuck Bar vs Inline)
			hstackDyn(
				func() core.Style {
					return core.Style{Height: core.Pt(44), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Borders: core.Edges{Bottom: 1}, BorderColor: paletteFor(ctrl.IsDark.Get()).Line}
				},
				hstack(
					core.Style{Gap: 9, AlignItems: core.AlignCenter},
					lucideIcon(lucide.PanelTop(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{Content: "展开形态", StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
				),
				hstackDyn(
					func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{Padding: core.All(3), CornerRadius: 9, Background: p.WellBg, BorderWidth: 1, BorderColor: p.Line, Gap: 2}
					},
					modePill("tuck_bar", "独立悬浮栏 (Tuck Bar)", lucide.Layers()),
					modePill("inline", "原栏展开", lucide.ArrowLeftRight()),
				),
			),
			// Row 2: Expand trigger
			hstackDyn(
				func() core.Style {
					return core.Style{Height: core.Pt(44), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Borders: core.Edges{Bottom: 1}, BorderColor: paletteFor(ctrl.IsDark.Get()).Line}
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
			// Row 3: Auto collapse after leaving top bar
			hstackDyn(
				func() core.Style {
					return core.Style{Height: core.Pt(44), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Borders: core.Edges{Bottom: 1}, BorderColor: paletteFor(ctrl.IsDark.Get()).Line}
				},
				hstack(
					core.Style{Gap: 9, AlignItems: core.AlignCenter},
					lucideIcon(lucide.Clock(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{Content: "移开顶栏后自动收起", StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
				),
				hstack(
					core.Style{Gap: 10, AlignItems: core.AlignCenter},
					ui.Select[int]{
						TestID:     "menubar-autocollapse-sec",
						Options:    delayOpts,
						Value:      func() int { return ctrl.MenuBarConfig.Get().AutoCollapseSec },
						OnChange:   func(sec int) { ctrl.SetMenuBarAutoCollapse(ctrl.MenuBarConfig.Get().AutoCollapse, sec) },
						Style:      core.Style{Width: core.Pt(94), AlignSelf: core.AlignCenter},
						PopupStyle: core.Style{Width: core.Pt(104)},
					},
					ui.Switch{
						TestID:   "menubar-autocollapse-switch",
						Checked:  func() bool { return ctrl.MenuBarConfig.Get().AutoCollapse },
						OnChange: func(on bool) { ctrl.SetMenuBarAutoCollapse(on, ctrl.MenuBarConfig.Get().AutoCollapseSec) },
						Label:    "自动收起",
					},
				),
			),
			// Row 4: Always-Hidden 3rd section switch + Separator style
			hstack(
				core.Style{Height: core.Pt(44), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				hstack(
					core.Style{Gap: 10, AlignItems: core.AlignCenter},
					lucideIcon(lucide.Sparkles(), 15, func() core.Color { return paletteFor(ctrl.IsDark.Get()).Mid }),
					core.Text{Content: "启用第三分区 · 分隔符", StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: paletteFor(ctrl.IsDark.Get()).Text} }},
					ui.Switch{
						TestID:   "menubar-always-hidden-switch",
						Checked:  func() bool { return ctrl.MenuBarConfig.Get().AlwaysHiddenEnabled },
						OnChange: ctrl.SetMenuBarAlwaysHiddenEnabled,
						Label:    "始终隐藏区",
					},
				),
				hstackDyn(
					func() core.Style {
						p := paletteFor(ctrl.IsDark.Get())
						return core.Style{Padding: core.All(3), CornerRadius: 9, Background: p.WellBg, BorderWidth: 1, BorderColor: p.Line, Gap: 2}
					},
					sepBtn("whale", "鲸尾"),
					sepBtn("chevron", "<"),
				),
			),
		),
	)
}
