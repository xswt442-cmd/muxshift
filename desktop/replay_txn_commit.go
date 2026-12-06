package main

import (
	"fmt"
	"sync"
	"time"

	"github.com/xswt442-cmd/muxshift/core/dvr"
)

// recheckTxn confirms the transaction's own evidence is still true. A seek has
// a replay seat to confirm: the item still shows the recording the plan was
// built from. An entry has no seat yet, so it confirms the frozen entry plan
// against the live stage it was planned from. Both run in the same drawing-
// thread step that installs the new resources, so nothing can move between the
// confirmation and the installation.
func (a *appState) recheckTxn(txn *seekTxn) error {
	for _, step := range txn.steps {
		if step.item.handover != nil {
			return fmt.Errorf("%s: a player replacement is still in progress", a.name(step.item))
		}
	}
	if txn.kind == replayKindEnter {
		return a.recheckReplayEntry(txn.entry)
	}
	return a.revalidateSeekTxn(txn)
}

// revalidateSeekTxn asks the live session again, now that the recordings exist:
// every source must still be reading the buffer and the player the plan was made
// for, and the plan rebuilt from the files that were cut must still describe the
// session. A plan that no longer holds means some other operation got there
// first, and the only honest answer is to give the new files back.
func (a *appState) revalidateSeekTxn(txn *seekTxn) error {
	current := make([]dvr.SeekSource, 0, len(txn.steps))
	for _, step := range txn.steps {
		if step.item.generation != step.generation {
			return fmt.Errorf("%s: the player was replaced while its recording was being prepared", a.name(step.item))
		}
		if a.runnerFor(step.item) != step.runner {
			return fmt.Errorf("%s: the replay buffer was replaced while its recording was being prepared", a.name(step.item))
		}
		live, err := a.replaySeekSource(step.item, txn.event)
		if err != nil {
			return err
		}
		if live.Instance != step.recording.BufferInstance || live.Epoch != step.recording.SourceMediaEpoch {
			return fmt.Errorf("%s: the buffer moved to a new instance or epoch while its recording was being prepared", a.name(step.item))
		}
		live.Recording = step.recording
		live.Range = dvr.Range{Start: step.recording.StartBufferTime, End: step.recording.EndBufferTime, Epoch: step.recording.SourceMediaEpoch}
		live.Anchor = step.anchor
		current = append(current, live)
	}
	return txn.prepared.Matches(current)
}

// commitSeekTxn makes the prepared players the items' own, and only then gives
// the previous players and leases back. The order is what keeps the picture on
// the stage: from the main-thread step on, each item draws its new player, so
// nothing a viewer sees is ever left without one.
func (a *appState) commitSeekTxn(txn *seekTxn) {
	type released struct {
		player desktopPlayer
		lease  *dvr.Lease
	}
	var refusal error
	finished := make(chan struct{})
	// Everything the commit depends on is checked in the same drawing-thread
	// step that installs the new resources. Checking source by source while
	// installing them would leave the first source committed when the second
	// one turns out to have moved; checking everything first and installing
	// afterwards is what makes the commit all-or-nothing.
	ran := a.seekOnMain(nil, func() {
		defer close(finished)
		// The decision to commit and the installation it authorises happen under
		// the same lock. Ownership cannot change between "this transaction still
		// owns the session" and the step that acts on it, and the slot is given
		// up as part of the same critical section, so a transaction that lost it
		// cannot install anything or clear whoever took its place.
		a.seekMu.Lock()
		if a.seek != txn || txn.stopped {
			a.seekMu.Unlock()
			refusal = fmt.Errorf("this replay transaction no longer owns the session")
			return
		}
		if err := a.recheckTxn(txn); err != nil {
			a.seekMu.Unlock()
			refusal = err
			return
		}
		previous := make([]released, 0, len(txn.steps))
		for _, step := range txn.steps {
			it := step.item
			previous = append(previous, released{player: it.player, lease: it.replayLease})
			recording := step.recording
			anchor := step.anchor
			it.player = step.player
			it.replayLease = step.lease
			it.replay = &recording
			it.replayAnchor = &anchor
			it.replayAnchorErr = nil
			it.generation++
			// The item now owns these resources. Clearing the step under the
			// same lock means a closing session cannot close or release them a
			// second time.
			step.player = nil
			step.lease = nil
		}
		txn.committed = true
		// The slot stays held until the account is published: a caller that
		// looked while the commit was finishing must not see the slot free and
		// then read the previous transaction's "preparing" line.
		a.seekMu.Unlock()
		a.apply()
		for i, old := range previous {
			if video := rawPlayer(old.player); video != nil {
				a.retireMediaOnMain([]pendingClose{{player: video, lease: old.lease}}, nil, nil)
				previous[i] = released{}
			}
		}
		if a.afterSeekCommit != nil {
			a.afterSeekCommit()
		}
		// An installed commit owns finalization even if the dispatch wait expires.
		for _, old := range previous {
			a.closeReplayPlayer(old.player, old.lease)
		}
		logf("seek", "committed %d recording(s) for event %s; each player is on the file cut for it, and the target sits %s into that file",
			len(txn.steps), shortDuration(txn.event), shortDuration(deepestPosition(txn.prepared)))
		txn.noticeOnce.Do(func() { a.publishReport(txn.reportFor(replayCommitted, "")) })
		a.clearSeek(txn)
	})
	if !ran {
		a.abortSeekTxn(txn, "the session did not run the commit step in time")
		a.seekMu.Lock()
		committed := txn.committed
		a.seekMu.Unlock()
		if committed {
			<-finished
		}
		return
	}
	if refusal != nil {
		a.abortSeekTxn(txn, refusal.Error())
		return
	}
}

// abortSeekTxn gives back every file and player the attempt took. The items keep
// the players and leases they had, because the commit is the only step that
// replaces them.
// seekShutdownWait is how long a closing session waits for the work it stopped
// to return. The work may be inside a cut, an ffprobe or a player open; it is
// bounded so a closing window does not hang on an engine call.
const seekShutdownWait = 2 * time.Second

// shutdownReplayTxn stops a transaction that is still preparing and waits for
// the work it started to return. A closing session runs this before it closes
// the buffers those files were cut from, so a player opened at the last moment
// is given back instead of outliving the session.
//
// The budget is a reporting threshold, not a licence to close underneath the
// work: the goroutine may be inside a cut, an ffprobe or a player open, and it
// still holds the buffer those calls read. Once the budget has passed the
// waiting is logged and continues, because destroying a buffer while a
// preparation is still reading it is worse than a slow close.
func (a *appState) shutdownReplayTxn() bool {
	txn := a.seekInFlight()
	if txn == nil {
		return true
	}
	a.seekMu.Lock()
	committed := txn.committed
	a.seekMu.Unlock()
	if committed {
		// The commit already owns the new resources. Waiting here would hold the
		// drawing thread while the commit waits to close the previous players on
		// that same thread; the commit finishes its own cleanup and publishes
		// the account.
		return true
	}
	a.abortSeekTxn(txn, "the session is closing")
	start := time.Now()
	if a.awaitSeekTxn(txn, seekShutdownWait) {
		return true
	}
	logf("seek", "the replay preparation is still running %s after the session closed; waiting for it to return before the buffers go", seekShutdownWait)
	<-txn.done
	logf("seek", "the replay preparation returned after %s, so the session can close", time.Since(start).Round(time.Millisecond))
	return true
}

// awaitSeekTxn waits for the preparing goroutine to return.
func (a *appState) awaitSeekTxn(txn *seekTxn, timeout time.Duration) bool {
	select {
	case <-txn.done:
		return true
	case <-time.After(timeout):
		return false
	}
}

// seekStep runs one drawing-thread step for a transaction while holding the
// lock that a stop takes, so a stop cannot give the player back in the middle
// of the call: either the step runs and then the stop proceeds, or the stop
// wins and the step does nothing. It reports whether the session ran the step
// at all, and whether the step was allowed to act on the player.
// stepOutcome is what one dispatch hands back. It travels on a private channel
// rather than into the caller's variables: a dispatch that times out returns
// while its callback may still be running, and the caller must not share memory
// with a callback it has stopped waiting for.
type stepOutcome struct {
	acted   bool
	started bool
	playing bool
	at      time.Duration
	frame   seekFrame
}

// seekStep runs fn on the drawing thread under the same lock a stop takes. A
// stop either waits for the call or gets there first and leaves nothing to
// call; the result comes back on its own channel, so a late callback cannot
// write into state its caller has already returned from.
func (a *appState) seekStep(txn *seekTxn, step *seekTxnStep, fn func(desktopPlayer) stepOutcome) (stepOutcome, bool) {
	var cancelled <-chan struct{}
	if txn.ctx != nil {
		cancelled = txn.ctx.Done()
	}
	results := make(chan stepOutcome, 1)
	dispatched := a.seekOnMain(cancelled, func() {
		a.seekMu.Lock()
		if txn.stopped || step.player == nil {
			a.seekMu.Unlock()
			results <- stepOutcome{}
			return
		}
		out := fn(step.player)
		a.seekMu.Unlock()
		out.acted = true
		results <- out
	})
	if !dispatched {
		if txn.ctx != nil && txn.ctx.Err() != nil {
			return stepOutcome{}, true
		}
		return stepOutcome{}, false
	}
	return <-results, true
}

func (a *appState) abortSeekTxn(txn *seekTxn, why string) {
	a.seekMu.Lock()
	if txn.committed {
		a.seekMu.Unlock()
		return
	}
	txn.stopped = true
	a.seekMu.Unlock()
	if txn.cancel != nil {
		txn.cancel()
	}
	// Take whatever the transaction still owns out of its steps under the lock,
	// then close it outside: a step reaches here at most once with resources
	// attached, whether the abort comes from the transaction itself, a newer
	// transaction taking over, or the session closing.
	type owned struct {
		player desktopPlayer
		lease  *dvr.Lease
	}
	var give []owned
	a.seekMu.Lock()
	for _, step := range txn.steps {
		if step.player == nil && step.lease == nil {
			continue
		}
		give = append(give, owned{player: step.player, lease: step.lease})
		step.player = nil
		step.lease = nil
	}
	report := txn.reportFor(replayRolledBack, why)
	a.seekMu.Unlock()
	for _, item := range give {
		a.closeReplayPlayer(item.player, item.lease)
	}
	logf("seek", "rolled back the replay for event %s: %s", shortDuration(txn.event), why)
	txn.noticeOnce.Do(func() { a.publishReport(report) })
	a.clearSeek(txn)
}

// seekInFlight returns the transaction the window is preparing, if any.
func (a *appState) seekInFlight() *seekTxn {
	a.seekMu.Lock()
	defer a.seekMu.Unlock()
	return a.seek
}

// holdsSeek reports whether this transaction is still the one in flight.
func (a *appState) holdsSeek(txn *seekTxn) bool {
	a.seekMu.Lock()
	defer a.seekMu.Unlock()
	return a.seek == txn
}

// clearSeek drops the transaction from the window's view once it is over, and
// only if it is still the transaction the window holds: a transaction that was
// replaced must not clear the one that replaced it.
func (a *appState) clearSeek(txn *seekTxn) bool {
	a.seekMu.Lock()
	defer a.seekMu.Unlock()
	if a.seek != txn {
		return false
	}
	a.seek = nil
	return true
}

// seekDispatchWait bounds how long a preparation waits for the drawing thread.
//
// The drawing thread can itself be waiting for the preparation: a window that
// closes while a transaction is preparing stops the transaction and waits for
// its work to return, and that wait happens in a close listener on the drawing
// thread. A dispatch that waited without a bound would then hold the thread the
// preparation needs, and neither side could move. Giving up after this budget
// lets the preparation end; the step it posted is guarded by the transaction's
// ownership, so it does nothing when it finally runs.
const seekDispatchWait = 2 * time.Second

// seekOnMain runs a step on the drawing thread and reports whether it ran.
// Tests replace it with a direct call, because they run without a window.
func (a *appState) seekOnMain(cancelled <-chan struct{}, fn func()) bool {
	done := make(chan struct{})
	var once sync.Once
	run := func() {
		once.Do(func() {
			fn()
			close(done)
		})
	}
	// The post itself can block: mygoRunOnMain waits for the drawing thread to
	// run the callback, and a close that is waiting for this transaction is
	// standing on that very thread. Post from a goroutine of our own so the
	// budget below applies to the post too, not only to the callback.
	go func() {
		if a.seekMain != nil {
			a.seekMain(run)
			return
		}
		mygoRunOnMain(run)
	}()
	select {
	case <-done:
		return true
	case <-cancelled:
		return false
	case <-time.After(seekDispatchWait):
		return false
	}
}

// closeReplayPlayer retires a native player with its recording lease. Decoder
// implementations without a native window can close immediately.
func (a *appState) closeReplayPlayer(player desktopPlayer, lease *dvr.Lease) {
	if video := rawPlayer(player); video != nil {
		if a.window == nil {
			a.mainDo(func() { a.closeReplayPlayerOnMain(player, lease) })
			return
		}
		// The window may be waiting for the preparation goroutine to finish.
		// Keep ownership in the queue until the callback or shutdown drains it.
		a.replayCloseMu.Lock()
		a.replayCloses = append(a.replayCloses, pendingClose{player: video, lease: lease})
		a.replayCloseMu.Unlock()
		a.window.Update(a.drainReplayCloses)
		return
	}
	if player != nil {
		player.Close()
	}
	a.releaseLease(lease, "of a closed replay player")
}

func (a *appState) closeReplayPlayerOnMain(player desktopPlayer, lease *dvr.Lease) {
	if video := rawPlayer(player); video != nil {
		a.retireMediaOnMain([]pendingClose{{player: video, lease: lease}}, nil, nil)
		return
	}
	a.closeReplayPlayer(player, lease)
}

func (a *appState) drainReplayCloses() {
	a.replayCloseMu.Lock()
	handles := a.replayCloses
	a.replayCloses = nil
	a.replayCloseMu.Unlock()
	if len(handles) != 0 {
		a.retireMediaOnMain(handles, nil, nil)
	}
}

// pendingSeekPlayer is the replacement a source is preparing, if any. The stage
// draws it under the picture the source already shows: a player that is never
// drawn never produces a frame, and this transaction waits for one.
func (a *appState) pendingSeekPlayer(it *item) desktopPlayer {
	a.seekMu.Lock()
	defer a.seekMu.Unlock()
	if a.seek == nil {
		return nil
	}
	for _, step := range a.seek.steps {
		if step.item == it {
			return step.player
		}
	}
	return nil
}

// deepestPosition is how far into its file the furthest target sits. It says how
// much work the seek step has left, and makes clear that the commit alone has
// not landed the players on the target frame.
func deepestPosition(plan dvr.SeekPlan) time.Duration {
	var deepest time.Duration
	for _, hop := range plan.Hops() {
		if hop.Position > deepest {
			deepest = hop.Position
		}
	}
	return deepest
}
