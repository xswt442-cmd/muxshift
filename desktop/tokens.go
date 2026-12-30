// Design tokens for the desktop window.
//
// midnightPalette and standardTypeScale are generated from design/tokens.json.
// The package-level defaults and the first-run entries in themePacks and
// typeScales refer to those generated values; applyPalette/applyTextScale replace
// them at runtime when another pack or scale is selected.
package main

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Colours shared with the web client. ui.Hex is a call, so these are vars.
// The ladder is deliberate: base, surface, raised, hover. Adjacent regions are
// separated by that ladder and an 8 DIP gap, not by a hairline on everything.
var (
	colorBg         = midnightPalette.bg
	colorBgSoft     = midnightPalette.bgSoft
	colorPanel      = midnightPalette.panel
	colorPanel2     = midnightPalette.panel2
	colorLine       = midnightPalette.line
	colorLineSoft   = midnightPalette.lineSoft
	colorText       = midnightPalette.text
	colorTextDim    = midnightPalette.textDim
	colorDim        = midnightPalette.dim
	colorAccent     = midnightPalette.accent
	colorAccentText = midnightPalette.accentText
	colorAccentHi   = midnightPalette.accentHover
	colorAccentDown = midnightPalette.accentPressed
	colorSound      = midnightPalette.sound
	colorGood       = midnightPalette.good
	colorWarn       = midnightPalette.warn
	colorBad        = midnightPalette.bad
	colorAccentSoft = midnightPalette.accentSoft
	colorSoundSoft  = midnightPalette.soundSoft
	// The pointer states every control shares. Hover and pressed are part of a
	// theme pack; the zero value keeps a window drawn before one applied usable.
	colorHover        = midnightPalette.hover
	colorPressed      = midnightPalette.pressed
	colorSelected     = midnightPalette.selected
	colorSelectedText = midnightPalette.selectedText
	colorEnabled      = midnightPalette.enabled
	colorEnabledHover = midnightPalette.enabledHover
	colorEnabledPress = midnightPalette.enabledPressed
	colorSliderKnob   = midnightPalette.sliderKnob
	colorInput        = midnightPalette.input
	colorSegment      = midnightPalette.segment
	colorCheckEdge    = style.Hex("#4b5563")
	colorRow          = midnightPalette.row
	colorRowEdge      = midnightPalette.rowEdge
	// Elevation is drawn with a shadow, never with a second border: cards sit
	// one step above the base, floating tools and dialogs one step above cards.
	shadowCard   = style.RGBA(0, 0, 0, 0.18)
	shadowFloat  = style.RGBA(0, 0, 0, 0.42)
	shadowDialog = style.RGBA(0, 0, 0, 0.52)
)

// Radii, spacing and text sizes shared with the web client. The ladder is
// deliberate: inner controls 8, cards 10, dialogs 12. A single radius on
// everything is what made the first pass read as flat rectangles.
const (
	radiusSm   = 6
	radiusMd   = 8
	radiusCard = 10
	radiusLg   = 12
	spaceXs    = 4
	spaceSm    = 8
	spaceMd    = 12
	spaceLg    = 16
	spaceXl    = 24
	spaceXxl   = 32
)

// Control geometry. One definition per control kind, so every button, field,
// segmented option and numeric readout shares a corner and a padding. Heights
// are deliberately absent: they come from controlHeight()/rowHeight(), so the
// Compact setting still tightens them, but the shape is identical at every
// scale and in every corner of the window.
const (
	controlPadX      = 12 // horizontal padding inside a standard button
	controlPadXDense = 8  // horizontal padding for a menu, ghost or segment option
	fieldPadX        = 10 // a text field reads one notch tighter than a button
	segmentPad       = 2  // inset of a segmented trough around its options
	segmentGap       = 2  // between two options in a trough
	readoutGap       = 6  // between a slider and its numeric readout
)

// Text sizes are vars because the Appearance page scales them. Six roles, three
// scales; nothing else in the window hard-codes a font size. The steps are the
// five the interface actually needs: title, heading, body, control, caption.
var (
	textMicro    float32 = standardTypeScale.micro
	textCaption  float32 = standardTypeScale.caption
	textSmall    float32 = standardTypeScale.caption
	textBody     float32 = standardTypeScale.body
	textLarge    float32 = standardTypeScale.subtitle
	textSubtitle float32 = standardTypeScale.subtitle
	textTitle    float32 = standardTypeScale.title
	textDisplay  float32 = standardTypeScale.display
)

// The three type scales. Micro is the smallest label still meant to be read,
// display is a page title. Buttons and inputs get their height from scale.
type typeScale struct {
	name                                           string
	micro, caption, body, subtitle, title, display float32
}

var typeScales = []typeScale{
	{name: "compact", micro: 11, caption: 12, body: 13, subtitle: 14, title: 16, display: 20},
	standardTypeScale,
	{name: "large", micro: 13, caption: 14, body: 16, subtitle: 17, title: 20, display: 26},
}

// palette is one theme pack: the colours the window is drawn from, plus the text
// that is drawn *on* the accent (a light accent needs dark ink) and the tone the
// tooltip uses (Inverse/InverseText), which the previous build left to chance.
type palette struct {
	name, label, labelZH   string
	dark                   bool
	bg, bgSoft             style.Color
	panel, panel2          style.Color
	hover, pressed         style.Color
	selected, selectedText style.Color
	enabled                style.Color
	enabledHover           style.Color
	enabledPressed         style.Color
	sliderKnob             style.Color
	input                  style.Color
	segment                style.Color
	row                    style.Color
	rowEdge                style.Color
	line, lineSoft         style.Color
	text, textDim, dim     style.Color
	accent, accentText     style.Color
	accentHover            style.Color
	accentPressed          style.Color
	sound                  style.Color
	good, warn, bad        style.Color
	inverse, inverseText   style.Color
	accentSoft, soundSoft  style.Color
}

var themePacks = []palette{
	midnightPalette,
	{
		name: "graphite", label: "Graphite", labelZH: "石墨", dark: true,
		bg: style.Hex("#121315"), bgSoft: style.Hex("#16171a"),
		panel: style.Hex("#1b1c20"), panel2: style.Hex("#232428"),
		hover: style.Hex("#232428"), pressed: style.Hex("#2c2f35"),
		selected: style.Hex("#2b3444"), selectedText: style.Hex("#c7d8f5"),
		enabled:      style.Hex("#2a313c"),
		enabledHover: style.Hex("#343d4b"), enabledPressed: style.Hex("#2b3442"),
		sliderKnob: style.Hex("#e2e6ee"),
		input:      style.Hex("#101113"),
		segment:    style.Hex("#34383f"),
		row:        style.Hex("#151619"),
		rowEdge:    style.Hex("#24262b"),
		line:       style.Hex("#303237"), lineSoft: style.Hex("#26282c"),
		text: style.Hex("#ededf0"), textDim: style.Hex("#a9aeb7"), dim: style.Hex("#8b9099"),
		accent: style.Hex("#8cb4ff"), accentText: style.Hex("#0a1420"),
		accentHover: style.Hex("#a6c7ff"), accentPressed: style.Hex("#7da9f0"),
		sound: style.Hex("#d99ac0"),
		good:  style.Hex("#86cfa4"), warn: style.Hex("#e3c069"), bad: style.Hex("#f08a8a"),
		inverse: style.Hex("#232428"), inverseText: style.Hex("#ededf0"),
		accentSoft: style.RGBA(140, 180, 255, 0.18), soundSoft: style.RGBA(217, 154, 192, 0.18),
	},
	{
		name: "daylight", label: "Daylight", labelZH: "日光", dark: false,
		bg: style.Hex("#f5f6f8"), bgSoft: style.Hex("#eceef1"),
		panel: style.Hex("#ffffff"), panel2: style.Hex("#f4f5f7"),
		hover: style.Hex("#eef0f3"), pressed: style.Hex("#e3e6ea"),
		selected: style.Hex("#dbe7fb"), selectedText: style.Hex("#1d4f9c"),
		enabled:      style.Hex("#e8f0fc"),
		enabledHover: style.Hex("#d2e2f8"), enabledPressed: style.Hex("#c5d8f3"),
		sliderKnob: style.Hex("#1f2937"),
		input:      style.Hex("#ffffff"),
		segment:    style.Hex("#dce7f5"),
		row:        style.Hex("#f7f8fa"),
		rowEdge:    style.Hex("#e2e5ea"),
		line:       style.Hex("#d6d9de"), lineSoft: style.Hex("#e6e8ec"),
		text: style.Hex("#14161a"), textDim: style.Hex("#4f5661"), dim: style.Hex("#6b7280"),
		accent: style.Hex("#1f6feb"), accentText: style.Hex("#ffffff"),
		accentHover: style.Hex("#4a86f0"), accentPressed: style.Hex("#1858c9"),
		sound: style.Hex("#b4327a"),
		good:  style.Hex("#16794a"), warn: style.Hex("#8a5a00"), bad: style.Hex("#b42318"),
		inverse: style.Hex("#14161a"), inverseText: style.Hex("#f5f6f8"),
		accentSoft: style.RGBA(31, 111, 235, 0.12), soundSoft: style.RGBA(180, 50, 122, 0.12),
	},
	{
		name: "celadon", label: "Celadon", labelZH: "青瓷", dark: false,
		bg: style.Hex("#f1f5f3"), bgSoft: style.Hex("#e7eeea"),
		panel: style.Hex("#ffffff"), panel2: style.Hex("#eef4f1"),
		hover: style.Hex("#e9f1ed"), pressed: style.Hex("#dde9e3"),
		selected: style.Hex("#d8ebe4"), selectedText: style.Hex("#0b5f4d"),
		enabled:      style.Hex("#e2f0ea"),
		enabledHover: style.Hex("#cfe4db"), enabledPressed: style.Hex("#c1d9cf"),
		sliderKnob: style.Hex("#173b33"),
		input:      style.Hex("#ffffff"),
		segment:    style.Hex("#d8e9e2"),
		row:        style.Hex("#f4f9f6"),
		rowEdge:    style.Hex("#dfe9e4"),
		line:       style.Hex("#cdddd4"), lineSoft: style.Hex("#dde9e3"),
		text: style.Hex("#10201a"), textDim: style.Hex("#4a5f56"), dim: style.Hex("#647a70"),
		accent: style.Hex("#0e7c66"), accentText: style.Hex("#ffffff"),
		accentHover: style.Hex("#2e947c"), accentPressed: style.Hex("#0b6553"),
		sound: style.Hex("#a63d72"),
		good:  style.Hex("#1a7f52"), warn: style.Hex("#7d5a00"), bad: style.Hex("#b02a2a"),
		inverse: style.Hex("#10201a"), inverseText: style.Hex("#f1f5f3"),
		accentSoft: style.RGBA(14, 124, 102, 0.14), soundSoft: style.RGBA(166, 61, 114, 0.14),
	},
	{
		name: "noir", label: "Noir", labelZH: "纯黑", dark: true,
		bg: style.Hex("#000000"), bgSoft: style.Hex("#07070a"),
		panel: style.Hex("#0d0d12"), panel2: style.Hex("#16161d"),
		hover: style.Hex("#16161d"), pressed: style.Hex("#20202a"),
		selected: style.Hex("#1b2a3f"), selectedText: style.Hex("#9ec8ff"),
		enabled:      style.Hex("#1e2c3d"),
		enabledHover: style.Hex("#26364a"), enabledPressed: style.Hex("#1e2c3e"),
		sliderKnob: style.Hex("#dfe7f5"),
		input:      style.Hex("#000000"),
		segment:    style.Hex("#253248"),
		row:        style.Hex("#0b0d12"),
		rowEdge:    style.Hex("#1c2028"),
		line:       style.Hex("#2b2b36"), lineSoft: style.Hex("#1d1d25"),
		text: style.Hex("#ffffff"), textDim: style.Hex("#c2c7d0"), dim: style.Hex("#9aa0ab"),
		accent: style.Hex("#4da3ff"), accentText: style.Hex("#00101f"),
		accentHover: style.Hex("#7cb8ff"), accentPressed: style.Hex("#3d8be8"),
		sound: style.Hex("#ff5fa8"),
		good:  style.Hex("#3ee08f"), warn: style.Hex("#ffc44d"), bad: style.Hex("#ff6060"),
		inverse: style.Hex("#16161d"), inverseText: style.Hex("#ffffff"),
		accentSoft: style.RGBA(77, 163, 255, 0.18), soundSoft: style.RGBA(255, 95, 168, 0.18),
	},
}

var (
	currentTheme   = themePacks[0]
	currentScale   = typeScales[1]
	currentFont    = ""
	currentDensity = false
)

// themePack finds a pack by its stored name; an unknown name is midnight, which
// is also the first-run theme.
func themePack(name string) palette {
	for _, p := range themePacks {
		if p.name == name {
			return p
		}
	}
	return themePacks[0]
}

// scalePack finds a type scale by name; an unknown name is the standard one.
func scalePack(name string) typeScale {
	for _, s := range typeScales {
		if s.name == name {
			return s
		}
	}
	return typeScales[1]
}

// applyPalette replaces the package's colour vars. Every drawing call reads those
// vars, so a switch needs no widget-by-widget plumbing: the next frame is drawn
// in the new pack.
func applyPalette(p palette) {
	currentTheme = p
	colorBg = p.bg
	colorBgSoft = p.bgSoft
	colorPanel = p.panel
	colorPanel2 = p.panel2
	colorHover = p.hover
	colorPressed = p.pressed
	colorSelected = p.selected
	colorSelectedText = p.selectedText
	colorEnabled = p.enabled
	colorEnabledHover = p.enabledHover
	colorEnabledPress = p.enabledPressed
	colorSliderKnob = p.sliderKnob
	colorInput = p.input
	colorSegment = p.segment
	colorRow = p.row
	colorRowEdge = p.rowEdge
	colorLine = p.line
	colorLineSoft = p.lineSoft
	colorText = p.text
	colorTextDim = p.textDim
	colorDim = p.dim
	colorAccent = p.accent
	colorAccentText = p.accentText
	colorAccentHi = p.accentHover
	colorAccentDown = p.accentPressed
	colorSound = p.sound
	colorGood = p.good
	colorWarn = p.warn
	colorBad = p.bad
	colorAccentSoft = p.accentSoft
	colorSoundSoft = p.soundSoft
}

// applyTextScale sets the six text roles from one scale.
func applyTextScale(s typeScale) {
	currentScale = s
	textMicro = s.micro
	textCaption = s.caption
	textBody = s.body
	textSmall = s.caption
	textLarge = s.subtitle
	textSubtitle = s.subtitle
	textTitle = s.title
	textDisplay = s.display
}

// uiFontSize is the size the theme gives text that does not set its own: the
// body role, so a widget's label grows with the scale like everything else.
func uiFontSize() float32 { return currentScale.body }

// muxshiftTheme is the desktop window's palette, built from the same tokens as
// the web page so the two clients read as one product.
func muxshiftTheme() *ui.Theme {
	p := currentTheme
	theme := ui.DarkTheme()
	theme.Dark = p.dark
	theme.Background = colorBg
	theme.Surface = colorPanel
	theme.SurfaceHover = colorHover
	theme.SurfacePressed = colorPressed
	// Borders are the quietest line in the interface: a hard outline around
	// every button and card is what makes a dark tool look like a spreadsheet.
	// The surface ladder separates regions; only inputs and popovers get a
	// visible edge.
	theme.Border = colorBg
	theme.Text = colorText
	theme.TextMuted = colorTextDim
	theme.Accent = colorAccent
	theme.AccentHover = colorAccentHi
	theme.AccentPressed = colorAccentDown
	theme.AccentText = colorAccentText
	theme.Selection = colorAccentSoft
	theme.Success = colorGood
	theme.Warning = colorWarn
	theme.Danger = colorBad
	// Tooltips were the one widget drawn in the wrong direction: Inverse was
	// left to the default, which is Text-on-Background, so a dark theme got a
	// near-white card. The pack names the tooltip's fill and ink explicitly.
	theme.Inverse = p.inverse
	theme.InverseText = p.inverseText
	theme.Focus = colorAccent
	theme.FocusRingWidth = 2
	theme.FocusRingOffset = 1
	theme.Radius = 8
	theme.Spacing = 4
	theme.Font = currentFont
	theme.FontSize = uiFontSize()
	theme.TooltipDelay = 400 * time.Millisecond
	return theme
}
