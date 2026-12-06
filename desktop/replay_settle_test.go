package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xswt442-cmd/muxshift/core/dvr"
)

// settleTxnFor is a transaction with one prepared step: the settle step only
// needs the player it landed, the item it names and the offset it wants.
func settleTxnFor(session replaySeekState, player desktopPlayer, offset time.Duration) *seekTxn {
	return &seekTxn{
		event: 6 * time.Second,
		steps: []*seekTxnStep{{item: session.items[0], source: session.items[0].source.ID, sourceName: session.app.name(session.items[0]), player: player, offset: offset}},
	}
}

// TestSettleSeekRetriesAnIgnoredRequest covers the engine behaviour the retry
// exists for: the first request is dropped, the second one takes.
func TestSettleSeekRetriesAnIgnoredRequest(t *testing.T) {
	session, _ := seekTxnFixture(t)
	player := &fakeSeekPlayer{ready: true, honourSeek: true, ignoreSeeks: 1}
	start := time.Now()
	if err := session.app.settleSeekTxn(settleTxnFor(session, player, time.Second)); err != nil {
		t.Fatalf("a dropped request that was re-issued did not settle: %v", err)
	}
	if player.position != time.Second {
		t.Fatalf("the player ended at %s, want the requested 1s", player.position)
	}
	if elapsed := time.Since(start); elapsed < 1200*time.Millisecond {
		t.Fatalf("the request was honoured after %s, so no re-issue happened", elapsed)
	}
}

// TestSettleSeekGivesUpAfterTheBudget keeps the re-issue bounded: a player
// that drops every request is a failed landing, not a longer wait.
func TestSettleSeekGivesUpAfterTheBudget(t *testing.T) {
	session, _ := seekTxnFixture(t)
	previous := session.app.runtimeConfig.handoverWait
	session.app.runtimeConfig.handoverWait = 300 * time.Millisecond
	t.Cleanup(func() { session.app.runtimeConfig.handoverWait = previous })

	player := &fakeSeekPlayer{ready: true, honourSeek: true, ignoreSeeks: 100}
	err := session.app.settleSeekTxn(settleTxnFor(session, player, time.Second))
	if err == nil || !strings.Contains(err.Error(), "could not settle at") {
		t.Fatalf("a player that never moved returned %v, want an unreportable position", err)
	}
	if !strings.Contains(err.Error(), "nothing was switched") || !strings.Contains(err.Error(), "The target is authorised") {
		t.Fatalf("the refusal does not say the target was authorised and nothing was switched: %v", err)
	}
	if player.position != 0 {
		t.Fatalf("the player moved to %s although every request was dropped", player.position)
	}
}

// TestSettleSeekTellsAMissedTargetFromAnUnreportableOne keeps the two failures
// apart: a player that moved and missed is a settle timeout, while a player that
// never moved at all is a position the engine would not report, which the entry
// shows as an execution refusal rather than a wrong window.
func TestSettleSeekTellsAMissedTargetFromAnUnreportableOne(t *testing.T) {
	session, _ := seekTxnFixture(t)
	previous := session.app.runtimeConfig.handoverWait
	session.app.runtimeConfig.handoverWait = 300 * time.Millisecond
	t.Cleanup(func() { session.app.runtimeConfig.handoverWait = previous })

	player := &fakeSeekPlayer{ready: true, honourSeek: true, missBy: 500 * time.Millisecond}
	err := session.app.settleSeekTxn(settleTxnFor(session, player, time.Second))
	if err == nil || !strings.Contains(err.Error(), "did not settle on the target") {
		t.Fatalf("a player that moved but missed returned %v, want a settle timeout", err)
	}
	if strings.Contains(err.Error(), "could not settle at") {
		t.Fatalf("a player that moved was called unreportable: %v", err)
	}
}

// TestShutdownWaitsForAnOpeningPlayer is the case the interleaving scenario
// did not cover: the session closes while a replacement player is still being
// opened. The player must not outlive the session, and shutdown must not
// return before the work it stopped has given its resources back.
func TestShutdownWaitsForAnOpeningPlayer(t *testing.T) {
	session, opened := seekTxnFixture(t)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	session.app.openSeek = func(recording dvr.Recording) (desktopPlayer, error) {
		entered <- struct{}{}
		<-release
		player := &fakeSeekPlayer{name: recording.FileName(), ready: true, honourSeek: true}
		*opened = append(*opened, player)
		return player, nil
	}
	if err := session.app.startSeekTxn(session.items, 6*time.Second); err != nil {
		t.Fatalf("the transaction did not start: %v", err)
	}
	<-entered
	txn := session.app.seekInFlight()

	closed := make(chan struct{})
	go func() {
		if !session.app.shutdownReplayTxn() {
			t.Error("the closing session gave up waiting for the preparation to return")
		}
		close(closed)
	}()
	select {
	case <-txn.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not cancel replay preparation")
	}
	select {
	case <-closed:
		t.Fatal("the session closed while a player was still being opened")
	case <-time.After(300 * time.Millisecond):
	}
	if open, _ := session.app.leaseStats(); open != 1 {
		t.Errorf("the opening player held %d leases after cancellation, want 1", open)
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the session did not close after the player opened")
	}

	if !allClosed(*opened) {
		t.Fatal("a player opened after the session asked to close was left open")
	}
	if owner := session.app.seekInFlight(); owner != nil {
		t.Fatalf("a transaction is still registered after the session closed: %s", owner.event)
	}
	if pending := session.app.releaseLeases(); len(pending) > 0 {
		t.Fatalf("leases were left open after the session closed: %v", pending)
	}
}

// TestShutdownWaitsPastTheBudgetForAnOpeningPlayer pins the closing rule: the
// budget is when the wait gets reported, not when the buffers may be destroyed.
// A preparation that is still inside an engine call keeps running, and the
// session waits for it to return instead of closing the buffer it is reading.
func TestShutdownWaitsPastTheBudgetForAnOpeningPlayer(t *testing.T) {
	session, opened := seekTxnFixture(t)
	release := make(chan struct{})
	entered := make(chan struct{})
	session.app.openSeek = func(recording dvr.Recording) (desktopPlayer, error) {
		close(entered)
		<-release
		player := &fakeSeekPlayer{name: recording.FileName(), ready: true}
		*opened = append(*opened, player)
		return player, nil
	}
	if err := session.app.startSeekTxn(session.items, 7*time.Second); err != nil {
		t.Fatalf("the transaction did not start: %v", err)
	}
	<-entered

	closed := make(chan struct{})
	go func() {
		session.app.shutdownReplayTxn()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("the close returned while a player was still opening")
	case <-time.After(seekShutdownWait + 400*time.Millisecond):
	}

	close(release)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the close did not return after the opening finished")
	}
	for _, player := range *opened {
		if !player.closed {
			t.Fatal("a player opened after the close began was left open")
		}
	}
}

// TestAClosedSessionDoesNotWaitForADrawingThreadItIsBlocking is the deadlock
// case: a window closes while a transaction is preparing, so the drawing thread
// stops the transaction and waits for it, while the transaction is waiting for
// the drawing thread to run its next step. Bounded dispatch breaks the cycle:
// the step gives up, the preparation ends, and the close can finish.
func TestAClosedSessionDoesNotWaitForADrawingThreadItIsBlocking(t *testing.T) {
	session, opened := seekTxnFixture(t)
	blocked := make(chan struct{})
	dispatching := make(chan struct{})
	var firstDispatch sync.Once
	defer close(blocked)
	session.app.seekMain = func(func()) {
		// This is what mygoRunOnMain does: it waits for the drawing thread to
		// run the callback. Here the drawing thread is inside the close that
		// waits for this transaction, so the post itself never returns.
		firstDispatch.Do(func() { close(dispatching) })
		<-blocked
	}
	if err := session.app.startSeekTxn(session.items, 7*time.Second); err != nil {
		t.Fatalf("the transaction did not start: %v", err)
	}
	select {
	case <-dispatching:
	case <-time.After(10 * time.Second):
		t.Fatal("the transaction did not reach the drawing thread")
	}

	start := time.Now()
	if !session.app.shutdownReplayTxn() {
		t.Fatal("the close reported that it could not stop the transaction")
	}
	if elapsed := time.Since(start); elapsed > 3*seekDispatchWait {
		t.Fatalf("the close waited %s for a step the drawing thread could not run", elapsed)
	}
	for _, player := range *opened {
		if !player.closed {
			t.Fatal("a player opened by the stopped transaction stayed open")
		}
	}
	if report, ok := session.app.lastReport(); !ok || report.Phase != replayRolledBack {
		t.Fatalf("the stopped transaction ended as %q, want rolled back", report.Phase)
	}
}

// TestAStoppedTransactionDoesNotTouchAQueuedStep is the first edge: a step is
// posted, the session stops the transaction and closes its players, and only
// then does the posted callback run. It must not pause, seek or play a player
// that has been given back.
func TestAStoppedTransactionDoesNotTouchAQueuedStep(t *testing.T) {
	session, _ := seekTxnFixture(t)
	player := &fakeSeekPlayer{ready: true, honourSeek: true}
	txn := settleTxnFor(session, player, time.Second)
	session.app.seek = txn

	queued := make(chan func(), 1)
	session.app.seekMain = func(fn func()) { queued <- fn }
	previousWait := session.app.runtimeConfig.handoverWait
	session.app.runtimeConfig.handoverWait = 200 * time.Millisecond
	defer func() { session.app.runtimeConfig.handoverWait = previousWait }()
	err := session.app.settleSeekTxn(txn)
	if err == nil || !strings.Contains(err.Error(), "did not run the seek step") {
		t.Fatalf("a step the session never ran produced %v", err)
	}

	session.app.abortSeekTxn(txn, "the session is closing")
	select {
	case fn := <-queued:
		fn()
	case <-time.After(10 * time.Second):
		t.Fatal("the drawing step was not queued")
	}
	if player.pauses != 0 || player.seeks != 0 || player.plays != 0 {
		t.Fatalf("a queued step touched a stopped transaction's player: paused %d, seeks %d, plays %d",
			player.pauses, player.seeks, player.plays)
	}
	if !player.closed {
		t.Fatal("the stopped transaction's player was left open")
	}
}

// TestAStopWaitsForAStepThatIsUsingItsPlayer is the second edge: the step is
// already inside the player when the session decides to stop. The stop waits
// for the call rather than closing the player under it.
func TestAStopWaitsForAStepThatIsUsingItsPlayer(t *testing.T) {
	session, _ := seekTxnFixture(t)
	player := &fakeSeekPlayer{
		ready:       true,
		honourSeek:  true,
		seekStarted: make(chan struct{}),
		seekRelease: make(chan struct{}),
	}
	txn := settleTxnFor(session, player, time.Second)
	session.app.seek = txn
	previousWait := session.app.runtimeConfig.handoverWait
	session.app.runtimeConfig.handoverWait = 5 * time.Second
	defer func() { session.app.runtimeConfig.handoverWait = previousWait }()

	done := make(chan struct{})
	go func() {
		session.app.settleSeekTxn(txn)
		close(done)
	}()
	<-player.seekStarted

	stopped := make(chan struct{})
	go func() {
		session.app.abortSeekTxn(txn, "the session is closing")
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Fatal("the stop returned while a step was still inside the player")
	case <-time.After(200 * time.Millisecond):
	}

	close(player.seekRelease)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the stop did not return after the step finished")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the canceled settle did not finish")
	}
	if !player.closed {
		t.Fatal("the stopped transaction's player was left open")
	}
}

// TestAStopWaitsForAPictureCheckThatIsReading is the third edge: the picture
// check asks the player whether it is ready, and a stop must not close the
// player while that question is being asked. The check runs inside the same
// lock a stop takes, so the stop waits for the answer.
func TestAStopWaitsForAPictureCheckThatIsReading(t *testing.T) {
	session, _ := seekTxnFixture(t)
	player := &fakeSeekPlayer{
		ready:        true,
		readyStarted: make(chan struct{}),
		readyRelease: make(chan struct{}),
	}
	txn := settleTxnFor(session, player, time.Second)
	session.app.seek = txn
	// Use the player's own answer: this test is about reading it under the
	// lock, not about the seam that stands in for a picture.
	session.app.seekStarted = nil
	previousWait := session.app.runtimeConfig.handoverWait
	session.app.runtimeConfig.handoverWait = 10 * time.Second
	defer func() { session.app.runtimeConfig.handoverWait = previousWait }()

	checked := make(chan error, 1)
	go func() { checked <- session.app.waitSeekPlayers(txn) }()
	select {
	case err := <-checked:
		t.Fatalf("the picture check returned before reading the player: %v", err)
	case <-player.readyStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("the picture check never asked the player whether it was ready")
	}

	stopped := make(chan struct{})
	go func() {
		session.app.abortSeekTxn(txn, "the session is closing")
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Fatal("the stop returned while the picture check was reading the player")
	case <-time.After(200 * time.Millisecond):
	}

	close(player.readyRelease)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the stop did not return after the check finished")
	}
	if !player.closed {
		t.Fatal("the stopped transaction's player was left open")
	}
	// The answer itself was read while the player was still open, so it may
	// well be a success; what matters is that the stop waited for it and then
	// gave the player back.
	<-checked
}

// TestWaitingForAPictureAsksForFrames covers the repair for a paused stage.
// The replacement only produces its first frame when the window draws, and a
// paused stage stops the window from drawing on its own; the wait therefore
// asks for a frame on every poll and stops asking the moment the picture
// arrives.
func TestWaitingForAPictureAsksForFrames(t *testing.T) {
	session, _ := seekTxnFixture(t)
	var frames atomic.Int64
	session.app.requestFrame = func() { frames.Add(1) }
	player := &fakeSeekPlayer{ready: true, readyStarted: make(chan struct{}), readyRelease: make(chan struct{})}
	txn := settleTxnFor(session, player, time.Second)
	session.app.seek = txn
	session.app.seekStarted = nil

	done := make(chan error, 1)
	go func() { done <- session.app.waitSeekPlayers(txn) }()
	select {
	case <-player.readyStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("the picture check never asked the player whether it was ready")
	}
	if frames.Load() == 0 {
		t.Fatal("the picture check asked for no frame while it waited")
	}
	close(player.readyRelease)
	if err := <-done; err != nil {
		t.Fatalf("the picture arrived, yet the check failed: %v", err)
	}
	settled := frames.Load()
	time.Sleep(500 * time.Millisecond)
	if frames.Load() != settled {
		t.Fatalf("the check asked for %d more frames after it returned", frames.Load()-settled)
	}
}

// TestAFailedPictureWaitStopsAskingForFrames is the other end of the same
// lifecycle: when the budget runs out the wait stops, it does not keep the
// window awake for the rest of the session.
func TestAFailedPictureWaitStopsAskingForFrames(t *testing.T) {
	session, _ := seekTxnFixture(t)
	var frames atomic.Int64
	session.app.requestFrame = func() { frames.Add(1) }
	player := &fakeSeekPlayer{ready: false}
	txn := settleTxnFor(session, player, time.Second)
	session.app.seek = txn
	session.app.seekStarted = nil
	previousWait := session.app.runtimeConfig.handoverWait
	session.app.runtimeConfig.handoverWait = 400 * time.Millisecond
	defer func() { session.app.runtimeConfig.handoverWait = previousWait }()

	if err := session.app.waitSeekPlayers(txn); err == nil {
		t.Fatal("the picture never arrived, yet the check passed")
	}
	waited := frames.Load()
	if waited == 0 {
		t.Fatal("the failing wait asked for no frame at all")
	}
	time.Sleep(500 * time.Millisecond)
	if frames.Load() != waited {
		t.Fatalf("the failed wait asked for %d more frames after it returned", frames.Load()-waited)
	}
}

func TestEnteringReplayIsNotWiredIntoTheProduct(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("listing the package: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("no Go files were found, so the guard checked nothing")
	}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "_scenario.go") {
			continue
		}
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		// A call is spelled through the receiver; the declaration in
		// replay_enter.go is the function itself and must stay.
		if strings.Contains(string(source), "a.startEnterReplayTxn(") {
			t.Errorf("%s calls startEnterReplayTxn; entering replay from live is not a product capability (P16.4g)", path)
		}
	}
}

// The same closure says there is no default lag: a refused entry must not leave
// a transaction behind. This pins the observable half of that rule — the refusal
// is a sentence, and nothing started.
func TestARefusedSeekStartsNothing(t *testing.T) {
	a := &appState{stageState: stageState{
		items: []*item{{}},
	}, replayState: replayState{
		seekText: "0",
	}}
	note := a.requestReplaySeek()
	if note == "" {
		t.Fatal("a refused request produced no sentence")
	}
	if !strings.Contains(note, "is not buffering") {
		t.Fatalf("the refusal should name what is missing: %q", note)
	}
	a.seekMu.Lock()
	started := a.seek != nil
	a.seekMu.Unlock()
	if started {
		t.Fatal("a refused request left a transaction behind")
	}
}

// A zero offset is a claim like any other, so nothing may substitute one when
// the evidence is absent: an entry with no buffer, and an entry with no sources,
// must both be refused rather than planned against a default target.
func TestZeroIsNotADefaultTarget(t *testing.T) {
	if _, err := (&appState{}).planReplayEntry(nil, 0, true); err == nil {
		t.Fatal("planning an entry with no sources succeeded")
	}
	if _, err := (&appState{stageState: stageState{
		items: []*item{{}},
	}}).planReplayEntry([]*item{{}}, 0, false); err == nil {
		t.Fatal("planning an entry with no buffer succeeded")
	}
}

func TestMediaFromEventMovesByTheOffset(t *testing.T) {
	cases := []struct {
		name   string
		event  time.Duration
		offset time.Duration
		want   time.Duration
	}{
		{"on the event", 10 * time.Second, 0, 10 * time.Second},
		{"content ahead", 10 * time.Second, -2 * time.Second, 8 * time.Second},
		{"content behind", 10 * time.Second, 3 * time.Second, 13 * time.Second},
		{"at the origin", 0, 0, 0},
	}
	for _, test := range cases {
		got, err := mediaFromEvent(test.event, test.offset)
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		if got != test.want {
			t.Fatalf("%s: %s, want %s", test.name, got, test.want)
		}
	}
}

func TestMediaFromEventRefusesBeforeTheStart(t *testing.T) {
	_, err := mediaFromEvent(time.Second, -2*time.Second)
	if !errors.Is(err, errBeforeStart) {
		t.Fatalf("err = %v, want the before-start refusal", err)
	}
}

func TestMediaFromEventRefusesOverflow(t *testing.T) {
	_, err := mediaFromEvent(time.Duration(1<<62), time.Duration(1<<62))
	if err == nil {
		t.Fatal("an overflowing target must be refused")
	}
}

func TestEventFromMediaIsTheInverse(t *testing.T) {
	media, err := mediaFromEvent(9*time.Second, -2*time.Second)
	if err != nil {
		t.Fatalf("forward: %v", err)
	}
	event, err := eventFromMedia(media, -2*time.Second)
	if err != nil {
		t.Fatalf("backward: %v", err)
	}
	if event != 9*time.Second {
		t.Fatalf("round trip = %s, want 9s", event)
	}
}

func TestEventFromMediaKeepsNegativeMediaOnTheClock(t *testing.T) {
	// A window that starts before the media origin is still a real window on a
	// stream that began earlier; the conversion reports where it sits rather
	// than hiding the range.
	event, err := eventFromMedia(-time.Second, -3*time.Second)
	if err != nil {
		t.Fatalf("conversion: %v", err)
	}
	if event != 2*time.Second {
		t.Fatalf("event = %s, want 2s", event)
	}
}

func TestShutdownDoesNotAbortACommittedTransaction(t *testing.T) {
	// The commit owns the installed players. A shutdown that waited for its
	// final cleanup would block the drawing thread the cleanup needs.
	txn := &seekTxn{committed: true}
	app := &appState{replayState: replayState{
		seek: txn,
	}}
	if !app.shutdownReplayTxn() {
		t.Fatal("a committed transaction was reported as unfinished")
	}
	if txn.stopped {
		t.Fatal("shutdown marked a committed transaction as stopped")
	}
}

func TestShutdownBetweenCommitAndOldReleaseDoesNotWait(t *testing.T) {
	// Pause the commit after it has installed its resources but before it
	// releases the previous players, then close. A shutdown that waited here
	// would deadlock against the commit's drawing-thread release.
	session, opened := seekTxnFixture(t)
	previous := make([]*fakeSeekPlayer, 0, len(session.items))
	for _, it := range session.items {
		player := &fakeSeekPlayer{name: string(it.source.ID), ready: true}
		it.player = player
		previous = append(previous, player)
	}
	reached := make(chan struct{})
	resume := make(chan struct{})
	resumed := false
	defer func() {
		if !resumed {
			close(resume)
		}
	}()
	session.app.afterSeekCommit = func() {
		close(reached)
		<-resume
	}
	if err := session.app.startSeekTxn(session.items, 6*time.Second); err != nil {
		t.Fatalf("starting: %v", err)
	}
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the commit did not reach the interleaving point")
	}
	closed := make(chan bool, 1)
	go func() { closed <- session.app.shutdownReplayTxn() }()
	select {
	case ok := <-closed:
		if !ok {
			t.Fatal("shutdown reported the committed transaction unfinished")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown waited for a committed transaction")
	}
	txn := session.app.seekInFlight()
	if txn == nil {
		t.Fatal("the transaction lost its slot before cleanup completed")
	}
	select {
	case <-txn.done:
		t.Fatal("the transaction finished before the installed commit was finalized")
	case <-time.After(seekDispatchWait + 100*time.Millisecond):
	}
	close(resume)
	resumed = true
	select {
	case <-txn.done:
	case <-time.After(2 * seekDispatchWait):
		t.Fatal("the installed commit did not finish")
	}
	waitSeekTxn(t, session.app)
	if report, ok := session.app.lastReport(); !ok || report.Phase != replayCommitted {
		t.Fatalf("the installed transaction did not publish its commit: %+v", report)
	}
	if open, given := session.app.leaseStats(); open != 2 || given != 2 {
		t.Fatalf("leases open=%d given=%d after the interleaving, want 2 and 2", open, given)
	}
	for _, player := range previous {
		if !player.closed {
			t.Fatalf("the previous player %s stayed open after the commit", player.name)
		}
	}
	for _, player := range *opened {
		if player.closed {
			t.Fatalf("%s was closed after a committed transaction", player.name)
		}
	}
}
