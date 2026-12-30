# Architecture

[简体中文](ARCHITECTURE.zh-CN.md)

MuxShift is an early prototype with a Go session model and event timeline, HLS metadata reading, and a bounded replay buffer with recording cuts. The MyGo desktop client saves stages, plays several sources, and supports manual alignment. The Web client plays HLS through hls.js, and the browser extension hands an address to the desktop session.

The desktop can play a cut recording and seek within a replay. It authorizes each seek per source, rejects requests outside the allowed window or while another seek is pending, and reports whether the target position settled. Media capture, an audio mixing bus, automatic cross-source synchronization, and live-to-replay entry are outside the current implementation. The verification index distinguishes controlled browser checks from the real toolbar permission grant.

## Modules and ownership

| Directory | Current state | Responsibility boundary |
| --- | --- | --- |
| `core/` | Session configuration model | Shared media-session configuration and control contracts |
| `core/align/` | Experimental alignment algorithms | Compares envelopes and candidate offsets; writes no timeline and controls no player |
| `core/hls/` | HLS metadata reading | Reads playlists, tracks, and first sample times; no transcoding and no serving |
| `core/dvr/` | Bounded replay buffer | Stores segments, reports gaps and contiguous ranges, cuts recordings, manages leases, and plans seeks inside recorded content |
| `internal/filelock/`, `internal/netguard/` | Runtime guards | Exclusive cross-process file ownership and guarded network dialing and redirect validation |
| `desktop/` | MyGo desktop experiment | Scene rail, canvas and console; registers several sources into one Core session, shows and hears what its scene selects, and owns the player lifecycle; no shared business logic |
| `desktop/internal/` | Desktop UI-free support packages | `atomicfile`, `mediauri`, `sessionstore`, `settings`, `version` and `win` own atomic writes, address rules, session files, settings, build information, and Windows helpers |
| `web/` | Web client (hls.js and MSE) | Loopback-only session service and static page; browser limits stay visible instead of being assumed equal to the desktop |
| `extension/` | Browser extension | Hands the one page address the user picked to the running session; copies no cookies, headers, or keys |
| `tools/align/` | Experimental script | Estimates an offset from audio envelopes or video frame fingerprints; not on the playback path |
| `tools/separate/` | Experimental script | Splits one recording into vocal and non-vocal WAV files with a model you supply; not on the playback path and the weights are not published with the repository |
| `design/`, `tools/designtokens/` | Design base values and generator | `design/tokens.json` is the single source for shared base values and generates Web and desktop files; `go run ./tools/designtokens --check` checks the output |
| `installer/`, `scripts/` | Packaging and release tools | Builds the portable package and per-user installer and verifies versions, builds, assets and third-party notices |
| `testplace/` | Ignored local directory | Experiments, temporary notes, and agent working material |

The intended client-to-core dependency direction is `desktop → core ← web`; the browser extension integrates through an explicit protocol instead of depending on the desktop UI. These are ownership constraints, not existing runtime calls.

`desktop/*_scenario.go`, `desktop/scenarios.go`, `desktop/webview_poc.go` and
`desktop/webpanel/` are selected by `//go:build scenarios`. The default build uses
`desktop/scenarios_stub.go` and contains no scripted scenarios, WebView proof of
concept, or scenario command-line flags.

## Core session model

`core.Session` holds configuration only, never playback state. A session owns the sources it reads, the tracks found in them, sync groups that bind tracks to one reference track, scenes that decide what is shown and heard, and outputs that hand a scene to a capability. Each track belongs to at most one sync group. Every operation either applies completely or leaves the session unchanged, a refused operation records no event, and removing a source removes its tracks and every reference to them.

## Core event timeline

`core.Timeline` maps one shared event time to each track's media time with `targetMediaTime = sharedEventTime + mappedOffset`. A positive offset marks a track whose media clock runs ahead, so following it live means holding it back by that offset; a negative offset marks a track that has not reached the current event yet. Setting an offset replaces the previous one, so applying the same calibration twice does not accumulate. A track without an offset is reported as `not_aligned` instead of being placed at a guessed time.

`core.Playhead` is the shared event clock: it starts paused at zero, advances only while playing, and seeking keeps the paused or playing state. Pause, resume, and seek move this clock and every track's target together; they never change a stored offset. `Timeline.AdjustShift` adds or subtracts one step from the stored offset and returns the new value, so ten 0.1-second nudges produce one second. An overflow returns `core.ErrTimeRange` and leaves the old offset in place. Neither type decodes media, seeks a player, or talks to a network.

## HLS metadata reading

`core/hls` does exactly two things: read the description of one HLS playlist, and read the audio and video tracks it carries with each track's first sample time. It uses `gohlslib` to parse the playlist and the segments, does not hand-write a parser, and does not download segments it does not need. `Read` accepts a media playlist only, leaving variant choice to the caller; `Probe` accepts a multivariant playlist, where the library picks the default variant.

A track's PTS is meaningful within its own stream: the library normalizes timestamps to that stream's first sample. The wall clock an `EXT-X-PROGRAM-DATE-TIME` entry declares can give a candidate cross-stream reference, but the same wall clock in two different live sources does not guarantee the same match event: different direction, transcoding, and buffering all change how content relates to time. `Align` therefore produces candidate offsets and does not claim content-level alignment. When the declaration is missing it returns `core.ErrNotAligned` instead of guessing an exact match. `Attach` turns a probed stream into Core sources and tracks and rolls back on failure; `Apply` validates first, then stores the offsets on `core.Timeline`.

Addresses must use HTTP or HTTPS and contain no credentials. Public metadata reads, including redirects and playlist subresources, use a connection address checked by `internal/netguard`. Timeout, cancellation, and HTTP response failures remain distinguishable. Error text omits credentials, query parameters, and fragments.

## Desktop adapter (MyGo)

`desktop/` registers opened media as Core sources. HLS probing registers declared tracks, while a local file or direct media address uses video and audio placeholders because MyGo does not enumerate those tracks. A session can hold several saved stages, each represented by a Core Scene. The desktop output points to the stage the user selects. `apply()` sets each player's visibility, mute, and volume from that stage and the current listening controls.

The desktop adapter keeps one player per source during steady playback. During a reload, the previous player continues supplying picture and sound until its replacement is ready. When the active stage uses a source only for sound, the adapter keeps its player alive and hides its picture.

The application exposes Stage, Diagnostics, and Settings from a shared navigation bar or narrow-window menu. The stage contains its scene rail, canvas, transport, and Sources, Mixer, and Sync console. The console can fold, hide individual panels, or resize. A narrow window uses tabs and a Properties drawer, and a setting switches to one row per source.

Stage membership is independent of picture visibility and audio routing. An imported source belongs to its importing stage until the user shares it. Unlinking an unshared source from that stage deletes it. A shared source remains in the catalog. Switching stages or unlinking a source stops players the active stage no longer uses. MyGo may keep one paused player until another produces its first picture.

The Sources panel uses the stage's actual placement to distinguish visible pictures from sources that exceed the selected layout's slots. The primary control sets the first slot. Each independent player has its own play and pause control. The stage transport controls the current stage's players. When a stage includes a member of the active sync group, it also controls the other players in that group.

The diagnostics page reports the replay buffers this run opened: for each one the cached segments and bytes, the recordings and the bytes they take, how many files the system would not let the buffer remove, and a short name for the buffer instance, with the limits the settings allow stated on their own line as a limit rather than as usage. Its one action, "Forget recordings nothing plays", asks each buffer to drop the recordings no lease holds: a recording a player has open is left alone, and the page names the file that stayed and why. The bytes a pass reports are measured before and after it, so a file the system still holds is never counted as freed. While a playlist read fails — or a segment cannot be fetched and stored — the buffer's row names the read that failed; only a segment that actually lands clears it, so a playlist that parses while its segments are refused still reads as an outage, and the log keeps how many attempts it took. A poll stops at the first segment it cannot store rather than skipping it, so a segment that starts working is picked up; one that has left the live window is let go, and the Core records the gap it leaves. Addresses are shown and logged without their user info, query or fragment, so a signed address never writes its token into the page or the log, while the reason it failed — the HTTP status, for one — stays. A source that will not open is the same: the item's error, the session's last error and the status bar carry the stripped text, so a signed address in the reason the player gave is never shown. The same rule applies where the Core stores a gap's reason: it is redacted before it is kept, because a window shows it and every log that describes the buffer prints it. A failure that happens away from the drawing thread — a save that did not land, an anchor that could not be measured — is counted for the run, and the page states how many and the newest one; dismissing the status bar's message hides the message, not the count.

Theme, text size, font, compact spacing, and “Show the timeline under the stage” apply immediately. Language is in General, and Console layout is in Appearance. Both use Apply. If the original settings file is damaged, the app applies changes in memory and preserves the file.

Workspace memory saves the window bounds, last page, and Rail, Inspector, and Dock states. A frame outside all displays returns to the primary display. The DVR section shows the active retention and byte limits and identifies whether they come from flags, settings, or defaults. A zero byte limit removes that limit.

Workbench shortcuts are Ctrl+1 through Ctrl+3 for navigation, Ctrl+S/H/R for the selected source, and F11 for entering full screen. Text fields and modal dialogs take precedence. Viewing mode provides F11, Esc, Tab, Space, M, and Up/Down.

The Sources section remembers the sound of a source somebody added: it is off by default, and with it on an address is kept by its normalized identity — scheme and host lower-cased, the default port dropped, the path left exactly as it was typed — because collapsing `/a//b` into `/a/b` would hand one source's volume to another; an address carrying credentials, a query, a fragment or a scheme the build cannot open is refused rather than stripped, and a local path is remembered only as an absolute path. Changing the volume of a source given with `-media` is not remembered, the level is installed before the scene's first audio state is applied, and a remembered level never bypasses the unaligned mute. A remembered level is routed into the scene's own level and handed to the player, so the card and the output agree rather than only the card knowing; an Apply that changed something else keeps the addresses remembered after the draft opened, unless the draft pressed Forget; and a start that could not read the settings file writes no memory, as it writes no workspace.

The desktop saves a JSON session next to its settings. Each scene stores its layout, primary order, picture positions, and audio routing. Startup restores the metadata first and reopens the active stage's sources in the background. Saved source IDs reconnect newly registered tracks to their assignments. Recovery can be cancelled, and unavailable sources remain available for retry or removal.

A snapshot keeps names and scene assignments for network addresses containing credentials, a query, or a fragment, and asks for a new address at restart. A launch with `-media` uses a temporary session. A snapshot that cannot be read or decoded is preserved on disk with saving disabled for that run.

An import reads in the background and can be cancelled. A failure leaves a notice in Sources with a summary, Retry, Details, and Dismiss. The notice survives unrelated commands, and the details omit credentials, query strings, and fragments. The desktop reports command results and reads them back with the source identity and player generation.

The window can also use a web page as the control surface inside the same window: the native video element sits on top, a MyGo web view below, and the page calls bound methods such as `Panel.Show` through `mygo.call`, which land in that same command entry point. This path has clear costs: the frontend and its bindings must be registered before `mygo.App.Run`, the field names the page sees depend on the lower-case JSON tags of the bound value, the page does not size itself to its element, and `CapturePage` cannot see the web view because the system view sits below the drawn content. The shell therefore keeps a native picture and an optional web control surface; the page consumes commands and snapshots, and the native path remains the working fallback.


One component creates, shows, hides, and closes players. After it detaches a player, it waits for three more frames before queuing the close. The window closes at most one queued player between frames. MyGo closes native players synchronously on the UI thread and each recording lease is released in the background after the corresponding player closes. On exit, the native window detaches its renderer before the app closes the remaining players and waits for outstanding lease releases. Asynchronous first-frame work stops when its generation no longer matches. During a reload, the old player keeps drawing and supplying sound until the new player is ready. Keeping a video element on the stage lets the new player deliver its first frame.

The handover has an explicit failure edge. When the new player shows no picture before the timeout, the old player keeps drawing and keeps playing, the replacement that never started is the one that gets closed, and the source line reports why; a player is released only once a replacement has a picture. Every handover is bound to the instance generation, so a burst of reloads leaves the last one owning the source, the handover object moves with the generation, and no player is closed twice or closed by an older task.

This MyGo build has several gaps, which the application compensates for and records. A network source does not deliver its first picture by itself; one forward seek brings it in. That seek happens once, while the player is opening, the position after it is read back from the player instead of assumed, and if it does not work the player stays not ready and reports the real error: no background task keeps moving the playhead. It is a first-frame compensation, never a time-alignment mechanism. Two videos in the same window, or a video that has not delivered a frame yet, make `CapturePage` panic while reading an empty buffer, so captures are wrapped in `recover` and only log the failure. A player that was never drawn does not advance, so "A's picture with B's sound" only holds once B has been drawn at least once. Replacing the video element that is being drawn stops the window from repainting, so every player's video element stays in the tree and only its visibility changes.

Sound is not judged by ear: `IAudioMeterInformation` samples the default output device read-only, showing a level while playing, zero while muted, and a higher level when two sources sound at once. The meter cannot tell which process is sounding, so each sampling window runs only the observed application and aligns its log in time.


Manual alignment uses a Core timeline with per-track offsets and a shared event playhead. Anchoring or a valid nudge can create a sync group from registered members of the current stage. Stage transport also controls the group when the stage contains a group member. A nudge on an independent stage uses that source's player clock without moving the group's playhead.

A nudge validates the target before storing an offset. A target before the player's first frame leaves the existing offset intact. Unaligned mute protection is off by default, so a new source can be heard. Enable it in Settings → Playback to allow or revoke unaligned audio per source.

A player's `Position()` is that stream's own time, not content time. Two streams starting at different points show different content at the same position, so a cross-source comparison has to use a content mark such as burnt-in timecode. A reported position also does not prove that the target frame is visible.

The player adapter keeps engine details behind `desktop/player.go`. It exposes
play, pause, seek, volume, mute and close operations and a read-only state for
readiness, playback, buffering, position, duration and errors. Drawing, handover
and waking still use the raw player. The time base in `desktop/timebase.go`
converts both directions as `media = event + offset` and rejects negative values
and overflow.

The desktop normally waits three frames before queuing a retired player for
close. When the window stops drawing because it is minimized or hidden, the
retirement timer advances the queue on the drawing thread. The recording lease
is released after the player closes.

Scenarios selected by `-tags scenarios` cover three rapid reloads, adding and
removing sources at runtime, an address that cannot open, and closing down to
zero. Only the last reload owns the source. Window and session agree after a
removal. An HLS source added at runtime can become ready. An unreachable address
may remain at `ready=false`, `err=nil`, in which case the interface shows "not
ready" instead of inventing a reason. The desktop currently pins MyGo at
`v1.0.0-beta.19` (retained reactive UI, MIT) for native Windows playback and no
longer depends on `lobe-mygo` (icons and draggable panels live in
`desktop/icons.go` and `desktop/panels.go`). Other media engines are not current
dependencies and would require separate licence, distribution and integration
work.

The replay window lives in `core/dvr` and `desktop/dvr.go`. `core/dvr` stores one source's segments in a directory, one file per sequence number, rejects a segment that is not a transport stream, keeps a gap instead of hiding it when a sequence number is skipped or a download fails, measures that gap from program-date times when both ends have one, and reports the contiguous ranges it really holds. `Retention` and `MaxBytes` bound the directory; `Evict` removes the oldest segments that are not protected, and `Close` removes files that no reader holds and eventually removes directories the buffer owns. `Join(from)` writes the stored range that holds `from` as a new transport stream file in the buffer directory, so a start that falls inside a segment begins at that segment's first frame, a range that crosses a gap is refused, and the resulting file plays on its own. Each call publishes a new file: a published recording is never overwritten, so a player that has one open keeps reading the bytes it was given, and `Close` removes every recording the buffer published along with the segments. `Record(from)` performs the same cut and also returns a `Recording`: a unique id and file name, the requested buffer time, the buffer time of the file's real first and last frame, the sequences it holds, the ranges and gaps as they stood, the source identity, and the file's size and timestamp. A cut pins its source segments and reserves space under the buffer lock. It streams those files to a temporary recording outside the lock, then checks the budget and publishes under the lock. Eviction and close preserve pinned segment files until the last cut releases them. `Recording.BufferTime(position)` is `position + StartBufferTime` on the buffer's own clock, which begins at the first segment the buffer stored, not on the source's media clock. Reaching the source clock needs a measured `Anchor{Source, BufferStart, MediaStart}`: `SourceMediaTime(position, anchor)` refuses with `ErrNoAnchor` when the anchor is missing or belongs to another source, instead of assuming the buffer started at zero. `EventTime(position, anchor, offset)` adds `StartBufferTime` to the file position and maps that buffer time through `Anchor.ContentTime` -- buffer time is the content clock the Core timeline holds -- then subtracts the confirmed track offset, because Core fixes `media = event + offset`; `SourceMediaTime` stays the explicit container-domain mapping for opening a file at a timestamp. `Valid()` reports whether the file still exists at that size. The requested time is not the file's first frame; only a request exactly on a segment boundary makes the two equal. A published recording stays while a consumer holds it: `Lease(id)` hands out a reference that the desktop takes when a player opens the file and gives back when that player really closes, so `Release` and `Close` remove only recordings nobody holds, and a file Windows still has open is reported through `PendingCleanup` instead of being assumed deleted. The recording budget (`Options.RecordingBytes`) is separate from the segment budget: a cut first drops the oldest recording nobody holds and is refused with `ErrNoSpace` when everything left is leased, so room is never made by deleting a file a player is reading. The `lease` scenario shows the rule end to end: with a 5 MiB budget and one leased snapshot, three further cuts each drop an unleased one, the leased file stays valid and still decodes after `Close` removed every segment, and it disappears only after the consumer closed and the lease went back. `-dvr-recording-bytes` sets that budget (default 256 MiB; 0 means unbounded) and the desktop takes one lease per player instance.

Switching a source to a recording is a transaction in `desktop/replay_swap.go`, not an address change. `RecordAndLease` publishes the recording and issues its lease under one buffer lock, the replacement player is opened on the drawing thread, and the switch is committed only after that player shows a picture: then the item's player, recording and lease are replaced in one main-thread step, and the old player is closed before its lease goes back. A player that cannot open the file, one that never starts and a switch overtaken by a later one all close the replacement, give its lease back and leave the picture and lease the item already had. The item keeps its own address and Core source throughout; the recording it is showing is recorded next to them, so the window and the logs can say "this is history of source 1" instead of pretending the source moved. Closing a source while a switch is still waiting finishes that replacement once — a `sync.Once` owns its player and lease, so the close and a late rollback cannot both give the same lease back — and a player that was showing a recording keeps its lease until it is really closed, even while it waits paused for another player to take over. A buffer only cuts recordings for the source it was started for, and a source that is not in the scene keeps its replacement hidden, so a background switch never takes the picture. The `swap` scenario covers the six switch paths, fails the run when a lease count or the recording on the stage is wrong, and asserts "no lease open" and "no player open" separately; `swap-two` covers a buffer of another source and a background switch.

Three identities are kept apart and never stand in for one another. `PlayerGeneration` names one player's life inside an item and moves when a switch replaces that player. `SourceMediaEpoch` names one run of the source's media clock: `Buffer.Epoch()` starts at `Options.SourceEpoch` (or 1) and moves forward when the playlist states `EXT-X-DISCONTINUITY`, so a recording cut before the jump keeps the epoch it was cut in. `BufferInstance` names one DVR buffer: `Buffer.Instance()` is fixed when the buffer is created, so two buffers of the same source keep two clocks even though their recordings name the same source. `RecordAndLease` copies the instance and the epoch into the `Recording`, and `Anchor` declares the same three things plus the interval it was measured in. `SourceMediaTime` refuses with `ErrNoAnchor` unless the anchor was measured (`MeasuredAt`), names the recording's source, came from the same buffer instance, is for the same epoch, and states an interval that contains the buffer time being mapped. A replay switch therefore increments only the player generation: the `swap` scenario prints `buffer buf-… epoch 1 -> buf-… epoch 1, generation 1 -> 2` and fails the run when any of the three values moves.

An anchor is **measured**, never inferred from the source id. `desktop/replay_clock.go`
asks ffprobe for the container timestamp of the recording's first frame and pairs
it with `Recording.StartBufferTime`. Measurement runs in the background after
the buffer holds a segment and never on the drawing thread. An anchor names the
segment it measured through `Buffer.CurrentSegment()`, which returns the
segment, epoch and buffer instance under one lock. A failed measurement is
retried when `Buffer.NewestSegment()` reports another stored segment. If one
segment cannot be read twice, the runner measures the newest segment and anchors
on that segment's own buffer start. Earlier windows stay refused.

Conversion follows `B = R + StartBufferTime`, `C = B` and
`E = C − the track's confirmed offset`. The container mapping
`M = Anchor.MediaStart + (B − Anchor.BufferStart)` is used only to place a
position inside a file. It refuses an unmeasured anchor, another source or
buffer instance, an epoch changed by a discontinuity, a window before the
measured segment, a window not contained in one contiguous range, or a track
without a confirmed offset. A zero offset is valid only when confirmed.

`commonReplay` converts each source's `Available()` start through its measured
anchor and derives the end from the window length. It does not subtract raw
buffer times as if they were media times. Container timestamps and content time
are distinct. Two files with the same frames but shifted container timestamps
can map to the same content time and player window. Material with a mux delay
also differs between the player's presentation time and its container time, so
event time is built on content time and the container conversion is used only to
open files.

The shared window is a candidate intersection on the content clock. It becomes
an authorised seek range only after `PlanSeek` succeeds. A settled player
position still does not confirm the frame.


A recording's own timeline is the buffer's clock, which begins at the first segment the buffer stored, so position `p` inside the file is buffer time `StartBufferTime + p`, where `StartBufferTime` is the first frame's buffer time and usually less than one segment before the request. That clock is not the source's media clock: the buffer may have joined a live stream mid-flight, so a recording is only placed on the source clock through an `Anchor` measured for that source instance, and a missing or foreign anchor is refused rather than defaulted to zero. Shared event time then subtracts the confirmed track offset. The `contract` scenario checks this against a source with a burned-in timecode: asking for 3 s produces a file that starts at 2 s, its first frame shows `00:00:02.000`, one second into the file the burned-in clock reads `00:00:03.000`, the time that was asked for, and a second cut leaves the first file intact.

The desktop adapter polls each live source's playlist once a second into such a buffer, independently of the picture: pausing the output does not pause the input. Two buffered sources agree on a common window by converting each `Available()` range to shared event time with the same offset rule as the timeline and intersecting the results; a source without a known offset makes the answer an error rather than a guess, and a source whose range does not overlap is reported rather than silently dropped.

A recording can be registered as a source when the session starts and shown
through the scene. A source imported while the session runs can also open and
draw: the player is created on the drawing thread, and after it reports ready
the stage draws it and the position advances. The `replay` scenario covers four
opening paths: registered at startup, hidden then switched to, imported while
the session runs, and reopened over an existing card. The `sources` scenario
covers an imported local file. A file written by `Join` can be opened as the only
source of a separate process, which is what `desktop`'s `-replay` mode does.

A card created or reopened while the session runs can draw a picture: players are created on the drawing thread, and both live playlists and recordings draw normally.

Cached segments are only checked structurally: a length that is a multiple of 188 bytes, a sync byte at the start of every packet, and a refusal of content that cannot be read or is not a transport stream. That does not prove every frame decodes, so the accurate description is "a bounded HLS segment cache, contiguous range queries over the cached segments, and recording joins"; playing a joined recording has been verified only on Windows with MyGo as the only source.

### Replay clock contract

Three time domains are named separately, and none of them may stand in for another:

| Domain | Produced by | Rule |
| --- | --- | --- |
| `ContainerPTS` | ffprobe's container timestamps, mux delay included | Diagnosis and basis identification; also what turns a file position into a player window (`MediaTime`/`playerWindow`), but never Core media time |
| `ContentTime` (buffer time) | The DVR buffer's own clock, counted from the first segment it stored | This is the media time Core's timeline uses: `commonReplay`, `Recording.EventTime` and `replayEventTime` are all built on it |
| `EventTime` | The Core timeline | `ContentTime` minus the track's **confirmed** offset; zero is legal only when confirmed |

Conversion and refusal:

- `B = R + StartBufferTime` (file position to buffer time), `E = B − the confirmed offset` (event time). The container takes no part in this chain.
- Opening a player is a different conversion: `M = Anchor.MediaStart + (B − Anchor.BufferStart)` (container time), then `playerWindow` turns that into a player window.
- An anchor must be measured (`MeasuredAt` non-zero), name the recording's source, the same buffer instance and the same epoch, and state an interval that covers the position being converted; anything else returns `ErrNoAnchor` instead of extrapolating.
- A position inside a recording is a **file position**, not buffer time; `Recording.EventTime` adds `StartBufferTime` itself, so callers must not add it again. The reverse goes through `replayPosition`.
- Two files with the same content but different container timestamps can convert
  to the same event time. That shift stays in the file-position conversion and
  never becomes a track offset. Writing the container difference into the
  second source's `TrackOffset` would falsify what a track offset means.
- A shared window is a candidate intersection in content time. A settled
  `Position()` still does not mean the target frame is on screen, so the window
  becomes a seekable range only when `PlanSeek` authorises it.

The replay inspector accepts a position inside the candidate common window. `PlanSeek` authorizes that target separately for each source, and the transaction confirms ownership before committing. The account distinguishes refusal, rollback, and position settled. A settled position does not confirm frame presentation.

The window exposes seeking only for a stage already in replay. The internal live-to-replay transaction is in `desktop/replay_enter.go` and has unit tests in `desktop/replay_group_test.go`. Cross-source content matching remains experimental. Audio continuity at a replay switch and seeking at the very first frame of a cut have limited real-window evidence.

### The replay authorisation contract

`PlanSeek` in `core/dvr` turns one replay request into an immutable `SeekPlan`: the target event time (private, read through `Event()`), the recording and file position each source would have to open, and the identities the decision was made from (source, buffer instance, epoch, player generation, recording id). Every buffer, anchor and recording must set a non-empty instance: three blanks compare equal yet prove nothing about which buffer produced them. It only decides — it opens no player, changes no scene and moves no lease — so it is provable with unit tests alone.

Every condition is checked separately, and any failure returns an error wrapping `ErrNotAuthorized` that names the source and the condition:

- An offset must state **where it came from** (`Alignment{Basis}`); only `measured`, `manual` and `shared-start` count, while an undefined basis or an empty one does not, not even for a zero offset — two buffers that joined a live stream at different moments both report `ContentTime=0s`, and equal numbers do not prove the same frame.
- `event + offset` must not overflow, and the content time must not be negative.
- The target must lie inside the **one contiguous range** the buffer holds; a gap, a skipped segment or an evicted range is refused rather than clamped.
- The anchor must be measured, name the recording's source, the same buffer instance and the same epoch, and state an interval covering the time; **the segment it measured must still be inside the range the buffer holds**, so an evicted measurement stops authorising anything.
- The recording must really cover the target content time (`[StartBufferTime, EndBufferTime)`, the right edge being half-open) and have an identity to open (a non-empty id and path).
- The file position is content time minus `StartBufferTime`, so a file cut mid-buffer starts at 0 instead of at the requested time.
- The plan binds the **player generation**: replacing the player invalidates it even when the source, instance, epoch and recording did not move.

`SeekPlan.Matches` compares again before anything is opened, and it compares the **whole identity snapshot** (source, buffer instance, epoch, player generation, offset and its basis, contiguous range, anchor measurement, recording identity) rather than the projected file position: a re-measured anchor or a replaced player can land on exactly the same position and still not be the same decision. A rebuilt buffer, a moved epoch, another recording, a withdrawn offset or a replaced player makes the old decision stale, and the answer says which source changed. The plan's hops are private and `Hops()` hands out a copy, so a decision cannot be rewritten after it was made. This layer only answers "where may we logically go"; whether a position settles, and whether the target frame is on screen, belong to the transaction and the result account and are not pretended here.

### Adapting a live session to that contract

`desktop/replay_seek.go` reads **the session as it stands** into the `SeekSource` values `PlanSeek` needs, and reads it again before commitment. Like the contract itself, it opens no file, cuts no recording, takes no lease and touches no player.

- Every field comes from live state: the recording that was really published, the anchor that was really measured, the offset the timeline holds, the generation of the player. Nothing is defaulted.
- **Where an offset came from, and which buffer clock it was placed against, is recorded as a fact.** Anchoring a source and the ±0.1 s nudge both write `manual`, together with the buffer instance and epoch the player was reading at that moment. `shared-start` stays defined for a check this build does not perform: choosing a source as the reference does not prove that two buffers started on the same content frame, so nothing may claim it. `SetShift` moves a number and proves nothing: an offset with no recorded origin is the first case the adapter refuses, because a zero offset and an unconfirmed one look identical.
- **An origin belongs to one buffer.** Content time counts from the first segment a buffer stored, so a calibration made against one buffer says nothing about a buffer built later for the same source; a re-measured anchor does not help either. The adapter refuses when the recorded instance or epoch differs from the buffer it is reading, and only placing that buffer on the timeline again makes it usable.
- **Only a player showing that buffer's recording can record an identity.** A live player runs beside its DVR buffer, but nothing has shown that the live position is that buffer's content clock, so a placement made while it plays records no identity and cannot authorise a replay; the refusal says the offset was placed on a player that was not reading this buffer's recording. A recording player does read a buffer's clock, but through its own file's zero, which begins `StartBufferTime` into the buffer: the playhead an anchor sets and the target a nudge computes are content positions, so they are translated into file positions before the player is asked to seek, and the placement is recorded against that buffer.
- **A recording is never invented.** A source may hold a buffer, but only a `Recording` that was really cut counts; without one the answer says there is no recording to plan around, instead of filling in an id or cutting a file to satisfy the contract.
- **A snapshot cannot splice two moments.** The instance, epoch and ranges are read under one lock (`Buffer.State()`), then read again and required to match; if they moved, the answer is that the buffer changed while its state was read. The test hook `replaySnapshotHook` sits between the two reads, so a unit test can push in a discontinuity and prove the refusal happens. The session is then asked again: a `runners` entry now pointing at another buffer, or an item whose source or generation changed, is refused as replaced while the state was read — the old buffer would otherwise be perfectly stable and its two readings would agree while describing something the session no longer plays.
- Every failure path only returns an error: the player is still nil, nothing was queued for closing, and the buffer's instance and the item's generation are unchanged. `planReplaySeek` hands each source to `PlanSeek`; `confirmReplaySeek` takes the snapshot again and asks `Matches`, passing core's reason through unchanged.

### Turning a decision into resources

`desktop/replay_txn.go` carries out one authorised decision. It reuses the replay player lifecycle that already existed — `recordAndHold` publishes a recording and takes its lease in one step, `measureRecordingAnchor` measures the file that was really written, `openReplayFile` opens a player — and adds only the transaction around them; there is no second player path.

- **The plan is rebuilt from the files that were cut**, not carried over from the one the transaction started with. Each hop's content time is cut, the new recording is measured, and `PlanSeek` runs again on the cut files; a hop whose position does not match where its file starts ends the transaction before anything is committed. The recording and its lease come out of one call, so a file that exists always has a lease holding it.
- **Nothing is replaced until everything is ready.** Each replacement player is drawn under the picture its source already shows (`stage` asks `pendingSeekPlayer`), because a player that is never drawn never produces its first frame, and the transaction waits for one within the same handover budget the single-source switch uses. Only then is the session re-read (`revalidateSeekTxn`): the item's generation, the runner behind it, the calibration's buffer identity and the rebuilt plan's `Matches` must all still hold.
- **The commit is one drawing-thread step** that swaps recording, lease, anchor and player for every source at once and bumps the generation. Everything it depends on is re-checked **inside that same step, before anything is installed**: if one source turns out to have moved, no source changes at all. Old players are closed and old leases released after the swap, so a viewer never sees an empty stage, and a failure anywhere before the commit closes what it opened, releases the leases it took and leaves the sources exactly as they were.
- **The commit does not land the players on the target frame.** A file cut for the target starts at a segment boundary, so the target may sit a few milliseconds into it; the players are at their file's start and the log says how far the seek step still has to go. Asking them for a position and confirming it belongs to the post-commit positioning step, and neither step may claim a frame was confirmed.

### Landing the players on the target

`settleSeekTxn` runs inside the same transaction, after every replacement has drawn a picture and before anything is committed. Each player is paused, asked for the target's offset inside its own file (`step.offset`, the plan's hop position, not the start of the file), and polled until it reports that position twice in a row within `seekSettleTolerance` (40 ms) while ready and not buffering. A player that keeps playing is played again from there once it has arrived.

- **A player that never arrives is rolled back like any other failure**: the transaction closes what it opened and releases its leases, so a session is never left on a file that cannot show the requested moment.
- **What the transaction proves is a position, not a picture.** The engine reports where the player was asked to go and has no reliable way to say that the frame at that position is the one on screen; the transaction records the position each player *reported* (with what it asked for and the residual between them) and never claims a confirmed frame. An engine error counts as no arrival, and a player within the 40 ms tolerance has not necessarily moved at all, so the log says `requested`, `reported` and `residual` rather than repeating the request.

### One session, two kinds of replay

A single-source switch (`playRecording`) and a multi-source transaction can overlap. They hand the session back rather than sharing it: the transaction checks that it is still the registered transaction inside its commit step, before anything is installed, and the switch checks the item's generation before replacing a player. A switch that was overtaken closes the player it opened and releases its lease exactly once; a transaction that was overtaken installs nothing.

Closing the session aborts an open transaction first, so leases and players go back through the same path a failure takes. The two-second budget there is a reporting threshold, not permission to close underneath the work: a preparation may still be inside a cut, an ffprobe or a player open and still reading the buffer, so the close logs that it has waited past the budget and then waits for the preparation to return before it closes any buffer. The preparing work also checks ownership after it opens a player, and closes that player itself if the session or a newer transaction has taken over; each transaction signals when its work has returned, and closing the session waits for that signal (bounded by `seekShutdownWait`) before it closes the buffers the files were cut from. The scenario `interleave` runs both orders and the closing case in one session and reports on leases and generations.

While a replay transaction drains, the window keeps its drawing thread available for posted steps and player cleanup. Each dispatch has a deadline. Stopping a transaction cancels measurement, and stopped steps do not use players that have been given back. A preparation owns its recording lease until the player and lease can be transferred together.
### The Mixer panel

Stage → Mixer shows each routed source's level, source mute, solo, and scene mute. Clear scene mute changes the scene mute without replacing the route or affecting the source's own mute. Use only this source for stage audio replaces the stage audio routes, while adjusting a level keeps the existing routes and scene mute. The window's audio and routing checks are listed in the verification index.

### The listening overlay

Mute, master mute and solo are a listening overlay, not a mixing bus. The
scene keeps saying who is routed and at what level; the overlay decides what is
heard right now:

- **A source's own mute** silences that source and nothing else. It does not
  change the level stored for it or its place in the routing.
- **Master mute** silences everything for as long as it is on, and turning it
  off brings back what each source said for itself.
- **Solo** keeps one source audible and silences the others. Clicking the same
  source again leaves solo; clicking another moves it. The other sources' volume,
  mute and routing are untouched, so leaving solo returns the mix to what each
  source says now — including changes made while solo was on.

The unaligned protection still wins: soloing a source whose shift is unknown
does not quietly take that protection off, and the command says so. A solo over
a source the scene does not route is refused rather than silencing everything
for nothing, and a solo whose source leaves the session is cleared with a log
line.

`apply()` composes the effective mute from the scene's level, the source's own
mute, master mute, solo and the unaligned protection, and only then tells the
player. Changing a volume keeps whatever mute the scene already carries, so
moving a slider cannot turn a muted track back on.

This build has no shared PCM bus: there is no ducking, panning, EQ or output
device switching, and the UI must not offer them.

### What a comparison found

A probe compares two windows of audio from local files and offers an offset. The inspector shows
that offer as an account, not as a number:

- **What was compared**: both sources, the track of each that was decoded, both
  windows, and how much of them actually overlapped at the proposed offset. A
  proposal built on four seconds of overlap and one built on thirty are different
  strengths of match. The comparison decodes `0:a:0`, so the window names the audio
  track it read, and a source without one is refused rather than described as a
  picture.
- **How strong it is**: the peak, the next candidate and where it sits, and the
  confidence the comparison computed from the gap between them. A peak of
  `1.000` next to a runner-up of `0.105` is a match; two peaks a hair apart are
  not, and the numbers say so before anyone applies them.
- **What it would change**: the suggested offset, the offset the timeline holds,
  and the difference between the two.
- **Whether it still holds**: the probe records the state it started from, so a
  nudge made while it ran (or after it finished) turns the account into
  `expired: …` with the reason. The status bar renders its summary from the same
  report, so it cannot keep saying `now +0.000s` for a session that moved.

When the newest comparison does not finish at all, the failure is the first line
and any earlier proposal is labelled as an earlier one; a session that failed to
measure must not look as if it had just measured something. The failure line
describes the pair it actually compared; the earlier proposal stays below it as
an earlier one and is never presented as the target that failed. A comparison's
result is accepted by the attempt number it was started with: only the current
attempt updates the account, and an attempt a newer one replaced is logged and
otherwise ignored, however late it finishes.

The account is read-only. It derives from a finished suggestion plus the
session as it is now, and rendering it writes no shift, so a window that redraws
cannot align anything. Refusals keep their measurements visible: a refused
comparison still shows the windows it read and the peak it found, because that is
what makes the refusal checkable, but it never shows a proposal. The inspector
uses the warning colour for the latest comparison failure even when an older
valid proposal remains visible. The colour returns to the proposal's state only
after the failure is cleared.
### Reading the timeline

The dock is a read-only view of what the session actually knows, one line per
source: the track and whether it is the sync group's reference, where the
offset came from, the offset itself, the media time the timeline maps the
shared event time to, and the clock the player itself reports.

Three things stay apart, because they answer different questions:

- **The event time** is the shared time the playhead holds.
- **The mapped media time** is what `core.Timeline.MediaTime` returns for that
  event. It is a request, not a measurement, and it is unknown for a track
  without a shift.
- **The player's position** is what the player reports. A player showing a
  recording reports a position inside that file, so the line says `file` there
  and `stream` otherwise; the file position is not the buffer's content time
  (see the replay clock contract).

A track with no shift reads `not aligned`, never `+0.0s`. An unknown alignment
and an alignment that happens to be zero are different facts. The reference
comes from the sync group that exists, not from whichever source is first in the
window. A row describes the reference track itself when it belongs to that
source. Core allows an audio track to be the reference, so always choosing the
picture would hide the track the group aligns to.

Drawing the view is a pure read: it sets no shift, moves no playhead and touches
no player, so a frame that redraws the dock cannot change what a person aligned.
### The replay result account

`desktop/replay_report.go` keeps one account per transaction, and keeps two things apart that are easy to confuse:

- The **phase** describes the transaction: `preparing`, `committed`, `refused`, `rolled back`. Only `committed` is published as a switch. A rolled back transaction keeps the positions it measured but is never shown as a success, and a refusal carries the reason it was refused.
- The **source detail** describes each source: what it was asked for, what its player reported, and the residual between the two. A settled position is reported as a settled position; `FrameConfirmed` is always false, because the engine reports positions and nothing in this build confirms that the frame at such a position is the frame on screen.

The workbench shows that account in the inspector, read-only, through `lastReport()` alone. It colours the phase (`committed` reads as a success, a refusal and a rollback read as what they are) and never reads the transaction itself, so a preparation that is still running cannot appear as a replay that happened.

The account is an immutable value held by the session: `lastReport` returns a copy, so a surface cannot turn a rollback into a success by waiting or by editing what it holds, and it never reads the transaction's live bookkeeping.
Two details follow from that contract. Whether a source has a position is carried by the transaction's "measured" flag, not by the value: a player that really reports `0s` for a 10 ms target has been measured, and the report keeps `requested 10ms, reported 0s, residual -10ms` in milliseconds (`time.Duration` wording) rather than rounding it away. And an account never moves backwards: a transaction that finishes earlier but publishes later keeps its line in the log, yet cannot replace the account of a request that came after it, so a surface never shows an old success over a fresh refusal.
## Web client

`web/` is one Go package (`package main`) that embeds `index.html`,
`app.js`, `styles.css`, `tokens.css`, `icon.svg`, `icon.png` and `vendor/`. One
process serves the static page, exposes one Core session as JSON, and serves
test media under `/media/`. It binds a loopback address only and prints a
bootstrap address carrying the page token at startup. The page strips the token
from the address bar, stores it in same-origin `sessionStorage` for reloads, and
sends it as `X-MuxShift-Token`. The legacy native host uses a separate
`X-MuxShift-Bridge` header for `/api/import`. `/api/session`, `/api/scene` and
`/media/` require the page token. Cookies are not credentials.

A page mutation must send JSON and an `Origin` matching the request's scheme
and host. The legacy Native Host lives in `extension/host/`, requires a separate
build and browser registration before use, and sends its bridge token in
`X-MuxShift-Bridge`. Every request must name a loopback `Host`, and responses
carry no CORS header. `/media/` accepts only `.m3u8`, `.ts`, `.m4s` and `.mp4`,
sends the matching content type and `X-Content-Type-Options: nosniff`, and uses
`os.OpenRoot` so `..`, symbolic links and junctions cannot escape
`-media-root`. A scene change applies in full or is rejected in full.

The page plays HLS through hls.js (the 1.7.4 light build vendored under
`web/vendor/`, Apache-2.0, with its source, size and SHA-256 recorded in
`web/vendor/README.md`) on top of Media Source Extensions, and hands MP4 files
straight to a media element. Local HLS requires Media Source Extensions.
`GET /api/session` reports sources, tracks and the
current scene. `POST /api/scene` changes it through `SetSceneVideo` and
`SetSceneAudio`. The web client shares the Core meaning with the desktop: the
picture comes from one source, the sound may come from another, and each level
and mute state stands on its own.

The difference from the desktop is stated rather than assumed: the web client does not align sources, keeps no history, can only seek inside what the browser has buffered, and starts a live playlist at the live edge. Browsers allow sound only after the user interacts, so every source starts muted and the first click unmutes the source the scene says is heard. Playback failures surface as hls.js error types or media element error codes, and are never smoothed over.

## Browser extension

`extension/` is a Manifest V3 extension whose permissions are `activeTab`, `scripting`, and `storage`, with a `host_permissions` entry for `http://127.0.0.1:8731/*` only, so it cannot read any page until the user clicks it. After a click the background script runs one read-only scan in the active tab: it collects `src` and `currentSrc` from `video`, `audio`, and `source` elements plus media-looking resource entries. For `blob:` addresses, the extension explains that the page holds the media segments. It rejects `mediasource:` and other non-HTTP(S) schemes, as well as addresses carrying credentials.

The popup shows candidate addresses with keyboard selection and an expandable full link on each row. On a supported live page, the popup can find a playlist address and offer it for manual handoff. Navigation invalidates older candidates and pending responses.

The popup exchanges the six-digit Diagnostics code for a token at POST /pair
and stores it in `chrome.storage.local`. Redemption expires the code. Five
consecutive failures against the current code also expire it, so the user must
generate a new code in Diagnostics. The desktop stores its token only in process
memory, so closing the window ends the pairing.

The extension posts `{url, requestId}` to `http://127.0.0.1:8731/import` with the
`X-MuxShift-Handoff` token. The listener requires its exact `Host`. A browser
origin must equal the pinned
`chrome-extension://agacmebmmcbkclbblmekgdkfcehehccl` origin, and both CORS
preflight and response headers allow only that origin. JSON bodies are limited
to 8 KiB. `/health` receives the same token and reports `paired`, which lets the
extension detect a restarted desktop and discard the stale pairing. Import logs
keep only the scheme, host and path because signed query parameters can carry
credentials. Retrying an unconfirmed import with the same request ID reuses the
desktop's result for up to two minutes.

The popup distinguishes scanning, pairing, sending, and desktop acceptance. Acceptance means the desktop has queued the import. Later playback or decoding failures appear in Stage → Sources.

The extension checks that resolved and selected addresses use HTTP(S), name a host, and contain no credentials. Pairing, health checks, and delivery use the fixed loopback origin. A supported site resolver runs in the page. The popup presents its result without probing the candidate host. The desktop uses the same source import command as Stage → Sources.

A release ships the loopback extension in an `extension` folder beside `muxshift.exe`. Settings → About shows that folder and opens it in the file manager. The user loads the unpacked extension and pairs it with the desktop. The legacy native-messaging host for Web imports lives in `extension/host/` and requires a separate build and browser registration.

## Separation experiment

`tools/separate/` splits one recording into a vocal and a non-vocal WAV file with chunked inference on a UVR MDX-Net ONNX export. It is not part of the playback path: neither client calls it, and there is no user-facing switch. The implementation follows the reference project `ultimatevocalremovergui` (`STFT` and `demix`): 44.1 kHz stereo, a 6144-point Hann window, hop 1024, 3072 kept bins, chunks of `hop * (dim_t - 1)` samples with Hann overlap-add, and the non-vocal stem taken as the mixture minus the vocal stem. The model input and output are both `[1, 4, 3072, 256]`.

The repository ships no model weights and no fixed test set of real programme
recordings, so it cannot claim separation quality, end-to-end latency, or
hardware performance. Chunk length is a model-input parameter and must not be
used as a fixed time offset between sources. Playback integration would also
need to preserve the source, sample rate, original timeline and processing delay.

The weights have no confirmed license: the code repository states MIT, the weight repository has no LICENSE file, and the upstream issue asking about it was never answered. The model therefore lives only in the ignored local experiment directory, the script requires an explicit `--model` path, and neither the repository nor a release ships any weights.

## Alignment probe experiment

`tools/align/` answers "how far apart are these two recordings?" from the content alone: `match.py` reduces a WAV to 10 ms-hop log-energy envelopes at 16 kHz and cross-correlates them, and `frame_hash.py` samples frames with ffmpeg, shrinks each to a 16x16 grey thumbnail, and averages the correlation per lag. Both report the best candidate, the runner-up, and how far the best stands above the median lag; when that gap is too small they refuse and name the failing test instead of picking the highest peak and calling it aligned.

Estimate alignment offset runs ffmpeg off the UI thread and correlates 16 kHz RMS envelopes sampled every 10 ms. The comparison checks minimum overlap and distinguishes peaks separated by more than 500 ms. The proposed offset is ReferenceOffset + (MediaStart_B − MediaStart_A) + LocalMatchOffset. The app checks both source identities, player generations, offsets, and group before displaying a current result. The proposal leaves the timeline untouched. Closing the window cancels the comparison.

Automated tests use synthetic audio and fingerprints to cover positive and
negative lags, invalid parameters, and output boundaries. The repository does
not include real match footage as a fixed test asset, so the video
fingerprint's accuracy on real broadcasts remains unverified. The tool only
offers a candidate offset and does not change the Core timeline.

## Boundaries

- Support independent sources and multiple synchronization groups; do not hard-code two sources as a Core limit.
- Sources, tracks, synchronization relationships, and output scenes are separate
  concepts. `core` fixes their shape, the event timeline, HLS metadata reading,
  and a bounded replay buffer. The desktop application registers several sources
  in one session, selects picture and sound per scene, adjusts each level,
  aligns one source against another by hand, keeps a bounded history of a live
  source, cuts a recording out of it, and plays and seeks that recording in the
  session. The web client plays several sources in a browser and switches
  picture and sound, and the browser extension hands one page address into the
  same session. Voice separation exists only as an experiment outside the
  playback path, and automatic alignment exists only as a read-only probe.
  Capture, mixing, automatic cross-source synchronization, a user-facing
  live-to-replay entry, and live separation are not implemented.
- Browser session access and media capabilities vary by platform. Web cannot assume access to Edge cookies or arbitrary third-party streams; the client states what it cannot do instead of imitating the desktop.
- Keep the Go Core separate from the MyGo UI lifecycle. The desktop application uses MyGo's native playback; other media engines, audio inference, and transport protocols are undecided, and candidates are not installed dependencies.
- `testplace/` stays untracked; formal documentation records stable, verifiable repository facts.

The [verification index](VERIFICATION.en.md) lists the check entry points,
their coverage, and the checks that need a visible Windows window. The root
module and `desktop/` are separate Go modules, each with its own
`go test ./...`. Desktop playback, switching, replay and layout need a
`-tags scenarios` build and a visible window. Real Web playback needs a browser,
and the extension's active-tab grant needs a user action. The separation and
alignment tools are not Go modules and have Python test suites.
