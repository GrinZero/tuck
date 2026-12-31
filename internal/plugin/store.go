package plugin

import (
	"slices"

	"github.com/pocketlake/tuck/internal/brand"
)

// StoreCategory classifies plugins inside Tuck's graphical Plugin Store.
type StoreCategory string

const (
	CategoryAll     StoreCategory = "all"
	CategoryDesktop StoreCategory = "desktop"
	CategoryVisual  StoreCategory = "visual"
	CategoryFocus   StoreCategory = "focus"
	CategoryInput   StoreCategory = "input"
)

// StoreCategoryLabel returns the concise Chinese display name for a category pill.
func StoreCategoryLabel(cat StoreCategory) string {
	switch cat {
	case CategoryDesktop:
		return "桌面整理"
	case CategoryVisual:
		return "视觉效率"
	case CategoryFocus:
		return "专注电源"
	case CategoryInput:
		return "外设输入"
	default:
		return "全部"
	}
}

// ConfigFieldKind selects the graphical control widget rendered inside the Store Config Studio.
type ConfigFieldKind string

const (
	FieldToggle  ConfigFieldKind = "toggle"
	FieldSegment ConfigFieldKind = "segment"
	FieldSlider  ConfigFieldKind = "slider"
	FieldSwatch  ConfigFieldKind = "swatch"
	FieldHotkey  ConfigFieldKind = "hotkey"
)

// ConfigOption represents one visual choice inside a segmented selector, swatch strip, or hotkey picker.
type ConfigOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Color string `json:"color,omitempty"` // Optional hex color for FieldSwatch
}

// ConfigField describes one declarative, graphical configuration parameter.
type ConfigField struct {
	Key     string          `json:"key"`
	Label   string          `json:"label"`
	Hint    string          `json:"hint,omitempty"`
	Kind    ConfigFieldKind `json:"kind"`
	Min     float64         `json:"min,omitempty"`
	Max     float64         `json:"max,omitempty"`
	Step    float64         `json:"step,omitempty"`
	Unit    string          `json:"unit,omitempty"`
	Presets []float64       `json:"presets,omitempty"`
	Options []ConfigOption  `json:"options,omitempty"`
}

// ConfigSection groups configuration fields with optional progressive disclosure.
type ConfigSection struct {
	ID                 string        `json:"id"`
	Title              string        `json:"title"`
	CollapsedByDefault bool          `json:"collapsed_by_default,omitempty"`
	Fields             []ConfigField `json:"fields"`
}

// ConfigPreset is a one-click visual profile that updates multiple plugin fields at once.
type ConfigPreset struct {
	ID     string         `json:"id"`
	Label  string         `json:"label"`
	Desc   string         `json:"desc,omitempty"`
	Values map[string]any `json:"values"`
}

// StorePluginListing defines a plugin card, visual stage metadata, and structured config schema.
type StorePluginListing struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	ShortLabel    string          `json:"short_label"`
	Tagline       string          `json:"tagline"`
	Summary       string          `json:"summary"`
	Category      StoreCategory   `json:"category"`
	Author        string          `json:"author"`
	Version       string          `json:"version"`
	AccentKey     string          `json:"accent_key"`  // "mint", "cyan", "amber", "lavender", "coral"
	VisualKind    string          `json:"visual_kind"` // custom graphic stage identifier
	Featured      bool            `json:"featured"`
	CoreBuiltin   bool            `json:"core_builtin"`
	DedicatedPage string          `json:"dedicated_page,omitempty"`
	Capabilities  []string        `json:"capabilities,omitempty"`
	Presets       []ConfigPreset  `json:"presets,omitempty"`
	Sections      []ConfigSection `json:"sections,omitempty"`
	DefaultConfig map[string]any  `json:"default_config,omitempty"`
}

// DefaultStoreCatalog returns Tuck's curated native Plugin Store catalog:
// 5 core pre-installed native plugins + 3 official installable store extensions.
func DefaultStoreCatalog() []StorePluginListing {
	return []StorePluginListing{
		{
			ID:            brand.FocusTidePluginID,
			Name:          "潮汐专注",
			ShortLabel:    "专注",
			Tagline:       "随鲸律动的番茄与心流计时器",
			Summary:       "把专注周期融入潮汐节律，支持一键切换番茄/心流预设、色环光效和防休眠联动。",
			Category:      CategoryFocus,
			Author:        "Tuck 官方",
			Version:       "1.0.0",
			AccentKey:     "amber",
			VisualKind:    "focus_tide",
			Featured:      true,
			CoreBuiltin:   false,
			Capabilities:  []string{"定时节律", "防休眠联动", "即时可视化"},
			DefaultConfig: map[string]any{
				"focus_minutes":   25.0,
				"break_minutes":   5.0,
				"rhythm_mode":     "pomodoro",
				"accent_color":    "#FFC86B",
				"auto_keep_awake": true,
				"gentle_chime":    true,
			},
			Presets: []ConfigPreset{
				{
					ID:    "pomodoro",
					Label: "经典番茄 25m",
					Desc:  "25 分钟专注 + 5 分钟小憩",
					Values: map[string]any{
						"focus_minutes": 25.0,
						"break_minutes": 5.0,
						"rhythm_mode":   "pomodoro",
						"accent_color":  "#FFC86B",
					},
				},
				{
					ID:    "deep_flow",
					Label: "深度心流 50m",
					Desc:  "50 分钟沉浸编码 + 10 分钟休息",
					Values: map[string]any{
						"focus_minutes": 50.0,
						"break_minutes": 10.0,
						"rhythm_mode":   "flow",
						"accent_color":  "#64D9FF",
					},
				},
				{
					ID:    "sprint",
					Label: "极速冲刺 15m",
					Desc:  "15 分钟高密度收尾",
					Values: map[string]any{
						"focus_minutes": 15.0,
						"break_minutes": 3.0,
						"rhythm_mode":   "countdown",
						"accent_color":  "#49E1B5",
					},
				},
			},
			Sections: []ConfigSection{
				{
					ID:    "core",
					Title: "核心节律",
					Fields: []ConfigField{
						{
							Key:     "focus_minutes",
							Label:   "专注时长",
							Hint:    "单轮专注周期长度",
							Kind:    FieldSlider,
							Min:     10,
							Max:     90,
							Step:    5,
							Unit:    "分钟",
							Presets: []float64{15, 25, 45, 60},
						},
						{
							Key:   "rhythm_mode",
							Label: "计时模式",
							Hint:  "选择倒计时或循环番茄节律",
							Kind:  FieldSegment,
							Options: []ConfigOption{
								{Value: "pomodoro", Label: "循环番茄"},
								{Value: "flow", Label: "深度心流"},
								{Value: "countdown", Label: "单次倒数"},
							},
						},
						{
							Key:   "accent_color",
							Label: "波纹光环色",
							Hint:  "同步渲染至专注光环与状态指示",
							Kind:  FieldSwatch,
							Options: []ConfigOption{
								{Value: "#FFC86B", Label: "琥珀金", Color: "#FFC86B"},
								{Value: "#64D9FF", Label: "潮汐青", Color: "#64D9FF"},
								{Value: "#49E1B5", Label: "薄荷绿", Color: "#49E1B5"},
								{Value: "#BEA4FF", Label: "星云紫", Color: "#BEA4FF"},
							},
						},
					},
				},
				{
					ID:                 "advanced",
					Title:              "进阶联动",
					CollapsedByDefault: true,
					Fields: []ConfigField{
						{
							Key:     "break_minutes",
							Label:   "休息时长",
							Hint:    "每轮结束后的放松间隔",
							Kind:    FieldSlider,
							Min:     3,
							Max:     20,
							Step:    1,
							Unit:    "分钟",
							Presets: []float64{3, 5, 10, 15},
						},
						{
							Key:   "auto_keep_awake",
							Label: "专注时自动保持清醒",
							Hint:  "开始计时自动联动 Tuck 防休眠",
							Kind:  FieldToggle,
						},
						{
							Key:   "gentle_chime",
							Label: "结束轻提示反馈",
							Hint:  "周期完成时展示轻柔状态提示",
							Kind:  FieldToggle,
						},
					},
				},
			},
		},
		{
			ID:            brand.WarmTidePluginID,
			Name:          "护眼暖潮",
			ShortLabel:    "暖潮",
			Tagline:       "色温光谱预览与日落柔光护眼",
			Summary:       "图形化调节屏幕暖色温与强度曲线，支持按日落自动柔和过渡及设计软件自动避让。",
			Category:      CategoryDesktop,
			Author:        "Tuck 官方",
			Version:       "1.0.0",
			AccentKey:     "cyan",
			VisualKind:    "warm_tide",
			Featured:      false,
			CoreBuiltin:   false,
			Capabilities:  []string{"色温光谱", "日落排程", "应用避让"},
			DefaultConfig: map[string]any{
				"color_temp_k":         4200.0,
				"intensity_pct":        45.0,
				"schedule":             "sunset",
				"tint_swatch":          "#FFB86C",
				"pause_in_design_apps": true,
				"smooth_transition":    true,
			},
			Presets: []ConfigPreset{
				{
					ID:    "midnight_amber",
					Label: "深夜暖灯 3400K",
					Desc:  "低蓝光高舒适度，适合夜间阅读",
					Values: map[string]any{
						"color_temp_k":  3400.0,
						"intensity_pct": 65.0,
						"schedule":      "sunset",
						"tint_swatch":   "#FF9E64",
					},
				},
				{
					ID:    "reading_soft",
					Label: "傍晚柔光 4400K",
					Desc:  "平衡色彩准确度与护眼舒缓",
					Values: map[string]any{
						"color_temp_k":  4400.0,
						"intensity_pct": 40.0,
						"schedule":      "sunset",
						"tint_swatch":   "#FFB86C",
					},
				},
				{
					ID:    "daylight_crisp",
					Label: "晴昼原色 6200K",
					Desc:  "轻柔过滤刺眼峰值，还原通透白平衡",
					Values: map[string]any{
						"color_temp_k":  6200.0,
						"intensity_pct": 15.0,
						"schedule":      "manual",
						"tint_swatch":   "#7CD4FF",
					},
				},
			},
			Sections: []ConfigSection{
				{
					ID:    "core",
					Title: "色温与氛围",
					Fields: []ConfigField{
						{
							Key:     "color_temp_k",
							Label:   "目标色温",
							Hint:    "数值越低越温暖柔和",
							Kind:    FieldSlider,
							Min:     2700,
							Max:     6500,
							Step:    100,
							Unit:    "K",
							Presets: []float64{3200, 4200, 5200, 6500},
						},
						{
							Key:     "intensity_pct",
							Label:   "暖潮强度",
							Hint:    "控制护眼过滤叠加强度",
							Kind:    FieldSlider,
							Min:     10,
							Max:     90,
							Step:    5,
							Unit:    "%",
							Presets: []float64{20, 45, 70},
						},
						{
							Key:   "schedule",
							Label: "生效排程",
							Hint:  "决定何时自动开启暖潮护眼",
							Kind:  FieldSegment,
							Options: []ConfigOption{
								{Value: "sunset", Label: "日落自动"},
								{Value: "always", Label: "全天柔和"},
								{Value: "manual", Label: "手动切换"},
							},
						},
						{
							Key:   "tint_swatch",
							Label: "氛围色相",
							Hint:  "微调暖潮滤镜的环境色调",
							Kind:  FieldSwatch,
							Options: []ConfigOption{
								{Value: "#FF9E64", Label: "落日琥珀", Color: "#FF9E64"},
								{Value: "#FFB86C", Label: "柔暖蜂蜜", Color: "#FFB86C"},
								{Value: "#FFD6A5", Label: "纸感米白", Color: "#FFD6A5"},
								{Value: "#7CD4FF", Label: "清澈晴空", Color: "#7CD4FF"},
							},
						},
					},
				},
				{
					ID:                 "advanced",
					Title:              "进阶避让",
					CollapsedByDefault: true,
					Fields: []ConfigField{
						{
							Key:   "pause_in_design_apps",
							Label: "设计软件自动还原原色",
							Hint:  "切至 Figma / 照片 / 视频剪辑时自动暂停",
							Kind:  FieldToggle,
						},
						{
							Key:   "smooth_transition",
							Label: "渐变色温过渡",
							Hint:  "切换色温时用 1.2 秒缓动避免闪屏",
							Kind:  FieldToggle,
						},
					},
				},
			},
		},
		{
			ID:            brand.QuickPastePluginID,
			Name:          "灵感剪贴板",
			ShortLabel:    "剪贴板",
			Tagline:       "纯文本净化与高频片段历史栈",
			Summary:       "一键清除富文本脏格式、去重收纳近期灵感片段，并保护密码管理器敏感内容。",
			Category:      CategoryVisual,
			Author:        "Tuck 官方",
			Version:       "1.0.0",
			AccentKey:     "coral",
			VisualKind:    "quick_paste",
			Featured:      false,
			CoreBuiltin:   false,
			Capabilities:  []string{"纯文本净化", "历史栈", "隐私保护"},
			DefaultConfig: map[string]any{
				"hotkey":               "cmd+shift+v",
				"history_limit":        40.0,
				"strip_format":         true,
				"paste_mode":           "direct",
				"ignore_password_apps": true,
				"deduplicate":          true,
			},
			Presets: []ConfigPreset{
				{
					ID:    "clean_writer",
					Label: "纯文本写作",
					Desc:  "始终去除字体样式，保持干净排版",
					Values: map[string]any{
						"strip_format":  true,
						"paste_mode":    "direct",
						"history_limit": 40.0,
					},
				},
				{
					ID:    "dev_stack",
					Label: "开发代码栈",
					Desc:  "扩容至 80 条并自动去重片段",
					Values: map[string]any{
						"strip_format":  true,
						"paste_mode":    "direct",
						"history_limit": 80.0,
						"deduplicate":   true,
					},
				},
			},
			Sections: []ConfigSection{
				{
					ID:    "core",
					Title: "剪贴策略",
					Fields: []ConfigField{
						{
							Key:   "hotkey",
							Label: "呼出快捷键",
							Hint:  "任意应用随时呼出历史浮层",
							Kind:  FieldHotkey,
							Options: []ConfigOption{
								{Value: "cmd+shift+v", Label: "⌘⇧V"},
								{Value: "alt+v", Label: "⌥V"},
								{Value: "ctrl+shift+v", Label: "⌃⇧V"},
							},
						},
						{
							Key:     "history_limit",
							Label:   "历史留存上限",
							Hint:    "自动滚动保留最近复制条数",
							Kind:    FieldSlider,
							Min:     10,
							Max:     100,
							Step:    10,
							Unit:    "条",
							Presets: []float64{20, 40, 80, 100},
						},
						{
							Key:   "strip_format",
							Label: "自动净化为纯文本",
							Hint:  "粘贴时自动剥离字号、底色与超链接样式",
							Kind:  FieldToggle,
						},
						{
							Key:   "paste_mode",
							Label: "选中后动作",
							Hint:  "选择直接输入或仅写入剪贴板",
							Kind:  FieldSegment,
							Options: []ConfigOption{
								{Value: "direct", Label: "直贴当前窗"},
								{Value: "copy_only", Label: "仅复制待贴"},
							},
						},
					},
				},
				{
					ID:                 "advanced",
					Title:              "隐私与去重",
					CollapsedByDefault: true,
					Fields: []ConfigField{
						{
							Key:   "ignore_password_apps",
							Label: "跳过密码管理器",
							Hint:  "自动忽略 1Password、钥匙串等敏感复制",
							Kind:  FieldToggle,
						},
						{
							Key:   "deduplicate",
							Label: "智能合并重复内容",
							Hint:  "重复复制同一文本时直接置顶而不占坑位",
							Kind:  FieldToggle,
						},
					},
				},
			},
		},
		{
			ID:            brand.MenuBarPluginID,
			Name:          "顶栏收纳",
			ShortLabel:    "顶栏",
			Tagline:       "三分区悬浮栏与鲸尾分隔图标整理",
			Summary:       "把杂乱的 macOS 顶部菜单栏图标收进独立悬浮栏或原栏折叠区，支持 60fps 拖拽排序。",
			Category:      CategoryDesktop,
			Author:        "Tuck 核心",
			Version:       brand.Version,
			AccentKey:     "mint",
			VisualKind:    "menubar",
			CoreBuiltin:   true,
			DedicatedPage: "menubar",
			Capabilities:  []string{"三分区管理", "Tuck Bar", "鲸尾分隔"},
			Presets: []ConfigPreset{
				{
					ID:    "tuck_bar_auto",
					Label: "悬浮栏自动收起",
					Desc:  "点击鲸尾呼出独立悬浮栏，5 秒自动收纳",
					Values: map[string]any{
						"expand_mode":           "tuck_bar",
						"expand_trigger":        "click",
						"auto_collapse":         true,
						"auto_collapse_sec":     5.0,
						"separator_style":       "whale",
						"always_hidden_enabled": true,
					},
				},
				{
					ID:    "hover_inline",
					Label: "悬停原栏展开",
					Desc:  "鼠标轻靠顶栏自动展开隐藏图标",
					Values: map[string]any{
						"expand_mode":       "inline",
						"expand_trigger":    "hover",
						"auto_collapse":     true,
						"auto_collapse_sec": 8.0,
						"separator_style":   "chevron",
					},
				},
			},
			Sections: []ConfigSection{
				{
					ID:    "core",
					Title: "展开与样式",
					Fields: []ConfigField{
						{
							Key:   "expand_mode",
							Label: "展开形态",
							Hint:  "刘海屏推荐使用独立悬浮栏 Tuck Bar",
							Kind:  FieldSegment,
							Options: []ConfigOption{
								{Value: "tuck_bar", Label: "独立悬浮栏"},
								{Value: "inline", Label: "原栏展开"},
							},
						},
						{
							Key:   "separator_style",
							Label: "顶栏分隔符样式",
							Hint:  "实时切换顶部菜单栏入口图形",
							Kind:  FieldSegment,
							Options: []ConfigOption{
								{Value: "whale", Label: "鲸尾"},
								{Value: "chevron", Label: "尖括号"},
								{Value: "dots", Label: "极简圆点"},
							},
						},
						{
							Key:   "expand_trigger",
							Label: "触发方式",
							Hint:  "如何呼出已收纳的顶栏图标",
							Kind:  FieldSegment,
							Options: []ConfigOption{
								{Value: "click", Label: "点击"},
								{Value: "hover", Label: "悬停"},
								{Value: "scroll", Label: "滚轮"},
							},
						},
					},
				},
				{
					ID:                 "advanced",
					Title:              "自动收纳与三分区",
					CollapsedByDefault: true,
					Fields: []ConfigField{
						{
							Key:   "auto_collapse",
							Label: "离开后自动收起",
							Hint:  "鼠标移出顶栏一段时间后自动收纳",
							Kind:  FieldToggle,
						},
						{
							Key:     "auto_collapse_sec",
							Label:   "自动收起等待",
							Hint:    "展开后保持可见的秒数",
							Kind:    FieldSlider,
							Min:     3,
							Max:     20,
							Step:    1,
							Unit:    "秒",
							Presets: []float64{3, 5, 10, 15},
						},
						{
							Key:   "always_hidden_enabled",
							Label: "启用「始终隐藏」第三分区",
							Hint:  "深度收纳极少点击的后台常驻图标",
							Kind:  FieldToggle,
						},
					},
				},
			},
		},
		{
			ID:            brand.CapturePluginID,
			Name:          "轻量截图与贴图",
			ShortLabel:    "截图",
			Tagline:       "极速框选标注、一键复制与桌面悬浮贴图",
			Summary:       "按下 F1 框选并绘制箭头/马赛克标注，按 F3 直接钉在所有窗口之上随时对照。",
			Category:      CategoryVisual,
			Author:        "Tuck 核心",
			Version:       brand.Version,
			AccentKey:     "cyan",
			VisualKind:    "capture",
			CoreBuiltin:   true,
			DedicatedPage: "capture",
			Capabilities:  []string{"选区吸附", "矢量标注", "桌面贴图"},
			Presets: []ConfigPreset{
				{
					ID:    "fast_pin",
					Label: "极速贴图流",
					Desc:  "F1 截图 / F3 直贴 + 珊瑚红箭头画笔",
					Values: map[string]any{
						"region_hotkey":    "f1",
						"pin_hotkey":       "f3",
						"default_tool":     "arrow",
						"default_color":    "#FF5C72",
						"save_format":      "png",
						"auto_window_snap": true,
					},
				},
				{
					ID:    "privacy_mosaic",
					Label: "脱敏分享流",
					Desc:  "默认马赛克画笔 + 轻量 JPG 分享",
					Values: map[string]any{
						"default_tool":     "mosaic",
						"default_color":    "#64D9FF",
						"save_format":      "jpg",
						"auto_window_snap": true,
					},
				},
			},
			Sections: []ConfigSection{
				{
					ID:    "core",
					Title: "标注与热键",
					Fields: []ConfigField{
						{
							Key:   "default_tool",
							Label: "默认标注工具",
							Hint:  "进入截图 HUD 时自动选中的画笔",
							Kind:  FieldSegment,
							Options: []ConfigOption{
								{Value: "arrow", Label: "箭头"},
								{Value: "rect", Label: "矩形"},
								{Value: "mosaic", Label: "马赛克"},
								{Value: "text", Label: "文字"},
							},
						},
						{
							Key:   "default_color",
							Label: "默认画笔色彩",
							Hint:  "同步应用至截图标注工具栏",
							Kind:  FieldSwatch,
							Options: []ConfigOption{
								{Value: "#FF5C72", Label: "珊瑚红", Color: "#FF5C72"},
								{Value: "#FFC86B", Label: "琥珀黄", Color: "#FFC86B"},
								{Value: "#49E1B5", Label: "薄荷绿", Color: "#49E1B5"},
								{Value: "#64D9FF", Label: "潮汐青", Color: "#64D9FF"},
								{Value: "#BEA4FF", Label: "星云紫", Color: "#BEA4FF"},
							},
						},
						{
							Key:   "region_hotkey",
							Label: "区域截图热键",
							Hint:  "全局随时触发区域选框",
							Kind:  FieldHotkey,
							Options: []ConfigOption{
								{Value: "f1", Label: "F1"},
								{Value: "cmd+shift+a", Label: "⌘⇧A"},
								{Value: "alt+a", Label: "⌥A"},
							},
						},
					},
				},
				{
					ID:                 "advanced",
					Title:              "输出与吸附",
					CollapsedByDefault: true,
					Fields: []ConfigField{
						{
							Key:   "save_format",
							Label: "保存图像格式",
							Hint:  "PNG 无损清晰，JPG 体积更小",
							Kind:  FieldSegment,
							Options: []ConfigOption{
								{Value: "png", Label: "PNG 无损"},
								{Value: "jpg", Label: "JPG 轻量"},
							},
						},
						{
							Key:   "auto_window_snap",
							Label: "自动吸附窗口边界",
							Hint:  "移动光标自动高亮识别屏幕窗口",
							Kind:  FieldToggle,
						},
					},
				},
			},
		},
		{
			ID:            brand.KeepAwakePluginID,
			Name:          "防休眠",
			ShortLabel:    "防休眠",
			Tagline:       "原生 IOKit 电源断言，低电与合盖智能守护",
			Summary:       "下载、演示或编译时阻止系统休眠与熄屏，支持自定义默认时长、电量保护与合盖策略。",
			Category:      CategoryFocus,
			Author:        "Tuck 核心",
			Version:       brand.Version,
			AccentKey:     "amber",
			VisualKind:    "keepawake",
			CoreBuiltin:   true,
			DedicatedPage: "keepawake",
			Capabilities:  []string{"IOKit 断言", "低电保护", "合盖策略"},
			Presets: []ConfigPreset{
				{
					ID:    "presentation",
					Label: "会议演示 1 小时",
					Desc:  "亮屏不休眠，低电量 < 20% 自动撤回",
					Values: map[string]any{
						"default_duration_min":  60.0,
						"allow_display_sleep":   false,
						"low_battery_disable":   true,
						"low_battery_threshold": 20.0,
						"lid_close_policy":      "system_default",
					},
				},
				{
					ID:    "overnight_build",
					Label: "后台编译熄屏跑",
					Desc:  "允许关闭显示器但保持系统不断线",
					Values: map[string]any{
						"default_duration_min": 300.0,
						"allow_display_sleep":  true,
						"auto_enable_on_ac":    true,
						"lid_close_policy":     "ac_only",
					},
				},
			},
			Sections: []ConfigSection{
				{
					ID:    "core",
					Title: "清醒时长与电池保护",
					Fields: []ConfigField{
						{
							Key:     "default_duration_min",
							Label:   "默认清醒时长",
							Hint:    "点击开关时启用的默认倒计时（0 表示无限）",
							Kind:    FieldSlider,
							Min:     0,
							Max:     300,
							Step:    15,
							Unit:    "分钟",
							Presets: []float64{30, 60, 120, 300},
						},
						{
							Key:   "allow_display_sleep",
							Label: "允许关闭显示器",
							Hint:  "仅维持系统后台运行，更省电护屏",
							Kind:  FieldToggle,
						},
						{
							Key:   "low_battery_disable",
							Label: "低电量自动停用",
							Hint:  "电池低于阈值时自动释放电源断言",
							Kind:  FieldToggle,
						},
					},
				},
				{
					ID:                 "advanced",
					Title:              "电源与合盖策略",
					CollapsedByDefault: true,
					Fields: []ConfigField{
						{
							Key:     "low_battery_threshold",
							Label:   "低电保护阈值",
							Hint:    "触发自动停用的剩余电量百分比",
							Kind:    FieldSlider,
							Min:     10,
							Max:     40,
							Step:    5,
							Unit:    "%",
							Presets: []float64{10, 15, 20, 30},
						},
						{
							Key:   "auto_enable_on_ac",
							Label: "接入电源自动保持清醒",
							Hint:  "插上充电器时自动激活防休眠",
							Kind:  FieldToggle,
						},
						{
							Key:   "lid_close_policy",
							Label: "合盖策略",
							Hint:  "合上笔记本屏幕时的休眠行为",
							Kind:  FieldSegment,
							Options: []ConfigOption{
								{Value: "system_default", Label: "跟随系统"},
								{Value: "ac_only", Label: "仅外接电源"},
								{Value: "keep_background", Label: "保持后台"},
							},
						},
					},
				},
			},
		},
		{
			ID:            brand.SideChordPluginID,
			Name:          "鼠标侧键 3×2",
			ShortLabel:    "侧键",
			Tagline:       "上下侧键与双键和弦的 6 槽手势状态机",
			Summary:       "原生 C11 确定性状态机将两枚鼠标侧键扩展为轻点/长按/和弦 6 种高频动作，滚轮中键零干扰。",
			Category:      CategoryInput,
			Author:        "Tuck 原生扩展",
			Version:       brand.Version,
			AccentKey:     "lavender",
			VisualKind:    "sidechord",
			CoreBuiltin:   true,
			DedicatedPage: "sidechord",
			Capabilities:  []string{".dylib 原生", "3×2 和弦", "中键透传"},
			Presets: []ConfigPreset{
				{
					ID:    "crisp_fast",
					Label: "轻快手感",
					Desc:  "更短长按阈值（150ms），触发干脆利落",
					Values: map[string]any{
						"up_hold_ms":         150.0,
						"down_hold_ms":       200.0,
						"repeat_interval_ms": 35.0,
					},
				},
				{
					ID:    "anti_mistouch",
					Label: "防误触稳健",
					Desc:  "加宽长按判定（260ms），避免轻点误发",
					Values: map[string]any{
						"up_hold_ms":         260.0,
						"down_hold_ms":       300.0,
						"repeat_interval_ms": 55.0,
					},
				},
			},
			Sections: []ConfigSection{
				{
					ID:    "core",
					Title: "接管与手感",
					Fields: []ConfigField{
						{
							Key:   "live_capture",
							Label: "实时接管鼠标侧键",
							Hint:  "关闭时处于安全「仅预览」模式，不改写系统输入",
							Kind:  FieldToggle,
						},
						{
							Key:     "up_hold_ms",
							Label:   "上侧键长按阈值",
							Hint:    "按住满该时长后触发长按动作",
							Kind:    FieldSlider,
							Min:     100,
							Max:     450,
							Step:    10,
							Unit:    "ms",
							Presets: []float64{150, 190, 260},
						},
						{
							Key:     "down_hold_ms",
							Label:   "下侧键长按阈值",
							Hint:    "控制连删/长按触发延迟",
							Kind:    FieldSlider,
							Min:     120,
							Max:     450,
							Step:    10,
							Unit:    "ms",
							Presets: []float64{200, 240, 300},
						},
					},
				},
				{
					ID:                 "advanced",
					Title:              "连发节奏",
					CollapsedByDefault: true,
					Fields: []ConfigField{
						{
							Key:     "repeat_interval_ms",
							Label:   "连发间隔",
							Hint:    "长按连发（如连续退格）的发送周期",
							Kind:    FieldSlider,
							Min:     25,
							Max:     120,
							Step:    5,
							Unit:    "ms",
							Presets: []float64{35, 45, 65},
						},
						{
							Key:     "chord_hold_ms",
							Label:   "双键和弦长按阈值",
							Hint:    "同时按住上下侧键的长按判定时长",
							Kind:    FieldSlider,
							Min:     140,
							Max:     450,
							Step:    10,
							Unit:    "ms",
							Presets: []float64{200, 240, 320},
						},
					},
				},
			},
		},
		{
			ID:            brand.MouseDPIPluginID,
			Name:          "鼠标 DPI 引擎",
			ShortLabel:    "DPI",
			Tagline:       "HID++ 2.0 免驱直调罗技鼠标硬件灵敏度",
			Summary:       "无需安装臃肿厂商驱动，直接读写硬件 DPI 并支持蓝牙重连与唤醒自动恢复。",
			Category:      CategoryInput,
			Author:        "Tuck 原生扩展",
			Version:       brand.Version,
			AccentKey:     "lavender",
			VisualKind:    "mousedpi",
			CoreBuiltin:   true,
			DedicatedPage: "mousedpi",
			Capabilities:  []string{"HID++ 2.0", "硬件回读", "重连恢复"},
			Presets: []ConfigPreset{
				{
					ID:    "always_restore",
					Label: "全自动守护",
					Desc:  "启动与蓝牙唤醒后自动恢复偏好硬件 DPI",
					Values: map[string]any{
						"auto_apply_on_launch":      true,
						"auto_restore_on_reconnect": true,
					},
				},
				{
					ID:    "manual_only",
					Label: "手动按需调节",
					Desc:  "仅在点击应用时写入硬件，后台静默",
					Values: map[string]any{
						"auto_apply_on_launch":      false,
						"auto_restore_on_reconnect": false,
					},
				},
			},
			Sections: []ConfigSection{
				{
					ID:    "core",
					Title: "自动恢复策略",
					Fields: []ConfigField{
						{
							Key:   "auto_apply_on_launch",
							Label: "启动时自动应用目标 DPI",
							Hint:  "Tuck 启动后自动对齐已记录的硬件档位",
							Kind:  FieldToggle,
						},
						{
							Key:   "auto_restore_on_reconnect",
							Label: "蓝牙重连与唤醒自动恢复",
							Hint:  "休眠唤醒或切换设备后自动补写目标灵敏度",
							Kind:  FieldToggle,
						},
					},
				},
			},
		},
	}
}

// FindStoreListing looks up a listing in DefaultStoreCatalog by plugin ID.
func FindStoreListing(id string) (StorePluginListing, bool) {
	for _, item := range DefaultStoreCatalog() {
		if item.ID == id {
			return item, true
		}
	}
	return StorePluginListing{}, false
}

// IsCoreBuiltinID reports whether id is one of the 5 pre-installed core plugins.
func IsCoreBuiltinID(id string) bool {
	return slices.Contains([]string{
		brand.MenuBarPluginID,
		brand.CapturePluginID,
		brand.KeepAwakePluginID,
		brand.SideChordPluginID,
		brand.MouseDPIPluginID,
	}, id)
}

// ListingFromSnapshot synthesizes a StorePluginListing for a third-party external .dylib plugin.
func ListingFromSnapshot(snap Snapshot) StorePluginListing {
	name := snap.Name
	if name == "" {
		name = snap.ID
	}
	desc := snap.Description
	if desc == "" {
		desc = "来自本地插件目录的原生 .dylib 扩展模块。"
	}
	accent := snap.Rail.AccentKey
	if accent == "" {
		accent = "cyan"
	}
	short := snap.Rail.ShortLabel
	if short == "" {
		short = "扩展"
	}
	return StorePluginListing{
		ID:           snap.ID,
		Name:         name,
		ShortLabel:   short,
		Tagline:      desc,
		Summary:      desc,
		Category:     CategoryDesktop,
		Author:       "本地扩展 (.dylib)",
		Version:      snap.Version,
		AccentKey:    accent,
		VisualKind:   "external",
		CoreBuiltin:  false,
		Capabilities: []string{".dylib 原生", "热加载"},
	}
}
