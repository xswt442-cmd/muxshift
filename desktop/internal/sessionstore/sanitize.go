package sessionstore

import (
	"fmt"
	"math"
	"strings"

	"github.com/xswt442-cmd/muxshift/desktop/internal/mediauri"
)

const (
	minStageSide = 0.05
	keepOnCanvas = 0.04
)

// Sanitize drops entries that cannot be reopened and clamps levels, so a
// hand-edited or older file cannot feed the session impossible values.
func Sanitize(snap Session) Session {
	out := Session{
		ActiveScene: snap.ActiveScene,
		Layout:      snap.Layout,
		LayoutOrder: append([]string(nil), snap.LayoutOrder...),
		StageEdits:  append([]StageEdits(nil), snap.StageEdits...),
		SyncGroups:  append([]SyncGroup(nil), snap.SyncGroups...),
		Shifts:      append([]Shift(nil), snap.Shifts...),
	}
	reservedSourceIDs := make(map[string]bool, len(snap.Sources))
	for _, src := range snap.Sources {
		if strings.TrimSpace(src.ID) != "" {
			reservedSourceIDs[src.ID] = true
		}
	}
	usedSourceIDs := make(map[string]bool, len(snap.Sources))
	nextSourceID := 1
	for _, src := range snap.Sources {
		if strings.TrimSpace(src.URI) == "" && !src.NeedsReselect {
			continue
		}
		if src.NeedsReselect {
			src.URI = ""
		} else {
			src.URI, src.NeedsReselect = mediauri.PersistentURI(src.URI)
		}
		if strings.TrimSpace(src.ID) == "" || usedSourceIDs[src.ID] {
			for {
				id := fmt.Sprintf("muxshift-source-%d", nextSourceID)
				nextSourceID++
				if !reservedSourceIDs[id] && !usedSourceIDs[id] {
					src.ID = id
					break
				}
			}
		}
		usedSourceIDs[src.ID] = true
		src.Volume = ClampVolume(src.Volume)
		src.PlaylistMaster, _ = mediauri.PersistentURI(src.PlaylistMaster)
		out.Sources = append(out.Sources, src)
	}
	usedSceneIDs := make(map[string]bool, len(snap.Scenes))
	for i := range snap.Scenes {
		scene := &snap.Scenes[i]
		if id := strings.TrimSpace(scene.ID); id != "" {
			usedSceneIDs[id] = true
		}
	}
	nextSceneID := 1
	for i := range snap.Scenes {
		scene := &snap.Scenes[i]
		if strings.TrimSpace(scene.ID) == "" {
			for {
				candidate := fmt.Sprintf("stage-%d", nextSceneID)
				nextSceneID++
				if !usedSceneIDs[candidate] {
					scene.ID = candidate
					usedSceneIDs[candidate] = true
					break
				}
			}
		}
		for i := range scene.Audio {
			scene.Audio[i].Volume = ClampVolume(scene.Audio[i].Volume)
		}
		out.Scenes = append(out.Scenes, *scene)
	}
	if !validLayoutName(out.Layout) {
		out.Layout = "focus"
	}
	for i := range out.StageEdits {
		edit := &out.StageEdits[i]
		if strings.TrimSpace(edit.Scene) == "" {
			edit.Scene = ""
			continue
		}
		boxes := edit.Boxes[:0]
		for _, box := range edit.Boxes {
			if box.Source != "" && box.Box.Valid() {
				box.Box = box.Box.Normalized()
				boxes = append(boxes, box)
			}
		}
		edit.Boxes = boxes
	}
	return out
}

func validLayoutName(name string) bool {
	switch name {
	case "", "focus", "split", "pip", "grid", "hero", "free":
		return true
	default:
		return false
	}
}

// ClampVolume keeps a level inside the 0..1 range Core accepts.
func ClampVolume(volume float64) float64 {
	if volume < 0 {
		return 0
	}
	if volume > 1 {
		return 1
	}
	return volume
}

// Valid reports whether the box is a rectangle a person could see.
func (box Rect) Valid() bool {
	for _, value := range []float32{box.X, box.Y, box.W, box.H} {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return false
		}
	}
	return box.W > 0 && box.H > 0
}

// Normalized clamps a box to something a person can still grab.
func (box Rect) Normalized() Rect {
	if !box.Valid() {
		return Rect{X: 0, Y: 0, W: 1, H: 1}
	}
	if box.W < minStageSide {
		box.W = minStageSide
	}
	if box.H < minStageSide {
		box.H = minStageSide
	}
	if box.W > 1 {
		box.W = 1
	}
	if box.H > 1 {
		box.H = 1
	}
	if box.W <= 1 {
		box.X = clampFloat(box.X, 0, 1-box.W)
	} else if box.X < -box.W+keepOnCanvas {
		box.X = -box.W + keepOnCanvas
	}
	if box.H <= 1 {
		box.Y = clampFloat(box.Y, 0, 1-box.H)
	} else if box.Y < -box.H+keepOnCanvas {
		box.Y = -box.H + keepOnCanvas
	}
	return box
}

func clampFloat(value, low, high float32) float32 {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func cloneStageEdits(edits []StageEdits) []StageEdits {
	cloned := make([]StageEdits, len(edits))
	for i, edit := range edits {
		cloned[i] = StageEdits{
			Scene:  edit.Scene,
			Boxes:  append([]Box(nil), edit.Boxes...),
			Order:  append([]string(nil), edit.Order...),
			Locked: append([]string(nil), edit.Locked...),
		}
	}
	return cloned
}

// MergeStageEdits combines live and pending placement while preserving the
// saved per-scene order.
func MergeStageEdits(active, pending []StageEdits) []StageEdits {
	byScene := make(map[string]*StageEdits, len(active)+len(pending))
	for _, source := range append(cloneStageEdits(active), cloneStageEdits(pending)...) {
		if source.Scene == "" || len(source.Boxes)+len(source.Order)+len(source.Locked) == 0 {
			continue
		}
		target := byScene[source.Scene]
		if target == nil {
			target = &StageEdits{Scene: source.Scene}
			byScene[source.Scene] = target
		}
		boxes := make(map[string]int, len(target.Boxes))
		for i, box := range target.Boxes {
			boxes[box.Source] = i
		}
		for _, box := range source.Boxes {
			if i, ok := boxes[box.Source]; ok {
				target.Boxes[i] = box
			} else {
				boxes[box.Source] = len(target.Boxes)
				target.Boxes = append(target.Boxes, box)
			}
		}
		if len(source.Order) > 0 {
			if len(target.Order) == 0 || len(target.Order) < len(source.Order) {
				target.Order = append([]string(nil), source.Order...)
			} else {
				for _, id := range source.Order {
					if !containsString(target.Order, id) {
						target.Order = append(target.Order, id)
					}
				}
			}
		}
		for _, id := range source.Locked {
			if !containsString(target.Locked, id) {
				target.Locked = append(target.Locked, id)
			}
		}
	}
	out := make([]StageEdits, 0, len(byScene))
	for _, edit := range byScene {
		sortStrings(edit.Locked)
		out = append(out, *edit)
	}
	sortStageEdits(out)
	return out
}

func containsString(values []string, value string) bool {
	for _, current := range values {
		if current == value {
			return true
		}
	}
	return false
}
