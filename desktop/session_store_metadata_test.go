package main

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
)

func TestStageLayoutsMigrateAndSaveIndependently(t *testing.T) {
	legacy := storedSession{
		ActiveScene: "one", Layout: "pip", LayoutOrder: []string{"b", "a"},
		Scenes:  []storedScene{{ID: "one", Name: "One"}, {ID: "two", Name: "Two"}},
		Sources: []storedSource{{ID: "a", NeedsReselect: true}, {ID: "b", NeedsReselect: true}},
	}
	app, err := newAppStateFromStore(defaultSettings(), legacy)
	if err != nil {
		t.Fatal(err)
	}
	scenes := app.session.Scenes()
	app.setLayout(layoutGrid)
	app.selectScene(scenes[1].ID)
	if app.layout != layoutPip || len(app.pendingLayoutOrder) != 0 {
		t.Fatalf("second stage should inherit the preset without the active stage's order: %s %v", app.layout, app.pendingLayoutOrder)
	}
	app.setLayout(layoutSplit)
	app.selectScene(scenes[0].ID)
	if app.layout != layoutGrid || app.session.Outputs()[0].Scene != scenes[0].ID || !slices.Equal(app.pendingLayoutOrder, legacy.LayoutOrder) {
		t.Fatalf("first stage did not recover its preset or output: %s %+v", app.layout, app.session.Outputs())
	}
	path := filepath.Join(t.TempDir(), "session.json")
	if err := saveSessionStore(path, app.captureSessionStore()); err != nil {
		t.Fatal(err)
	}
	snap, note := loadSessionStore(path)
	if note != "" || snap.Scenes[0].Layout != "grid" || snap.Scenes[1].Layout != "split" {
		t.Fatalf("stage presets did not round trip: %+v (%s)", snap.Scenes, note)
	}
	app.removeScene(scenes[0].ID)
	if len(app.session.Scenes()) != 1 || app.layout != layoutSplit || app.session.Outputs()[0].Scene != scenes[1].ID {
		t.Fatalf("removing active stage did not move layout and output: %s %+v", app.layout, app.session.Outputs())
	}
}

func TestLegacyGlobalLayoutOrderBelongsOnlyToActiveStage(t *testing.T) {
	snap := storedSession{
		ActiveScene: "second", Layout: "pip", LayoutOrder: []string{"source-b"},
		Scenes:  []storedScene{{ID: "first"}, {ID: "second"}},
		Sources: []storedSource{{ID: "source-a", NeedsReselect: true}, {ID: "source-b", NeedsReselect: true}},
	}
	app, err := newAppStateFromStore(defaultSettings(), snap)
	if err != nil {
		t.Fatal(err)
	}
	scenes := app.session.Scenes()
	a, b := app.itemByPersistentID("source-a"), app.itemByPersistentID("source-b")
	app.selectScene(scenes[0].ID)
	if app.isStageMember(b) {
		t.Fatal("legacy global order leaked active-stage membership into another stage")
	}
	app.selectScene(scenes[1].ID)
	if !app.isStageMember(b) || app.isStageMember(a) {
		t.Fatalf("active-stage migration membership: b=%v a=%v", app.isStageMember(b), app.isStageMember(a))
	}
}

func TestPersistentStageIDsSurviveDeletingMiddleStageAndRestore(t *testing.T) {
	app, first, _ := newStoreFixture(t)
	prepareStageMembershipFixture(t, app, first)
	source := app.items[0]
	source.persistentID = "source-a"
	app.addScene()
	middle := app.scene
	app.addScene()
	last := app.scene
	if middle == first || last == middle {
		t.Fatal("could not create and select the middle and last stages")
	}
	app.linkStageMember(source)
	lastPersistent := app.persistentSceneID(last)
	app.pendingStageEdits = []storedStageEdits{{
		Scene: lastPersistent, Order: []string{source.persistentID}, Locked: []string{source.persistentID},
	}}
	app.removeScene(middle)
	firstSnap := app.captureSessionStore()
	if len(firstSnap.Scenes) != 2 || firstSnap.ActiveScene != lastPersistent {
		t.Fatalf("snapshot stage IDs = %+v, active=%q, want two stages and active=%q", firstSnap.Scenes, firstSnap.ActiveScene, lastPersistent)
	}
	snapshot := firstSnap
	for reopen := 1; reopen <= 2; reopen++ {
		restored, err := newAppStateFromStoreDeferred(defaultSettings(), snapshot)
		if err != nil {
			t.Fatal(err)
		}
		snapshot = restored.captureSessionStore()
		if snapshot.ActiveScene != lastPersistent || snapshot.Scenes[1].ID != lastPersistent ||
			!slices.Equal(snapshot.Scenes[1].Members, []string{source.persistentID}) ||
			!slices.Equal(snapshot.Scenes[1].Video, []string{source.persistentID}) ||
			len(snapshot.Scenes[1].Audio) != 1 || snapshot.Scenes[1].Audio[0].Source != source.persistentID {
			t.Fatalf("reopen %d changed stage identity or routes: %+v active=%q", reopen, snapshot.Scenes, snapshot.ActiveScene)
		}
		if len(snapshot.StageEdits) != 1 || snapshot.StageEdits[0].Scene != lastPersistent ||
			!slices.Equal(snapshot.StageEdits[0].Order, []string{source.persistentID}) ||
			!slices.Equal(snapshot.StageEdits[0].Locked, []string{source.persistentID}) {
			t.Fatalf("reopen %d changed pending placement: %+v", reopen, snapshot.StageEdits)
		}
	}
}

func TestMissingStageIDDoesNotTakeLaterValidID(t *testing.T) {
	snap := storedSession{
		ActiveScene: "stage-1",
		Scenes:      []storedScene{{ID: ""}, {ID: "stage-1"}},
	}
	app, err := newAppStateFromStore(defaultSettings(), snap)
	if err != nil {
		t.Fatal(err)
	}
	stored := app.captureSessionStore()
	if stored.Scenes[0].ID == "stage-1" || stored.Scenes[1].ID != "stage-1" || stored.ActiveScene != "stage-1" {
		t.Fatalf("ID allocation stole a valid later ID: %+v active=%q", stored.Scenes, stored.ActiveScene)
	}
}

func TestSessionStoreCaptureOwnsNestedSlices(t *testing.T) {
	app, _, _ := newStoreFixture(t)
	other, err := app.session.AddScene("Inactive stage")
	if err != nil {
		t.Fatal(err)
	}
	source := app.items[0]
	source.persistentID = "saved-source"
	order := []string{source.persistentID}
	otherID := app.persistentSceneID(other.ID)
	app.sceneLayouts = map[core.SceneID]storedSceneLayout{other.ID: {Layout: "grid", LayoutOrder: order}}
	app.pendingStageEdits = []storedStageEdits{{Scene: otherID, Order: []string{source.persistentID}}}
	app.pendingSyncGroups = []storedSyncGroup{{Tracks: []storedTrackRef{{Source: source.persistentID}}}}

	snapshot := app.captureSessionStore()
	order[0] = "changed"
	app.pendingStageEdits[0].Order[0] = "changed"
	app.pendingSyncGroups[0].Tracks[0].Source = "changed"

	if got := snapshot.Scenes[1].LayoutOrder; !slices.Equal(got, []string{source.persistentID}) {
		t.Fatalf("captured layout changed: %v", got)
	}
	if got := snapshot.StageEdits[0].Order; !slices.Equal(got, []string{source.persistentID}) {
		t.Fatalf("captured stage edits changed: %v", got)
	}
	if got := snapshot.SyncGroups[0].Tracks[0].Source; got != source.persistentID {
		t.Fatalf("captured sync group changed: %q", got)
	}
}

func TestSessionStorePreservesLayoutStageEditsAndSync(t *testing.T) {
	app, sceneID, _ := newStoreFixture(t)
	it := app.items[0]
	it.persistentID = "source-a"
	app.persistentSceneIDs = map[string]core.SceneID{string(sceneID): sceneID}
	app.layout = layoutHero
	app.layoutTaken = []core.SourceID{it.source.ID}
	app.edits = map[core.SceneID]*stageEdits{
		sceneID: {
			boxes:  map[core.SourceID]stageBox{it.source.ID: {X: .1, Y: .2, W: .6, H: .7}},
			order:  []core.SourceID{it.source.ID},
			locked: map[core.SourceID]bool{it.source.ID: true},
		},
	}
	app.sync = newSyncState()
	if _, err := app.session.AddSyncGroup(it.video, it.video, it.audio); err != nil {
		t.Fatalf("add sync group: %v", err)
	}
	if err := app.sync.timeline.SetShift(it.video, 420*time.Millisecond); err != nil {
		t.Fatalf("set video shift: %v", err)
	}
	if err := app.sync.timeline.SetShift(it.audio, -80*time.Millisecond); err != nil {
		t.Fatalf("set audio shift: %v", err)
	}
	snap := app.captureSessionStore()
	if snap.Layout != "hero" || len(snap.LayoutOrder) != 1 || snap.LayoutOrder[0] != "source-a" {
		t.Fatalf("layout snapshot = %+v", snap)
	}
	if len(snap.StageEdits) != 1 || len(snap.StageEdits[0].Boxes) != 1 || snap.StageEdits[0].Boxes[0].Source != "source-a" || len(snap.StageEdits[0].Locked) != 1 {
		t.Fatalf("stage edits = %+v", snap.StageEdits)
	}
	if len(snap.SyncGroups) != 1 || snap.SyncGroups[0].Reference != (storedTrackRef{Source: "source-a", Kind: "video"}) || len(snap.Shifts) != 2 {
		t.Fatalf("sync snapshot = groups %+v shifts %+v", snap.SyncGroups, snap.Shifts)
	}

	session := core.NewSession("restored")
	scene, err := session.AddScene("Opening")
	if err != nil {
		t.Fatal(err)
	}
	source, err := session.AddSource("C:\\media\\camera.mp4")
	if err != nil {
		t.Fatal(err)
	}
	video, err := session.AddTrack(source.ID, core.MediaVideo, "video")
	if err != nil {
		t.Fatal(err)
	}
	audio, err := session.AddTrack(source.ID, core.MediaAudio, "audio")
	if err != nil {
		t.Fatal(err)
	}
	restoredSource, _ := session.Source(source.ID)
	restored := &appState{
		stageState: stageState{
			session: session,
			items:   []*item{{persistentID: "source-a", source: restoredSource, video: video.ID, audio: audio.ID}},
			sync:    newSyncState(),
		},
		settingsState: settingsState{
			pendingStageEdits:  snap.StageEdits,
			pendingSyncGroups:  snap.SyncGroups,
			pendingShifts:      snap.Shifts,
			persistentSceneIDs: map[string]core.SceneID{string(sceneID): scene.ID},
		},
	}
	restored.restorePersistentMetadata(restored.persistentSceneIDs)
	if restored.layout != layoutFocus {
		t.Fatalf("zero-value layout changed unexpectedly: %v", restored.layout)
	}
	group, ok := restored.existingGroup()
	if !ok || len(group.Tracks) != 2 || group.Reference != video.ID {
		t.Fatalf("restored group = %+v, %v", group, ok)
	}
	if shift, ok := restored.sync.timeline.Shift(video.ID); !ok || shift.Offset != 420*time.Millisecond {
		t.Fatalf("video shift = %+v, %v", shift, ok)
	}
	edit := restored.edits[scene.ID]
	if edit == nil || edit.boxes[source.ID].X != .1 || !edit.locked[source.ID] || len(edit.order) != 1 || edit.order[0] != source.ID {
		t.Fatalf("restored stage edit = %+v", edit)
	}
}
