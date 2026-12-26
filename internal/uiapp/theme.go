package uiapp

import "github.com/nsgo-dev/nsgo/core"

// Palette holds the exact Dark and Light color tokens from DESIGN_SPEC_V2.md.
type Palette struct {
	Dark            bool
	WindowBg        core.Color
	BarBg           core.Color
	Line            core.Color
	Edge            core.Color
	Text            core.Color
	Mid             core.Color
	Hint            core.Color
	Blue            core.Color
	Purple          core.Color
	UpIcon          core.Color
	DownIcon        core.Color
	WellBg          core.Color
	TabSelBg        core.Color
	KeyBg           core.Color
	FieldBg         core.Color
	TintBg          core.Color
	Ring            core.Color
	SaveBg          core.Color
	SaveText        core.Color
	Connected       core.Color
	Warn            core.Color
	Danger          core.Color
	StageFallbackBg core.Color
}

var DarkPalette = Palette{
	Dark:            true,
	WindowBg:        core.RGB(0x131929),
	BarBg:           core.RGB(0x181F31),
	Line:            core.RGB(0x30394F),
	Edge:            core.RGB(0x3C4861),
	Text:            core.RGB(0xF1F6FF),
	Mid:             core.RGB(0xBAC8DF),
	Hint:            core.RGB(0x9DAECA),
	Blue:            core.RGB(0x64D9FF),
	Purple:          core.RGB(0xBEA4FF),
	UpIcon:          core.RGB(0x53CAFB),
	DownIcon:        core.RGB(0xAC95FF),
	WellBg:          core.RGB(0x0F1524),
	TabSelBg:        core.RGB(0x2A3951),
	KeyBg:           core.RGB(0x252F44),
	FieldBg:         core.RGB(0x25344D),
	TintBg:          core.RGB(0x192C45),
	Ring:            core.RGB(0x3079A6),
	SaveBg:          core.RGB(0x71DCFF),
	SaveText:        core.RGB(0x082645),
	Connected:       core.RGB(0x49E1B5),
	Warn:            core.RGB(0xFFCC7A),
	Danger:          core.RGB(0xFF9D98),
	StageFallbackBg: core.RGB(0x172748),
}

var LightPalette = Palette{
	Dark:            false,
	WindowBg:        core.RGB(0xFDFEFF),
	BarBg:           core.RGB(0xF9FBFF),
	Line:            core.RGB(0xDFE6F0),
	Edge:            core.RGB(0xD4DEEC),
	Text:            core.RGB(0x142746),
	Mid:             core.RGB(0x405470),
	Hint:            core.RGB(0x546986),
	Blue:            core.RGB(0x0869AD),
	Purple:          core.RGB(0x6846C4),
	UpIcon:          core.RGB(0x0A88D4),
	DownIcon:        core.RGB(0x8062E7),
	WellBg:          core.RGB(0xEAF0F8),
	TabSelBg:        core.RGB(0xFFFFFF),
	KeyBg:           core.RGB(0xF0F4F9),
	FieldBg:         core.RGB(0xFFFFFF),
	TintBg:          core.RGB(0xEAF4FF),
	Ring:            core.RGB(0x97CCF2),
	SaveBg:          core.RGB(0x0871C9),
	SaveText:        core.RGB(0xFFFFFF),
	Connected:       core.RGB(0x0C987C),
	Warn:            core.RGB(0x8E5200),
	Danger:          core.RGB(0xAD2F35),
	StageFallbackBg: core.RGB(0xE6F4FF),
}

func paletteFor(dark bool) Palette {
	if dark {
		return DarkPalette
	}
	return LightPalette
}

// TuckTheme returns the custom NSGo core.Theme aligning native ui.Select,
// ui.Input, and ui.NumberInput surfaces with Tuck's deep-ocean dark and
// crisp-snow light palettes.
func TuckTheme() *core.Theme {
	t := core.DefaultTheme()

	// Dark: cool navy-slate input surfaces matching DESIGN_SPEC_V2.md.
	t.Dark.Background = DarkPalette.WindowBg
	t.Dark.Surface = DarkPalette.BarBg
	t.Dark.Border = DarkPalette.Line
	t.Dark.Text = DarkPalette.Text
	t.Dark.TextMuted = DarkPalette.Mid
	t.Dark.Accent = DarkPalette.Blue
	t.Dark.AccentHover = core.RGB(0x70DCFF)
	t.Dark.AccentPressed = core.RGB(0x30B8E8)
	t.Dark.AccentText = DarkPalette.SaveText
	t.Dark.Focus = DarkPalette.Blue.Faded(0.55)
	t.Dark.Selection = DarkPalette.Blue.Faded(0.24)
	t.Dark.SetColor("field", DarkPalette.FieldBg)
	t.Dark.SetColor("fieldBorder", DarkPalette.Edge)
	t.Dark.SetColor("inset", DarkPalette.WellBg)
	t.Dark.SetColor("raised", DarkPalette.TabSelBg)
	t.Dark.SetColor("line", DarkPalette.Line)
	t.Dark.SetColor("faint", DarkPalette.Hint)

	// Light: crisp white form surfaces with cool blue-gray borders.
	t.Light.Background = LightPalette.WindowBg
	t.Light.Surface = LightPalette.BarBg
	t.Light.Border = LightPalette.Line
	t.Light.Text = LightPalette.Text
	t.Light.TextMuted = LightPalette.Mid
	t.Light.Accent = LightPalette.Blue
	t.Light.AccentHover = core.RGB(0x0066B5)
	t.Light.AccentPressed = core.RGB(0x005396)
	t.Light.AccentText = LightPalette.SaveText
	t.Light.Focus = LightPalette.Blue.Faded(0.45)
	t.Light.Selection = LightPalette.Blue.Faded(0.18)
	t.Light.SetColor("field", LightPalette.FieldBg)
	t.Light.SetColor("fieldBorder", LightPalette.Edge)
	t.Light.SetColor("inset", LightPalette.WellBg)
	t.Light.SetColor("raised", LightPalette.TabSelBg)
	t.Light.SetColor("line", LightPalette.Line)
	t.Light.SetColor("faint", LightPalette.Hint)

	return t
}
