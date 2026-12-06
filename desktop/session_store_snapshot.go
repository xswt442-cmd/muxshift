package main

import (
	"fmt"
	"slices"
	"sort"

	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/desktop/internal/sessionstore"
)

// captureSessionStore reads the live session into a snapshot. Track ids are
// translated back to the source that owns them, because a track id means
// nothing after a restart while a source id does.
func (a *appState) captureSessionStore() storedSession {
	return a.sessionStoreSnapshot(true)
}

func (a *appState) sessionStoreSnapshot(includePendingMetadata bool) storedSession {
	activeLayout := a.captureSceneLayout()
	activeID := a.persistentSceneID(a.scene)
	snap := storedSession{ActiveScene: activeID, Layout: activeLayout.Layout, LayoutOrder: slices.Clone(activeLayout.LayoutOrder)}
	owner := make(map[core.TrackID]string, len(a.items)*2)
	trackRefs := make(map[core.TrackID]storedTrackRef, len(a.items)*2)
	for _, it := range a.items {
		if it.persistentID == "" {
			it.persistentID = a.nextPersistentSourceID()
		}
		if it.source.ID == "" {
			continue
		}
		if it.video != "" {
			owner[it.video] = it.persistentID
			trackRefs[it.video] = storedTrackRef{Source: it.persistentID, Kind: "video"}
		}
		if it.audio != "" {
			owner[it.audio] = it.persistentID
			trackRefs[it.audio] = storedTrackRef{Source: it.persistentID, Kind: "audio"}
		}
	}
	for _, it := range a.items {
		uri, needsReselect := persistentURI(it.uri)
		master, _ := persistentURI(it.playlistMaster)
		name := it.source.Name
		if name == "" {
			name = it.persistedName
		}
		snap.Sources = append(snap.Sources, storedSource{
			ID:             it.persistentID,
			URI:            uri,
			Name:           name,
			Volume:         it.volume,
			Muted:          it.muted,
			Shown:          it.shown,
			NeedsReselect:  needsReselect,
			StageOnly:      it.stageOnly,
			PlaylistMaster: master,
		})
	}
	scenes := a.session.Scenes()
	sceneIDs := make(map[core.SceneID]string, len(scenes))
	for _, scene := range scenes {
		layout := a.sceneLayouts[scene.ID]
		if scene.ID == a.scene {
			layout = activeLayout
		}
		if layout.Layout == "" {
			layout.Layout = layoutFocus.String()
		}
		id := a.persistentSceneID(scene.ID)
		sceneIDs[scene.ID] = id
		stored := storedScene{
			ID:          id,
			Name:        scene.Name,
			SceneLayout: sessionstore.CloneSceneLayout(layout),
			Members:     []string{},
		}
		members := a.sceneMembers[scene.ID]
		for _, it := range a.items {
			if members == nil || members[it.persistentID] {
				stored.Members = append(stored.Members, it.persistentID)
			}
		}
		videoSources := make(map[string]bool, len(scene.Video))
		audioSources := make(map[string]bool, len(scene.Audio))
		for _, track := range scene.Video {
			if source := owner[track]; source != "" {
				stored.Video = append(stored.Video, source)
				videoSources[source] = true
			}
		}
		for _, level := range scene.Audio {
			source := owner[level.Track]
			if source == "" {
				continue
			}
			stored.Audio = append(stored.Audio, storedAudio{
				Source: source,
				Volume: level.Volume,
				Muted:  level.Muted,
			})
			audioSources[source] = true
		}
		pendingVideo := make([]struct {
			source string
			index  int
		}, 0)
		for source, binding := range a.pendingBindings[scene.ID] {
			if binding.video && !videoSources[source] {
				pendingVideo = append(pendingVideo, struct {
					source string
					index  int
				}{source: source, index: binding.videoIndex})
			}
		}
		sort.Slice(pendingVideo, func(i, j int) bool {
			if pendingVideo[i].index == pendingVideo[j].index {
				return pendingVideo[i].source < pendingVideo[j].source
			}
			return pendingVideo[i].index < pendingVideo[j].index
		})
		for _, pending := range pendingVideo {
			insertAt := min(max(pending.index, 0), len(stored.Video))
			stored.Video = append(stored.Video, "")
			copy(stored.Video[insertAt+1:], stored.Video[insertAt:])
			stored.Video[insertAt] = pending.source
		}
		pendingAudio := make([]struct {
			audio storedAudio
			index int
		}, 0)
		for source, binding := range a.pendingBindings[scene.ID] {
			if binding.audio != nil && !audioSources[source] {
				pendingAudio = append(pendingAudio, struct {
					audio storedAudio
					index int
				}{audio: *binding.audio, index: binding.audioIndex})
			}
		}
		sort.Slice(pendingAudio, func(i, j int) bool {
			if pendingAudio[i].index == pendingAudio[j].index {
				return pendingAudio[i].audio.Source < pendingAudio[j].audio.Source
			}
			return pendingAudio[i].index < pendingAudio[j].index
		})
		for _, pending := range pendingAudio {
			insertAt := min(max(pending.index, 0), len(stored.Audio))
			stored.Audio = append(stored.Audio, storedAudio{})
			copy(stored.Audio[insertAt+1:], stored.Audio[insertAt:])
			stored.Audio[insertAt] = pending.audio
		}
		for _, source := range stored.Video {
			stored.Members = appendUniqueString(stored.Members, source)
		}
		for _, level := range stored.Audio {
			stored.Members = appendUniqueString(stored.Members, level.Source)
		}
		snap.Scenes = append(snap.Scenes, stored)
	}
	for sceneID, edits := range a.edits {
		if edits == nil || len(edits.boxes)+len(edits.order)+len(edits.locked) == 0 {
			continue
		}
		stored := storedStageEdits{Scene: sceneIDs[sceneID]}
		if stored.Scene == "" {
			continue
		}
		boxSources := make([]string, 0, len(edits.boxes))
		for id := range edits.boxes {
			if it := a.itemOf(id); it != nil && it.persistentID != "" {
				boxSources = append(boxSources, it.persistentID)
			}
		}
		sort.Strings(boxSources)
		for _, id := range boxSources {
			it := a.itemByPersistentID(id)
			stored.Boxes = append(stored.Boxes, storedBox{
				Source: id,
				Box:    sessionstore.Rect(edits.boxes[it.source.ID]),
			})
		}
		for _, id := range edits.order {
			if it := a.itemOf(id); it != nil && it.persistentID != "" {
				stored.Order = append(stored.Order, it.persistentID)
			}
		}
		for id, locked := range edits.locked {
			if locked {
				if it := a.itemOf(id); it != nil && it.persistentID != "" {
					stored.Locked = append(stored.Locked, it.persistentID)
				}
			}
		}
		sort.Strings(stored.Locked)
		snap.StageEdits = append(snap.StageEdits, stored)
	}
	if includePendingMetadata {
		snap.StageEdits = sessionstore.MergeStageEdits(snap.StageEdits, a.pendingStageEdits)
	}
	for _, group := range a.session.SyncGroups() {
		stored := storedSyncGroup{Reference: trackRefs[group.Reference]}
		if stored.Reference.Source == "" {
			continue
		}
		for _, track := range group.Tracks {
			if ref := trackRefs[track]; ref.Source != "" {
				stored.Tracks = append(stored.Tracks, ref)
			}
		}
		snap.SyncGroups = append(snap.SyncGroups, stored)
	}
	if includePendingMetadata {
		for _, pending := range a.pendingSyncGroups {
			pending.Tracks = slices.Clone(pending.Tracks)
			snap.SyncGroups = append(snap.SyncGroups, pending)
		}
	}
	if a.sync != nil && a.sync.timeline != nil {
		for _, shift := range a.sync.timeline.Shifts() {
			if ref := trackRefs[shift.Track]; ref.Source != "" {
				snap.Shifts = append(snap.Shifts, storedShift{Track: ref, Offset: int64(shift.Offset)})
			}
		}
	}
	if includePendingMetadata {
		snap.Shifts = append(snap.Shifts, a.pendingShifts...)
	}
	return snap
}

func (a *appState) persistentSceneID(id core.SceneID) string {
	if id == "" {
		return ""
	}
	if stored := a.scenePersistentIDs[id]; stored != "" {
		return stored
	}
	if a.scenePersistentIDs == nil {
		a.scenePersistentIDs = make(map[core.SceneID]string)
	}
	for stored, runtime := range a.persistentSceneIDs {
		if runtime == id && stored != "" {
			a.scenePersistentIDs[id] = stored
			return stored
		}
	}
	if a.persistentSceneIDs == nil {
		a.persistentSceneIDs = make(map[string]core.SceneID)
	}
	for n := 1; ; n++ {
		candidate := fmt.Sprintf("stage-%d", n)
		if a.persistentSceneIDs[candidate] == "" {
			a.scenePersistentIDs[id] = candidate
			a.persistentSceneIDs[candidate] = id
			return candidate
		}
	}
}

func (a *appState) captureSceneLayout() storedSceneLayout {
	layout := storedSceneLayout{Layout: a.layout.String()}
	for _, id := range a.pendingLayoutOrder {
		if a.itemByPersistentID(id) != nil && !containsString(layout.LayoutOrder, id) {
			layout.LayoutOrder = append(layout.LayoutOrder, id)
		}
	}
	for _, id := range a.layoutTaken {
		if it := a.itemOf(id); it != nil {
			if it.persistentID == "" {
				it.persistentID = a.nextPersistentSourceID()
			}
			if !containsString(layout.LayoutOrder, it.persistentID) {
				layout.LayoutOrder = append(layout.LayoutOrder, it.persistentID)
			}
		}
	}
	return layout
}

func (a *appState) activateSceneLayout(id core.SceneID) {
	if a.sceneLayouts == nil {
		a.sceneLayouts = make(map[core.SceneID]storedSceneLayout)
	}
	if a.scene != "" && a.scene != id {
		a.sceneLayouts[a.scene] = a.captureSceneLayout()
	}
	a.scene = id
	layout := a.sceneLayouts[id]
	a.layout = parseLayout(layout.Layout)
	a.pendingLayoutOrder = append([]string(nil), layout.LayoutOrder...)
	a.layoutTaken = nil
	for _, saved := range layout.LayoutOrder {
		if it := a.itemByPersistentID(saved); it != nil && it.source.ID != "" {
			a.layoutTaken = append(a.layoutTaken, it.source.ID)
		}
	}
}

func containsString(values []string, value string) bool {
	for _, current := range values {
		if current == value {
			return true
		}
	}
	return false
}

func appendUniqueString(values []string, value string) []string {
	if value != "" && !containsString(values, value) {
		return append(values, value)
	}
	return values
}

func (a *appState) itemByPersistentID(id string) *item {
	for _, it := range a.items {
		if it.persistentID == id {
			return it
		}
	}
	return nil
}
