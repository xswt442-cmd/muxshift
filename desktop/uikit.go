// The small set of controls the console, the rail and the pages share. A
// picture of one product needs one icon button, one list row and one offset
// stepper: when each panel builds its own, the same action looks different in
// every corner of the window.
//
// The rules come from the ms-v0 spec: a control is transparent until the
// pointer is on it; hover is the raised surface, pressed is one step further,
// selected is the low-saturation accent, and disabled text is the quietest
// ink. Nothing here draws a permanent grey box around an operation.
package main

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// stateFill is the one table of pointer states. A selected control keeps its
// mark while the pointer is elsewhere; a disabled one has no pointer state at
// all, so callers leave it unselected.
func stateFill(hovered, pressed, selected bool) s.Color {
	switch {
	case pressed:
		return colorPressed
	case selected:
		return colorSelected
	case hovered:
		return colorHover
	}
	return s.Transparent
}

// iconButton is the one icon operation: a 28x28 hit area, 16 DIP of icon, no
// border, and a background only while the pointer is on it. selected marks a
// mode that stays on (the list layout, an enabled panel), not a press.
func (a *appState) iconButton(key string, icon *ui.SVG, tip string, selected bool, onClick func()) bool {
	ink := colorTextDim
	if selected {
		ink = colorSelectedText
	}
	return a.iconButtonSized(key, icon, tip, 28, ink, selected, onClick)
}

// ghostButton is a quiet text action: no face until the pointer is on it.
// Keeping the background transparent is what makes the transport read as
// controls on the canvas rather than as a row of dark blocks.
func (a *appState) ghostButton(key, label string, width float32, onClick func()) ui.Element {
	attrs := []s.Attr{
		s.Height(32), s.Padding(0, spaceMd), s.Radius(radiusMd),
		s.Align(s.Center), s.NoShrink(true), s.AlignSelf(s.Center),
		s.Background(s.Transparent), s.TextColor(colorTextDim),
		s.Hover(s.Background(colorHover), s.TextColor(colorText)),
		s.Pressed(s.Background(colorPressed), s.TextColor(colorText)),
	}
	if width > 0 {
		attrs = append(attrs, s.Width(width))
	}
	button := ui.ButtonBase().Key(key).Style(attrs...)
	button.Children(func() {
		ui.Text(label).Style(s.FontSize(textSmall), s.FontWeight(500), s.TextColor(colorTextDim), s.SingleLine(true))
	})
	if onClick != nil {
		button.OnClick(onClick)
	}
	return button
}

// ghostIconButton is a quiet text action with one 14 DIP icon: the transport
// uses it where a word alone left the row looking like a list of links. The
// icon and the label share the button's ink, so hover and pressed stay one
// state.
func (a *appState) ghostIconButton(key, label string, icon *ui.SVG, width float32, compact bool, onClick func()) ui.Element {
	attrs := []s.Attr{
		s.Height(32), s.Radius(radiusMd),
		s.Align(s.Center), s.NoShrink(true), s.AlignSelf(s.Center),
		s.Background(s.Transparent), s.TextColor(colorTextDim),
		s.Hover(s.Background(colorHover), s.TextColor(colorText)),
		s.Pressed(s.Background(colorPressed), s.TextColor(colorText)),
	}
	if compact {
		attrs = append(attrs, s.Width(a.controlHeight()), s.Padding(0), s.Justify(s.Center))
	} else {
		attrs = append(attrs, s.Padding(0, spaceMd))
		if width > 0 {
			attrs = append(attrs, s.Width(width))
		}
	}
	button := ui.ButtonBase().Key(key).Label(label).Style(attrs...)
	if compact {
		button = button.Tooltip(label)
	}
	button.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Icon(icon).Style(s.Width(14), s.Height(14), s.TextColor(colorTextDim))
			if !compact {
				ui.Text(label).Style(s.FontSize(textSmall), s.FontWeight(500), s.TextColor(colorTextDim), s.SingleLine(true))
			}
		})
	})
	if onClick != nil {
		button.OnClick(onClick)
	}
	return button
}

// rowSurface is the shared inset row. A list row carries its grouping in the
// background and its hover/selected state, not in a permanent outline: the
// outline is reserved for an operation block such as one source's sync card.
func (a *appState) rowSurface() ui.Element {
	return ui.Row().Style(s.Width(s.Percent(100)), s.Background(colorRow), s.Radius(radiusMd))
}

// columnSurface is rowSurface for a block with two lines, as one source's
// sync control is.
func (a *appState) columnSurface() ui.Element {
	return ui.Column().Style(s.Width(s.Percent(100)), s.Background(colorRow), s.Radius(radiusMd))
}

// quietIconButton is an operation that carries its state in the icon's ink and
// stays transparent otherwise: the eye on the stage, the sound a channel is
// making. A permanent square around every one of them is what the spec's
// "transparent until hover" rule removes.
func (a *appState) quietIconButton(key string, icon *ui.SVG, tip string, ink s.Color, onClick func()) bool {
	return a.iconButtonSized(key, icon, tip, 28, ink, false, onClick)
}

// iconButtonSized is the one drawing of an icon operation. The stage's tool
// cluster is the only caller that asks for 32 instead of 28.
func (a *appState) iconButtonSized(key string, icon *ui.SVG, tip string, size float32, ink s.Color, background bool, onClick func()) bool {
	baseFill := s.Transparent
	if background {
		baseFill = colorSelected
	}
	button := ui.ButtonBase().Key(key).Tooltip(tip).Style(
		s.Width(size), s.Height(size), s.Radius(radiusMd), s.Padding(0),
		s.Background(baseFill), s.TextColor(ink),
		s.Hover(s.Background(colorHover)),
		s.Pressed(s.Background(colorPressed)),
	)
	button.Children(func() {
		ui.Icon(icon).Style(s.Width(16), s.Height(16))
	})
	if onClick != nil {
		button.OnClick(onClick)
	}
	return false
}

// volumeSlider is the one level control: 0..1 with the console's width.
func (a *appState) volumeSlider(key string, value *float64, width float32, onChange func(float64)) ui.Element {
	sig := ui.NewSignal(*value)
	return a.rangeSlider(key, sig, 0, 1, width, func(v float64) {
		*value = v
		if onChange != nil {
			onChange(v)
		}
	})
}

// rangeSlider draws a 4 DIP track, a 12 DIP round knob and the accent on the
// part that is in effect; width <= 0 fills the parent. SliderBase keeps the
// dragging, the arrow keys and the accessibility range, the look is ours.
func (a *appState) rangeSlider(key string, value *ui.Signal[float64], lo, hi float64, width float32, onChange func(float64)) ui.Element {
	w := s.Percent(100)
	if width > 0 {
		w = s.Px(width)
	}
	slider := ui.SliderBase(value, lo, hi).Key(key).Style(s.Width(w), s.Height(24), s.Padding(0, 6))
	ui.Effect(func() {
		_ = value.Get()
		slider.Repaint()
	})
	slider.Draw(func(p *ui.Painter, r ui.Rect) {
		frac := float32(0)
		if hi > lo {
			frac = float32((value.Peek() - lo) / (hi - lo))
		}
		if frac < 0 {
			frac = 0
		} else if frac > 1 {
			frac = 1
		}
		mid := r.Y + r.H/2
		x0 := r.X
		track := r.W
		if track < 0 {
			track = 0
		}
		p.Fill(ui.Rect{X: x0, Y: mid - 2, W: track, H: 4}, colorLine, 2)
		p.Fill(ui.Rect{X: x0, Y: mid - 2, W: track * frac, H: 4}, colorAccent, 2)
		p.Fill(ui.Rect{X: x0 + track*frac - 8, Y: mid - 8, W: 16, H: 16},
			s.RGBA(0, 0, 0, 0.28), 8)
		p.Fill(ui.Rect{X: x0 + track*frac - 7, Y: mid - 7, W: 14, H: 14}, colorSliderKnob, 7)
	})
	if onChange != nil {
		slider.OnChange(func() {
			onChange(value.Peek())
		})
	}
	return slider
}

// offsetStepper is the one time-offset control: a 136x28 box holding a minus, a
// monospaced number with its unit in the quiet ink, and a plus. The border is
// the one place in the console that earns a line; the buttons inside do not.
func (a *appState) offsetStepper(key string, offset time.Duration, step time.Duration, onChange func(time.Duration)) {
	ui.Row().Style(s.Width(136), s.Height(28), s.Radius(radiusCard), s.Background(colorBg), s.BorderWidth(1), s.BorderColor(colorLineSoft), s.Align(s.Center)).Children(func() {
		stepButton := func(buttonKey string, icon *ui.SVG, tip string, delta time.Duration) {
			button := ui.ButtonBase().Key(buttonKey).Tooltip(tip).Style(
				s.Width(26), s.Height(26), s.Radius(radiusSm), s.Padding(0),
				s.Background(s.Transparent), s.TextColor(colorTextDim),
				s.Hover(s.Background(colorHover)),
				s.Pressed(s.Background(colorPressed)),
			)
			button.Children(func() {
				ui.Icon(icon).Style(s.Width(16), s.Height(16))
			})
			button.OnClick(func() {
				onChange(delta)
			})
		}
		stepButton(key+"-", iconMinus(),
			fmt.Sprintf(a.tr("offset -%.2f s", "偏移 −%.2f 秒"), step.Seconds()), -step)
		ui.Box().Style(s.Width(1), s.Height(16), s.Background(colorLineSoft))
		ui.Box().Style(s.Width(80), s.Height(s.Percent(100)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Row().Style(s.Gap(3), s.Align(s.Center)).Children(func() {
				ui.Textf("%+.2f", offset.Seconds()).Style(s.FontSize(textBody), s.FontWeight(500), s.TextColor(colorText), s.FontFeatures("tnum"))
				ui.Text("s").Style(s.FontSize(textMicro), s.FontWeight(400), s.TextColor(colorDim))
			})
		})
		ui.Box().Style(s.Width(1), s.Height(16), s.Background(colorLineSoft))
		stepButton(key+"+", iconPlus(),
			fmt.Sprintf(a.tr("offset +%.2f s", "偏移 +%.2f 秒"), step.Seconds()), step)
	})
}

// --- P7 control primitives --------------------------------------------------

// controlFrame is the shared skeleton of a family button. Width 0 means "as wide
// as the label and padding need"; pass a width to pin it.
func (a *appState) controlFrame(key string, width float32, attrs ...s.Attr) ui.Element {
	base := []s.Attr{
		s.Height(a.controlHeight()), s.Padding(0, controlPadX), s.Radius(radiusMd),
		s.Align(s.Center), s.NoShrink(true), s.AlignSelf(s.Center),
	}
	if width > 0 {
		base = append(base, s.Width(width))
	}
	base = append(base, attrs...)
	return ui.ButtonBase().Key(key).Style(base...)
}

// primaryButton is the accent-filled call to action: Add, OK, Play.
func (a *appState) primaryButton(key, label string, width float32, enabled bool, onClick func()) ui.Element {
	var attrs []s.Attr
	ink := colorAccentText
	if !enabled {
		ink = colorDim
		attrs = []s.Attr{s.Background(colorPanel2), s.TextColor(colorDim)}
	} else {
		attrs = []s.Attr{
			s.Background(colorAccent), s.TextColor(colorAccentText),
			s.Hover(s.Background(colorAccentHi), s.TextColor(colorAccentText)),
			s.Pressed(s.Background(colorAccentDown), s.TextColor(colorAccentText)),
		}
	}
	button := a.controlFrame(key, width, attrs...)
	if !enabled {
		button = button.Disabled(true)
	}
	button.Children(func() {
		ui.Text(label).Style(s.FontSize(textSmall), s.FontWeight(500), s.TextColor(ink), s.SingleLine(true))
	})
	if enabled && onClick != nil {
		button.OnClick(onClick)
	}
	return button
}

// secondaryButton is the quiet raised action beside a primary one.
func (a *appState) secondaryButton(key, label string, width float32, enabled bool, onClick func()) ui.Element {
	var attrs []s.Attr
	ink := colorText
	if !enabled {
		ink = colorDim
		attrs = []s.Attr{s.Background(s.Transparent), s.TextColor(colorDim)}
	} else {
		attrs = []s.Attr{
			s.Background(colorPanel2), s.TextColor(colorText),
			s.Hover(s.Background(colorHover)),
			s.Pressed(s.Background(colorPressed)),
		}
	}
	button := a.controlFrame(key, width, attrs...)
	if !enabled {
		button = button.Disabled(true)
	}
	button.Children(func() {
		ui.Text(label).Style(s.FontSize(textSmall), s.FontWeight(500), s.TextColor(ink), s.SingleLine(true))
	})
	if enabled && onClick != nil {
		button.OnClick(onClick)
	}
	return button
}

// dangerButton is the destructive action.
func (a *appState) dangerButton(key, label string, width float32, onClick func()) ui.Element {
	button := a.controlFrame(key, width,
		s.Background(s.Transparent), s.TextColor(colorBad),
		s.Hover(s.Background(colorHover)),
		s.Pressed(s.Background(colorPressed)),
	)
	button.Children(func() {
		ui.Text(label).Style(s.FontSize(textSmall), s.FontWeight(500), s.TextColor(colorBad), s.SingleLine(true))
	})
	if onClick != nil {
		button.OnClick(onClick)
	}
	return button
}

// segmentTrack is the rounded trough a segmented control sits in.
func (a *appState) segmentTrack() ui.Element {
	return ui.Row().Style(s.Height(a.controlHeight()), s.Padding(segmentPad), s.Gap(segmentGap), s.Radius(radiusMd), s.Background(colorBgSoft), s.BorderWidth(1), s.BorderColor(colorLineSoft), s.Align(s.Center))
}

// segmentedOption is one choice inside a segmentTrack.
func (a *appState) segmentedOption(key, label string, selected, grow bool, onClick func()) {
	fill, ink := s.Transparent, colorTextDim
	weight := 400
	if selected {
		fill, ink = colorSelected, colorSelectedText
		weight = 500
	}
	attrs := []s.Attr{
		s.Height(a.controlHeight() - 2*segmentPad), s.Padding(0, controlPadXDense),
		s.Radius(radiusSm), s.Align(s.Center), s.AlignSelf(s.Center),
		s.Background(fill), s.TextColor(ink),
		s.Pressed(s.Background(colorPressed), s.TextColor(colorText)),
	}
	if !selected {
		attrs = append(attrs, s.Hover(s.Background(colorHover), s.TextColor(colorText)))
	}
	if grow {
		attrs = append(attrs, s.Grow(1))
	}
	option := ui.ButtonBase().Key(key).Style(attrs...)
	option.Children(func() {
		ui.Text(label).Style(s.FontSize(textSmall), s.FontWeight(s.Weight(weight)), s.TextColor(ink), s.SingleLine(true))
	})
	if onClick != nil {
		option.OnClick(onClick)
	}
}

// field is the one text input: returns *ui.TextInputElement so callers can set
// Placeholder, MaxLength, OnSubmit, etc. before calling Style.
func (a *appState) field(bind *ui.Signal[string]) *ui.TextInputElement {
	return ui.TextInput(bind)
}

func (a *appState) fieldStyle(extra ...s.Attr) []s.Attr {
	attrs := []s.Attr{
		s.Height(a.controlHeight()), s.Padding(0, fieldPadX), s.Radius(radiusMd),
		s.Background(colorInput), s.BorderWidth(1), s.BorderColor(colorLine),
		s.PlaceholderColor(colorDim),
	}
	return append(attrs, extra...)
}

// sectionTitle is a panel or page section heading: 13 DIP, semibold, full ink.
func (a *appState) sectionTitle(label string) {
	ui.Text(label).Style(s.FontSize(textBody), s.FontWeight(600), s.TextColor(colorText), s.SingleLine(true))
}

// overlineLabel is a quiet group label above a control cluster.
func (a *appState) overlineLabel(label string) {
	ui.Text(label).Style(s.FontSize(textMicro), s.FontWeight(600), s.TextColor(colorTextDim), s.SingleLine(true))
}

// numericReadout is one numeric value beside a slider or stepper.
func (a *appState) numericReadout(text string, width float32) {
	ui.Text(text).Style(s.Width(width), s.FontSize(textSmall), s.FontWeight(500), s.TextColor(colorTextDim), s.TextAlign(s.End), s.FontFeatures("tnum"), s.SingleLine(true))
}
