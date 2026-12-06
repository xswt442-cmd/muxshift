package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/core/dvr"
)

func entryFixture(name string, start, end time.Duration) entrySourceState {
	anchor := dvr.Anchor{
		Source:         core.SourceID(name),
		Epoch:          2,
		BufferInstance: "buf-" + name,
		BufferStart:    start,
		MediaStart:     100*time.Second + start,
		Interval:       dvr.Range{Start: start, End: end, Epoch: 2},
		MeasuredAt:     time.Unix(1_700_000_000, 0),
	}
	return entrySourceState{
		Source:         core.SourceID(name),
		Name:           name,
		Track:          "track-1",
		Generation:     3,
		Instance:       "buf-" + name,
		Epoch:          2,
		Window:         dvr.Range{Start: start, End: end, Epoch: 2},
		Anchor:         anchor,
		Offset:         2 * time.Second,
		OriginInstance: "buf-" + name,
		OriginEpoch:    2,
	}
}

func TestEntryPlansTheFirstWholeSecondBothSourcesCanReach(t *testing.T) {
	first := entryFixture("source-1", 0, 30*time.Second)
	second := entryFixture("source-2", 4*time.Second, 34*time.Second)

	plan, err := planEntry([]entrySourceState{first, second}, 0, false)
	if err != nil {
		t.Fatalf("a shared window was not planned: %v", err)
	}
	// The first window is enterable from -2s, the second from 2s, so the first
	// shared whole second is 2s.
	if plan.Event != 2*time.Second {
		t.Fatalf("the default target is %s, want 2s (the later window's start)", plan.Event)
	}
	if len(plan.Steps) != 2 {
		t.Fatalf("the plan has %d steps, want one per source", len(plan.Steps))
	}
	if got, want := plan.Steps[0].Cut, 4*time.Second; got != want {
		t.Fatalf("source-1 would be cut at %s, want %s", got, want)
	}
	if plan.Steps[0].InFile != 0 {
		t.Fatalf("source-1 would start %s into its file, but a recording begins at the cut", plan.Steps[0].InFile)
	}
	if plan.Steps[0].Media != 104*time.Second {
		t.Fatalf("source-1's container media is %s, want 1m44s", plan.Steps[0].Media)
	}
}

func TestEntryRefusesWhenNoInstantIsShared(t *testing.T) {
	early := entryFixture("source-1", 0, 10*time.Second)
	late := entryFixture("source-2", 12*time.Second, 22*time.Second)

	if _, err := planEntry([]entrySourceState{early, late}, 0, false); err == nil {
		t.Fatal("a plan was made for sources whose windows never overlap")
	} else if !strings.Contains(err.Error(), "no shared instant") {
		t.Fatalf("the refusal does not explain the gap: %v", err)
	}
}

func TestEntryNamesASourceWithoutARecordedOrigin(t *testing.T) {
	source := entryFixture("source-1", 0, 30*time.Second)
	source.OriginInstance = ""

	_, err := planEntry([]entrySourceState{source}, 0, false)
	if err == nil || !strings.Contains(err.Error(), "source-1") || !strings.Contains(err.Error(), "another buffer") {
		t.Fatalf("a missing origin was not refused by name: %v", err)
	}
}

func TestEntryNamesASourceWithoutAMeasuredAnchor(t *testing.T) {
	source := entryFixture("source-1", 0, 30*time.Second)
	source.Anchor = dvr.Anchor{}

	_, err := planEntry([]entrySourceState{source}, 0, false)
	if err == nil || !strings.Contains(err.Error(), "source-1") || !strings.Contains(err.Error(), "no measured anchor") {
		t.Fatalf("an unmeasured anchor was not refused by name: %v", err)
	}
}

func TestEntryRefusesAnAnchorFromAnotherEpoch(t *testing.T) {
	source := entryFixture("source-1", 0, 30*time.Second)
	source.Anchor.Epoch = 3

	_, err := planEntry([]entrySourceState{source}, 0, false)
	if err == nil || !strings.Contains(err.Error(), "another buffer or epoch") {
		t.Fatalf("an anchor from another epoch was accepted: %v", err)
	}
}

func TestEntryDoesNotCrossAGapBetweenRanges(t *testing.T) {
	// The buffer holds [0s, 10s) and would hold more after the gap, but the
	// plan's window is the one continuous range the anchor explains.
	source := entryFixture("source-1", 0, 10*time.Second)
	source.Anchor.Interval = dvr.Range{Start: 0, End: 2 * time.Second, Epoch: 2}

	// Entering at 8s would be content 10s: exactly at the end of the range,
	// which belongs to whatever comes next.
	if _, err := planEntry([]entrySourceState{source}, 8*time.Second, true); err == nil {
		t.Fatal("a target at the edge of a range was accepted")
	}
	if _, err := planEntry([]entrySourceState{source}, 7*time.Second, true); err != nil {
		t.Fatalf("a target inside the range was refused: %v", err)
	}
}

func TestEntryKeepsAnExplicitTargetExactly(t *testing.T) {
	source := entryFixture("source-1", 0, 30*time.Second)

	plan, err := planEntry([]entrySourceState{source}, 12_300*time.Millisecond, true)
	if err != nil {
		t.Fatalf("an explicit target inside the window was refused: %v", err)
	}
	if plan.Event != 12_300*time.Millisecond {
		t.Fatalf("the explicit target became %s, want 12.3s unchanged", plan.Event)
	}
	if !plan.Explicit {
		t.Fatal("the plan does not record that the target was explicit")
	}
}

func TestEntryRefusesAnExplicitTargetOutsideTheWindow(t *testing.T) {
	source := entryFixture("source-1", 0, 30*time.Second)

	_, err := planEntry([]entrySourceState{source}, 140*time.Second, true)
	if err == nil || !strings.Contains(err.Error(), "source-1") || !strings.Contains(err.Error(), "cannot enter replay at") {
		t.Fatalf("a target outside the window was not refused by name: %v", err)
	}
}

func TestEntryRefusesADefaultTargetAtTheEndBoundary(t *testing.T) {
	// The content window is [2.4s, 3s), so the event window is [0.4s, 1s):
	// rounding the start up to a whole second lands on the end.
	source := entryFixture("source-1", 2_400*time.Millisecond, 3_000*time.Millisecond)

	_, err := planEntry([]entrySourceState{source}, 0, false)
	if err == nil || !strings.Contains(err.Error(), "no shared instant") {
		t.Fatalf("a default target at the end boundary was accepted: %v", err)
	}
}

func TestRecheckEntryRefusesAChangedGeneration(t *testing.T) {
	source := entryFixture("source-1", 0, 30*time.Second)
	plan, err := planEntry([]entrySourceState{source}, 0, false)
	if err != nil {
		t.Fatalf("the plan was refused: %v", err)
	}

	moved := source
	moved.Generation++
	err = recheckEntry(plan, []entrySourceState{moved})
	if err == nil || !strings.Contains(err.Error(), "player was replaced") {
		t.Fatalf("a replaced player did not stop the commit: %v", err)
	}
}

func TestRecheckEntryRefusesToRemeasuredClock(t *testing.T) {
	source := entryFixture("source-1", 0, 30*time.Second)
	plan, err := planEntry([]entrySourceState{source}, 0, false)
	if err != nil {
		t.Fatalf("the plan was refused: %v", err)
	}

	remeasured := source
	remeasured.Anchor.MeasuredAt = source.Anchor.MeasuredAt.Add(time.Second)
	err = recheckEntry(plan, []entrySourceState{remeasured})
	if err == nil || !strings.Contains(err.Error(), "measured again") {
		t.Fatalf("a re-measured clock did not stop the commit: %v", err)
	}
}

func TestRecheckEntryRefusesAChangedOffset(t *testing.T) {
	source := entryFixture("source-1", 0, 30*time.Second)
	plan, err := planEntry([]entrySourceState{source}, 0, false)
	if err != nil {
		t.Fatalf("the plan was refused: %v", err)
	}

	same := source
	if err := recheckEntry(plan, []entrySourceState{same}); err != nil {
		t.Fatalf("an unchanged session was refused: %v", err)
	}
	moved := source
	moved.Offset += 10 * time.Millisecond
	err = recheckEntry(plan, []entrySourceState{moved})
	if err == nil || !strings.Contains(err.Error(), "offset") {
		t.Fatalf("a changed offset did not stop the commit: %v", err)
	}
}

func TestEntryAccountsAreLabelledAsEntering(t *testing.T) {
	enter := (&seekTxn{event: 5 * time.Second, id: 7, kind: replayKindEnter}).reportFor(replayPreparing, "")
	if line := enter.Line(); !strings.HasPrefix(line, "enter replay 7 at 5s: preparing") {
		t.Fatalf("an entry account reads %q", line)
	}
	seek := (&seekTxn{event: 5 * time.Second, id: 8}).reportFor(replayPreparing, "")
	if line := seek.Line(); !strings.HasPrefix(line, "replay 8 for event 5s: preparing") {
		t.Fatalf("a seek account reads %q", line)
	}
}

func enterReplaySession(t *testing.T) (replaySeekState, *[]*fakeSeekPlayer) {
	t.Helper()
	session, opened := seekTxnFixture(t)
	for _, it := range session.items {
		runner := session.app.runnerFor(it)
		if runner == nil {
			t.Fatalf("%s has no runner to take a clock from", it.source.ID)
		}
		point, err := runner.buffer.CurrentSegment()
		if err != nil {
			t.Fatalf("%s: the buffer has no current segment: %v", it.source.ID, err)
		}
		anchor := *it.replayAnchor
		done := make(chan struct{})
		close(done)
		runner.anchorMu.Lock()
		runner.attempt = &anchorAttempt{point: point, done: done, anchor: &anchor}
		runner.anchorMu.Unlock()

		it.replay = nil
		it.replayAnchor = nil
		it.replayAnchorErr = nil
		it.replayLease = nil
	}
	return session, opened
}

func TestEnterReplayTxnCommitsEverySource(t *testing.T) {
	session, opened := enterReplaySession(t)

	if err := session.app.startEnterReplayTxn(session.items, 0, false); err != nil {
		t.Fatalf("entering replay was refused: %v", err)
	}
	waitSeekTxn(t, session.app)

	if len(*opened) != len(session.items) {
		t.Fatalf("opened %d players, want %d", len(*opened), len(session.items))
	}
	for _, it := range session.items {
		if it.replay == nil {
			t.Fatalf("%s still has no recording after the commit", it.source.ID)
		}
		if it.replayLease == nil {
			t.Fatalf("%s has no lease on the file it plays", it.source.ID)
		}
		if it.replayAnchor == nil {
			t.Fatalf("%s has no measured anchor after the commit", it.source.ID)
		}
		if it.generation != 3 {
			t.Fatalf("%s: generation = %d, want 3", it.source.ID, it.generation)
		}
	}
	line := session.app.notice.Line()
	if !strings.Contains(line, "enter replay") || !strings.Contains(line, "committed") {
		t.Fatalf("the account does not describe an entry that committed: %s", line)
	}
	if !strings.Contains(line, "position settled, frame not confirmed") {
		t.Fatalf("the account claims more than a settled position: %s", line)
	}
}

func TestPrepareSeekTxnRechecksSourceOnDrawingThread(t *testing.T) {
	session, opened := enterReplaySession(t)
	checks := make(chan func(), 1)
	session.app.seekMain = func(fn func()) { checks <- fn }
	if err := session.app.startEnterReplayTxn(session.items, 0, false); err != nil {
		t.Fatal(err)
	}
	select {
	case check := <-checks:
		session.items[0].generation++
		check()
	case <-time.After(time.Second):
		t.Fatal("the transaction did not dispatch the entry recheck before preparing files")
	}
	waitSeekTxn(t, session.app)
	if len(*opened) != 0 || !strings.Contains(session.app.notice.Line(), "after the entry was planned") {
		t.Fatalf("entry continued after the source changed: opened %d, report %s", len(*opened), session.app.notice.Line())
	}
}

func TestEnterReplayTxnLeavesTheStageAloneWhenAPlayerCannotOpen(t *testing.T) {
	session, _ := enterReplaySession(t)
	inner := session.app.openSeek
	opens := 0
	session.app.openSeek = func(recording dvr.Recording) (desktopPlayer, error) {
		opens++
		if opens == 2 {
			return nil, fmt.Errorf("the engine refused the file")
		}
		return inner(recording)
	}

	if err := session.app.startEnterReplayTxn(session.items, 0, false); err != nil {
		t.Fatalf("entering replay was refused before it started: %v", err)
	}
	waitSeekTxn(t, session.app)

	for _, it := range session.items {
		if it.replay != nil || it.replayLease != nil {
			t.Fatalf("%s moved to a replay file even though the entry failed", it.source.ID)
		}
		if it.generation != 2 {
			t.Fatalf("%s: generation = %d, want the unchanged 2", it.source.ID, it.generation)
		}
	}
	line := session.app.notice.Line()
	if !strings.Contains(line, "rolled back") {
		t.Fatalf("the account does not say the entry rolled back: %s", line)
	}
	if !strings.Contains(line, "the engine refused the file") {
		t.Fatalf("the account does not name the failure: %s", line)
	}
}

func TestEnterReplayTxnConfirmsThePlanRatherThanAReplaySeat(t *testing.T) {
	session, _ := enterReplaySession(t)
	// Move the source after settlement but before the commit: the frozen plan
	// no longer describes the stage, so the commit has to refuse. A seek would
	// say the player was replaced while its recording was prepared; an entry
	// has to say the player was replaced after the entry was planned.
	session.app.beforeSeekCommit = func() {
		session.items[0].generation++
	}

	if err := session.app.startEnterReplayTxn(session.items, 0, false); err != nil {
		t.Fatalf("entering replay was refused before it started: %v", err)
	}
	waitSeekTxn(t, session.app)

	line := session.app.notice.Line()
	if !strings.Contains(line, "rolled back") {
		t.Fatalf("the account does not say the entry rolled back: %s", line)
	}
	if !strings.Contains(line, "after the entry was planned") {
		t.Fatalf("the commit did not confirm the entry plan: %s", line)
	}
	if session.items[1].replay != nil {
		t.Fatal("the second source was installed even though the first one moved")
	}
}

func TestEnterReplayTxnRefusesASecondRequest(t *testing.T) {
	session, _ := enterReplaySession(t)
	release := make(chan struct{})
	opened := make(chan struct{}, 4)
	inner := session.app.openSeek
	session.app.openSeek = func(recording dvr.Recording) (desktopPlayer, error) {
		opened <- struct{}{}
		<-release
		return inner(recording)
	}

	if err := session.app.startEnterReplayTxn(session.items, 0, false); err != nil {
		t.Fatalf("the first entry did not start: %v", err)
	}
	<-opened
	err := session.app.startEnterReplayTxn(session.items, 0, false)
	if err == nil {
		t.Fatal("a second entry started while the first was still preparing")
	}
	if !strings.Contains(err.Error(), "already being prepared") {
		t.Fatalf("the refusal did not explain itself: %v", err)
	}
	close(release)
	waitSeekTxn(t, session.app)
}

func TestEnterReplayTxnUsesTheSharedWindowStart(t *testing.T) {
	session, _ := enterReplaySession(t)

	if err := session.app.startEnterReplayTxn(session.items, 0, false); err != nil {
		t.Fatalf("entering replay was refused: %v", err)
	}
	waitSeekTxn(t, session.app)

	line := session.app.notice.Line()
	// Both fixtures buffer from content zero, so the first whole second both
	// windows hold is zero; the plan must take that instead of inventing a
	// target further in.
	if got := session.app.notice.Event; got != 0 {
		t.Fatalf("entry target = %s, want the shared window start 0s", got)
	}
	if !strings.Contains(line, "committed") {
		t.Fatalf("the account does not describe an entry that committed: %s", line)
	}
}

func TestTheSeekFieldReadsSeconds(t *testing.T) {
	cases := []struct {
		text string
		want time.Duration
	}{
		{"0", 0},
		{"3.5", 3500 * time.Millisecond},
		{"12", 12 * time.Second},
		{" 12s ", 12 * time.Second},
	}
	for _, c := range cases {
		got, err := parseSeekOffset(c.text)
		if err != nil {
			t.Fatalf("parseSeekOffset(%q): %v", c.text, err)
		}
		if got != c.want {
			t.Fatalf("parseSeekOffset(%q) = %s, want %s", c.text, got, c.want)
		}
	}
	for _, text := range []string{"", "   ", "abc", "NaN", "Inf", "1e20", "1,5"} {
		_, err := parseSeekOffset(text)
		if err == nil {
			t.Fatalf("parseSeekOffset(%q) was accepted", text)
		}
		if !strings.Contains(err.Error(), "is not a number of seconds") && !strings.Contains(err.Error(), "type how many seconds") {
			t.Fatalf("the refusal for %q should say what is wrong: %v", text, err)
		}
	}
}

// A second request while one transaction is preparing is refused before the
// window or the field is even read: a disabled button is a courtesy, not the
// only guard.
func TestTheEntryRefusesWhileAReplayIsPreparing(t *testing.T) {
	a := &appState{replayState: replayState{
		seek:     &seekTxn{},
		seekText: "0",
	}}
	got := a.requestReplaySeek()
	if !strings.Contains(got, "already being prepared") {
		t.Fatalf("a second request was not refused: %q", got)
	}
}

// A source that is not buffering cannot take part, and the entry says so
// instead of offering a window that only some sources could honour.
func TestTheEntryNamesTheSourceThatCannotTakePart(t *testing.T) {
	a := &appState{stageState: stageState{
		items: []*item{{}},
	}}
	got := a.requestReplaySeek()
	if !strings.Contains(got, "is not buffering") {
		t.Fatalf("the entry should name what is missing: %q", got)
	}
}

// TestTheWindowIsOfferedAsACandidate guards the wording of the entry: the
// window it shows is the intersection the buffers can offer, not a range the
// plan has authorised, and the note says a target inside it can still be
// refused for a source whose anchor does not explain it.
func TestTheWindowIsOfferedAsACandidate(t *testing.T) {
	caption := seekWindowCaption(0, 30*time.Second)
	if caption != "Candidate common replay window: 0.0s..30.0s" {
		t.Errorf("the window reads %q, want %q", caption, "Candidate common replay window: 0.0s..30.0s")
	}
	if !strings.Contains(seekAuthorizationNote, "per-source anchor authorization") {
		t.Errorf("the note does not say a target needs per-source authorisation: %q", seekAuthorizationNote)
	}
	if !strings.Contains(seekAuthorizationNote, "may be refused") {
		t.Errorf("the note does not say a target can be refused: %q", seekAuthorizationNote)
	}
	for _, claim := range []string{"the window is authorised", "authorised window", "authorised range"} {
		if strings.Contains(strings.ToLower(seekAuthorizationNote), claim) {
			t.Errorf("the note claims the window as a whole is authorised: %q", seekAuthorizationNote)
		}
	}
}
