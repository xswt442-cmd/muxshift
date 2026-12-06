package main

import (
	"time"

	"github.com/xswt442-cmd/muxshift/core"
)

func (a *appState) restorePersistentMetadata(sceneIDs map[string]core.SceneID) {
	remainingEdits := make([]storedStageEdits, 0, len(a.pendingStageEdits))
	for _, stored := range a.pendingStageEdits {
		scene := sceneIDs[stored.Scene]
		if scene == "" {
			continue
		}
		edits := a.edits[scene]
		if edits == nil {
			fresh := newStageEdits()
			edits = &fresh
		}
		left := storedStageEdits{Scene: stored.Scene}
		for _, box := range stored.Boxes {
			if it := a.itemByPersistentID(box.Source); it != nil && it.source.ID != "" && stageBox(box.Box).valid() {
				edits.boxes[it.source.ID] = stageBox(box.Box).normalized()
			} else {
				left.Boxes = append(left.Boxes, box)
			}
		}
		ordered := make([]core.SourceID, 0, len(stored.Order))
		unresolvedOrder := false
		validOrder := make([]string, 0, len(stored.Order))
		for _, id := range stored.Order {
			it := a.itemByPersistentID(id)
			if it == nil {
				continue
			}
			validOrder = append(validOrder, id)
			if it.source.ID == "" {
				unresolvedOrder = true
				continue
			}
			ordered = append(ordered, it.source.ID)
		}
		if len(ordered) > 0 || unresolvedOrder {
			seen := make(map[core.SourceID]bool, len(ordered))
			for _, id := range ordered {
				seen[id] = true
			}
			for _, id := range edits.order {
				if !seen[id] {
					ordered = append(ordered, id)
				}
			}
			edits.order = ordered
		}
		if unresolvedOrder {
			left.Order = validOrder
		}
		for _, id := range stored.Locked {
			if it := a.itemByPersistentID(id); it != nil && it.source.ID != "" {
				edits.locked[it.source.ID] = true
			} else {
				left.Locked = append(left.Locked, id)
			}
		}
		if len(edits.boxes)+len(edits.order)+len(edits.locked) > 0 {
			if a.edits == nil {
				a.edits = make(map[core.SceneID]*stageEdits)
			}
			a.edits[scene] = edits
		}
		if len(left.Boxes)+len(left.Order)+len(left.Locked) > 0 {
			remainingEdits = append(remainingEdits, left)
		}
	}
	a.pendingStageEdits = remainingEdits
	remainingShifts := make([]storedShift, 0, len(a.pendingShifts))
	for _, shift := range a.pendingShifts {
		if track := a.trackForStoredRef(shift.Track); track != "" {
			if err := a.sync.timeline.SetShift(track, time.Duration(shift.Offset)); err != nil {
				a.lastErr = safeOpenError(err)
			}
		} else {
			remainingShifts = append(remainingShifts, shift)
		}
	}
	a.pendingShifts = remainingShifts
	remaining := make([]storedSyncGroup, 0, len(a.pendingSyncGroups))
	for _, stored := range a.pendingSyncGroups {
		reference := a.trackForStoredRef(stored.Reference)
		tracks := make([]core.TrackID, 0, len(stored.Tracks))
		complete := reference != "" && len(stored.Tracks) > 0
		for _, ref := range stored.Tracks {
			track := a.trackForStoredRef(ref)
			if track == "" {
				complete = false
				break
			}
			tracks = append(tracks, track)
		}
		if !complete {
			remaining = append(remaining, stored)
			continue
		}
		group, err := a.restoreSyncGroup(reference, tracks)
		if err != nil {
			a.lastErr = safeOpenError(err)
			remaining = append(remaining, stored)
			continue
		}
		if a.sync.group == "" {
			a.sync.group = group.ID
		}
	}
	a.pendingSyncGroups = remaining
}

func (a *appState) restoreSyncGroup(reference core.TrackID, tracks []core.TrackID) (core.SyncGroup, error) {
	member := make(map[core.TrackID]bool, len(tracks))
	for _, id := range tracks {
		member[id] = true
	}
	for _, existing := range a.session.SyncGroups() {
		subset := len(existing.Tracks) > 0
		for _, id := range existing.Tracks {
			subset = subset && member[id]
		}
		if subset {
			return a.session.UpdateSyncGroup(existing.ID, reference, tracks...)
		}
	}
	return a.session.AddSyncGroup(reference, tracks...)
}

func (a *appState) trackForStoredRef(ref storedTrackRef) core.TrackID {
	it := a.itemByPersistentID(ref.Source)
	if it == nil {
		return ""
	}
	switch ref.Kind {
	case "video":
		return it.video
	case "audio":
		return it.audio
	default:
		return ""
	}
}
