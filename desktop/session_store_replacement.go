package main

import (
	"fmt"
	"slices"
	"sort"

	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/desktop/internal/sessionstore"
)

func (a *appState) preserveSourceBeforeReplacement(it *item) {
	if it == nil || it.source.ID == "" || it.persistentID == "" {
		return
	}
	oldSource, oldVideo, oldAudio := it.source.ID, it.video, it.audio
	for _, scene := range a.session.Scenes() {
		binding := a.pendingBindings[scene.ID][it.persistentID]
		for index, track := range scene.Video {
			if track == oldVideo && !binding.video {
				binding.video = true
				binding.videoIndex = expandedPendingIndex(index, a.pendingBindings[scene.ID], pendingVideoSlot)
				break
			}
		}
		for index, level := range scene.Audio {
			if level.Track == oldAudio && binding.audio == nil {
				copy := storedAudio{Source: it.persistentID, Volume: level.Volume, Muted: level.Muted}
				binding.audio = &copy
				binding.audioIndex = expandedPendingIndex(index, a.pendingBindings[scene.ID], pendingAudioSlot)
				break
			}
		}
		if binding.video || binding.audio != nil {
			if a.pendingBindings == nil {
				a.pendingBindings = make(map[core.SceneID]map[string]pendingSceneBinding)
			}
			if a.pendingBindings[scene.ID] == nil {
				a.pendingBindings[scene.ID] = make(map[string]pendingSceneBinding)
			}
			a.pendingBindings[scene.ID][it.persistentID] = binding
		}
	}

	snap := a.sessionStoreSnapshot(false)
	var preservedEdits []storedStageEdits
	for _, edits := range sessionstore.MergeStageEdits(snap.StageEdits, a.pendingStageEdits) {
		filtered := storedStageEdits{Scene: edits.Scene}
		for _, box := range edits.Boxes {
			if box.Source == it.persistentID {
				filtered.Boxes = append(filtered.Boxes, box)
			}
		}
		if slices.Contains(edits.Order, it.persistentID) {
			filtered.Order = slices.Clone(edits.Order)
		}
		for _, source := range edits.Locked {
			if source == it.persistentID {
				filtered.Locked = append(filtered.Locked, source)
			}
		}
		if len(filtered.Boxes)+len(filtered.Order)+len(filtered.Locked) > 0 {
			preservedEdits = append(preservedEdits, filtered)
		}
	}
	a.pendingStageEdits = sessionstore.MergeStageEdits(a.pendingStageEdits, preservedEdits)
	for _, group := range snap.SyncGroups {
		member := group.Reference.Source == it.persistentID
		for _, track := range group.Tracks {
			member = member || track.Source == it.persistentID
		}
		if !member {
			continue
		}
		index := slices.IndexFunc(a.pendingSyncGroups, func(saved storedSyncGroup) bool {
			for _, track := range group.Tracks {
				if !slices.Contains(saved.Tracks, track) {
					return false
				}
			}
			return true
		})
		if index < 0 {
			a.pendingSyncGroups = append(a.pendingSyncGroups, group)
		} else if len(a.pendingSyncGroups[index].Tracks) == len(group.Tracks) {
			a.pendingSyncGroups[index] = group
		}
	}
	for _, shift := range snap.Shifts {
		if shift.Track.Source != it.persistentID {
			continue
		}
		if index := slices.IndexFunc(a.pendingShifts, func(saved storedShift) bool { return saved.Track == shift.Track }); index >= 0 {
			a.pendingShifts[index] = shift
		} else {
			a.pendingShifts = append(a.pendingShifts, shift)
		}
	}
	if containsTrackSource(a.layoutTaken, oldSource) && !containsString(a.pendingLayoutOrder, it.persistentID) {
		a.pendingLayoutOrder = append(a.pendingLayoutOrder, it.persistentID)
	}
	a.layoutTaken = removeTrackID(a.layoutTaken, oldSource)
	delete(a.audible, oldAudio)
	if a.sync != nil {
		if a.sync.origins != nil {
			delete(a.sync.origins, oldVideo)
			delete(a.sync.origins, oldAudio)
		}
		if a.sync.timeline != nil {
			a.sync.timeline.Forget(oldVideo)
			a.sync.timeline.Forget(oldAudio)
		}
	}
}

func (a *appState) keepValidActiveSyncGroup() {
	if a.sync == nil || a.sync.group == "" {
		return
	}
	for _, group := range a.session.SyncGroups() {
		if group.ID == a.sync.group {
			return
		}
	}
	a.sync.group = ""
}

func containsTrackSource(ids []core.SourceID, source core.SourceID) bool {
	for _, id := range ids {
		if id == source {
			return true
		}
	}
	return false
}

func removeTrackID(ids []core.SourceID, source core.SourceID) []core.SourceID {
	for i, id := range ids {
		if id == source {
			return append(ids[:i], ids[i+1:]...)
		}
	}
	return ids
}

func (a *appState) nextPersistentSourceID() string {
	used := make(map[string]bool, len(a.items))
	for _, it := range a.items {
		if it.persistentID != "" {
			used[it.persistentID] = true
		}
	}
	for {
		a.sourceIdentitySeq++
		id := fmt.Sprintf("muxshift-source-%d", a.sourceIdentitySeq)
		if !used[id] {
			return id
		}
	}
}

func (a *appState) projectLayoutOrder() {
	rank := make(map[string]int, len(a.pendingLayoutOrder))
	for i, id := range a.pendingLayoutOrder {
		rank[id] = i
	}
	sort.SliceStable(a.layoutTaken, func(i, j int) bool {
		left, right := a.itemOf(a.layoutTaken[i]), a.itemOf(a.layoutTaken[j])
		if left == nil || right == nil {
			return right == nil && left != nil
		}
		li, lok := rank[left.persistentID]
		ri, rok := rank[right.persistentID]
		if lok != rok {
			return lok
		}
		if lok {
			return li < ri
		}
		return false
	})
}
