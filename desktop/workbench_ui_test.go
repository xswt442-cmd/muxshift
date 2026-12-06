package main

import (
	"math"
	"testing"

	"github.com/xswt442-cmd/muxshift/core"
)

func closeEnough(got, want float32) bool {
	return math.Abs(float64(got-want)) < 0.01
}

func inStage(r slotRect) bool {
	return r.left >= -0.01 && r.top >= -0.01 &&
		r.left+r.width <= 100.01 && r.top+r.height <= 100.01
}

func TestFocusAlwaysFillsTheStage(t *testing.T) {
	for _, n := range []int{1, 2, 4} {
		slots := layoutSlots(layoutFocus, n)
		if len(slots) != 1 {
			t.Fatalf("focus with %d shown placed %d slots, want 1", n, len(slots))
		}
		if slots[0] != (slotRect{0, 0, 100, 100, 0}) {
			t.Fatalf("focus placed %+v, want the whole stage", slots[0])
		}
	}
	if got := layoutSlots(layoutFocus, 0); got != nil {
		t.Fatalf("focus with nothing shown placed %+v, want nothing", got)
	}
}

func TestSplitGivesEqualColumns(t *testing.T) {
	slots := layoutSlots(layoutSplit, 2)
	if len(slots) != 2 {
		t.Fatalf("split placed %d slots, want 2", len(slots))
	}
	left, right := slots[0], slots[1]
	if !closeEnough(left.height, 100) || !closeEnough(right.height, 100) {
		t.Fatalf("split heights %v and %v, want the full stage", left.height, right.height)
	}
	if !closeEnough(left.width, right.width) {
		t.Fatalf("split widths differ: %v vs %v", left.width, right.width)
	}
	if left.left != 0 {
		t.Fatalf("split starts at %v, want 0", left.left)
	}
	if !closeEnough(left.left+left.width, 50-0.5) || !closeEnough(right.left, 50.5) {
		t.Fatalf("split columns are %+v and %+v", left, right)
	}
	if left.z != 0 || right.z != 0 {
		t.Fatalf("split stacked at %d and %d, want both at the bottom", left.z, right.z)
	}
}

func TestPipFloatsTheSecondPicture(t *testing.T) {
	slots := layoutSlots(layoutPip, 2)
	if len(slots) != 2 {
		t.Fatalf("pip placed %d slots, want 2", len(slots))
	}
	main, small := slots[0], slots[1]
	if main != (slotRect{0, 0, 100, 100, 0}) {
		t.Fatalf("pip main is %+v, want the whole stage below", main)
	}
	if small.z <= main.z {
		t.Fatalf("pip small is stacked at %d, main at %d", small.z, main.z)
	}
	if small.width > 40 || small.height > 40 {
		t.Fatalf("pip small is %vx%v, too big", small.width, small.height)
	}
	if !inStage(small) {
		t.Fatalf("pip small %+v leaves the stage", small)
	}
	if !closeEnough(small.left+small.width, 98) || !closeEnough(small.top+small.height, 98) {
		t.Fatalf("pip small is not in the lower right corner: %+v", small)
	}
	if got := layoutSlots(layoutPip, 1); len(got) != 1 {
		t.Fatalf("pip with one shown placed %d slots, want 1", len(got))
	}
}

func TestGridFillsCellsInReadingOrder(t *testing.T) {
	slots := layoutSlots(layoutGrid, 4)
	if len(slots) != 4 {
		t.Fatalf("grid placed %d slots, want 4", len(slots))
	}
	wantLeft := []float32{0, 50.5, 0, 50.5}
	wantTop := []float32{0, 0, 50.5, 50.5}
	for i, s := range slots {
		if !closeEnough(s.left, wantLeft[i]) || !closeEnough(s.top, wantTop[i]) {
			t.Fatalf("grid slot %d is at %v,%v; want %v,%v", i, s.left, s.top, wantLeft[i], wantTop[i])
		}
		if s.z != 0 {
			t.Fatalf("grid slot %d is stacked at %d, want 0", i, s.z)
		}
		if !inStage(s) {
			t.Fatalf("grid slot %d %+v leaves the stage", i, s)
		}
	}
	if len(layoutSlots(layoutGrid, 2)) != 2 {
		t.Fatal("grid with two sources should place two slots, not repeat them")
	}
	if len(layoutSlots(layoutGrid, 9)) != 4 {
		t.Fatal("grid cannot place more than four pictures")
	}
}

func TestHeroStacksTheSidePictures(t *testing.T) {
	slots := layoutSlots(layoutHero, 3)
	if len(slots) != 3 {
		t.Fatalf("hero placed %d slots, want 3", len(slots))
	}
	hero, a, b := slots[0], slots[1], slots[2]
	if !closeEnough(hero.width, 66) || !closeEnough(hero.height, 100) {
		t.Fatalf("hero is %vx%v, want two thirds of the stage", hero.width, hero.height)
	}
	if hero.z != 0 || a.z != 1 || b.z != 1 {
		t.Fatalf("hero stacking is %d/%d/%d", hero.z, a.z, b.z)
	}
	if !closeEnough(a.left, 67) || !closeEnough(b.left, 67) {
		t.Fatalf("side pictures start at %v and %v, want 67", a.left, b.left)
	}
	if !closeEnough(a.height, b.height) {
		t.Fatalf("side heights differ: %v vs %v", a.height, b.height)
	}
	if a.top != 0 || !closeEnough(b.top, 50.5) {
		t.Fatalf("side pictures sit at %v and %v", a.top, b.top)
	}
	for _, s := range slots {
		if !inStage(s) {
			t.Fatalf("hero slot %+v leaves the stage", s)
		}
	}
	if got := layoutSlots(layoutHero, 1); len(got) != 1 || got[0] != (slotRect{0, 0, 100, 100, 0}) {
		t.Fatalf("hero with one source placed %+v, want a full stage", got)
	}
}

func TestLayoutNamesRoundTrip(t *testing.T) {
	for _, k := range layoutKinds {
		if got := parseLayout(k.String()); got != k {
			t.Fatalf("%q parsed as %v, want %v", k.String(), got, k)
		}
		if k.label() == "" {
			t.Fatalf("%v has no button label", k)
		}
	}
	if got := parseLayout("nonsense"); got != layoutFocus {
		t.Fatalf("an unknown name parsed as %v, want focus", got)
	}
}

func TestSlotPixelsKeepsThePictureShape(t *testing.T) {
	// A half-width slot on a 800x450 stage, for a 16:9 picture: the slot is
	// 400x450, so the picture keeps 400x225 and is centered vertically.
	got := slotPixels(slotRect{left: 50, top: 0, width: 50, height: 100}, 800, 450, 1920, 1080)
	if got.width != 400 || got.height != 225 {
		t.Fatalf("got %vx%v, want 400x225", got.width, got.height)
	}
	if got.left != 400 || got.top != 112.5 {
		t.Fatalf("got at %v,%v, want 400,112.5", got.left, got.top)
	}
	// Without a picture size the slot is used as it is.
	plain := slotPixels(slotRect{left: 0, top: 0, width: 50, height: 50}, 800, 450, 0, 0)
	if plain.width != 400 || plain.height != 225 {
		t.Fatalf("got %vx%v, want the slot 400x225", plain.width, plain.height)
	}
	// A 4:3 picture in a wide slot is limited by height.
	tall := slotPixels(slotRect{left: 0, top: 0, width: 100, height: 100}, 800, 450, 640, 480)
	if tall.width != 600 || tall.height != 450 {
		t.Fatalf("got %vx%v, want 600x450", tall.width, tall.height)
	}
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 0.0005 }

func TestABoxStaysGrabbable(t *testing.T) {
	box := stageBox{X: 0.5, Y: 0.5, W: 0.0001, H: -3}
	got := box.normalized()
	if !got.valid() || got.W < minStageSide || got.H < minStageSide {
		t.Fatalf("a degenerate box was not repaired: %+v", got)
	}
	// A box dragged past the right edge stops at it, keeping every pixel of
	// the picture on the stage.
	pushed := stageBox{X: 0.1, Y: 0.1, W: 0.3, H: 0.3}.movedBy(5, 5)
	if !near(pushed.X, 1-pushed.W) || !near(pushed.Y, 1-pushed.H) {
		t.Fatalf("dragging off the stage left %+v, want the inside clamp", pushed)
	}
	// And one pushed off the left stops at the left edge.
	pushed = stageBox{X: 0.1, Y: 0.1, W: 0.3, H: 0.3}.movedBy(-5, -5)
	if !near(pushed.X, 0) || !near(pushed.Y, 0) {
		t.Fatalf("dragging past the top left left %+v", pushed)
	}
}

func TestMovingABoxNeverChangesItsSize(t *testing.T) {
	box := stageBox{X: 0.2, Y: 0.3, W: 0.4, H: 0.25}
	for _, delta := range [][2]float32{{0.1, 0}, {-0.1, 0}, {0, 0.05}, {0, -0.05}} {
		got := box.movedBy(delta[0], delta[1])
		if !near(got.W, box.W) || !near(got.H, box.H) {
			t.Fatalf("moving by %v changed the size: %+v", delta, got)
		}
	}
	if got := box.movedBy(float32(math.NaN()), 0); got != box {
		t.Fatalf("a NaN delta moved the box: %+v", got)
	}
}

func TestAResizeDragsTheEdgeItWasGrabbedBy(t *testing.T) {
	box := stageBox{X: 0.2, Y: 0.2, W: 0.4, H: 0.4}
	// The east handle moves the right edge; the left one stays put.
	east, ok := box.resizedBy(handleE, 0.1, 0, 0, false)
	if !ok || !near(east.X, 0.2) || !near(east.W, 0.5) || !near(east.H, 0.4) {
		t.Fatalf("east resize gave %+v ok=%v", east, ok)
	}
	// The west handle moves the left edge; the right one stays put.
	west, ok := box.resizedBy(handleW, -0.1, 0, 0, false)
	if !ok || !near(west.X, 0.1) || !near(west.W, 0.5) {
		t.Fatalf("west resize gave %+v ok=%v", west, ok)
	}
	// The north handle moves the top edge; the bottom stays.
	north, ok := box.resizedBy(handleN, 0, -0.1, 0, false)
	if !ok || !near(north.Y, 0.1) || !near(north.H, 0.5) {
		t.Fatalf("north resize gave %+v ok=%v", north, ok)
	}
	// A corner moves both of its edges and keeps the opposite corner fixed.
	se, ok := box.resizedBy(handleSE, 0.1, 0.1, 0, false)
	if !ok || !near(se.X, 0.2) || !near(se.Y, 0.2) || !near(se.W, 0.5) || !near(se.H, 0.5) {
		t.Fatalf("south east resize gave %+v ok=%v", se, ok)
	}
}

func TestRatioLockedResizeKeepsThePictureShape(t *testing.T) {
	box := stageBox{X: 0.2, Y: 0.2, W: 0.4, H: 0.2} // 2:1
	aspect := float32(2)
	// A side drag changes both sides: width follows height at the same ratio.
	got, ok := box.resizedBy(handleE, 0.1, 0, aspect, true)
	if !ok || !near(got.W/got.H, aspect) {
		t.Fatalf("east ratio resize gave %+v ok=%v", got, ok)
	}
	// A corner keeps its opposite corner where it was.
	corner, ok := box.resizedBy(handleNW, -0.05, -0.05, aspect, true)
	if !ok || !near(corner.W/corner.H, aspect) ||
		!near(corner.X+corner.W, box.X+box.W) || !near(corner.Y+corner.H, box.Y+box.H) {
		t.Fatalf("corner ratio resize gave %+v ok=%v", corner, ok)
	}
}

func TestAResizeRefusesToShrinkOrFlip(t *testing.T) {
	box := stageBox{X: 0.2, Y: 0.2, W: 0.4, H: 0.4}
	if _, ok := box.resizedBy(handleE, -0.4, 0, 0, false); ok {
		t.Fatal("a resize under the minimum side was accepted")
	}
	if _, ok := box.resizedBy(handleE, -0.45, 0, 0, false); ok {
		t.Fatal("a resize that turned the box inside out was accepted")
	}
	if _, ok := box.resizedBy(handleNone, 0.1, 0.1, 0, false); ok {
		t.Fatal("a resize without a handle was accepted")
	}
	if _, ok := box.resizedBy(handleSE, float32(math.Inf(1)), 0, 0, false); ok {
		t.Fatal("an infinite delta was accepted")
	}
}

func TestHandleAtNamesTheCornerThePressAimedAt(t *testing.T) {
	box := stageBox{X: 0.2, Y: 0.2, W: 0.4, H: 0.4}
	cases := map[handleKind][2]float32{
		handleNW: {0.2, 0.2},
		handleNE: {0.6, 0.2},
		handleSE: {0.6, 0.6},
		handleSW: {0.2, 0.6},
		handleN:  {0.4, 0.2},
		handleS:  {0.4, 0.6},
		handleW:  {0.2, 0.4},
		handleE:  {0.6, 0.4},
	}
	for want, point := range cases {
		if got := box.handleAt(point[0], point[1]); got != want {
			t.Fatalf("press at %v named %v, want %v", point, got, want)
		}
	}
	if got := box.handleAt(0.4, 0.4); got != handleNone {
		t.Fatalf("a press in the middle named a handle: %v", got)
	}
	if got := box.handleAt(0.9, 0.9); got != handleNone {
		t.Fatalf("a press far away named a handle: %v", got)
	}
}

func TestTheSceneKnowsItsOwnRectangles(t *testing.T) {
	edits := newStageEdits()
	fallback := stageBox{X: 0, Y: 0, W: 0.5, H: 1}
	if got, ok := edits.boxFor("a", fallback); !ok || got != fallback {
		t.Fatalf("a source without a rectangle did not get the layout slot: %+v", got)
	}
	edits.setBox("a", stageBox{X: 0.1, Y: 0.2, W: 0.3, H: 0.4})
	if got, _ := edits.boxFor("a", fallback); !near(got.X, 0.1) || !near(got.H, 0.4) {
		t.Fatalf("the stored rectangle was not used: %+v", got)
	}
	edits.forget("a")
	if got, _ := edits.boxFor("a", fallback); got != fallback {
		t.Fatalf("forgetting a rectangle did not fall back to the layout: %+v", got)
	}
	if _, ok := edits.boxFor("b", stageBox{}); ok {
		t.Fatal("a source with neither an edit nor a slot was placed")
	}
}

func TestStageEditorKeepsOnlyAPlacedSelection(t *testing.T) {
	geometry := []stagePlacement{
		{item: &item{source: core.Source{ID: "first"}}},
		{item: &item{source: core.Source{ID: "second"}}},
	}
	for _, tc := range []struct {
		name, selected string
		geometry       []stagePlacement
		want           core.SourceID
	}{
		{"retain visible", "second", geometry, "second"},
		{"empty selection", "", geometry, "first"},
		{"placeholder selection", "restoring", geometry, "first"},
		{"off-stage selection", "overflow", geometry, "first"},
		{"no pictures", "stale", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := stageEditSelection(core.SourceID(tc.selected), tc.geometry); got != tc.want {
				t.Fatalf("editor selection = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStackingOrderMovesOneStepAndToTheEnds(t *testing.T) {
	edits := newStageEdits()
	sources := []core.SourceID{"a", "b", "c"}
	got := edits.ordered(sources)
	if len(got) != 3 || got[0] != "a" || got[2] != "c" {
		t.Fatalf("ordered without edits gave %v", got)
	}
	edits.raise("a", sources, false)
	if got := edits.ordered(sources); got[0] != "b" || got[1] != "a" || got[2] != "c" {
		t.Fatalf("a step forward put %v", got)
	}
	edits.raise("a", sources, true)
	if got := edits.ordered(sources); got[len(got)-1] != "a" {
		t.Fatalf("to front put %v", got)
	}
	edits.lower("a", sources, true)
	if got := edits.ordered(sources); got[0] != "a" {
		t.Fatalf("to back put %v", got)
	}
	// The back-most source has nowhere further back to go.
	edits.lower("a", sources, false)
	if got := edits.ordered(sources); got[0] != "a" {
		t.Fatalf("a step back from the back moved it: %v", got)
	}
	edits.raise("c", sources, false)
	if got := edits.ordered(sources); got[2] != "c" || got[1] != "b" {
		t.Fatalf("a step forward put %v", got)
	}
	got = edits.ordered([]core.SourceID{"c"})
	if len(got) != 1 || got[0] != "c" {
		t.Fatalf("a source that is no longer shown leaked into the order: %v", got)
	}
}

// A picture that fits on the stage is kept wholly inside it: dragging a
// full-size picture does nothing, and a smaller one stops at the edge instead
// of sliding under the bars around the stage.
func TestABoxThatFitsStaysInsideTheStage(t *testing.T) {
	full := stageBox{X: 0, Y: 0, W: 1, H: 1}
	if moved := full.movedBy(0.4, 0.4); !near(moved.X, 0) || !near(moved.Y, 0) {
		t.Fatalf("a full-size picture moved to %.3f,%.3f", moved.X, moved.Y)
	}
	small := stageBox{X: 0.1, Y: 0.1, W: 0.4, H: 0.4}
	if moved := small.movedBy(0.9, 0.9); !near(moved.X, 0.6) || !near(moved.Y, 0.6) {
		t.Fatalf("a picture stopped at %.3f,%.3f, want 0.6,0.6", moved.X, moved.Y)
	}
	if moved := small.movedBy(-9, -9); !near(moved.X, 0) || !near(moved.Y, 0) {
		t.Fatalf("a picture stopped at %.3f,%.3f, want 0,0", moved.X, moved.Y)
	}
	// Growing by a handle cannot push the box out of the stage either.
	fitted := stageBox{X: 0, Y: 0, W: 1, H: 1}
	if out, ok := fitted.resizedBy(handleNW, 0.3, 0.3, 1, false); ok && (out.X < -0.0001 || out.Y < -0.0001 || out.X+out.W > 1.0001 || out.Y+out.H > 1.0001) {
		t.Fatalf("resize left the stage: %.3f,%.3f %.3fx%.3f", out.X, out.Y, out.W, out.H)
	}
}

func TestEveryLayoutKeepsItsPicturesApart(t *testing.T) {
	for _, kind := range layoutKinds {
		limit := kind.slots()
		if kind == layoutFree {
			limit = 9
		}
		for n := 1; n <= limit; n++ {
			rects := layoutSlots(kind, n)
			if len(rects) != n {
				t.Fatalf("%v with %d sources placed %d rects", kind, n, len(rects))
			}
			for i, r := range rects {
				if r.width <= 0 || r.height <= 0 {
					t.Fatalf("%v with %d sources: slot %d has no area: %+v", kind, n, i, r)
				}
				if !inStage(r) {
					t.Fatalf("%v with %d sources: slot %d leaves the stage: %+v", kind, n, i, r)
				}
				for j := 0; j < i; j++ {
					// Overlap is only allowed when the later slot is painted
					// above the earlier one: picture in picture floats over the
					// main picture instead of hiding under it.
					if overlap(r, rects[j]) && r.z <= rects[j].z {
						t.Fatalf("%v with %d sources: slot %d %+v overlaps slot %d %+v without being stacked above it", kind, n, i, r, j, rects[j])
					}
				}
			}
		}
	}
}

func overlap(a, b slotRect) bool {
	return a.left < b.left+b.width && b.left < a.left+a.width &&
		a.top < b.top+b.height && b.top < a.top+a.height
}
