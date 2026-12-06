package main

import (
	"slices"

	"github.com/xswt442-cmd/muxshift/core"
)

func (a *appState) setPendingVideo(scene core.SceneID, source string, index int) {
	if a.pendingBindings == nil {
		a.pendingBindings = make(map[core.SceneID]map[string]pendingSceneBinding)
	}
	bySource := a.pendingBindings[scene]
	if bySource == nil {
		bySource = make(map[string]pendingSceneBinding)
		a.pendingBindings[scene] = bySource
	}
	binding := bySource[source]
	binding.video = true
	binding.videoIndex = index
	bySource[source] = binding
}

func (a *appState) setPendingAudio(scene core.SceneID, source string, audio storedAudio, index int) {
	if a.pendingBindings == nil {
		a.pendingBindings = make(map[core.SceneID]map[string]pendingSceneBinding)
	}
	bySource := a.pendingBindings[scene]
	if bySource == nil {
		bySource = make(map[string]pendingSceneBinding)
		a.pendingBindings[scene] = bySource
	}
	binding := bySource[source]
	binding.audio = &audio
	binding.audioIndex = index
	bySource[source] = binding
}

func (a *appState) clearPendingSceneAudio(scene core.SceneID) {
	for source, binding := range a.pendingBindings[scene] {
		binding.audio = nil
		if !binding.video {
			delete(a.pendingBindings[scene], source)
		} else {
			a.pendingBindings[scene][source] = binding
		}
	}
}

func (a *appState) forgetPendingSource(source string) {
	if source == "" {
		return
	}
	for _, bindings := range a.pendingBindings {
		delete(bindings, source)
	}
	a.pendingLayoutOrder = removeString(a.pendingLayoutOrder, source)
	for id, layout := range a.sceneLayouts {
		layout.LayoutOrder = removeString(slices.Clone(layout.LayoutOrder), source)
		a.sceneLayouts[id] = layout
	}
	a.forgetPendingSourceEdits("", source)
	groups := a.pendingSyncGroups[:0]
	for _, group := range a.pendingSyncGroups {
		group.Tracks = slices.DeleteFunc(group.Tracks, func(track storedTrackRef) bool {
			return track.Source == source
		})
		if len(group.Tracks) == 0 {
			continue
		}
		if group.Reference.Source == source {
			group.Reference = group.Tracks[0]
		}
		groups = append(groups, group)
	}
	a.pendingSyncGroups = groups
	shifts := a.pendingShifts[:0]
	for _, shift := range a.pendingShifts {
		if shift.Track.Source != source {
			shifts = append(shifts, shift)
		}
	}
	a.pendingShifts = shifts
}

func (a *appState) forgetPendingSourceEdits(scene core.SceneID, source string) {
	for i := range a.pendingStageEdits {
		edit := &a.pendingStageEdits[i]
		if scene != "" && a.persistentSceneIDs[edit.Scene] != scene {
			continue
		}
		edit.Boxes = slices.DeleteFunc(edit.Boxes, func(box storedBox) bool { return box.Source == source })
		edit.Order = removeString(edit.Order, source)
		edit.Locked = removeString(edit.Locked, source)
	}
	a.pendingStageEdits = slices.DeleteFunc(a.pendingStageEdits, func(edit storedStageEdits) bool {
		return len(edit.Boxes)+len(edit.Order)+len(edit.Locked) == 0
	})
}

// mergePendingStageOrder refills the visible source slots in their new order.
// Offline sources keep their slots and recover into the same order the user saved.
func (a *appState) mergePendingStageOrder(scene core.SceneID, visible []core.SourceID) {
	for i := range a.pendingStageEdits {
		edit := &a.pendingStageEdits[i]
		if a.persistentSceneIDs[edit.Scene] != scene || len(edit.Order) == 0 {
			continue
		}
		moved := make([]string, 0, len(visible))
		slots := make(map[string]bool, len(visible))
		for _, id := range visible {
			if it := a.itemOf(id); it != nil {
				persistent := a.stageSourceID(it)
				moved = append(moved, persistent)
				slots[persistent] = true
			}
		}
		next := 0
		for slot, source := range edit.Order {
			if slots[source] {
				edit.Order[slot] = moved[next]
				next++
				delete(slots, source)
			}
		}
		edit.Order = append(edit.Order, moved[next:]...)
	}
}

func (a *appState) forgetPendingStageEdits(scene core.SceneID) {
	persistent := ""
	for id, current := range a.persistentSceneIDs {
		if current == scene {
			persistent = id
			break
		}
	}
	kept := a.pendingStageEdits[:0]
	for _, edit := range a.pendingStageEdits {
		if edit.Scene != persistent {
			kept = append(kept, edit)
		}
	}
	a.pendingStageEdits = kept
}

func removeString(values []string, value string) []string {
	for i, current := range values {
		if current == value {
			return append(values[:i], values[i+1:]...)
		}
	}
	return values
}
