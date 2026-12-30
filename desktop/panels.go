package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type bottomPanelOptions struct {
	minSize           float32
	maxSize           float32
	collapseThreshold float32
	onChange          func(height float32, open bool)
}

func draggableBottomPanel(heightSig *ui.Signal[float32], openSig *ui.Signal[bool], opts bottomPanelOptions, body func()) {
	minSize := opts.minSize
	if minSize <= 0 {
		minSize = 140
	}
	maxSize := opts.maxSize
	if maxSize < minSize {
		maxSize = 520
	}
	collapseAt := opts.collapseThreshold
	if collapseAt <= 0 {
		collapseAt = 110
	}

	var dragging bool
	var startY float32
	var startHeight float32

	ui.Column().Hidden(func() bool { return !openSig.Get() }).Style(
		s.Width(s.Percent(100)),
		s.NoShrink(true),
		s.Height(func() s.Length {
			h := heightSig.Get()
			if h < minSize {
				h = minSize
			}
			if h > maxSize {
				h = maxSize
			}
			return s.Px(h)
		}),
	).Children(func() {
		ui.Box().Style(
			s.Width(s.Percent(100)),
			s.Height(6),
			s.NoShrink(true),
			s.Cursor(s.CursorResizeRow),
			s.Background(colorLine),
			s.Hover(s.Background(colorAccent)),
		).OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				dragging = true
				startY = ev.Window.Y
				startHeight = heightSig.Peek()
				if startHeight < minSize {
					startHeight = minSize
				}
			case ui.PointerMove:
				if !dragging {
					return
				}
				next := startHeight + (startY - ev.Window.Y)
				if next < collapseAt {
					dragging = false
					openSig.Set(false)
					if opts.onChange != nil {
						opts.onChange(heightSig.Peek(), false)
					}
					return
				}
				if next < minSize {
					next = minSize
				}
				if next > maxSize {
					next = maxSize
				}
				heightSig.Set(next)
				if opts.onChange != nil {
					opts.onChange(next, true)
				}
			case ui.PointerRelease, ui.PointerCancel:
				dragging = false
			}
		})
		ui.Box().Style(
			s.Width(s.Percent(100)),
			s.Grow(1),
			s.MinHeight(0),
			s.Overflow(s.Clip),
		).Children(body)
	})
}

type sideNavOptions struct {
	minWidth   float32
	maxWidth   float32
	background s.Color
	onChange   func(width float32, open bool)
}

func draggableSideNav(widthSig *ui.Signal[float32], openSig *ui.Signal[bool], opts sideNavOptions, body func(expanded bool)) {
	minW := opts.minWidth
	if minW <= 0 {
		minW = 64
	}
	maxW := opts.maxWidth
	if maxW < minW {
		maxW = 360
	}

	var dragging bool
	var startX float32
	var startWidth float32

	ui.Row().Style(
		s.Height(s.Percent(100)),
		s.NoShrink(true),
		s.Background(opts.background),
		s.Align(s.Stretch),
		s.Width(func() s.Length {
			if !openSig.Get() {
				return s.Px(minW)
			}
			w := widthSig.Get()
			if w < minW {
				w = minW
			}
			if w > maxW {
				w = maxW
			}
			return s.Px(w)
		}),
	).Children(func() {
		ui.Box().Style(
			s.Grow(1),
			s.MinWidth(0),
			s.Height(s.Percent(100)),
			s.Overflow(s.Clip),
		).Children(func() {
			ui.DynamicOn(func() bool { return openSig.Get() }, func(expanded bool) {
				body(expanded)
			})
		})
		ui.Box().Style(
			s.Width(5),
			s.Height(s.Percent(100)),
			s.NoShrink(true),
			s.Cursor(s.CursorResizeColumn),
			s.Background(s.Transparent),
			s.Hover(s.Background(colorAccentSoft)),
		).OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				dragging = true
				startX = ev.Window.X
				if openSig.Peek() {
					startWidth = widthSig.Peek()
				} else {
					startWidth = minW
				}
			case ui.PointerMove:
				if !dragging {
					return
				}
				next := startWidth + (ev.Window.X - startX)
				if next < minW+24 {
					openSig.Set(false)
					if opts.onChange != nil {
						opts.onChange(widthSig.Peek(), false)
					}
					return
				}
				if next > maxW {
					next = maxW
				}
				openSig.Set(true)
				widthSig.Set(next)
				if opts.onChange != nil {
					opts.onChange(next, true)
				}
			case ui.PointerRelease, ui.PointerCancel:
				dragging = false
			}
		})
	})
}
