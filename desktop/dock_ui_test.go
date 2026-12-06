package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/core/dvr"
)

func timelineViewApp(t *testing.T, tracks ...core.TrackID) *appState {
	t.Helper()
	app := &appState{stageState: stageState{
		sync: newSyncState(),
	}}
	for index, track := range tracks {
		app.items = append(app.items, &item{
			source: core.Source{ID: core.SourceID("source-" + string(rune('1'+index)))},
			uri:    "example" + string(rune('1'+index)) + ".m3u8",
			video:  track,
		})
	}
	return app
}

// An unaligned track is not a track calibrated to zero: the two must not read
// the same in the view.
func TestAnUnalignedRowSaysUnknownRatherThanZero(t *testing.T) {
	app := timelineViewApp(t, "track-1")
	lines := app.timelineLines()
	if len(lines) != 1 {
		t.Fatalf("want one line, got %d", len(lines))
	}
	if !strings.Contains(lines[0], "not aligned") || !strings.Contains(lines[0], "media unknown") {
		t.Fatalf("an unaligned row does not say it is unknown: %q", lines[0])
	}
	if strings.Contains(lines[0], "+0.0s") || strings.Contains(lines[0], "offset") {
		t.Fatalf("an unaligned row claims an offset: %q", lines[0])
	}
}

// A real zero offset is a calibration and reads as one.
func TestAnAlignedZeroRowShowsZero(t *testing.T) {
	app := timelineViewApp(t, "track-1")
	if err := app.sync.timeline.SetShift("track-1", 0); err != nil {
		t.Fatal(err)
	}
	app.sync.place("track-1", dvr.BasisManual, "buf-1", 1)
	line := app.timelineLines()[0]
	if !strings.Contains(line, "offset +0.0s") || !strings.Contains(line, "manual") {
		t.Fatalf("an aligned zero row does not read as one: %q", line)
	}
	if strings.Contains(line, "not aligned") {
		t.Fatalf("an aligned row still reads as unknown: %q", line)
	}
}

// The mapped media time is the timeline's answer for the shared event time, in
// the sign the rest of the app uses.
func TestTheRowSeparatesEventMediaAndPlayerPosition(t *testing.T) {
	app := timelineViewApp(t, "track-1")
	if err := app.sync.timeline.SetShift("track-1", -1500*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := app.sync.playhead.Seek(6 * time.Second); err != nil {
		t.Fatal(err)
	}
	line := app.timelineLines()[0]
	for _, want := range []string{"offset -1.5s", "media 4.5s", "not open"} {
		if !strings.Contains(line, want) {
			t.Fatalf("the row is missing %q: %q", want, line)
		}
	}
}

// Reading the view must not move anything: refreshes and re-renders happen on
// every frame.
func TestReadingTheViewChangesNothing(t *testing.T) {
	app := timelineViewApp(t, "track-1", "track-2")
	if err := app.sync.timeline.SetShift("track-1", 0); err != nil {
		t.Fatal(err)
	}
	if err := app.sync.playhead.Seek(3 * time.Second); err != nil {
		t.Fatal(err)
	}
	before := app.sync.timeline.Shifts()
	app.timelineLines()
	app.timelineLines()
	after := app.sync.timeline.Shifts()
	if len(before) != len(after) {
		t.Fatalf("the view changed the number of shifts: %d -> %d", len(before), len(after))
	}
	for index := range before {
		if before[index] != after[index] {
			t.Fatalf("the view changed shift %d: %+v -> %+v", index, before[index], after[index])
		}
	}
	if event := app.sync.playhead.Event(); event != 3*time.Second {
		t.Fatalf("the view moved the playhead to %s", event)
	}
	if _, ok := app.sync.timeline.Shift("track-2"); ok {
		t.Fatalf("the view aligned a track nobody aligned")
	}
}

// The reference is the sync group's reference track, not whichever source
// happens to be first.
func TestTheReferenceComesFromTheSyncGroup(t *testing.T) {
	session := core.NewSession("view")
	first, err := session.AddSource("a.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	second, err := session.AddSource("b.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	firstTrack, err := session.AddTrack(first.ID, core.MediaVideo, "first")
	if err != nil {
		t.Fatal(err)
	}
	secondTrack, err := session.AddTrack(second.ID, core.MediaVideo, "second")
	if err != nil {
		t.Fatal(err)
	}
	// The group's reference is the second source's track: being first in the
	// window does not make a source the reference.
	group, err := session.AddSyncGroup(secondTrack.ID, secondTrack.ID, firstTrack.ID)
	if err != nil {
		t.Fatal(err)
	}
	app := &appState{stageState: stageState{
		session: session,
		sync:    newSyncState(),
	}}
	app.sync.group = group.ID
	app.items = []*item{
		{source: first, uri: "a.m3u8", video: firstTrack.ID},
		{source: second, uri: "b.m3u8", video: secondTrack.ID},
	}
	if got := app.referenceTrack(); got != secondTrack.ID {
		t.Fatalf("the reference is %q, want %q", got, secondTrack.ID)
	}
	lines := app.timelineLines()
	// The second source carries the reference track, even though it is the
	// second line in the window.
	if !strings.Contains(lines[1], "track-2 ref") {
		t.Fatalf("the reference track is not marked: %q", lines[1])
	}
	if strings.Contains(lines[0], "ref") {
		t.Fatalf("a non-reference track is marked as one: %q", lines[0])
	}
}

// Core lets an audio track be the sync group's reference. A row that always
// prefers the video track would then hide the very track the group aligns to.
func TestAnAudioReferenceLabelsItsOwnRow(t *testing.T) {
	session := core.NewSession("view")
	// One source carries both a picture and a sound, and the group aligns to
	// its sound: a row that always prefers the picture would hide that.
	mixedSource, err := session.AddSource("a.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	picture, err := session.AddTrack(mixedSource.ID, core.MediaVideo, "picture")
	if err != nil {
		t.Fatal(err)
	}
	sound, err := session.AddTrack(mixedSource.ID, core.MediaAudio, "sound")
	if err != nil {
		t.Fatal(err)
	}
	otherSource, err := session.AddSource("b.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	other, err := session.AddTrack(otherSource.ID, core.MediaVideo, "other")
	if err != nil {
		t.Fatal(err)
	}
	group, err := session.AddSyncGroup(sound.ID, picture.ID, sound.ID, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	app := &appState{stageState: stageState{
		session: session,
		sync:    newSyncState(),
	}}
	app.sync.group = group.ID
	app.items = []*item{
		{source: mixedSource, uri: "a.m3u8", video: picture.ID, audio: sound.ID},
		{source: otherSource, uri: "b.m3u8", video: other.ID},
	}
	rows := app.timelineRows()
	if len(rows) != 2 {
		t.Fatalf("want two rows, got %d", len(rows))
	}
	if rows[0].Track != sound.ID || !rows[0].Reference {
		t.Fatalf("a source whose sound is the reference describes its picture instead: %+v", rows[0])
	}
	if rows[1].Track != other.ID || rows[1].Reference {
		t.Fatalf("the other source picked up the reference: %+v", rows[1])
	}
}

// TestPaneModeNamesRoundTrip pins the stored spellings: a name is part of the
// file format, so renaming one silently would make an old file meaningless.
func TestPaneModeNamesRoundTrip(t *testing.T) {
	for _, mode := range []paneMode{paneAuto, paneOpen, paneClosed} {
		name := paneModeName(mode)
		back, ok := parsePaneMode(name)
		if !ok || back != mode {
			t.Fatalf("%v named %q came back as %v (%v)", mode, name, back, ok)
		}
	}
	if _, ok := parsePaneMode("OPEN"); ok {
		t.Fatal("a pane name is case-sensitive and OPEN was accepted")
	}
}

// TestClampWorkspaceKeepsTheFrameReachable is the rule for a display that went
// away: keep the size when it fits, and bring the title bar back to a place a
// person can grab.
func TestClampWorkspaceKeepsTheFrameReachable(t *testing.T) {
	displays := []mygo.Display{
		{Primary: true, WorkArea: mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1040}},
		{WorkArea: mygo.Rectangle{X: 1920, Y: 0, Width: 1280, Height: 1024}},
	}
	onScreen := mygo.Rectangle{X: 100, Y: 80, Width: 1180, Height: 840}
	if got := clampWorkspace(onScreen, displays); got != onScreen {
		t.Fatalf("an on-screen frame moved: %+v", got)
	}
	onSecond := mygo.Rectangle{X: 2000, Y: 100, Width: 900, Height: 700}
	if got := clampWorkspace(onSecond, displays); got != onSecond {
		t.Fatalf("a frame on the second display moved: %+v", got)
	}
	// Just the title strip has to be reachable, so a window hanging off the
	// right edge is still fine.
	hanging := mygo.Rectangle{X: 1900, Y: 10, Width: 600, Height: 400}
	if got := clampWorkspace(hanging, displays); got != hanging {
		t.Fatalf("a deliberately overhanging frame moved: %+v", got)
	}
	gone := mygo.Rectangle{X: -4000, Y: -3000, Width: 1180, Height: 840}
	got := clampWorkspace(gone, displays)
	if got.Width != 1180 || got.Height != 840 {
		t.Fatalf("the size changed while only the position was unreachable: %+v", got)
	}
	if !intersects(mygo.Rectangle{X: got.X, Y: got.Y, Width: got.Width, Height: 40}, displays[0].WorkArea) {
		t.Fatalf("the frame was not brought back to the primary display: %+v", got)
	}
	huge := mygo.Rectangle{X: 0, Y: 0, Width: 3000, Height: 1400}
	got = clampWorkspace(huge, displays)
	if got.Width != 1920 || got.Height != 1040 {
		t.Fatalf("a frame larger than the screen was not shrunk to it: %+v", got)
	}
}

// TestWorkspaceMemorySurvivesTheSettingsFile is the whole point of the feature:
// what one start writes, the next start reads back as the same shape.
func TestWorkspaceMemorySurvivesTheSettingsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	want := defaultSettings()
	want.Workspace = workspaceMemory{
		On: true, Page: "mixer", X: 220, Y: 140, Width: 1180, Height: 840,
		Rail: "closed", Inspector: "auto", Dock: "open",
	}
	if err := saveSettings(path, want); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, note := loadSettings(path)
	if note != "" {
		t.Fatalf("load reported %q", note)
	}
	if loaded.Workspace != want.Workspace {
		t.Fatalf("workspace came back as %+v, want %+v", loaded.Workspace, want.Workspace)
	}
	// A file without the block is still a valid file: the memory is off.
	plain := defaultSettings()
	if err := saveSettings(path, plain); err != nil {
		t.Fatalf("save without the block: %v", err)
	}
	loaded, note = loadSettings(path)
	if note != "" || loaded.Workspace.On {
		t.Fatalf("a file without the block loaded as %+v (%q)", loaded.Workspace, note)
	}
}
