package main

// Lucide icons (ISC License, https://lucide.dev).
// Only the subset of 25 SVG paths used by the desktop client is bundled here.

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

const (
	lucideSVGOpen  = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">`
	lucideSVGClose = `</svg>`
)

var (
	iconCacheMu sync.Mutex
	iconCache   = map[string]*ui.SVG{}
)

func loadIcon(name, shapes string) *ui.SVG {
	iconCacheMu.Lock()
	defer iconCacheMu.Unlock()
	if svg, ok := iconCache[name]; ok {
		return svg
	}
	svg := ui.MustParseSVG([]byte(lucideSVGOpen + shapes + lucideSVGClose))
	iconCache[name] = svg
	return svg
}

func iconAlertTriangle() *ui.SVG {
	return loadIcon("alert-triangle", `<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4"/><path d="M12 17h.01"/>`)
}

func iconCheck() *ui.SVG {
	return loadIcon("check", `<path d="M20 6 9 17l-5-5"/>`)
}

func iconChevronDown() *ui.SVG {
	return loadIcon("chevron-down", `<path d="m6 9 6 6 6-6"/>`)
}

func iconChevronUp() *ui.SVG {
	return loadIcon("chevron-up", `<path d="m18 15-6-6-6 6"/>`)
}

func iconCrosshair() *ui.SVG {
	return loadIcon("crosshair", `<circle cx="12" cy="12" r="10"/><line x1="22" x2="18" y1="12" y2="12"/><line x1="6" x2="2" y1="12" y2="12"/><line x1="12" x2="12" y1="6" y2="2"/><line x1="12" x2="12" y1="22" y2="18"/>`)
}

func iconEye() *ui.SVG {
	return loadIcon("eye", `<path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0"/><circle cx="12" cy="12" r="3"/>`)
}

func iconEyeOff() *ui.SVG {
	return loadIcon("eye-off", `<path d="M10.733 5.076a10.744 10.744 0 0 1 11.205 6.575 1 1 0 0 1 0 .696 10.747 10.747 0 0 1-1.444 2.49"/><path d="M14.084 14.158a3 3 0 0 1-4.242-4.242"/><path d="M17.479 17.499a10.75 10.75 0 0 1-15.417-5.151 1 1 0 0 1 0-.696 10.75 10.75 0 0 1 4.446-5.143"/><path d="m2 2 20 20"/>`)
}

func iconGrid2x2() *ui.SVG {
	return loadIcon("grid-2x2", `<path d="M12 3v18"/><path d="M3 12h18"/><rect x="3" y="3" width="18" height="18" rx="2"/>`)
}

func iconHeadphones() *ui.SVG {
	return loadIcon("headphones", `<path d="M3 14h3a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-7a9 9 0 0 1 18 0v7a2 2 0 0 1-2 2h-1a2 2 0 0 1-2-2v-3a2 2 0 0 1 2-2h3"/>`)
}

func iconListMusic() *ui.SVG {
	return loadIcon("list-music", `<path d="M16 5H3"/><path d="M11 12H3"/><path d="M11 19H3"/><path d="M21 16V5"/><circle cx="18" cy="16" r="3"/>`)
}

func iconLock() *ui.SVG {
	return loadIcon("lock", `<rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>`)
}

func iconMaximize() *ui.SVG {
	return loadIcon("maximize", `<path d="M8 3H5a2 2 0 0 0-2 2v3"/><path d="M21 8V5a2 2 0 0 0-2-2h-3"/><path d="M3 16v3a2 2 0 0 0 2 2h3"/><path d="M16 21h3a2 2 0 0 0 2-2v-3"/>`)
}

func iconMinus() *ui.SVG {
	return loadIcon("minus", `<path d="M5 12h14"/>`)
}

func iconMonitorPlay() *ui.SVG {
	return loadIcon("monitor-play", `<path d="M15.033 9.44a.647.647 0 0 1 0 1.12l-4.065 2.352a.645.645 0 0 1-.968-.56V7.648a.645.645 0 0 1 .967-.56z"/><path d="M12 17v4"/><path d="M8 21h8"/><rect x="2" y="3" width="20" height="14" rx="2"/>`)
}

func iconMove() *ui.SVG {
	return loadIcon("move", `<path d="M12 2v20"/><path d="m15 19-3 3-3-3"/><path d="m19 9 3 3-3 3"/><path d="M2 12h20"/><path d="m5 9-3 3 3 3"/><path d="m9 5 3-3 3 3"/>`)
}

func iconPanelRight() *ui.SVG {
	return loadIcon("panel-right", `<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M15 3v18"/>`)
}

func iconPause() *ui.SVG {
	return loadIcon("pause", `<rect x="14" y="3" width="5" height="18" rx="1"/><rect x="5" y="3" width="5" height="18" rx="1"/>`)
}

func iconPencil() *ui.SVG {
	return loadIcon("pencil", `<path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z"/><path d="m15 5 4 4"/>`)
}

func iconPlay() *ui.SVG {
	return loadIcon("play", `<path d="M5 5a2 2 0 0 1 3.008-1.728l11.997 6.998a2 2 0 0 1 .003 3.458l-12 7A2 2 0 0 1 5 19z"/>`)
}

func iconPlus() *ui.SVG {
	return loadIcon("plus", `<path d="M5 12h14"/><path d="M12 5v14"/>`)
}

func iconRotateCcw() *ui.SVG {
	return loadIcon("rotate-ccw", `<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/>`)
}

func iconScanSearch() *ui.SVG {
	return loadIcon("scan-search", `<path d="M3 7V5a2 2 0 0 1 2-2h2"/><path d="M17 3h2a2 2 0 0 1 2 2v2"/><path d="M21 17v2a2 2 0 0 1-2 2h-2"/><path d="M7 21H5a2 2 0 0 1-2-2v-2"/><circle cx="12" cy="12" r="3"/><path d="m16 16-1.9-1.9"/>`)
}

func iconVolume2() *ui.SVG {
	return loadIcon("volume-2", `<path d="M11 4.702a.705.705 0 0 0-1.203-.498L6.413 7.587A1.4 1.4 0 0 1 5.416 8H3a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2.416a1.4 1.4 0 0 1 .997.413l3.383 3.384A.705.705 0 0 0 11 19.298z"/><path d="M16 9a5 5 0 0 1 0 6"/><path d="M19.364 18.364a9 9 0 0 0 0-12.728"/>`)
}

func iconVolumeX() *ui.SVG {
	return loadIcon("volume-x", `<path d="M11 4.702a.7.7 0 0 0-1.203-.498L6.413 7.587A1.4 1.4 0 0 1 5.416 8H3a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2.416a1.4 1.4 0 0 1 .997.413l3.383 3.384A.7.7 0 0 0 11 19.298z"/><path d="m16.5 14.5 5-5"/><path d="m16.5 9.5 5 5"/>`)
}

func iconX() *ui.SVG {
	return loadIcon("x", `<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`)
}
