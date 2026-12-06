package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/xswt442-cmd/muxshift/core"
)

// retryUnavailableSource repeats address inspection off the drawing thread;
// only the resulting Core registration and player open return to the window.
func (a *appState) retryUnavailableSource(it *item, uri string) error {
	if !a.isStageMember(it) {
		return errors.New(a.tr("This source is no longer on the active stage.", "此来源已不在当前舞台上。"))
	}
	if it.restoring {
		return errors.New(a.tr("This source is already being recovered.", "此来源正在恢复。"))
	}
	if a.importing != "" {
		return errors.New("another source read is still in progress")
	}
	if it.persistentID == "" {
		it.persistentID = a.nextPersistentSourceID()
	}
	a.importToken++
	token := a.importToken
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.importing = uri
	a.retryTargetID = it.persistentID
	a.retryScene = a.scene
	a.retryStageGeneration = a.stageGeneration
	a.importSince = time.Now()
	a.importCancel = cancel
	a.importDone = make(chan struct{})
	go a.tickImport(a.importDone)
	go func(targetID string) {
		plan, err := inspectImport(ctx, uri)
		a.mainDo(func() { a.landUnavailableRetry(token, targetID, uri, plan, err) })
	}(it.persistentID)
	return nil
}

func (a *appState) startStoredSourceRestores() {
	if len(a.startupSources) == 0 || a.closed || a.startupRestoreCancel != nil || (a.window == nil && a.onMain == nil) {
		return
	}
	a.startupRestoreToken++
	token := a.startupRestoreToken
	ctx, cancel := context.WithCancel(context.Background())
	a.startupRestoreCancel = cancel
	sceneID, generation := a.scene, a.stageGeneration
	sem := make(chan struct{}, 3)
	for _, stored := range a.startupSources {
		if stored.NeedsReselect || strings.TrimSpace(stored.URI) == "" {
			continue
		}
		it := a.itemByPersistentID(stored.ID)
		if it == nil || it.source.ID != "" || it.restoring || it.openErr != nil ||
			a.retryTargetID == stored.ID || !a.sceneConsumesItem(sceneID, it) {
			continue
		}
		it.restoring = true
		it.restoringGeneration = token
		targetID, uri := stored.ID, stored.URI
		go func() {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				a.mainDo(func() {
					current := a.itemByPersistentID(targetID)
					if current != nil && current.restoringGeneration == token {
						current.restoring = false
					}
				})
				return
			}
			defer func() { <-sem }()
			probeCtx, probeCancel := context.WithTimeout(ctx, 20*time.Second)
			plan, err := inspectImport(probeCtx, uri)
			probeCancel()
			a.mainDo(func() {
				current := a.itemByPersistentID(targetID)
				if current != nil && current.restoringGeneration == token {
					current.restoring = false
				}
				defer func() {
					if token == a.startupRestoreToken && !a.hasRestoringSources() {
						restart := !a.closed && ctx.Err() == nil
						cancel()
						a.startupRestoreCancel = nil
						if restart {
							a.startStoredSourceRestores()
						}
					}
				}()
				if a.closed || ctx.Err() != nil {
					return
				}
				if a.scene != sceneID || a.stageGeneration != generation || !a.sceneConsumesItem(sceneID, current) {
					return
				}
				if current != nil && current.source.ID == "" {
					if openErr := a.installSavedSource(current, plan, err); openErr != nil {
						current.openErr = safeOpenError(openErr)
						a.lastErr = current.openErr
					} else if current.player != nil {
						go a.watchFirstOpen(current, current.generation, true)
					}
				}
				a.invalidate()
			})
		}()
	}
	if token == a.startupRestoreToken && !a.hasRestoringSources() {
		cancel()
		a.startupRestoreCancel = nil
	}
}

func (a *appState) advanceStageGeneration() {
	a.stageGeneration++
	for _, it := range a.items {
		it.closeMediaMenu()
	}
	if a.startupRestoreCancel == nil {
		return
	}
	a.startupRestoreCancel()
	a.startupRestoreCancel = nil
	for _, it := range a.items {
		if it.restoringGeneration == a.startupRestoreToken {
			it.restoring = false
		}
	}
}

func (a *appState) hasRestoringSources() bool {
	for _, it := range a.items {
		if it.restoring {
			return true
		}
	}
	return false
}

func (a *appState) startCommandLineSources(uris []string) {
	a.startupMediaQueue = append([]string(nil), uris...)
	a.startupMediaScene = a.scene
	a.advanceCommandLineSources()
}

func (a *appState) advanceCommandLineSources() {
	if a.closed || len(a.startupMediaQueue) == 0 {
		a.startupMediaQueue = nil
		a.startupMediaScene = ""
		return
	}
	uri := a.startupMediaQueue[0]
	a.startupMediaQueue = a.startupMediaQueue[1:]
	a.importToken++
	token := a.importToken
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.importing = uri
	a.importScene = a.startupMediaScene
	a.importSince = time.Now()
	a.importCancel = cancel
	a.importDone = make(chan struct{})
	go a.tickImport(a.importDone)
	go func() {
		plan, err := inspectImport(ctx, uri)
		mygoRunOnMain(func() {
			if token != a.importToken || a.closed {
				return
			}
			a.pendingImportOrigin = originCommandLine
			a.landImportPlan(token, plan, err)
			a.advanceCommandLineSources()
		})
	}()
}

func (a *appState) landUnavailableRetry(token int, targetID, requestedURI string, plan importPlan, inspectErr error) {
	commandID := core.SourceID("saved:" + targetID)
	if token != a.importToken {
		return
	}
	if a.closed {
		a.clearUnavailableRetry()
		return
	}
	it := a.itemByPersistentID(targetID)
	if a.scene != a.retryScene || a.stageGeneration != a.retryStageGeneration || !a.isStageMember(it) {
		a.clearUnavailableRetry()
		a.importText = ""
		if a.isStageMember(it) && a.sceneConsumesItem(a.scene, it) {
			a.lastErr = a.retryUnavailableSource(it, requestedURI)
		} else {
			a.lastErr = errors.New("the reopen request ended because the active stage no longer uses the source")
		}
		a.reconcileScenePlayers(a.scene, a.stageGeneration)
		a.invalidate()
		return
	}
	err := a.installSavedSource(it, plan, inspectErr)
	if err == nil {
		a.saveSession()
		if it.player != nil && (a.window != nil || a.onMain != nil) {
			go a.watchFirstOpen(it, it.generation, true)
		}
	}
	a.clearUnavailableRetry()
	result := commandResult{Command: command{Kind: commandRetry, Source: commandID, URI: requestedURI}, At: time.Now()}
	if err != nil {
		it.openErr = safeOpenError(err)
		result.Err = it.openErr
		result.Message = "the source could not be reopened"
		a.lastErr = it.openErr
	} else {
		result.Generation = it.generation
		result.Message = "reopened " + sourceDisplayName(it)
		a.lastErr = nil
	}
	a.lastCommand = result
	a.report(result)
	a.invalidate()
}

func (a *appState) clearUnavailableRetry() {
	a.closeImportTicker()
	a.importing = ""
	a.retryTargetID = ""
	a.retryScene = ""
}

func (a *appState) installSavedSource(it *item, plan importPlan, inspectErr error) error {
	oldKey := itemKey(it)
	oldSourceID := it.source.ID
	wasShown := it.shown
	savedName := it.persistedName
	if savedName == "" {
		savedName = it.source.Name
	}
	if inspectErr != nil {
		return inspectErr
	}
	candidate := &item{uri: plan.uri, volume: it.volume, muted: it.muted, origin: originAdded}
	switch plan.mode {
	case importProbed:
		inspectErr = a.attachStream(candidate, plan.stream)
	case importDirect:
		inspectErr = a.addDirect(candidate)
	default:
		inspectErr = a.addLocal(candidate)
	}
	if inspectErr == nil && savedName != "" {
		inspectErr = a.session.RenameSource(candidate.source.ID, savedName)
		if inspectErr == nil {
			candidate.source, _ = a.session.Source(candidate.source.ID)
		}
	}
	if inspectErr == nil {
		var player *ui.VideoPlayer
		player, inspectErr = a.openImportedPlayer(plan.uri)
		if inspectErr == nil && player == nil {
			inspectErr = errors.New("player open returned no player")
		}
		if inspectErr == nil {
			candidate.player = player
			if oldSourceID != "" {
				a.preserveSourceBeforeReplacement(it)
				a.closeOnMain(it)
				if removeErr := a.session.RemoveSource(oldSourceID); removeErr != nil {
					candidate.player.Close()
					candidate.player = nil
					inspectErr = removeErr
				} else {
					a.keepValidActiveSyncGroup()
				}
			}
			if inspectErr == nil {
				candidate.generation = it.generation + 1
				candidate.persistentID = it.persistentID
				candidate.persistedName = savedName
				candidate.shown = wasShown
				if plan.master != "" || it.uri != candidate.uri {
					it.playlistMaster = plan.master
				}
				it.uri = candidate.uri
				it.source = candidate.source
				it.video = candidate.video
				it.audio = candidate.audio
				it.player = candidate.player
				it.generation = candidate.generation
				it.persistedName = savedName
				it.shown = wasShown
				it.restored = true
				it.openErr = nil
				a.pruneStageEdits()
				a.updateRecoveredSourceKey(it, oldKey)
				a.restoreRetryBindings(it)
				a.restorePersistentMetadata(a.persistentSceneIDs)
				for _, id := range a.pendingLayoutOrder {
					if id == it.persistentID {
						if !containsTrackSource(a.layoutTaken, it.source.ID) {
							a.layoutTaken = append(a.layoutTaken, it.source.ID)
						}
					}
				}
				a.projectLayoutOrder()
				a.wakeNetworkPlayer(it.uri, rawPlayer(it.player), a.generationIs(it, it.generation))
				a.closePendingWhenReady()
				a.apply()
				return nil
			}
		}
	}
	a.dropUnreachableSource(candidate)
	return inspectErr
}

func (a *appState) restoreRetryBindings(it *item) {
	for sceneID, bindings := range a.pendingBindings {
		binding, ok := bindings[it.persistentID]
		if !ok {
			continue
		}
		if binding.video && it.video != "" {
			scene, err := a.session.Scene(sceneID)
			if err == nil && !containsTrack(scene.Video, it.video) {
				tracks := append([]core.TrackID(nil), scene.Video...)
				index := binding.videoIndex
				for _, pending := range bindings {
					if pending.video && pending.videoIndex < binding.videoIndex {
						index--
					}
				}
				index = min(max(index, 0), len(tracks))
				tracks = append(tracks, "")
				copy(tracks[index+1:], tracks[index:])
				tracks[index] = it.video
				_, err = a.session.SetSceneVideo(sceneID, tracks...)
			}
			if err == nil {
				binding.video = false
			}
		}
		if binding.audio != nil && it.audio != "" {
			scene, err := a.session.Scene(sceneID)
			if err == nil {
				levels := append([]core.AudioLevel(nil), scene.Audio...)
				ordered := make([]storedAudio, 0, len(levels)+1)
				for _, level := range levels {
					if owner := a.sourceOfTrack(level.Track); owner != "" {
						if source := a.itemBySourceID(owner); source != nil {
							ordered = append(ordered, storedAudio{Source: source.persistentID, Volume: level.Volume, Muted: level.Muted})
						}
					}
				}
				index := binding.audioIndex
				for _, pending := range bindings {
					if pending.audio != nil && pending.audioIndex < binding.audioIndex {
						index--
					}
				}
				index = min(max(index, 0), len(ordered))
				ordered = append(ordered, storedAudio{})
				copy(ordered[index+1:], ordered[index:])
				ordered[index] = *binding.audio
				for _, level := range levels {
					_, _ = a.session.RemoveSceneAudio(sceneID, level.Track)
				}
				for _, level := range ordered {
					if source := a.itemByPersistentID(level.Source); source != nil && source.audio != "" {
						if _, err = a.session.SetSceneAudio(sceneID, source.audio, level.Volume, level.Muted); err != nil {
							break
						}
					}
				}
			}
			if err == nil {
				binding.audio = nil
			}
		}
		if !binding.video && binding.audio == nil {
			delete(bindings, it.persistentID)
		} else {
			bindings[it.persistentID] = binding
		}
	}
}

func (a *appState) replaceFailedStartupPicture(it *item) {
	sceneID := it.startupPictureScene
	it.startupPictureScene = ""
	if sceneID == "" {
		return
	}
	scene, err := a.session.Scene(sceneID)
	if err != nil || !containsTrack(scene.Video, it.video) {
		return
	}
	video := slices.DeleteFunc(slices.Clone(scene.Video), func(track core.TrackID) bool { return track == it.video })
	if _, err := a.session.SetSceneVideo(sceneID, video...); err != nil {
		a.lastErr = safeOpenError(err)
		return
	}
	a.selectStartupPicture(sceneID)
	a.apply()
	a.reconcileScenePlayers(a.scene, a.stageGeneration)
}

func (a *appState) selectStartupPicture(sceneID core.SceneID) {
	scene, err := a.session.Scene(sceneID)
	if err != nil || len(scene.Video) != 0 {
		return
	}
	for _, binding := range a.pendingBindings[sceneID] {
		if binding.video {
			return
		}
	}
	members := a.sceneMembers[sceneID]
	for _, candidate := range a.items {
		if candidate.origin == originCommandLine && (members == nil || members[candidate.persistentID]) &&
			candidate.video != "" && candidate.openErr == nil && (candidate.player == nil || candidate.player.Err() == nil) {
			if _, err := a.session.SetSceneVideo(sceneID, candidate.video); err != nil {
				a.lastErr = safeOpenError(err)
				return
			}
			candidate.startupPictureScene = sceneID
			if sceneID == a.scene {
				a.setSelectedSource(itemKey(candidate))
				a.apply()
				a.wakeShown(candidate)
			}
			return
		}
	}
}
