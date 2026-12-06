package main

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/xswt442-cmd/muxshift/core"
)

// apply maps the current scene onto the players: the video tracks in the scene
// are drawn, everything else is hidden, and each source's player takes the
// level the scene gives its audio track, muted when it is not in the scene.
// addScene creates a scene and switches to it. A new scene starts empty: its
// purpose is to hold a different arrangement of the same sources.
func (a *appState) addScene() {
	// An empty name keeps the friendly "Scene N" label; only a name the person
	// typed is stored, so a default scene is never displayed as "scene 2".
	scene, err := a.session.AddScene("")
	if err != nil {
		a.lastErr = safeOpenError(err)
		a.invalidate()
		return
	}
	a.persistentSceneID(scene.ID)
	a.materializeStageMembers(a.scene)
	a.sceneMembers[scene.ID] = make(map[string]bool)
	a.selectScene(scene.ID)
}

func (a *appState) apply() {
	a.pruneStageEdits()
	scene, err := a.session.Scene(a.scene)
	if err != nil {
		a.lastErr = safeOpenError(err)
		return
	}
	shown := make(map[core.TrackID]bool, len(scene.Video))
	for _, track := range scene.Video {
		shown[track] = true
	}
	levels := make(map[core.TrackID]core.AudioLevel, len(scene.Audio))
	for _, level := range scene.Audio {
		levels[level.Track] = level
	}
	a.dropSoloIfGone()
	for _, it := range a.items {
		if it.player == nil {
			it.shown = false
			continue
		}
		it.shown = shown[it.video]
		player := it.outputPlayer()
		if player != it.player {
			it.player.SetMuted(true)
		}
		level, ok := levels[it.audio]
		if !ok {
			player.SetMuted(true)
			continue
		}
		// A source whose place on the shared timeline is unknown makes no claim
		// about which moment of the match it is playing, so its sound stays off
		// until someone who can see both pictures says it is safe; the mixer
		// overlay adds mute, master mute and solo on top of that.
		muted := level.Muted || it.muted || a.masterMute || (a.solo != "" && it.source.ID != a.solo)
		if !muted && a.protectedSilence(it) {
			muted = true
		}
		player.SetMuted(muted)
		if !muted {
			player.SetVolume(a.volumeFor(level.Volume))
		}
	}
}

func (it *item) outputPlayer() desktopPlayer {
	if it.handover != nil && it.previous != nil {
		return it.previous
	}
	return it.player
}

// sceneConsumesItem reports whether the selected scene actually uses this
// source for picture or sound. Membership alone is intentionally insufficient:
// it records where a source may be used, not whether it should run now.
func (a *appState) sceneConsumesItem(sceneID core.SceneID, it *item) bool {
	if it == nil {
		return false
	}
	if it.source.ID == "" {
		binding := a.pendingBindings[sceneID][it.persistentID]
		return binding.video || binding.audio != nil
	}
	scene, err := a.session.Scene(sceneID)
	if err != nil {
		return false
	}
	for _, track := range scene.Video {
		if track == it.video && it.video != "" {
			return true
		}
	}
	for _, level := range scene.Audio {
		if level.Track == it.audio && it.audio != "" {
			return true
		}
	}
	return false
}

// reconcileScenePlayers runs after a stage change. Player close waits for
// frames and therefore must not run in the frame callback that selected the
// stage. Completion is checked against both the scene and its generation so a
// rapid switch cannot restore a player for an older stage.
func (a *appState) reconcileScenePlayers(sceneID core.SceneID, generation uint64) {
	if a.window == nil || a.closed || a.scene != sceneID || a.stageGeneration != generation {
		return
	}
	needsRestore := false
	for _, it := range a.items {
		needed := a.sceneConsumesItem(sceneID, it)
		if !needed {
			if it.player != nil && !it.lifecyclePending {
				output := it.outputPlayer()
				it.resumePaused = output.Ready() && !output.Buffering() && !output.Playing()
				it.resumePositionOK = it.replay == nil && !isNetworkAddress(it.uri)
				if it.resumePositionOK {
					it.resumePosition = output.Position()
				}
				it.lifecyclePending = true
				a.retireItemOnMain(it, func() {
					it.lifecyclePending = false
					if a.sceneConsumesItem(a.scene, it) {
						a.reconcileScenePlayers(a.scene, a.stageGeneration)
					}
				})
			}
			continue
		}
		if it.player != nil || it.lifecyclePending || it.restoring || it.openErr != nil || strings.TrimSpace(it.uri) == "" {
			continue
		}
		if it.source.ID == "" {
			needsRestore = true
			continue
		}
		go func(source *item) {
			a.mainDo(func() {
				if a.closed || a.scene != sceneID || a.stageGeneration != generation || !a.sceneConsumesItem(sceneID, source) || source.player != nil || source.lifecyclePending {
					return
				}
				player, err := a.openImportedPlayer(source.uri)
				if err == nil && player == nil {
					err = errors.New("player open returned no player")
				}
				if err != nil {
					source.openErr = safeOpenError(err)
					a.lastErr = source.openErr
					a.replaceFailedStartupPicture(source)
					a.saveSession()
					a.invalidate()
					return
				}
				source.player = player
				source.openErr = nil
				source.generation++
				if source.resumePositionOK {
					source.player.Seek(source.resumePosition)
				}
				if source.resumePaused {
					source.player.Pause()
				}
				source.resumePositionOK = false
				a.closePendingWhenReady()
				a.apply()
				a.wakeNetworkPlayer(source.uri, rawPlayer(source.player), a.generationIs(source, source.generation))
				go a.watchFirstOpen(source, source.generation, true)
				a.invalidate()
			})
		}(it)
	}
	if needsRestore {
		a.startStoredSourceRestores()
	}
}

// showVideo puts a source's picture on the stage, or takes it off again when it
// is already there. The scene keeps every shown track in the order it was added,
// which is the order the layout places the pictures in; the audio levels are
// untouched either way.
func (a *appState) showVideo(index int) error {
	reference := a.syncReference()
	defer a.invalidateChangedAlignmentReference(reference)
	it, err := a.at(index)
	if err != nil {
		return err
	}
	scene, err := a.session.Scene(a.scene)
	if err != nil {
		return err
	}
	if it.source.ID == "" && (it.canRestoreOnDemand() || a.pendingBindings[scene.ID][it.persistentID].video) {
		id := a.stageSourceID(it)
		bindings := a.pendingBindings[scene.ID]
		if bindings[id].video {
			a.removePendingStageRoutes(scene, it, true, false)
		} else {
			a.setPendingVideo(scene.ID, id, expandedPendingIndex(len(scene.Video), bindings, pendingVideoSlot))
			it.openErr = nil
			a.startStoredSourceRestores()
		}
		a.invalidate()
		return nil
	}
	if it.video == "" {
		return fmt.Errorf("source %d has no video track", index+1)
	}
	tracks := make([]core.TrackID, 0, len(scene.Video)+1)
	showing := false
	for _, track := range scene.Video {
		if track == it.video {
			showing = true
			continue
		}
		tracks = append(tracks, track)
	}
	if !showing {
		if err := a.ensurePlayer(it); err != nil {
			return err
		}
		tracks = append(tracks, it.video)
	}
	if _, err := a.session.SetSceneVideo(a.scene, tracks...); err != nil {
		return err
	}
	if it.startupPictureScene == a.scene {
		it.startupPictureScene = ""
	}
	if showing {
		a.removePendingStageRoutes(scene, it, true, false)
	}
	a.apply()
	if !showing {
		a.wakeShown(it)
	}
	return nil
}

// hearAudio makes the scene play one source's audio at the given level and mute
// every other source, so what is heard is unambiguous.
func (a *appState) hearAudio(index int, volume float64) error {
	it, err := a.at(index)
	if err != nil {
		return err
	}
	deferred := it.canRestoreOnDemand()
	if it.audio == "" && !deferred {
		return fmt.Errorf("source %d has no audio track", index+1)
	}
	if deferred {
		if math.IsNaN(volume) || volume < 0 || volume > 1 {
			return fmt.Errorf("source %d: %w: the volume must be between 0 and 1", index+1, core.ErrInvalid)
		}
	} else {
		if err := a.ensurePlayer(it); err != nil {
			return err
		}
	}
	scene, err := a.session.Scene(a.scene)
	if err != nil {
		return err
	}
	for _, level := range scene.Audio {
		if level.Track == it.audio {
			continue
		}
		if _, err := a.session.RemoveSceneAudio(a.scene, level.Track); err != nil {
			return err
		}
	}
	if deferred {
		a.clearPendingSceneAudio(a.scene)
		id := a.stageSourceID(it)
		a.setPendingAudio(a.scene, id, storedAudio{Source: id, Volume: volume}, 0)
		it.openErr = nil
		a.startStoredSourceRestores()
	} else {
		if _, err := a.session.SetSceneAudio(a.scene, it.audio, volume, false); err != nil {
			return err
		}
		a.clearPendingSceneAudio(a.scene)
	}
	// The scene holds the level now; the source's own copy has to agree, or the
	// inspector shows one number while the output plays another, and the
	// remembered preference would save the stale one.
	it.volume = volume
	a.apply()
	return nil
}

// setVolume changes the level of one source's audio track inside the scene.
func (a *appState) setVolume(index int, volume float64) error {
	it, err := a.at(index)
	if err != nil {
		return err
	}
	if it.audio == "" {
		return fmt.Errorf("source %d has no audio track", index+1)
	}
	if volume < 0 || volume > 1 {
		return fmt.Errorf("volume %.2f is outside 0..1", volume)
	}
	// Changing a level is not routing. A source outside the scene has no level
	// to change, and writing one would put its sound on the output as a side
	// effect of touching a slider, so refuse and point at Hear instead.
	level, routed := a.sceneLevel(it)
	if !routed {
		return fmt.Errorf("source %d is not in the scene, so it has no level to change; use Hear to route it first", index+1)
	}
	// The level that reaches the scene keeps whatever mute the scene already
	// carries: changing a volume must not turn a muted track back on, which is
	// what passing a fresh `false` here would do.
	if _, err := a.session.SetSceneAudio(a.scene, it.audio, volume, level.Muted); err != nil {
		return err
	}
	// The scene now holds the number the controls must show; keeping the item's
	// copy in step is what makes a slider and its label agree on the next frame.
	it.volume = volume
	a.apply()
	a.noteSourcePreference(it)
	return nil
}

// sceneLevel reports the level the scene holds for a source's audio track.
func (a *appState) sceneLevel(it *item) (core.AudioLevel, bool) {
	scene, err := a.session.Scene(a.scene)
	if err != nil {
		return core.AudioLevel{}, false
	}
	for _, level := range scene.Audio {
		if level.Track == it.audio {
			return level, true
		}
	}
	return core.AudioLevel{}, false
}

// hearBoth makes the scene play two sources' audio together, each at its own
// level, which is what independent volume control means here.
func (a *appState) hearBoth(first, second int, firstVolume, secondVolume float64) error {
	a1, err := a.at(first)
	if err != nil {
		return err
	}
	a2, err := a.at(second)
	if err != nil {
		return err
	}
	if a1.audio == "" || a2.audio == "" {
		return fmt.Errorf("source %d or %d has no audio track", first+1, second+1)
	}
	scene, err := a.session.Scene(a.scene)
	if err != nil {
		return err
	}
	for _, level := range scene.Audio {
		if level.Track == a1.audio || level.Track == a2.audio {
			continue
		}
		if _, err := a.session.RemoveSceneAudio(a.scene, level.Track); err != nil {
			return err
		}
	}
	if _, err := a.session.SetSceneAudio(a.scene, a1.audio, firstVolume, false); err != nil {
		return err
	}
	if _, err := a.session.SetSceneAudio(a.scene, a2.audio, secondVolume, false); err != nil {
		return err
	}
	a.apply()
	return nil
}

// remove deletes a source from the session and closes its player. The session
// drops its tracks and every scene reference; the player is closed only after
// the window stopped drawing it.
func (a *appState) remove(index int) error {
	it, err := a.at(index)
	if err != nil {
		return err
	}
	it.closeMediaMenu()
	scenes := a.session.Scenes()
	if it.source.ID != "" {
		if err := a.session.RemoveSource(it.source.ID); err != nil {
			return err
		}
	}
	for _, scene := range scenes {
		a.removePendingStageRoutes(scene, it, true, true)
	}
	if a.retryTargetID != "" && a.retryTargetID == it.persistentID {
		a.importToken++
		a.clearUnavailableRetry()
	}
	if a.probeRunning {
		a.invalidateAlignmentRow()
	}
	a.forgetPendingSource(it.persistentID)
	a.layoutTaken = removeTrackID(a.layoutTaken, it.source.ID)
	delete(a.audible, it.audio)
	if a.sync != nil {
		delete(a.sync.origins, it.video)
		delete(a.sync.origins, it.audio)
		if a.sync.timeline != nil {
			a.sync.timeline.Forget(it.video)
			a.sync.timeline.Forget(it.audio)
		}
		a.keepValidActiveSyncGroup()
	}
	for _, members := range a.sceneMembers {
		delete(members, it.persistentID)
	}
	if !it.lifecyclePending {
		a.closeOnMain(it)
	}
	a.items = append(a.items[:index], a.items[index+1:]...)
	a.reconcileStageSelection()
	a.apply()
	return nil
}

// at is the item at a zero-based index.
func (a *appState) at(index int) (*item, error) {
	if index < 0 || index >= len(a.items) {
		return nil, fmt.Errorf("source %d: %w", index+1, core.ErrNotFound)
	}
	return a.items[index], nil
}

// sceneLabel describes the scene by source number, which is what the cards and
// the web page both show: "picture 2 · sound 1 at 1.00 · 3 at 0.50".
func (a *appState) sceneLabel() string {
	scene, err := a.session.Scene(a.scene)
	if err != nil {
		return "scene: " + err.Error()
	}
	picture := "none"
	for i, it := range a.items {
		if it.video != "" && containsTrack(scene.Video, it.video) {
			picture = itoa(i + 1)
			break
		}
	}
	audio := make([]string, 0, len(scene.Audio))
	for _, level := range scene.Audio {
		if i := itemIndex(a.items, level.Track); i >= 0 {
			audio = append(audio, fmt.Sprintf("%d at %.2f", i+1, level.Volume))
		}
	}
	if len(audio) == 0 {
		base := "picture " + picture + " · silent"
		if name := strings.TrimSpace(scene.Name); name != "" {
			return name + " · " + base
		}
		return base
	}
	base := "picture " + picture + " · sound " + strings.Join(audio, " + ")
	if name := strings.TrimSpace(scene.Name); name != "" {
		return name + " · " + base
	}
	return base
}

// itemIndex finds the card that owns a track, so the window can name sources by
// the number it prints instead of by the file behind them.
func itemIndex(items []*item, track core.TrackID) int {
	for i, it := range items {
		if it.video == track || it.audio == track {
			return i
		}
	}
	return -1
}

// containsTrack reports whether the track is in the list.
func containsTrack(tracks []core.TrackID, want core.TrackID) bool {
	for _, track := range tracks {
		if track == want {
			return true
		}
	}
	return false
}

// trackURI is the address of the source that owns an audio track.
func trackURI(items []*item, track core.TrackID) string {
	for _, it := range items {
		if it.audio == track {
			return it.uri
		}
	}
	return ""
}

// shortURI is the last path element, with the directory before it when that
// element is a playlist, so a status line stays readable and still tells two
// index.m3u8 addresses apart.
// shortURI names a source the way a person does: the file, with the directory
// that makes it unique when several sources share a file name. Windows paths
// use backslashes, so they are folded onto the same separator first.
func shortURI(uri string) string {
	if uri == "" {
		return "none"
	}
	uri = stripSecrets(uri)
	trimmed := strings.TrimSuffix(strings.ReplaceAll(uri, "\\", "/"), "/")
	parts := strings.Split(trimmed, "/")
	last := parts[len(parts)-1]
	if strings.HasPrefix(last, "index.") && len(parts) >= 2 {
		return parts[len(parts)-2] + "/" + last
	}
	return last
}

// sourceDisplayName is what the window calls a source: the person's own name
// when they set one, otherwise the short address. Keep shortURI as the fallback
// so a source without a name reads exactly as it always did.
func sourceDisplayName(it *item) string {
	if it == nil {
		return "none"
	}
	if name := strings.TrimSpace(it.source.Name); name != "" {
		return name
	}
	if name := strings.TrimSpace(it.persistedName); name != "" {
		return name
	}
	return shortURI(it.uri)
}

// sceneDisplayName is what the window calls a scene: the person's own name when
// they set one, otherwise the generated "Scene N" label.
func (a *appState) sceneDisplayName(sc core.Scene, index int) string {
	if name := strings.TrimSpace(sc.Name); name != "" {
		return name
	}
	return fmt.Sprintf(a.tr("Scene %d", "场景 %d"), index+1)
}
