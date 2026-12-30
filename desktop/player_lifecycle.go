package main

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/xswt442-cmd/muxshift/core/dvr"
)

// close dispatches the scenario entry point to the drawing thread.
func (a *appState) close(it *item) {
	a.mainDo(func() { a.closeOnMain(it) })
}

type pendingClose struct {
	player *ui.VideoPlayer
	lease  *dvr.Lease
}

type mediaRetirement struct {
	handles []pendingClose
	keep    *ui.VideoPlayer
	after   func()
	frame   int
	drawn   chan struct{}
}

type queuedMediaClose struct {
	handle pendingClose
	after  func()
}

func (a *appState) closeOnMain(it *item) {
	a.retireItemOnMain(it, nil)
}

// retireItemOnMain invalidates the generation and takes every handle in one
// drawing-thread step. An obsolete handover can no longer reinstall a player.
func (a *appState) retireItemOnMain(it *item, after func()) {
	if it == nil {
		return
	}
	it.closeMediaMenu()
	current := rawPlayer(it.player)
	previous := rawPlayer(it.previous)
	keep := rawPlayer(it.outputPlayer())
	if it.handover != nil {
		previous = it.handover.take()
	}
	lease, swap := it.replayLease, it.swap
	it.player, it.previous, it.handover, it.swap = nil, nil, nil, nil
	it.replay, it.replayLease, it.replayAnchor, it.replayAnchorErr = nil, nil, nil, nil
	it.shown = false
	it.generation++

	var handles []pendingClose
	if swap != nil {
		swap.finished.Do(func() {
			handles = append(handles, pendingClose{player: swap.player, lease: swap.lease})
		})
	}
	if previous != nil && previous != current {
		handles = append(handles, pendingClose{player: previous})
	}
	if current != nil || lease != nil {
		handles = append(handles, pendingClose{player: current, lease: lease})
	}
	a.retireMediaOnMain(handles, keep, after)
}

func (a *appState) retireMediaOnMain(handles []pendingClose, keep *ui.VideoPlayer, after func()) {
	if len(handles) == 0 {
		if after != nil {
			after()
		}
		return
	}
	for _, handle := range handles {
		if handle.player != nil {
			handle.player.SetMuted(true)
			handle.player.Pause()
		}
	}
	select {
	case <-a.closeDone:
		for _, handle := range handles {
			a.closeMediaOnMain(handle)
		}
		return
	default:
	}
	if a.closeDone == nil {
		a.closeDone = make(chan struct{})
	}
	if a.retiring == nil {
		a.retiring = make(map[*mediaRetirement]struct{})
	}
	job := &mediaRetirement{
		handles: handles, keep: keep, after: after, frame: a.frameCount + 3, drawn: make(chan struct{}),
	}
	a.retiring[job] = struct{}{}
	stop := a.closeDone
	window := a.window
	a.closeWait.Go(func() {
		if window == nil {
			return
		}
		timer := time.NewTicker(250 * time.Millisecond)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				return
			case <-job.drawn:
				window.Update(func() { a.finishRetirementOnMain(job) })
				return
			case <-timer.C:
			}
			finished := make(chan bool, 1)
			window.Update(func() {
				offScreen := window.IsMinimized() || !window.IsVisible()
				if _, owned := a.retiring[job]; owned && offScreen {
					job.frame = a.frameCount
				}
				a.finishRetirementOnMain(job)
				if offScreen {
					a.scheduleMediaCloseOnMain()
				}
				_, owned := a.retiring[job]
				finished <- !owned
			})
			select {
			case <-stop:
				return
			case retired := <-finished:
				if retired {
					return
				}
			}
		}
	})
	a.invalidate()
	a.ensureLifecyclePump()
}

func (a *appState) readyOutputPlayer() bool {
	for _, it := range a.items {
		if player := it.outputPlayer(); player != nil && player.Ready() && !player.Buffering() {
			return true
		}
	}
	return false
}

func (a *appState) finishRetirementOnMain(job *mediaRetirement) {
	if _, owned := a.retiring[job]; !owned || a.frameCount < job.frame {
		return
	}
	delete(a.retiring, job)
	keep := job.keep != nil && !a.readyOutputPlayer()
	var handles []pendingClose
	for _, handle := range job.handles {
		if keep && handle.player == job.keep {
			// MyGo needs a paused player until another player produces a
			// picture. Keep one, along with any lease on its recording.
			a.pendingMu.Lock()
			alreadyKept := len(a.pending) != 0
			if !alreadyKept {
				a.pending = append(a.pending, handle)
			}
			a.pendingMu.Unlock()
			if !alreadyKept {
				continue
			}
		}
		handles = append(handles, handle)
	}
	a.queueMediaCloseOnMain(handles, job.after)
}

func (a *appState) queueMediaCloseOnMain(handles []pendingClose, after func()) {
	if len(handles) == 0 {
		if after != nil {
			after()
		}
		return
	}
	for _, handle := range handles {
		a.mediaCloseQueue = append(a.mediaCloseQueue, queuedMediaClose{handle: handle})
	}
	a.mediaCloseQueue[len(a.mediaCloseQueue)-1].after = after
	a.invalidate()
	a.ensureLifecyclePump()
}

// ensureLifecyclePump drives signalFrame on a 16ms tick while retirement or
// close queues are non-empty, since retained-mode views do not re-run on
// invalidate.
func (a *appState) ensureLifecyclePump() {
	if a.window == nil || a.lifecyclePumpRunning {
		return
	}
	if len(a.retiring) == 0 && len(a.mediaCloseQueue) == 0 {
		return
	}
	a.lifecyclePumpRunning = true
	stop := a.closeDone
	window := a.window
	a.closeWait.Go(func() {
		ticker := time.NewTicker(16 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
			done := make(chan bool, 1)
			window.Update(func() {
				a.signalFrame()
				empty := len(a.retiring) == 0 && len(a.mediaCloseQueue) == 0
				if empty {
					a.lifecyclePumpRunning = false
				}
				done <- empty
			})
			select {
			case <-stop:
				return
			case empty := <-done:
				if empty {
					return
				}
			}
		}
	})
}

// MyGo closes native players on the UI thread. Post one close after a frame
// so the drawing callback itself never closes a player or releases its lease.
func (a *appState) scheduleMediaCloseOnMain() {
	if a.window == nil || a.mediaCloseScheduled || len(a.mediaCloseQueue) == 0 {
		return
	}
	a.mediaCloseScheduled = true
	a.window.Update(func() {
		a.mediaCloseScheduled = false
		if len(a.mediaCloseQueue) == 0 {
			return
		}
		next := a.mediaCloseQueue[0]
		a.mediaCloseQueue[0] = queuedMediaClose{}
		a.mediaCloseQueue = a.mediaCloseQueue[1:]
		a.closeMediaOnMain(next.handle)
		if next.after != nil {
			next.after()
		}
		if len(a.mediaCloseQueue) > 0 {
			a.invalidate()
			if a.window.IsMinimized() || !a.window.IsVisible() {
				a.scheduleMediaCloseOnMain()
			}
		}
	})
}

func (a *appState) closeMediaOnMain(handle pendingClose) {
	if handle.player != nil {
		handle.player.Close()
	}
	if handle.lease != nil {
		a.leaseCloseWait.Go(func() { a.releaseLease(handle.lease, "of a closed player") })
	}
}

// releaseLease gives a recording lease back and counts it done.
func (a *appState) releaseLease(lease *dvr.Lease, where string) {
	if lease == nil {
		return
	}
	if err := lease.Release(); err != nil {
		logf("replay", "release the lease %s: %v", where, err)
	}
	a.leftLease()
}

// livePlayers counts players still open for a source in this session.
func (a *appState) livePlayers() int {
	n := 0
	mygoRunOnMain(func() {
		for _, it := range a.items {
			if it.player != nil {
				n++
			}
		}
	})
	return n
}

// closePendingWhenReady queues the retained player for closing after another output
// can supply an actual picture. It runs on the drawing thread.
func (a *appState) closePendingWhenReady() {
	a.pendingMu.Lock()
	hasPending := len(a.pending) > 0
	a.pendingMu.Unlock()
	if !hasPending || !a.readyOutputPlayer() {
		return
	}
	a.pendingMu.Lock()
	wait := a.pending
	a.pending = nil
	a.pendingMu.Unlock()
	a.queueMediaCloseOnMain(wait, nil)
}

// signalFrame records that the window built a frame, so a close that just
// dropped a player can wait for the view to stop drawing it. The counter next to
// it lets a scenario prove the window kept drawing while a probe ran.
func (a *appState) signalFrame() {
	a.frameCount++
	a.closePendingWhenReady()
	a.scheduleMediaCloseOnMain()
	for job := range a.retiring {
		if job.frame == a.frameCount {
			close(job.drawn)
		} else if job.frame > a.frameCount {
			a.invalidate()
		}
	}
}

// framesBuilt reports how many frames the window has drawn. It is read on the UI
// thread, where the counter is written.
func (a *appState) framesBuilt() int {
	return a.frameCount
}
