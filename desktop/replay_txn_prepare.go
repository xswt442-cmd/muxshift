package main

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/core/dvr"
)

// seekTxnStep is one source's share of a replay transaction.
type seekTxnStep struct {
	item       *item
	source     core.SourceID
	sourceName string
	runner     *dvrRunner
	generation int

	// content is the buffer time the transaction cuts at, the plan's hop for
	// this source. Everything else is derived from the file that cutting
	// produced, never from the file that was playing before.
	content time.Duration

	recording dvr.Recording
	anchor    dvr.Anchor
	alignment dvr.Alignment

	lease  *dvr.Lease
	player desktopPlayer

	// offset is where the target sits inside the file that cutting produced,
	// and settled is where the player reported it had arrived. They are two
	// different facts: the second says the player is at that position, not that
	// the frame there is on screen.
	offset   time.Duration
	settled  time.Duration
	reported time.Duration
	measured bool

	// wasPlaying is the state the player was committed in. Settling it means
	// stopping, asking for the position and letting it go again, so the state
	// it had before is restored afterwards rather than left paused.
	wasPlaying bool

	// finished makes the lease and the player be given back by exactly one
	// path: a rollback, a superseded run, or the commit that released them as
	// the previous resources.
	finished sync.Once
}

// seekTxn is one attempt to prepare a plan's files and players.
type seekTxn struct {
	event time.Duration
	plan  dvr.SeekPlan

	// kind names the request this transaction executes. A seek starts from a
	// stage that is already replaying; an entry starts from the live stage.
	// The preparation, settlement, commit and rollback are shared, but the
	// account and the identity snapshot are not: an entry's stage was live,
	// so it cannot be confirmed with the rules that confirm a replay seat.
	kind replayKind

	// prepared is the plan rebuilt from the recordings that were really cut.
	// The transaction commits only while that plan still matches the session.
	prepared dvr.SeekPlan

	// entry is the frozen evidence an entry was planned from. A seek confirms
	// the replay seat it already has; an entry has no seat yet, so the commit
	// confirms this plan against the live stage instead.
	entry *entryPlan

	// id ties every report about this transaction to the same attempt.
	id uint64

	// noticeOnce keeps one account per transaction: the first ending wins, and
	// a later abort of the same transaction cannot rewrite it.
	noticeOnce sync.Once
	// stopped is set by abortSeekTxn. A drawing-thread step that was posted
	// before the stop still runs after it, and must then do nothing.
	stopped bool
	// committed marks the point where the items own the prepared resources.
	// From then on an abort must not give them back as if the transaction had
	// failed; the slot is still held until the final account is published.
	committed bool

	steps []*seekTxnStep

	// done is closed when the preparing goroutine has returned. A closing
	// session waits on it so the files and players the work opened are given
	// back before the buffers they were cut from are closed.
	done chan struct{}

	// ctx bounds the work this transaction started: stopping it cancels a
	// probe or an open that is still running, so a closing session does not
	// have to wait for a call that no longer matters.
	ctx    context.Context
	cancel context.CancelFunc
}

// stepFor returns the step preparing a source, or nil when the transaction does
// not cover it.
func (txn *seekTxn) stepFor(source core.SourceID) *seekTxnStep {
	for _, step := range txn.steps {
		if step.source == source {
			return step
		}
	}
	return nil
}

// startSeekTxn decides whether the event time may be replayed, and starts
// preparing the files and players it needs. It returns as soon as the work is
// off the caller's thread; progress goes to the log, and a failure leaves the
// sources untouched.
func (a *appState) startSeekTxn(items []*item, event time.Duration) (err error) {
	// Every refusal is its own account: a request that never became a
	// transaction is still something a surface may have to explain.
	defer func() {
		if err != nil {
			a.publishReport(replayReport{ID: replaySeq.Add(1), Event: event, Phase: replayRefused, Reason: err.Error()})
		}
	}()
	if len(items) == 0 {
		return fmt.Errorf("no source was offered for the replay seek")
	}
	a.seekStart.Lock()
	defer a.seekStart.Unlock()

	a.seekMu.Lock()
	busy := a.seek != nil
	a.seekMu.Unlock()
	if busy {
		return fmt.Errorf("a replay is already being prepared; wait for it to finish")
	}

	plan, err := a.planReplaySeek(event, items)
	if err != nil {
		return err
	}
	txn := &seekTxn{event: event, plan: plan, done: make(chan struct{}), id: replaySeq.Add(1)}
	txn.ctx, txn.cancel = context.WithCancel(context.Background())
	for _, hop := range plan.Hops() {
		it, _, err := a.itemBySource(hop.Source)
		if err != nil {
			txn.cancel()
			return err
		}
		runner := a.runnerFor(it)
		if runner == nil {
			txn.cancel()
			return fmt.Errorf("%s has no replay buffer to cut from", a.name(it))
		}
		source, err := a.replaySeekSource(it, event)
		if err != nil {
			txn.cancel()
			return err
		}
		txn.steps = append(txn.steps, &seekTxnStep{
			item:       it,
			source:     it.source.ID,
			sourceName: a.name(it),
			runner:     runner,
			generation: it.generation,
			content:    hop.Content,
			alignment:  source.Alignment,
		})
	}

	a.seekMu.Lock()
	a.seek = txn
	a.seekMu.Unlock()
	a.publishReport(txn.reportFor(replayPreparing, ""))
	go func() {
		defer close(txn.done)
		a.prepareSeekTxn(txn)
	}()
	return nil
}

// prepareSeekTxn cuts one recording per source, opens a player on each, and
// commits only once every player has a picture and the authorisation still
// describes the session. Every exit either commits or gives back what it took.
func (a *appState) prepareSeekTxn(txn *seekTxn) {
	// An entry's evidence is confirmed before anything is cut: a stage that
	// moved between planning and preparation spends no files on a decision that
	// no longer holds. A seek has nothing to confirm yet at this point; its
	// plan is rebuilt from the recordings and checked at the commit.
	if txn.kind == replayKindEnter {
		if err := a.recheckReplayEntryOnMain(txn); err != nil {
			a.abortSeekTxn(txn, err.Error())
			return
		}
	}
	for _, step := range txn.steps {
		// Ownership is re-read between sources: a newer transaction or a closing
		// session gives the work back instead of spending more files on it.
		if !a.holdsSeek(txn) {
			a.abortSeekTxn(txn, "another replay transaction took the session over")
			return
		}
		recording, lease, err := step.runner.recordAndHold(step.content)
		if err != nil {
			a.abortSeekTxn(txn, fmt.Sprintf("cut %s at %s: %v", step.sourceName, shortDuration(step.content), err))
			return
		}
		a.tookLease()

		// The preparation owns the lease until it can hand off a complete
		// player and lease together. Cancellation may race a native open.
		anchor, anchorErr := measureRecordingAnchorIn(txn.ctx, recording)
		if anchorErr != nil {
			a.releaseLease(lease, "of an unprepared replay")
			a.abortSeekTxn(txn, fmt.Sprintf("measure %s: %v", recording.FileName(), anchorErr))
			return
		}
		if txn.ctx.Err() != nil || !a.holdsSeek(txn) {
			a.releaseLease(lease, "of a canceled replay")
			a.abortSeekTxn(txn, "the session stopped preparing the replacement")
			return
		}

		player, err := a.openSeekPlayer(txn, recording)
		if err != nil {
			a.releaseLease(lease, "of a replay player that could not open")
			a.abortSeekTxn(txn, fmt.Sprintf("open %s: %v", recording.FileName(), err))
			return
		}
		a.seekMu.Lock()
		owned := a.seek == txn && !txn.stopped
		if owned {
			step.recording = recording
			step.anchor = anchor
			step.player = player
			step.lease = lease
		}
		a.seekMu.Unlock()
		if !owned {
			a.closeReplayPlayer(player, lease)
			a.abortSeekTxn(txn, "the session gave up while a replacement was opening")
			return
		}
	}

	// The cuts took time. An entry still has to be the same entry: the stage it
	// came from may have been paused, replaced or realigned meanwhile.
	if txn.kind == replayKindEnter {
		if err := a.recheckReplayEntryOnMain(txn); err != nil {
			a.abortSeekTxn(txn, err.Error())
			return
		}
	}
	prepared, err := dvr.PlanSeek(txn.event, seekTxnSources(txn))
	if err != nil {
		a.abortSeekTxn(txn, fmt.Sprintf("the cut recordings do not authorise the target: %v", err))
		return
	}
	// The plan is rebuilt from the files that were really cut, so it has to
	// agree with where those files start: the target sits at the cut's own
	// offset into the file, which is zero only when the cut began on the target
	// frame. A disagreement means the file and the plan describe different cuts.
	for _, hop := range prepared.Hops() {
		step := txn.stepFor(hop.Source)
		if step == nil {
			a.abortSeekTxn(txn, fmt.Sprintf("%s: the rebuilt plan names a source the transaction did not prepare", hop.Source))
			return
		}
		want := step.content - step.recording.StartBufferTime
		if hop.Position != want {
			a.abortSeekTxn(txn, fmt.Sprintf("%s: the file starts at %s, so the target sits at %s into it, not at %s",
				hop.Source, shortDuration(step.recording.StartBufferTime), shortDuration(want), shortDuration(hop.Position)))
			return
		}
		a.seekMu.Lock()
		step.offset = hop.Position
		a.seekMu.Unlock()
	}
	txn.prepared = prepared

	logf("seek", "prepared %d recording(s) for event %s; waiting for every replacement to show a picture",
		len(txn.steps), shortDuration(txn.event))
	if err := a.waitSeekPlayers(txn); err != nil {
		a.abortSeekTxn(txn, err.Error())
		return
	}
	// Position the replacements before the commit, while the players that are on
	// screen still exist: a player that never reaches its position can then be
	// given back with the rest of the transaction instead of leaving the session
	// on a file that cannot show the requested moment.
	if err := a.settleSeekTxn(txn); err != nil {
		a.abortSeekTxn(txn, err.Error())
		return
	}
	if a.beforeSeekCommit != nil {
		a.beforeSeekCommit()
	}
	a.commitSeekTxn(txn)
}

// seekTxnSources is what the transaction itself asks the contract: one source
// per cut file, with that file's own identity, range and measured anchor.
func seekTxnSources(txn *seekTxn) []dvr.SeekSource {
	sources := make([]dvr.SeekSource, 0, len(txn.steps))
	for _, step := range txn.steps {
		sources = append(sources, dvr.SeekSource{
			Source:           step.recording.Source,
			Epoch:            step.recording.SourceMediaEpoch,
			Instance:         step.recording.BufferInstance,
			Range:            dvr.Range{Start: step.recording.StartBufferTime, End: step.recording.EndBufferTime, Epoch: step.recording.SourceMediaEpoch},
			Anchor:           step.anchor,
			Alignment:        step.alignment,
			Recording:        step.recording,
			PlayerGeneration: uint64(step.generation),
		})
	}
	return sources
}

// openSeekPlayer opens the file a recording published. The test seam stands in
// for a window; production opens the file on the drawing thread.
func (a *appState) openSeekPlayer(txn *seekTxn, recording dvr.Recording) (desktopPlayer, error) {
	if a.openSeek != nil {
		return a.openSeek(recording)
	}
	var player desktopPlayer
	var err error
	accepting := true
	a.seekOnMain(txn.ctx.Done(), func() {
		a.seekMu.Lock()
		defer a.seekMu.Unlock()
		if accepting && !txn.stopped {
			opened, openErr := a.openReplayFile(recording.Path)
			if opened != nil {
				player = opened
			}
			err = openErr
		}
	})
	a.seekMu.Lock()
	defer a.seekMu.Unlock()
	accepting = false
	if err != nil {
		return nil, err
	}
	if player == nil {
		if err := txn.ctx.Err(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("the session did not open the replay player within %s", seekDispatchWait)
	}
	return player, nil
}

// seekPlayerStarted reports whether a replacement player has a picture to show.
func (a *appState) seekPlayerStarted(player desktopPlayer) bool {
	if player == nil {
		return false
	}
	if a.seekStarted != nil {
		return a.seekStarted(player)
	}
	return player.Ready() && !player.Buffering()
}

// seekSettleTolerance is how far from the requested position a player may be
// and still count as having arrived. It is the same tolerance the sampling
// checks use: roughly a frame at 30fps plus the engine's own reporting step.
const seekSettleTolerance = 40 * time.Millisecond

// settleSeekTxn asks every replacement for the target position inside its own
// file and waits until each reports a position close to it. It runs before the
// commit so that a player which never arrives is rolled back with the rest of
// the transaction.
//
// What this proves is a position, not a picture: the player reports where it
// was asked to go, and the engine has no reliable way to say that the frame at
// that position is the one on screen. The transaction therefore records the
// position each player actually reported, together with what was requested and
// what is left between them, and never claims a confirmed frame.
func (a *appState) settleSeekTxn(txn *seekTxn) error {
	opened := make([]time.Duration, 0, len(txn.steps))
	for _, step := range txn.steps {
		target := step.offset
		out, dispatched := a.seekStep(txn, step, func(player desktopPlayer) stepOutcome {
			at := player.Position()
			playing := player.Playing()
			player.Pause()
			player.Seek(target)
			return stepOutcome{playing: playing, at: at}
		})
		if !dispatched {
			return fmt.Errorf("the session did not run the seek step within %s", seekDispatchWait)
		}
		if !out.acted {
			return fmt.Errorf("%s was not asked to seek: the transaction had been stopped", step.sourceName)
		}
		step.wasPlaying = out.playing
		opened = append(opened, out.at)
	}
	// A seek issued while a player is still settling can be dropped by the
	// engine; the player then keeps the position it had. Re-issuing the request
	// a few times is what makes the wait describe "never arrived" instead of
	// "the first request was ignored", and each attempt is still held to the
	// same two consecutive samples within tolerance.
	const settleAttempts = 4
	const retryAfter = 1200 * time.Millisecond
	wait := a.runtimeConfig.handoverWait
	deadline := time.Now().Add(wait)
	issued := make([]time.Time, len(txn.steps))
	attempts := make([]int, len(txn.steps))
	for i := range issued {
		issued[i] = time.Now()
		attempts[i] = 1
	}
	stable := 0
	failed := -1
	for {
		short := ""
		failed = -1
		frames := make([]seekFrame, len(txn.steps))
		for i, step := range txn.steps {
			out, dispatched := a.seekStep(txn, step, func(player desktopPlayer) stepOutcome {
				// The same reasoning as the picture wait: settling a paused
				// stage keeps the window awake while the transaction runs.
				a.invalidate()
				return stepOutcome{frame: readSeekFrame(player)}
			})
			switch {
			case !dispatched:
				frames[i].err = fmt.Errorf("the session did not report the player's state within %s", seekDispatchWait)
			case !out.acted:
				return fmt.Errorf("%s was not read: the transaction had been stopped", step.sourceName)
			default:
				frames[i] = out.frame
			}
			frame := frames[i]
			if frame.err != nil {
				failed = i
				short = fmt.Sprintf("%s reports an engine error: %s", step.sourceName, redactSecrets(frame.err.Error()))
				break
			}
			if !frame.ready || frame.buffering {
				failed = i
				short = fmt.Sprintf("%s is not ready yet", step.sourceName)
				break
			}
			if absDuration(frame.position-step.offset) > seekSettleTolerance {
				if attempts[i] < settleAttempts && time.Since(issued[i]) >= retryAfter {
					attempts[i]++
					issued[i] = time.Now()
					logf("seek", "%s did not take the first request; asking again (%d/%d)",
						step.sourceName, attempts[i], settleAttempts)
					out, dispatched := a.seekStep(txn, step, func(player desktopPlayer) stepOutcome {
						player.Pause()
						player.Seek(step.offset)
						return stepOutcome{}
					})
					if !dispatched {
						short = fmt.Sprintf("the session did not run the seek step within %s", seekDispatchWait)
						break
					}
					if !out.acted {
						return fmt.Errorf("%s was not asked to seek again: the transaction had been stopped", step.sourceName)
					}
					stable = 0
				}
				failed = i
				short = fmt.Sprintf("%s reports %s, %s away from the %s it was asked for",
					step.sourceName, frame.position, absDuration(frame.position-step.offset), step.offset)
				break
			}
		}
		if short == "" {
			stable++
		} else {
			stable = 0
		}
		if short == "" && stable >= 2 {
			for _, step := range txn.steps {
				if !step.wasPlaying {
					continue
				}
				out, dispatched := a.seekStep(txn, step, func(player desktopPlayer) stepOutcome {
					player.Play()
					return stepOutcome{}
				})
				if !dispatched || !out.acted {
					logf("seek", "%s was not played again: the step could not run", step.sourceName)
				}
			}
			landings := make([]seekLanding, 0, len(txn.steps))
			a.seekMu.Lock()
			for i, step := range txn.steps {
				landings = append(landings, seekLanding{
					source:    step.source,
					requested: step.offset,
					reported:  frames[i].position,
					residual:  frames[i].position - step.offset,
				})
				step.settled = frames[i].position
				step.reported = frames[i].position
				step.measured = true
			}
			a.settled = landings
			a.seekMu.Unlock()
			for _, landing := range landings {
				logf("seek", "%s requested %s, reported %s, residual %s",
					landing.source, landing.requested, landing.reported, landing.residual)
			}
			logf("seek", "every replacement reports a position within %s of the target; that is a position, not a confirmed frame",
				seekSettleTolerance)
			return nil
		}
		if !time.Now().Before(deadline) {
			if short == "" {
				short = "the players did not hold a position"
			}
			if failed >= 0 && failed < len(opened) && absDuration(frames[failed].position-opened[failed]) <= seekSettleTolerance {
				return fmt.Errorf("%s could not settle at %s: it still reports %s, the position it opened at. The target is authorised, but this player could not report it; nothing was switched",
					txn.steps[failed].sourceName, txn.steps[failed].offset, frames[failed].position)
			}
			return fmt.Errorf("did not settle on the target within %s: %s", wait, short)
		}
		time.Sleep(60 * time.Millisecond)
	}
}

// seekLanding is what one replacement reported when it settled: what it was
// asked for, where it says it is, and what is left between the two. The
// residual is reported rather than hidden, because a player within the
// tolerance has not necessarily moved at all.
type seekLanding struct {
	source    core.SourceID
	requested time.Duration
	reported  time.Duration
	residual  time.Duration
}

// seekLandings returns what the last settled transaction reported.
func (a *appState) seekLandings() []seekLanding {
	a.seekMu.Lock()
	defer a.seekMu.Unlock()
	return append([]seekLanding(nil), a.settled...)
}

// seekFrame is what one player reports on the drawing thread. The error is read
// too: a player can be ready and not buffering while the engine is holding an
// error, and that is not a settled position.
type seekFrame struct {
	position  time.Duration
	ready     bool
	buffering bool
	err       error
}

// readSeekFrame reads one player's state. It runs on the drawing thread, inside
// the step lock, so the player cannot be given back while it is being read.
func readSeekFrame(player desktopPlayer) seekFrame {
	return seekFrame{
		position:  player.Position(),
		ready:     player.Ready(),
		buffering: player.Buffering(),
		err:       player.Err(),
	}
}

// waitSeekPlayers gives every replacement the same handover budget a single
// switch has, and says which one did not make it.
func (a *appState) waitSeekPlayers(txn *seekTxn) error {
	wait := a.runtimeConfig.handoverWait
	deadline := time.Now().Add(wait)
	for {
		// An entry's evidence is confirmed while the replacements wait for their
		// first picture. The wait can last seconds, and a source that moved in
		// that time must end the attempt rather than commit stale evidence.
		if txn.kind == replayKindEnter {
			if err := a.recheckReplayEntryOnMain(txn); err != nil {
				return err
			}
		}
		pending := ""
		for _, step := range txn.steps {
			out, dispatched := a.seekStep(txn, step, func(player desktopPlayer) stepOutcome {
				// A paused stage stops the window from repainting, and a
				// replacement player only produces its first frame when it is
				// drawn. Ask for a frame on every poll: bounded by this loop,
				// gone the moment the picture arrives or the budget runs out.
				a.invalidate()
				return stepOutcome{started: a.seekPlayerStarted(player)}
			})
			if !dispatched {
				// The session is not running the steps this transaction
				// posts, so polling for a picture would only wait out the
				// budget. Say so and let the transaction end.
				return fmt.Errorf("%s: the session did not run the picture check within %s", step.sourceName, seekDispatchWait)
			}
			if !out.acted {
				return fmt.Errorf("%s: the transaction had been stopped", step.sourceName)
			}
			if !out.started {
				pending = step.sourceName
				break
			}
		}
		if pending == "" {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("%s did not show a picture within %s", pending, wait)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
