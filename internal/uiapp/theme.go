package uiapp

import "github.com/nsgo-dev/nsgo/core"

// Palette holds the exact Dark and Light color tokens from DESIGN_SPEC_V3.md.
type Palette struct {
	Dark            bool
	WindowBg        core.Color
	BarBg           core.Color
	RailBg          core.Color
	CardBg          core.Color
	WellBg          core.Color
	TabSelBg        core.Color
	KeyBg           core.Color
	FieldBg         core.Color
	TintBg          core.Color
	Line            core.Color
	Edge            core.Color
	Text            core.Color
	Mid             core.Color
	Hint            core.Color
	AccentCyan      core.Color
	AccentMint      core.Color
	AccentAmber     core.Color
	AccentLavender  core.Color
	AccentCoral     core.Color
	UpIcon          core.Color
	DownIcon        core.Color
	Ring            core.Color
	SaveBg          core.Color
	SaveText        core.Color
	StageFallbackBg core.Color

	// Aliases preserved for readability across side-chord components.
	Blue      core.Color
	Purple    core.Color
	Connected core.Color
	Warn      core.Color
	Danger    core.Color
}

// SoftFill returns the spec-compliant semantic tinted background (0.14 dark / 0.10 light).
func (p Palette) SoftFill(accent core.Color) core.Color {
	if p.Dark {
		return accent.Faded(0.14)
	}
	return accent.Faded(0.10)
}

// SoftBorder returns the spec-compliant semantic tinted border (0.34 dark / 0.28 light).
func (p Palette) SoftBorder(accent core.Color) core.Color {
	if p.Dark {
		return accent.Faded(0.34)
	}
	return accent.Faded(0.28)
}

var DarkPalette = Palette{
	Dark:            true,
	WindowBg:        core.RGB(0x131929),
	BarBg:           core.RGB(0x171E30),
	RailBg:          core.RGB(0x151C2D),
	CardBg:          core.RGB(0x1A2337),
	WellBg:          core.RGB(0x0E1422),
	TabSelBg:        core.RGB(0x283750),
	KeyBg:           core.RGB(0x242E43),
	FieldBg:         core.RGB(0x223049),
	TintBg:          core.RGB(0x192C45),
	Line:            core.RGB(0x2B354B),
	Edge:            core.RGB(0x3A4762),
	Text:            core.RGB(0xF1F6FF),
	Mid:             core.RGB(0xBAC8DF),
	Hint:            core.RGB(0x8FA3C2),
	AccentCyan:      core.RGB(0x64D9FF),
	AccentMint:      core.RGB(0x49E1B5),
	AccentAmber:     core.RGB(0xFFC86B),
	AccentLavender:  core.RGB(0xBEA4FF),
	AccentCoral:     core.RGB(0xFF7B89),
	UpIcon:          core.RGB(0x53CAFB),
	DownIcon:        core.RGB(0xAC95FF),
	Ring:            core.RGB(0x3079A6),
	SaveBg:          core.RGB(0x6FDBFF),
	SaveText:        core.RGB(0x08233F),
	StageFallbackBg: core.RGB(0x172748),

	Blue:      core.RGB(0x64D9FF),
	Purple:    core.RGB(0xBEA4FF),
	Connected: core.RGB(0x49E1B5),
	Warn:      core.RGB(0xFFC86B),
	Danger:    core.RGB(0xFF7B89),
}

var LightPalette = Palette{
	Dark:            false,
	WindowBg:        core.RGB(0xFDFEFF),
	BarBg:           core.RGB(0xF6F9FE),
	RailBg:          core.RGB(0xF3F7FD),
	CardBg:          core.RGB(0xFFFFFF),
	WellBg:          core.RGB(0xEAF0F8),
	TabSelBg:        core.RGB(0xFFFFFF),
	KeyBg:           core.RGB(0xF0F4F9),
	FieldBg:         core.RGB(0xFFFFFF),
	TintBg:          core.RGB(0xEAF4FF),
	Line:            core.RGB(0xDFE6F0),
	Edge:            core.RGB(0xCFDCEB),
	Text:            core.RGB(0x142746),
	Mid:             core.RGB(0x405470),
	Hint:            core.RGB(0x607593),
	AccentCyan:      core.RGB(0x0A84D6),
	AccentMint:      core.RGB(0x0C9C7E),
	AccentAmber:     core.RGB(0xD97706),
	AccentLavender:  core.RGB(0x6F52D9),
	AccentCoral:     core.RGB(0xE13D52),
	UpIcon:          core.RGB(0x0A88D4),
	DownIcon:        core.RGB(0x8062E7),
	Ring:            core.RGB(0x97CCF2),
	SaveBg:          core.RGB(0x0871C9),
	SaveText:        core.RGB(0xFFFFFF),
	StageFallbackBg: core.RGB(0xE6F4FF),

	Blue:      core.RGB(0x0A84D6),
	Purple:    core.RGB(0x6F52D9),
	Connected: core.RGB(0x0C9C7E),
	Warn:      core.RGB(0xD97706),
	Danger:    core.RGB(0xE13D52),
}

func paletteFor(dark bool) Palette {
	if dark {
		return DarkPalette
	}
	return LightPalette
}

// TuckTheme returns the custom NSGo core.Theme aligning native ui.Select,
// ui.Input, ui.NumberInput, and ui.Switch surfaces with Tuck v3 palettes.
func TuckTheme() *core.Theme {
	t := core.DefaultTheme()

	t.Dark.Background = DarkPalette.WindowBg
	t.Dark.Surface = DarkPalette.BarBg
	t.Dark.Border = DarkPalette.Line
	t.Dark.Text = DarkPalette.Text
	t.Dark.TextMuted = DarkPalette.Mid
	t.Dark.Accent = DarkPalette.AccentCyan
	t.Dark.AccentHover = core.RGB(0x70DCFF)
	t.Dark.AccentPressed = core.RGB(0x30B8E8)
	t.Dark.AccentText = DarkPalette.SaveText
	t.Dark.Focus = DarkPalette.AccentCyan.Faded(0.55)
	t.Dark.Selection = DarkPalette.AccentCyan.Faded(0.24)
	t.Dark.SetColor("field", DarkPalette.FieldBg)
	t.Dark.SetColor("fieldBorder", DarkPalette.Edge)
	t.Dark.SetColor("inset", DarkPalette.WellBg)
	t.Dark.SetColor("raised", DarkPalette.TabSelBg)
	t.Dark.SetColor("line", DarkPalette.Line)
	t.Dark.SetColor("faint", DarkPalette.Hint)

	t.Light.Background = LightPalette.WindowBg
	t.Light.Surface = LightPalette.BarBg
	t.Light.Border = LightPalette.Line
	t.Light.Text = LightPalette.Text
	t.Light.TextMuted = LightPalette.Mid
	t.Light.Accent = LightPalette.AccentCyan
	t.Light.AccentHover = core.RGB(0x0066B5)
	t.Light.AccentPressed = core.RGB(0x005396)
	t.Light.AccentText = LightPalette.SaveText
	t.Light.Focus = LightPalette.AccentCyan.Faded(0.45)
	t.Light.Selection = LightPalette.AccentCyan.Faded(0.18)
	t.Light.SetColor("field", LightPalette.FieldBg)
	t.Light.SetColor("fieldBorder", LightPalette.Edge)
	t.Light.SetColor("inset", LightPalette.WellBg)
	t.Light.SetColor("raised", LightPalette.TabSelBg)
	t.Light.SetColor("line", LightPalette.Line)
	t.Light.SetColor("faint", LightPalette.Hint)

	return t
}
