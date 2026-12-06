package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/core/dvr"
	"github.com/xswt442-cmd/muxshift/core/hls"
)

// item is one media source, the Core objects that describe it, and the player
// opened for it.
type item struct {
	uri string
	// persistentID identifies this source in saved scenes independently of the
	// Core ID, which is allocated afresh whenever a session is rebuilt.
	persistentID  string
	persistedName string
	restored      bool

	// origin says whether the address came from the command line; only a source
	// somebody added by hand writes its level back to the settings file.
	origin              sourceOrigin
	startupPictureScene core.SceneID

	source core.Source
	video  core.TrackID
	audio  core.TrackID

	player              desktopPlayer
	openErr             error
	restoring           bool
	restoringGeneration uint64
	// lifecyclePending is set while a stage transition closes this player's
	// resources off the drawing thread. It prevents a second transition from
	// starting a competing close for the same player.
	lifecyclePending bool
	resumePosition   time.Duration
	resumePositionOK bool
	resumePaused     bool
	stageOnly        bool
	playlistMaster   string
	mediaMenu        bool
	mediaLoading     bool
	mediaCancel      context.CancelFunc
	mediaLoadSeq     uint64
	mediaChoices     []liveVariant
	mediaError       string
	mediaReplaceErr  error

	// previous is the player this item opened before the current one, kept
	// alive and drawn until the current one has a picture. See reopenPlayer.
	previous desktopPlayer

	// handover owns previous while a task waits for the replacement's picture.
	// It moves to the newer task on a reload, so a burst of reloads releases
	// each player exactly once. See handOver.
	handover *handover

	// shown is whether the window draws this player right now. It changes
	// before the player is closed, never after.
	shown bool

	// generation counts how many players this item has opened. A wake task
	// carries the generation it was started for, so a task left over from an
	// earlier player cannot seek the current one or a closed one.
	generation int

	// replay is the recording this item currently shows, nil when it shows the
	// address it was opened from. The recording belongs to the source its
	// buffer was started for, which is what SourceID on it says.
	replay *dvr.Recording

	// replayAnchor is the measured pair that places that recording on the
	// source's media clock, and replayAnchorErr says why it could not be
	// measured. A switch commits without an anchor — the picture is the product
	// — and a time conversion then refuses instead of guessing.
	replayAnchor    *dvr.Anchor
	replayAnchorErr error

	// replayLease keeps the file of replay alive while its player reads it. A
	// live source has none.
	replayLease *dvr.Lease

	// swap is a replacement player and its lease waiting for a picture, drawn
	// under the current picture until it commits. See playRecording.
	swap *replaySwap

	// volume is the level this source's audio track gets when the scene plays
	// it, kept here so the window's buttons can raise and lower it.
	volume float64

	// muted is this source's own mute. The scene keeps its routing and level;
	// the mixer overlay decides whether the sound is heard. See mixer.go.
	muted bool
}

// itemKey is the stable identifier the UI and command boundary can use before
// an unavailable saved source has been registered into Core.
func itemKey(it *item) core.SourceID {
	if it == nil {
		return ""
	}
	if it.source.ID != "" {
		return it.source.ID
	}
	if it.persistentID != "" {
		return core.SourceID("saved:" + it.persistentID)
	}
	return ""
}

func (it *item) canRestoreOnDemand() bool {
	return it.source.ID == "" && strings.TrimSpace(it.uri) != ""
}

func (a *appState) updateRecoveredSourceKey(it *item, oldKey core.SourceID) {
	if it == nil {
		return
	}
	newKey := itemKey(it)
	savedKey := core.SourceID("saved:" + it.persistentID)
	legacyKey := core.SourceID(it.persistentID)
	if a.selected == oldKey || a.selected == savedKey || a.selected == legacyKey {
		a.selected = newKey
	}
	if a.reselectSource == oldKey || a.reselectSource == savedKey || a.reselectSource == legacyKey {
		a.reselectSource = newKey
	}
}

type pendingSceneBinding struct {
	video      bool
	videoIndex int
	audio      *storedAudio
	audioIndex int
}

// trackedRunner is one replay buffer this run opened, kept so shutdown can stop
// recording before it closes anything else.
type trackedRunner struct {
	uri    string
	runner *dvrRunner
}

// add registers one source and the tracks its player exposes, then opens the
// player. It is the manual route: the address came from the page or a check, so
// the source may be remembered once somebody changes its sound.
func (a *appState) add(uri string) (*item, error) {
	return a.addFrom(uri, originAdded)
}

// sourceOrigin says how a source came into the session. A remembered level is
// written back only for a source somebody added by hand: replaying the same
// command line flag on every start must not keep saving the same preference.
type sourceOrigin int

const (
	originAdded sourceOrigin = iota
	originCommandLine
)

func (a *appState) addFrom(uri string, origin sourceOrigin) (*item, error) {
	it := &item{uri: uri, volume: a.settingsSourceVolume(), origin: origin}
	if isNetworkAddress(uri) {
		if err := a.addProbed(it); err != nil {
			return it, err
		}
	} else if err := a.addLocal(it); err != nil {
		return it, err
	}
	// A remembered preference is installed before the first scene is applied, so
	// a source that was muted last time never speaks for a frame at the default
	// volume first.
	a.applySourceMemory(it)
	player, err := a.openImportedPlayer(uri)
	if err != nil {
		a.dropUnreachableSource(it)
		it.openErr = safeOpenError(err)
		return it, err
	}
	it.player = player
	it.generation++
	a.wakeNetworkPlayer(it.uri, rawPlayer(player), a.generationIs(it, it.generation))
	a.closePendingWhenReady()
	return it, nil
}

// generationIs returns a function that reports whether it still owns the player
// of the given generation. A wake task left over from an earlier player stops
// asking as soon as the item opened a new one, so it cannot seek a player that
// was closed or take over one that replaced it.
func (a *appState) generationIs(it *item, generation int) func() bool {
	return func() bool {
		return !a.closed && it.generation == generation && it.player != nil
	}
}

// addProbed reads an HLS address with core/hls, so the tracks in the session
// are the ones the stream really declares.
func (a *appState) addProbed(it *item) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	stream, err := hls.Probe(ctx, it.uri, hls.Options{})
	if err != nil {
		it.openErr = safeOpenError(err)
		return err
	}
	return a.attachStream(it, stream)
}

// attachStream puts the tracks a probed stream declared into the session. It is
// separate from the probe so an import can read the origin off the drawing
// thread and only then touch the session, which is not safe to write from two
// threads.
func (a *appState) attachStream(it *item, stream hls.Stream) error {
	source, attachments, err := stream.Attach(a.session)
	if err != nil {
		it.openErr = safeOpenError(err)
		return err
	}
	it.source = source
	for _, attachment := range attachments {
		switch attachment.Track.Kind {
		case core.MediaVideo:
			if it.video == "" {
				it.video = attachment.Track.ID
			}
		case core.MediaAudio:
			if it.audio == "" {
				it.audio = attachment.Track.ID
			}
		}
	}
	return nil
}

// addLocal registers a local file. MyGo does not enumerate the tracks of a
// file it opens, so the session records the one video and one audio stream the
// player takes from it, and says so in the labels.
func (a *appState) addLocal(it *item) error {
	// A local choice names a file that must already be there: a path that does
	// not exist, a directory or a device is refused before the session grows a
	// source that could never play.
	info, err := os.Stat(it.uri)
	if err != nil {
		it.openErr = safeOpenError(err)
		return fmt.Errorf("no file at %s: %w", shortURI(it.uri), err)
	}
	if info.IsDir() {
		it.openErr = fmt.Errorf("%s is a directory, not a media file", shortURI(it.uri))
		return it.openErr
	}
	if !info.Mode().IsRegular() {
		it.openErr = fmt.Errorf("%s is not a regular file", shortURI(it.uri))
		return it.openErr
	}
	return a.registerUnenumerated(it)
}

// addDirect registers an http(s) address that serves a media file rather than a
// playlist. The player opens it the way it opens a local file and does not
// enumerate its tracks either, so the session records the same two streams and
// says so in the labels.
func (a *appState) addDirect(it *item) error {
	return a.registerUnenumerated(it)
}

// registerUnenumerated adds a source whose tracks the player does not list: one
// video and one audio stream, labelled so a reader knows where they came from.
func (a *appState) registerUnenumerated(it *item) error {
	source, err := a.session.AddSource(it.uri)
	if err != nil {
		it.openErr = safeOpenError(err)
		return err
	}
	it.source = source
	videoTrack, err := a.session.AddTrack(source.ID, core.MediaVideo, "video (player does not enumerate tracks)")
	if err != nil {
		return err
	}
	audioTrack, err := a.session.AddTrack(source.ID, core.MediaAudio, "audio (player does not enumerate tracks)")
	if err != nil {
		return err
	}
	it.video = videoTrack.ID
	it.audio = audioTrack.ID
	return nil
}

// importMode says how an import reached the session. A local path is recorded as
// the one video and one audio stream the player takes from it; a playlist
// brings the tracks it declared; a plain media address is recorded like a local
// file, because the player does not enumerate its tracks either.
type importMode int

const (
	importLocal importMode = iota
	importProbed
	importDirect
)

type importPlan struct {
	uri    string
	stream hls.Stream
	mode   importMode
	live   bool
	master string
}

func inspectImport(ctx context.Context, uri string) (importPlan, error) {
	plan := importPlan{uri: uri}
	if !isNetworkAddress(uri) {
		return plan, nil
	}
	kind, err := sniffAddress(ctx, uri)
	if err != nil {
		return plan, err
	}
	if kind != addressPlaylist {
		plan.mode = importDirect
		return plan, nil
	}
	role, err := inspectPlaylist(ctx, uri)
	if err != nil {
		return plan, err
	}
	if role.live {
		plan.uri = role.address
		plan.mode = importDirect
		plan.live = true
		plan.master = role.master
		return plan, nil
	}
	plan.stream, err = hls.Probe(ctx, uri, hls.Options{})
	if err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("reading %s stopped: %w", shortURI(uri), ctx.Err())
		}
		return plan, err
	}
	plan.mode = importProbed
	return plan, nil
}

// importSource adds a source without freezing the window. Reading a network
// address takes as long as the origin takes, so both the sniff and the probe run
// off the drawing thread; everything that writes the session or opens a player
// happens back on it. The outcome is reported as a command result, so the status
// line and the log say what happened to the import that was asked for.
//
// An http(s) address is not assumed to be HLS: it is asked what it serves first.
// A playlist goes through core/hls, so the session gets the tracks the stream
// declares; anything else that looks like media is handed to the player as it
// is. A failed probe is never treated as "probably an MP4": the failure is the
// outcome, with the address's own words in it.
func (a *appState) importSource(ctx context.Context, uri string, token int) {
	plan, probeErr := inspectImport(ctx, uri)
	mygoRunOnMain(func() {
		a.landImportPlan(token, plan, probeErr)
	})
}

// firstOpenGrace is how long an imported player gets to report an error before
// the import is treated as shown. Media Foundation accepts a file when the
// player is created and answers "could not play the video" a moment later.
const firstOpenGrace = 3 * time.Second

// shouldAbandonImport says an import did not become a source: the player
// reported an error and never reached ready. A player that is merely slow has no
// error and is left alone.
func shouldAbandonImport(ready bool, err error) bool {
	return err != nil && !ready
}

// watchFirstOpen watches a freshly added source for the deferred error Media
// Foundation reports after openPlayerOnMain has already returned nil. An import
// that never shows a frame is handed back, so a source nothing can play is not
// counted in the window or picked up by the scene.
func (a *appState) watchFirstOpen(it *item, generation int, keepSource bool) {
	var expires <-chan time.Time
	if !keepSource {
		deadline := time.NewTimer(firstOpenGrace)
		defer deadline.Stop()
		expires = deadline.C
	}
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-a.closeDone:
			return
		case <-expires:
			return
		case <-ticker.C:
		}
		ready, err, live := a.playerState(it, generation)
		if !live {
			return
		}
		if !shouldAbandonImport(ready, err) {
			if ready {
				return
			}
			continue
		}
		a.abandonImport(it, generation, err, keepSource)
		return
	}
}

// playerState reads the player on the drawing thread. live is false once the
// item left the window or someone else owns its player now.
func (a *appState) playerState(it *item, generation int) (ready bool, err error, live bool) {
	a.mainDo(func() {
		if a.closed || it.generation != generation || it.player == nil {
			return
		}
		live = true
		ready = it.player.Ready()
		err = it.player.Err()
	})
	return ready, err, live
}

// abandonImport takes a source back out after its player failed to show it, and
// says so in the same words a failed import uses.
func (a *appState) abandonImport(it *item, generation int, cause error, keepSource bool) {
	a.mainDo(func() {
		if a.closed || it.generation != generation || it.handover != nil {
			return
		}
		if keepSource || it.restored {
			a.closeOnMain(it)
			err := safeOpenError(cause)
			it.openErr = err
			a.replaceFailedStartupPicture(it)
			a.lastErr = err
			result := commandResult{
				Command: command{Kind: commandRetry, Source: itemKey(it)},
				At:      time.Now(),
				Err:     err,
				Message: fmt.Sprintf("could not open %s; the saved source and its bindings are still here", shortURI(it.uri)),
			}
			a.lastCommand = result
			a.report(result)
			a.saveSession()
			a.invalidate()
			return
		}
		removed := false
		startupScene := it.startupPictureScene
		for index, candidate := range a.items {
			if candidate != it {
				continue
			}
			if err := a.remove(index); err != nil {
				log.Printf("import: could not remove %s after the player failed: %v", it.source.ID, err)
				return
			}
			removed = true
			break
		}
		if removed {
			if startupScene != "" {
				a.selectStartupPicture(startupScene)
				a.reconcileScenePlayers(a.scene, a.stageGeneration)
			}
			a.saveSession()
		}
		err := safeOpenError(cause)
		if removed {
			a.importFailureURI = it.uri
			a.importFailureErr = err
		}
		a.lastErr = err
		result := commandResult{
			Command: command{Kind: commandAdd, URI: it.uri},
			At:      time.Now(),
			Err:     err,
			Message: fmt.Sprintf("could not import %s: the player could not show it", shortURI(it.uri)),
		}
		a.lastCommand = result
		a.report(result)
		a.invalidate()
	})
}

// openImportedPlayer opens the player of an imported source on the drawing
// thread. openPlayerForImport is the seam a test uses to make the open fail
// without depending on what this machine's Media Foundation accepts.
func (a *appState) openImportedPlayer(uri string) (*ui.VideoPlayer, error) {
	if a.openPlayerForImport != nil {
		return a.openPlayerForImport(uri)
	}
	return openPlayerOnMain(uri)
}

// dropUnreachableSource hands back a source the session accepted when the
// player that would have shown it could not be opened. The item never reaches
// a.items, so nothing else in the window knows the source exists; leaving it in
// the session would leave a source counted in every scene and in "N sources".
func (a *appState) dropUnreachableSource(it *item) {
	if it.source.ID == "" {
		return
	}
	if err := a.session.RemoveSource(it.source.ID); err != nil {
		log.Printf("import: could not remove %s after the player failed to open: %v", it.source.ID, err)
		return
	}
	it.source = core.Source{}
	it.video = ""
	it.audio = ""
}

var errPlayerClosing = errors.New("the previous player is still closing")
var errPlayerReplaying = errors.New("the source is replaying or preparing a replay")

// ensurePlayer opens the player of a source that has none yet. Sources added
// while the window runs stay closed until something needs them: the player of
// a source that never draws does not become ready, so opening it on import only
// produces a card that says "opening" forever.
func (a *appState) ensurePlayer(it *item) error {
	if it.lifecyclePending {
		return errPlayerClosing
	}
	if it.player != nil {
		return it.openErr
	}
	player, err := openPlayerOnMain(it.uri)
	if err != nil {
		it.openErr = safeOpenError(err)
		return err
	}
	it.openErr = nil
	it.player = player
	it.generation++
	a.closePendingWhenReady()
	return nil
}

// wakeShown asks one seek of a network player that only became visible now. A
// network source that is shown for the first time after it was opened does not
// deliver its first picture on its own with this build of MyGo, and the seek is
// the only signal observed to make it start.
func (a *appState) wakeShown(it *item) {
	if it == nil || it.player == nil {
		return
	}
	if it.player.Ready() || it.player.Err() != nil {
		return
	}
	a.wakeNetworkPlayer(it.uri, rawPlayer(it.player), a.generationIs(it, it.generation))
}
