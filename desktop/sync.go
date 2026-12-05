// The sync panel: one shared event clock, one offset per track, and the
// commands that move the real players to the targets those offsets give.
//
// The sign convention is Core's, not a second one invented here:
//
//	targetMediaTime = sharedEventTime + mappedOffset
//
// A positive offset asks a track for media that belongs after the shared event,
// so its content is late at that event time and following the event means
// holding it back. A negative offset asks for media before the event, so the
// track runs ahead and is pulled back. Every message prints the offset, the
// target it produced and where the player actually landed, so the same number
// is never read as "delay" in one place and "advance" in another.
package main

import (
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/core/dvr"
)

// syncState is the shared event clock and the per-track offsets that map it to
// media time.
type syncState struct {
	timeline *core.Timeline
	playhead *core.Playhead
	last     time.Time
	// group is the Core sync group the pause and play commands act on. It is
	// set the first time a synchronised command runs and is not derived from
	// the scene again, so changing what is shown cannot change who pauses.
	group core.SyncGroupID
	// origins records where each track's offset came from, and which buffer's
	// content clock it was established against. The second half matters as much
	// as the first: a replay's content time counts from the first segment its own
	// buffer stored, so a calibration made against one buffer says nothing about
	// a buffer built later, even for the same source.
	origins map[core.TrackID]origin
}

// origin is an offset's provenance: what established it and the buffer clock the
// calibration was made against. An origin with no buffer is a live source's
// placement, which cannot authorise a replay of any buffer.
type origin struct {
	basis    dvr.Basis
	instance string
	epoch    uint64
}

// newSyncState starts paused at the origin with no track aligned, which is what
// Core's zero values mean.
func newSyncState() *syncState {
	return &syncState{
		timeline: core.NewTimeline(),
		playhead: core.NewPlayhead(),
		origins:  make(map[core.TrackID]origin),
	}
}

// place records where a track's offset came from, and which buffer clock it was
// established against. Replacing an offset replaces its origin too, so a number
// left over from an earlier calibration cannot borrow the authority of a later
// measurement.
func (s *syncState) place(track core.TrackID, basis dvr.Basis, instance string, epoch uint64) {
	if s == nil || track == "" {
		return
	}
	if s.origins == nil {
		s.origins = make(map[core.TrackID]origin)
	}
	s.origins[track] = origin{basis: basis, instance: instance, epoch: epoch}
}

// originOf returns the recorded origin of a track's offset.
func (s *syncState) originOf(track core.TrackID) (origin, bool) {
	if s == nil {
		return origin{}, false
	}
	recorded, ok := s.origins[track]
	if !ok || recorded.basis == dvr.BasisNone {
		return origin{}, false
	}
	return recorded, true
}

// calibrationAt says what a player's position means for a placement made now.
// A player in front of a person reads its own file's zero: a recording cut from a
// buffer begins StartBufferTime into that buffer, so the content position is the
// file's position moved onto the buffer's clock. A recording from another buffer,
// or one cut before the buffer's epoch moved, is a different clock and is refused
// rather than guessed at.
func calibrationAt(recording *dvr.Recording, buffer dvr.BufferState, position time.Duration) (content time.Duration, instance string, epoch uint64, ok bool) {
	if recording == nil || buffer.Instance == "" {
		return 0, "", 0, false
	}
	if recording.BufferInstance != buffer.Instance || recording.SourceMediaEpoch != buffer.Epoch {
		return 0, "", 0, false
	}
	at, err := addDuration(recording.StartBufferTime, position)
	if err != nil {
		return 0, "", 0, false
	}
	return at, buffer.Instance, buffer.Epoch, true
}

// calibrationClock is calibrationAt against the live session. A live player runs
// beside a DVR buffer, but nothing has shown that its position is that buffer's
// content clock, so it has no identity to record and no placement made on it may
// authorise a replay.
func (a *appState) calibrationClock(it *item) (content time.Duration, instance string, epoch uint64, ok bool) {
	if it == nil || it.player == nil || it.replay == nil {
		return 0, "", 0, false
	}
	runner := a.runnerFor(it)
	if runner == nil || runner.buffer == nil {
		return 0, "", 0, false
	}
	return calibrationAt(it.replay, runner.buffer.State(), it.player.Position())
}

// playerPositionFor turns a content position into the position this item's player
// can be asked for. A recording counts from its own first frame; a live player is
// asked for its own clock, because no other mapping has been proven.
func (a *appState) playerPositionFor(it *item, content time.Duration) (time.Duration, error) {
	position := content
	if it != nil && it.replay != nil {
		var err error
		position, err = offsetAfter(content, -it.replay.StartBufferTime)
		if err != nil {
			return 0, err
		}
	}
	if position < 0 {
		return 0, fmt.Errorf("%w: the target is before the player's first frame", core.ErrTimeRange)
	}
	return position, nil
}

// replaySource is one source's replay buffer, paired with the index of its item
// so a window can be reported back in the same terms the window shows.
type replaySource struct {
	index  int
	runner *dvrRunner
}

// commonReplay is the part of the buffered history that every listed source can
// play after its own offset moves it onto the shared event clock. The answer is
// an intersection, not the union: a window only one source holds is not a moment
// both can show. An unaligned source, or one whose buffered range has not
// reached the others, makes an honest answer impossible, so the error says which
// source refused instead of guessing a number.
//
// The window is in content time, which is the buffer's own clock and the media
// clock the Core timeline holds: two files of one event that differ only in
// container timestamps give the same window. It is not yet a position a player
// may be asked for: a player reports zero at the first frame of the file it
// opened, so a caller that wants to seek converts each source's window through
// its measured anchor with playerWindow first.
func (a *appState) commonReplay(sources []replaySource) (time.Duration, time.Duration, error) {
	if len(sources) == 0 {
		return 0, 0, fmt.Errorf("no buffered source")
	}
	var start, end time.Duration
	first := true
	for _, source := range sources {
		it, err := a.at(source.index)
		if err != nil {
			return 0, 0, err
		}
		track := it.audio
		if track == "" {
			track = it.video
		}
		if track == "" {
			return 0, 0, fmt.Errorf("source %d (%s) has no track in the session", source.index+1, shortURI(it.uri))
		}
		shift, ok := a.sync.timeline.Shift(track)
		if !ok {
			return 0, 0, fmt.Errorf("source %d (%s): %w", source.index+1, shortURI(it.uri), core.ErrNotAligned)
		}
		window, ok := source.runner.buffer.Available()
		if !ok {
			return 0, 0, fmt.Errorf("source %d (%s) has no playable buffered range", source.index+1, shortURI(it.uri))
		}
		// The buffer's clock is not the source's media clock, and the source's
		// media clock in the container is not the content clock the timeline
		// holds: the container carries a mux delay that differs between files of
		// the same content. ContentTime removes that delay (it counts from the
		// buffer's origin), so two sources showing the same frame land on the
		// same event time instead of four seconds apart.
		anchor, err := source.runner.bufferAnchor(window)
		if err != nil {
			return 0, 0, fmt.Errorf("source %d (%s): %w", source.index+1, shortURI(it.uri), err)
		}
		contentStart, err := anchor.ContentTime(window.Start)
		if err != nil {
			return 0, 0, fmt.Errorf("source %d (%s): %w", source.index+1, shortURI(it.uri), err)
		}
		// Only the start is measured. Buffer time and content time advance
		// together within one epoch, so the length of the window carries over
		// unchanged and the end is a limit of that relation, not a second
		// sample. See bufferAnchor.
		contentEnd := contentStart + (window.End - window.Start)
		eventStart, err := eventFromMedia(contentStart, shift.Offset)
		if err != nil {
			return 0, 0, fmt.Errorf("source %d (%s): %w", source.index+1, shortURI(it.uri), err)
		}
		eventEnd, err := eventFromMedia(contentEnd, shift.Offset)
		if err != nil {
			return 0, 0, fmt.Errorf("source %d (%s): %w", source.index+1, shortURI(it.uri), err)
		}
		if first {
			start, end = eventStart, eventEnd
			first = false
			continue
		}
		if eventStart > start {
			start = eventStart
		}
		if eventEnd < end {
			end = eventEnd
		}
	}
	if end <= start {
		return 0, 0, fmt.Errorf("the buffered ranges do not overlap on shared event time: %s..%s", start, end)
	}
	return start, end, nil
}

// tick moves the shared event clock by the wall time that has passed since the
// previous tick. A paused timeline keeps its event where it is: Core's Advance
// ignores elapsed time while paused. It runs on the main thread, from the
// ticker main starts.
func (s *syncState) tick(now time.Time) error {
	if s.last.IsZero() {
		s.last = now
		return nil
	}
	elapsed := now.Sub(s.last)
	s.last = now
	if elapsed <= 0 {
		return nil
	}
	return s.playhead.Advance(elapsed)
}

// group is the sources that pause and play together: the tracks of the one Core
// sync group this session uses, not whatever the scene happens to select. The
// scene decides what is shown and heard; a scene that later shows a second,
// unrelated match must not make one pause stop both.
func (a *appState) group() ([]*item, error) {
	members, err := a.syncMembers()
	if err != nil {
		return nil, err
	}
	inGroup := make(map[core.TrackID]bool, len(members.Tracks))
	for _, track := range members.Tracks {
		inGroup[track] = true
	}
	out := make([]*item, 0, len(a.items))
	for _, it := range a.items {
		if it.player == nil {
			continue
		}
		if inGroup[it.video] || inGroup[it.audio] {
			out = append(out, it)
		}
	}
	return out, nil
}

// syncMembers returns the session's sync group, creating it from the tracks the
// scene selects the first time a synchronised command runs. Membership is fixed
// at that point, which is what keeps a later scene change from silently pulling
// unrelated sources into the same pause.
func (a *appState) syncMembers() (core.SyncGroup, error) {
	if a.sync.group != "" {
		for _, group := range a.session.SyncGroups() {
			if group.ID == a.sync.group {
				return group, nil
			}
		}
		// Core drops a group whose last track left with its source. Build a
		// new one from what is left rather than acting on a stale id.
		a.sync.group = ""
	}
	if _, err := a.session.Scene(a.scene); err != nil {
		return core.SyncGroup{}, err
	}
	var reference core.TrackID
	tracks := make([]core.TrackID, 0, 2*len(a.items))
	add := func(track core.TrackID) {
		if track == "" || containsTrack(tracks, track) {
			return
		}
		tracks = append(tracks, track)
		if reference == "" {
			reference = track
		}
	}
	for _, it := range a.items {
		if !a.isStageMember(it) {
			continue
		}
		add(it.video)
		add(it.audio)
	}
	if len(tracks) == 0 {
		return core.SyncGroup{}, fmt.Errorf("no source in the scene to synchronize")
	}
	group, err := a.session.AddSyncGroup(reference, tracks...)
	if err != nil {
		return core.SyncGroup{}, err
	}
	a.sync.group = group.ID
	log.Printf("sync: created %s with %d tracks", group.ID, len(group.Tracks))
	a.saveSession()
	return group, nil
}

// existingGroup reports the session sync group without creating one. The
// alignment probe reads through this: showing a suggestion must not change the
// session, and building the group belongs to the first sync command instead.
func (a *appState) existingGroup() (core.SyncGroup, bool) {
	if a.sync == nil || a.sync.group == "" {
		return core.SyncGroup{}, false
	}
	for _, group := range a.session.SyncGroups() {
		if group.ID == a.sync.group {
			return group, true
		}
	}
	return core.SyncGroup{}, false
}

// sourceInExplicitGroup reports membership without creating a group.
func (a *appState) sourceInExplicitGroup(it *item) bool {
	group, ok := a.existingGroup()
	if !ok {
		return false
	}
	for _, track := range group.Tracks {
		if track == it.video || track == it.audio {
			return true
		}
	}
	return false
}

// transportPlan is the set of players the stage transport reads or controls.
// A matching existing sync group is included as a whole, while other stage
// members remain independent players.
type transportPlan struct {
	items     []*item
	syncGroup bool
}

// stageTransportPlan selects current stage members and adds the current sync
// group only when a stage target belongs to it. It does not create or change a
// group, and route or picture visibility does not affect stage membership.
func (a *appState) stageTransportPlan() (transportPlan, error) {
	if a == nil || a.session == nil {
		return transportPlan{}, fmt.Errorf("no active session")
	}
	if _, err := a.session.Scene(a.scene); err != nil {
		return transportPlan{}, err
	}

	plan := transportPlan{items: make([]*item, 0, len(a.items))}
	targets := make(map[*item]bool, len(a.items))
	for _, it := range a.items {
		if it == nil || it.player == nil || !a.isStageMember(it) {
			continue
		}
		plan.items = append(plan.items, it)
		targets[it] = true
	}

	group, ok := a.existingGroup()
	if !ok {
		return plan, nil
	}
	groupTracks := make(map[core.TrackID]bool, len(group.Tracks))
	for _, track := range group.Tracks {
		groupTracks[track] = true
	}
	intersects := false
	for it := range targets {
		if groupTracks[it.video] || groupTracks[it.audio] {
			intersects = true
			break
		}
	}
	if !intersects {
		return plan, nil
	}

	plan.syncGroup = true
	for _, it := range a.items {
		if it == nil || it.player == nil || (!groupTracks[it.video] && !groupTracks[it.audio]) || targets[it] {
			continue
		}
		plan.items = append(plan.items, it)
		targets[it] = true
	}
	return plan, nil
}

// applyTransportPlan follows the stage while there is no sync group. Once a
// group exists, only transport that includes it controls that event clock.
func (a *appState) applyTransportPlan(plan transportPlan, play bool) []string {
	_, grouped := a.existingGroup()
	if (plan.syncGroup || !grouped) && len(plan.items) > 0 && a.sync != nil && a.sync.playhead != nil {
		if play {
			a.sync.playhead.Play()
		} else {
			a.sync.playhead.Pause()
		}
	}
	problems := make([]string, 0, 1)
	for _, it := range plan.items {
		player := it.outputPlayer()
		if play {
			player.Play()
		} else {
			player.Pause()
		}
		if err := player.Err(); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", a.name(it), safeOpenError(err)))
		}
	}
	return problems
}

// name labels a source in group messages so a failure names the source it came
// from instead of only the error text.
func (a *appState) name(it *item) string {
	for i, other := range a.items {
		if other == it {
			return fmt.Sprintf("source %d (%s)", i+1, shortURI(it.uri))
		}
	}
	return "source"
}

// pauseAll stops the shared clock and every player of the group. It returns the
// members that could not be told, so a half-pause is reported rather than
// looking like a working one.
func (a *appState) pauseAll() []string {
	if _, ok := a.existingGroup(); !ok {
		return a.transportScene(false)
	}
	a.sync.playhead.Pause()
	members, err := a.group()
	if err != nil {
		return []string{err.Error()}
	}
	problems := make([]string, 0, 1)
	for _, it := range members {
		if it.player == nil {
			problems = append(problems, a.name(it)+" has no player")
			continue
		}
		it.player.Pause()
		if err := it.player.Err(); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %s", a.name(it), redactSecrets(err.Error())))
		}
	}
	return problems
}

// playAll starts the shared clock and every player of the group, reporting the
// members that failed the same way pauseAll does.
func (a *appState) playAll() []string {
	if _, ok := a.existingGroup(); !ok {
		return a.transportScene(true)
	}
	a.sync.playhead.Play()
	members, err := a.group()
	if err != nil {
		return []string{err.Error()}
	}
	problems := make([]string, 0, 1)
	for _, it := range members {
		if it.player == nil {
			problems = append(problems, a.name(it)+" has no player")
			continue
		}
		it.player.Play()
		if err := it.player.Err(); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %s", a.name(it), redactSecrets(err.Error())))
		}
	}
	return problems
}

// transportScene controls the live scene members without creating a sync group.
func (a *appState) transportScene(play bool) []string {
	scene, err := a.session.Scene(a.scene)
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	for _, it := range a.items {
		if it.player == nil {
			continue
		}
		member := containsTrack(scene.Video, it.video)
		if !member {
			for _, level := range scene.Audio {
				if level.Track == it.audio {
					member = true
					break
				}
			}
		}
		if !member {
			continue
		}
		if play {
			it.player.Play()
		} else {
			it.player.Pause()
		}
		if err := it.player.Err(); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %s", a.name(it), redactSecrets(err.Error())))
		}
	}
	return problems
}

// anchor adopts a player's current media position as the shared event time.
// Manual alignment starts from where the reference player actually is, not from
// an assumed clock, and doing it again after a seek cannot make the target drift
// away from the picture.
func (a *appState) anchor(index int) error {
	it, err := a.at(index)
	if err != nil {
		return err
	}
	// Anchoring is the start of manual alignment, so it is also where the one
	// sync group of this session comes into being.
	if _, err := a.syncMembers(); err != nil {
		return fmt.Errorf("sync group: %w", err)
	}
	if it.player == nil {
		return fmt.Errorf("source %d: no player to anchor on", index+1)
	}
	if !it.player.Ready() {
		return fmt.Errorf("source %d: not ready, so its position is not a usable anchor", index+1)
	}
	if err := it.player.Err(); err != nil {
		return safeWrap(fmt.Sprintf("source %d", index+1), err)
	}
	position := it.player.Position()
	// What the playhead should hold depends on the clock in front of the person:
	// a recording reads its own file, whose first frame sits StartBufferTime into
	// the buffer, so the playhead takes the content position; a live player's
	// position is its own clock and stays what it is.
	content, instance, epoch, proven := a.calibrationClock(it)
	playheadAt := position
	if proven {
		playheadAt = content
	}
	if err := a.sync.playhead.Seek(playheadAt); err != nil {
		return err
	}
	// The anchored source is the reference, so its tracks are on the timeline by
	// definition; without this its own sound would count as unverified.
	//
	// Choosing a reference is a person's decision, not a proof that two buffers
	// started on the same content frame, so it is recorded as a manual placement
	// rather than a shared start. BasisSharedStart stays defined for a check this
	// build does not perform; nothing here may claim it.
	//
	// The buffer identity is recorded only when the player was reading a
	// recording of that buffer; a live player's position was never shown to be
	// the buffer's content clock, so it records no identity and no replay may
	// lean on it.
	for _, track := range []core.TrackID{it.video, it.audio} {
		if track == "" {
			continue
		}
		if err := a.sync.timeline.SetShift(track, 0); err != nil {
			return err
		}
		a.sync.place(track, dvr.BasisManual, instance, epoch)
	}
	a.apply()
	a.saveSession()
	return nil
}

// aligned reports whether a source has a known place on the shared timeline.
// A source that has never been anchored and never had an offset set is where a
// spoiler comes from, so it is treated as unverified rather than assumed equal.
func (a *appState) aligned(it *item) bool {
	track := it.audio
	if track == "" {
		track = it.video
	}
	if track == "" || a.sync == nil || a.sync.timeline == nil {
		return false
	}
	return a.sync.timeline.Aligned(track)
}

// allowAudio makes one source audible even though its place on the shared
// timeline is unknown. It is the visible, reversible way out of the conservative
// mute, and calling it again puts the mute back.
func (a *appState) allowAudio(index int) error {
	it, err := a.at(index)
	if err != nil {
		return err
	}
	if it.audio == "" {
		return fmt.Errorf("source %d has no audio track", index+1)
	}
	if a.audible[it.audio] {
		delete(a.audible, it.audio)
		a.syncNote = fmt.Sprintf("source %d muted again: its offset is still unknown", index+1)
	} else {
		a.audible[it.audio] = true
		a.syncNote = fmt.Sprintf("source %d heard without a known offset", index+1)
	}
	a.apply()
	return nil
}

// nudge moves one source's offset by delta and seeks its player to the media
// time the new offset gives.
//
// The offset moves from what the timeline already holds, so two presses of a
// tenth of a second move it by two tenths whatever the player did in between.
// The seek is refused when the target lies before the start of the stream: that
// is the case where the player has no history to go back to, and pretending
// otherwise by slowing the other source down would move one of them off the
// event.
func (a *appState) nudge(index int, delta time.Duration) (string, error) {
	it, err := a.at(index)
	if err != nil {
		return "", err
	}
	player := it.outputPlayer()
	if player == nil {
		return "", fmt.Errorf("source %d: no player", index+1)
	}
	if !player.Ready() {
		return "", fmt.Errorf("source %d: not ready, so there is nothing to seek yet", index+1)
	}
	if err := player.Err(); err != nil {
		return "", fmt.Errorf("source %d: %w", index+1, safeOpenError(err))
	}
	track := it.audio
	if track == "" {
		track = it.video
	}
	if track == "" {
		return "", fmt.Errorf("source %d: no track to place on the timeline", index+1)
	}

	// A player takes a source as a whole, so the picture and the sound of one
	// source move together. Keeping their offsets equal is what makes the
	// target of either one describe the same content.
	current, _ := a.sync.timeline.Shift(track)
	_, grouped := a.existingGroup()
	independent := grouped && !a.sourceInExplicitGroup(it)
	event := a.sync.playhead.Event()
	var target, projected time.Duration
	if independent {
		target, err = addDuration(player.Position(), delta)
		if err == nil && it.replay != nil {
			target, err = addDuration(target, it.replay.StartBufferTime)
		}
		if err == nil {
			projected, err = addDuration(target, -event)
		}
	} else {
		projected, err = offsetAfter(current.Offset, delta)
		if err == nil {
			target, err = mediaFromEvent(event, projected)
		}
	}
	if err != nil {
		return "", fmt.Errorf("source %d: offset %+.1fs puts the target %w; this player has no history that far back",
			index+1, projected.Seconds(), err)
	}

	position, err := a.playerPositionFor(it, target)
	if err != nil {
		return "", fmt.Errorf("source %d: %w", index+1, err)
	}
	offsets := [2]time.Duration{projected, projected}
	tracks := [2]core.TrackID{it.video, it.audio}
	for i, other := range tracks {
		if !independent && other != "" && other != track {
			otherShift, _ := a.sync.timeline.Shift(other)
			offsets[i], err = offsetAfter(otherShift.Offset, delta)
			if err != nil {
				return "", fmt.Errorf("source %d: %w", index+1, err)
			}
		}
	}
	if !grouped {
		if _, err := a.syncMembers(); err != nil {
			return "", fmt.Errorf("sync group: %w", err)
		}
	}
	// Validate every track and the player's target before storing the shifts.
	for i, other := range tracks {
		if other != "" {
			if err := a.sync.timeline.SetShift(other, offsets[i]); err != nil {
				return "", err
			}
		}
	}
	if a.alignRow.Reference == it.source.ID || a.alignRow.Target == it.source.ID {
		a.invalidateAlignmentRow()
	}
	// Both tracks of one player moved together, so they share one origin, and
	// that origin belongs to the buffer this player is reading: the offset places
	// a content position, and a different buffer counts that content from a
	// different first frame. A live player reads no recording of this buffer, so
	// it records no identity and the placement cannot authorise a replay.
	_, instance, epoch, _ := a.calibrationClock(it)
	for _, other := range []core.TrackID{it.video, it.audio} {
		a.sync.place(other, dvr.BasisManual, instance, epoch)
	}

	outcome := seekAndMeasure(player, position)
	// The source now has a known offset, so the conservative mute can lift.
	a.apply()
	a.lastSeek = outcome
	a.lastSeekSource = it.source.ID
	a.saveSession()
	return fmt.Sprintf("source %d offset=%+.3fs requested=%s actual=%s residual=%s window=%s at %s",
		index+1, projected.Seconds(), outcome.Requested.Round(time.Millisecond),
		outcome.Actual.Round(time.Millisecond), outcome.Residual.Round(time.Millisecond),
		outcome.Window.String(), outcome.RequestedAt.Format("15:04:05.000")), nil
}

// offsetAfter adds delta to an offset, reporting a sum a duration cannot hold.
func offsetAfter(current, delta time.Duration) (time.Duration, error) {
	next := current + delta
	if (delta > 0 && next < current) || (delta < 0 && next > current) {
		return 0, fmt.Errorf("%w: offset overflow", core.ErrTimeRange)
	}
	return next, nil
}

// addDuration adds two durations, reporting a sum a duration cannot hold.
func addDuration(a, b time.Duration) (time.Duration, error) {
	next := a + b
	if (b > 0 && next < a) || (b < 0 && next > a) {
		return 0, fmt.Errorf("%w: time overflow", core.ErrTimeRange)
	}
	return next, nil
}

// nudgeAndRecord applies a nudge from a button and keeps the outcome visible in
// the window and the log.
func (a *appState) nudgeAndRecord(index int, delta time.Duration) {
	report, err := a.nudge(index, delta)
	if err != nil {
		a.syncNote = "sync: " + err.Error()
		log.Printf("nudge source %d: %v", index+1, err)
		return
	}
	a.syncNote = "sync: " + report
	log.Printf("nudge source %d: %s", index+1, report)
}

// syncLabel is the shared clock and every offset as one line, for the window.
func (a *appState) syncLabel() string {
	state := "paused"
	if a.sync.playhead.Playing() {
		state = "playing"
	}
	event := a.sync.playhead.Event()
	group := "group none"
	if a.sync.group != "" {
		for _, candidate := range a.session.SyncGroups() {
			if candidate.ID == a.sync.group {
				group = fmt.Sprintf("group %s (%d tracks)", candidate.ID, len(candidate.Tracks))
				break
			}
		}
	}
	shifts := a.sync.timeline.Shifts()
	if len(shifts) == 0 {
		return fmt.Sprintf("event %s (%s) · %s · sync 0", event.Round(time.Millisecond), state, group)
	}
	parts := make([]string, 0, len(shifts))
	for _, shift := range shifts {
		when := "content " + shift.Offset.Abs().Round(100*time.Millisecond).String() + " ahead"
		if shift.Offset < 0 {
			when = "content " + shift.Offset.Abs().Round(100*time.Millisecond).String() + " behind"
		} else if shift.Offset == 0 {
			when = "on the event"
		}
		parts = append(parts, fmt.Sprintf("%s %s", shift.Track, when))
	}
	return fmt.Sprintf("event %s (%s) · %s · %s", event.Round(time.Millisecond), state, group, strings.Join(parts, " "))
}
