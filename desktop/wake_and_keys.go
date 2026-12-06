package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

// mygoRunOnMain runs fn on the thread that draws the window and waits for it.
func mygoRunOnMain(fn func()) {
	mygo.RunOnMain(fn)
}

// reopenPlayer closes the player of it and opens it again from the same
// address, keeping the session's source and tracks.
//
// The old player is not closed first. In this MyGo build a window that is left
// with no video element at all never hands a picture to the next player: the
// player reports its duration but stays not ready and keeps its position at
// zero. The smallest reproduction (testplace/poc/onevid -reopen -reopen-mode
// view) fails the same way, while reopening the address with the old player
// still drawn works for both a local file and HLS (testplace/poc/onevid -reopen
// -reopen-mode keep). So the old player stays drawn until the new one has a
// picture, and is closed then.
func (a *appState) reopenPlayer(it *item) {
	a.openReplacement(it, it.uri, false)
}

// openReplacement keeps the original media address until the selected
// replacement is ready. Explicit media controls also retain the old play state.
func (a *appState) openReplacement(it *item, uri string, retainState bool) {
	it.closeMediaMenu()
	previous := it.player
	player, err := a.openImportedPlayer(uri)
	if err != nil {
		if retainState {
			it.mediaReplaceErr = safeOpenError(err)
		} else {
			it.openErr = safeOpenError(err)
		}
		return
	}
	if !retainState {
		it.openErr = nil
	}
	// During a burst of reloads the original player is still drawn. Carry it
	// forward and retire the uncommitted candidate, so a rollback stays usable.
	if older := it.handover; older != nil {
		if original := older.take(); original != nil {
			if candidate := rawPlayer(previous); candidate != nil {
				a.retireMediaOnMain([]pendingClose{{player: candidate}}, nil, nil)
			}
			previous = original
		}
	}
	var kept *handover
	it.previous = previous
	if previous != nil {
		kept = &handover{previous: rawPlayer(previous), uri: uri, retainState: retainState}
	}
	it.handover = kept
	it.player = player
	it.generation++
	if key := itemKey(it); key != "" && (a.alignRow.Reference == key || a.alignRow.Target == key) {
		a.invalidateAlignmentRow()
	}
	generation := it.generation
	a.apply()
	a.wakeNetworkPlayer(uri, player, a.generationIs(it, generation))
	a.closePendingWhenReady()
	if kept != nil {
		go a.handOver(it, generation, kept)
	}
}

// handover owns the player a reopen kept drawn until the replacement has a
// picture. Exactly one goroutine releases each player: the task that started
// the handover, or the task a later reopen hands the player over to.
type handover struct {
	mu          sync.Mutex
	previous    *ui.VideoPlayer
	released    bool
	uri         string
	retainState bool
}

// take returns the player this handover still owns, or nil when it was
// released already.
func (h *handover) take() *ui.VideoPlayer {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		return nil
	}
	h.released = true
	player := h.previous
	h.previous = nil
	return player
}

// open reports whether the handover still owns a player, without taking it.
func (h *handover) open() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.released && h.previous != nil
}

// armControlsTimer replaces the overlay's one outstanding timer. It is called on
// the drawing thread; a fired timer is returned there before it may change UI
// state.
func (a *appState) armControlsTimer(delay time.Duration, fn func()) {
	if a.closed {
		return
	}
	if a.controlsTimer != nil {
		a.controlsTimer.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		a.mainDo(func() {
			if a.controlsTimer != timer {
				return
			}
			a.controlsTimer = nil
			if !a.closed {
				fn()
			}
		})
	})
	a.controlsTimer = timer
}

// stopControlsTimer cancels the outstanding overlay timer for this app. It runs
// on the drawing thread, where controlsTimer is read and written.
func (a *appState) stopControlsTimer() {
	if a.controlsTimer != nil {
		a.controlsTimer.Stop()
		a.controlsTimer = nil
	}
}

// runEvery calls fn on fixed intervals until done closes. The returned
// goroutine has no ticker of its own after done, so a normal window shutdown
// does not leave the old time.Tick loops behind.
func runEvery(done <-chan struct{}, interval time.Duration, fn func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			fn()
		}
	}
}

var dvrDir = filepath.Join(os.TempDir(), "muxshift-dvr")

// handOver waits for the replacement player of a reopen to show a picture, then
// releases the player the reopen kept drawn.
//
// Two outcomes matter. When the replacement starts, the old player is closed
// and the item ends up with one player again. When it never starts, the old
// player stays drawn and the replacement is closed instead: a handover that
// fails must not leave the source with a player that never shows anything, and
// the failure is reported in the source line instead of disappearing in a log.
//
// Every step checks the item's generation. A newer reload, or a close, bumps it,
// and this task then only releases the player it still owns: the view draws a
// newer player, so the pointer it was waiting on is not drawn any more.
func (a *appState) handOver(it *item, generation int, kept *handover) {
	wait := a.runtimeConfig.handoverWait
	deadline := time.Now().Add(wait)
	for {
		var current, ready bool
		var playerErr error
		a.mainDo(func() {
			current = it.generation == generation && it.handover == kept && !a.closed
			if current && it.player != nil {
				ready = it.player.Ready() && !it.player.Buffering()
				playerErr = it.player.Err()
			}
		})
		if !current {
			return
		}
		if playerErr != nil {
			break
		}
		if ready {
			var confirmed string
			a.mainDo(func() {
				if it.generation == generation && it.handover == kept && !a.closed {
					player := it.player
					if player == nil || !player.Ready() || player.Buffering() || player.Err() != nil {
						return
					}
					old := kept.take()
					if old == nil {
						return
					}
					previous := it.previous
					it.previous = nil
					it.handover = nil
					if kept.retainState {
						if !isNetworkAddress(it.uri) && !isNetworkAddress(kept.uri) {
							if position := previous.Position(); position > 0 {
								it.player.Seek(position)
							}
						}
						if previous.Playing() {
							it.player.Play()
						} else {
							it.player.Pause()
						}
						it.openErr = nil
						if it.uri != kept.uri {
							it.uri = kept.uri
							a.saveSession()
						}
					}
					a.retireMediaOnMain([]pendingClose{{player: old}}, nil, nil)
					a.apply()
					confirmed = shortURI(it.uri)
				}
			})
			if confirmed != "" {
				log.Printf("handover: replaced the player of %s after %s", confirmed, "a picture")
				return
			}
		}
		if !time.Now().Before(deadline) {
			break
		}
		select {
		case <-a.closeDone:
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
	// The replacement never started: keep what was drawn and drop the new one.
	var restored string
	a.mainDo(func() {
		restored = a.rollbackHandoverOnMain(it, generation, kept, wait)
	})
	if restored != "" {
		log.Printf("handover: %s did not start within %s; kept the previous player and closed the new one", restored, wait)
	}
}

func (a *appState) rollbackHandoverOnMain(it *item, generation int, kept *handover, wait time.Duration) string {
	if it.generation != generation || it.handover != kept || a.closed {
		return ""
	}
	previous := kept.take()
	if previous == nil {
		return ""
	}
	replacement := rawPlayer(it.player)
	it.player = previous
	it.previous = nil
	it.handover = nil
	it.generation++
	if replacement != nil {
		a.retireMediaOnMain([]pendingClose{{player: replacement}}, nil, nil)
	}
	a.apply()
	if kept.retainState {
		it.mediaReplaceErr = fmt.Errorf("replacement did not start; kept the previous player")
	} else {
		it.openErr = fmt.Errorf("reopen did not start within %s; kept the previous player", wait)
	}
	a.invalidate()
	return shortURI(it.uri)
}

// openPlayer opens a local file or a network address.
// openPlayerOnMain creates a player on the thread that draws the window. A
// player created from another goroutine never delivered a picture for a live
// playlist in the runs recorded in testplace/evidence/P8/replay-isolation.md,
// while a probe that created its players inside WhenReady drew frames at once.
func openPlayerOnMain(uri string) (*ui.VideoPlayer, error) {
	var player *ui.VideoPlayer
	var err error
	mygoRunOnMain(func() { player, err = openPlayer(uri) })
	return player, err
}

func openPlayer(uri string) (*ui.VideoPlayer, error) {
	if isNetworkAddress(uri) {
		return video.OpenURL(uri)
	}
	return video.Open(uri)
}

// isNetworkAddress reports whether uri is something to stream rather than a
// file on this machine.
func isNetworkAddress(uri string) bool {
	lower := strings.ToLower(strings.TrimSpace(uri))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// needsWake reports whether a source is played through a player that does not
// deliver its first picture on its own. A local media file does, but an HLS
// playlist holds segments behind another layer even when it sits on this
// machine, and it behaved like a network source in the replay runs.
func needsWake(uri string) bool {
	if isNetworkAddress(uri) {
		return true
	}
	lower := strings.ToLower(uri)
	return strings.HasSuffix(lower, ".m3u8")
}

// wakeNetworkPlayer nudges a network player into showing its first picture.
//
// In this desktop build a network source plays, reports its duration and moves
// its position, but its first picture does not reach the window: the player
// stays not ready with a black area, and a seek is what brings a frame over. A
// seek to just ahead of the current position keeps the playhead where it was
// and is enough. A second video in the same window was once believed to do it
// too; an isolation probe (testplace/poc/twowin) showed that a second player,
// a second window, and a paused window all draw frames, so that explanation is
// no longer used. What the probe did not settle is why a live playlist nudged
// this way stops at the point of the seek instead of playing on.
//
// The seek is a compensation for the missing first frame, not a synchronisation
// step: it moves the playhead by a millisecond and is not something a precise
// timeline should build on. It runs once, while the player is being opened; if
// that one seek does not bring a picture the player stays not ready and the
// window says so, instead of a background task moving the playhead again and
// again. live reports whether this task still owns the player it was started
// for; once the player is replaced or closed the task stops, so it never
// touches a released player.
func (a *appState) wakeNetworkPlayer(uri string, player *ui.VideoPlayer, live func() bool) {
	if player == nil || a.runtimeConfig.wakeMode == "none" || !needsWake(uri) {
		return
	}
	go func() {
		// A few attempts while the player still reports no picture, spaced so a
		// source that needs to buffer first gets the chance: the task stops as
		// soon as the player is ready or reports an error, and gives up after
		// six attempts instead of moving the playhead forever. How many attempts
		// a live playlist tolerates is still open; testplace/poc/twowin is where
		// that question is being narrowed down.
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		for attempt := 0; attempt < 6; attempt++ {
			select {
			case <-a.closeDone:
				return
			case <-ticker.C:
			}
			var before, after time.Duration
			var done bool
			a.mainDo(func() {
				if !live() || player.Ready() || player.Err() != nil {
					done = true
					return
				}
				before = player.Position()
				player.Seek(before + time.Millisecond)
				// The position the player reports afterwards is the real result;
				// the millisecond asked for is not assumed to have taken effect.
				after = player.Position()
			})
			if done {
				return
			}
			if before != 0 || after != 0 {
				log.Printf("wake: %s seeked from %s to %s (asked for +1ms)", shortURI(uri), before, after)
			}
		}
	}()
}

// replayMode marks a process that was started to play one recording as its only
// source; the window title and the status line say so.
var replayMode bool
