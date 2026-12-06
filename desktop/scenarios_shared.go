package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/core/dvr"
)

// logRange spells a range for the log.
func logRange(r dvr.Range) string {
	return r.String()
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// itoa is a small decimal of a non-negative int.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// errorString is an error as text, or nil.
func errorString(err error) string {
	if err == nil {
		return "nil"
	}
	return err.Error()
}

func tracksLine(tracks []core.TrackID) string {
	if len(tracks) == 0 {
		return "none"
	}
	out := ""
	for i, track := range tracks {
		if i > 0 {
			out += ","
		}
		out += string(track)
	}
	return out
}

// sceneClock prints a duration without its nanoseconds, which is noise here.
func sceneClock(d time.Duration) string {
	return d.Round(10 * time.Millisecond).String()
}

// parseFrame reads "x,y,width,height" as a window frame. It is a check's
// starting point, not a setting: nothing writes it back to the file.
func parseFrame(s string) (mygo.Rectangle, bool) {
	var x, y, w, h int
	if _, err := fmt.Sscanf(s, "%d,%d,%d,%d", &x, &y, &w, &h); err != nil {
		return mygo.Rectangle{}, false
	}
	if w < 320 || h < 240 {
		return mygo.Rectangle{}, false
	}
	return mygo.Rectangle{X: x, Y: y, Width: w, Height: h}, true
}

// intersects reports whether two rectangles share any area.
func intersects(a, b mygo.Rectangle) bool {
	return a.X < b.X+b.Width && b.X < a.X+a.Width && a.Y < b.Y+b.Height && b.Y < a.Y+a.Height
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
