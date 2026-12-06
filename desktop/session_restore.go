package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/desktop/internal/sessionstore"
)

// newAppStateFromStore rebuilds the session a previous run saved. Sources are
// reopened through the same path the command line uses; one that fails keeps its
// open error and the rest of the session still comes back. An empty snapshot is
// just a first start.
func newAppStateFromStore(loaded settings, snap storedSession, configs ...runtimeConfig) (*appState, error) {
	if len(snap.Scenes) == 0 {
		return newAppStateWithSettings(nil, loaded, configs...)
	}
	session := core.NewSession("desktop")
	app := newAppShell(session, "", "", loaded, configs...)
	app.pendingBindings = make(map[core.SceneID]map[string]pendingSceneBinding)
	app.sceneLayouts = make(map[core.SceneID]storedSceneLayout)
	app.sceneMembers = make(map[core.SceneID]map[string]bool)
	app.pendingStageEdits = append([]storedStageEdits(nil), snap.StageEdits...)
	app.pendingSyncGroups = append([]storedSyncGroup(nil), snap.SyncGroups...)
	app.pendingShifts = append([]storedShift(nil), snap.Shifts...)

	byID := make(map[string]*item, len(snap.Sources))
	for _, stored := range snap.Sources {
		var it *item
		var err error
		if stored.NeedsReselect || strings.TrimSpace(stored.URI) == "" {
			it = &item{
				uri:     "",
				volume:  sessionstore.ClampVolume(stored.Volume),
				openErr: errors.New("choose this source address again to reopen it"),
			}
		} else {
			it, err = app.addFrom(stored.URI, originAdded)
		}
		it.persistentID = stored.ID
		it.persistedName = stored.Name
		it.restored = true
		it.stageOnly = stored.StageOnly
		it.playlistMaster = stored.PlaylistMaster
		if err != nil {
			// One source that cannot reopen must not stop the start: the item
			// keeps its open error so the window can report it.
			app.lastErr = safeOpenError(err)
		}
		it.volume = sessionstore.ClampVolume(stored.Volume)
		it.muted = stored.Muted
		it.shown = stored.Shown
		if stored.Name != "" && it.source.ID != "" {
			if rerr := session.RenameSource(it.source.ID, stored.Name); rerr != nil {
				app.lastErr = safeOpenError(rerr)
			} else if src, rerr := session.Source(it.source.ID); rerr == nil {
				it.source = src
				it.persistedName = ""
			}
		}
		app.items = append(app.items, it)
		if stored.ID != "" {
			byID[stored.ID] = it
		}
	}

	var first core.SceneID
	sceneIDs := make(map[string]core.SceneID, len(snap.Scenes))
	persistentIDs := make([]string, len(snap.Scenes))
	reservedIDs := make(map[string]bool, len(snap.Scenes))
	for i, stored := range snap.Scenes {
		if stored.ID != "" && !reservedIDs[stored.ID] {
			persistentIDs[i] = stored.ID
			reservedIDs[stored.ID] = true
		}
	}
	nextID := 1
	for i := range persistentIDs {
		if persistentIDs[i] != "" {
			continue
		}
		for {
			candidate := fmt.Sprintf("stage-%d", nextID)
			nextID++
			if !reservedIDs[candidate] {
				persistentIDs[i] = candidate
				reservedIDs[candidate] = true
				break
			}
		}
	}
	var restoreErr error
	for sceneIndex, stored := range snap.Scenes {
		scene, err := session.AddScene(stored.Name)
		if err != nil {
			return nil, err
		}
		if first == "" {
			first = scene.ID
		}
		persistentID := persistentIDs[sceneIndex]
		sceneIDs[persistentID] = scene.ID
		layout := stored.SceneLayout
		if layout.Layout == "" {
			layout.Layout = snap.Layout
			if layout.LayoutOrder == nil && (persistentID == snap.ActiveScene || len(snap.Scenes) == 1) {
				layout.LayoutOrder = snap.LayoutOrder
			}
		}
		layout.LayoutOrder = append([]string(nil), layout.LayoutOrder...)
		app.sceneLayouts[scene.ID] = layout
		members := make(map[string]bool)
		app.sceneMembers[scene.ID] = members
		for _, source := range stored.Members {
			if byID[source] != nil {
				members[source] = true
			}
		}
		if stored.Members == nil && len(snap.Scenes) == 1 {
			for source := range byID {
				members[source] = true
			}
		}
		if stored.Members == nil {
			for _, edit := range snap.StageEdits {
				if edit.Scene != stored.ID {
					continue
				}
				for _, box := range edit.Boxes {
					if byID[box.Source] != nil {
						members[box.Source] = true
					}
				}
				for _, source := range append(slices.Clone(edit.Order), edit.Locked...) {
					if byID[source] != nil {
						members[source] = true
					}
				}
			}
			if stored.ID == snap.ActiveScene {
				for _, source := range snap.LayoutOrder {
					if byID[source] != nil {
						members[source] = true
					}
				}
			}
			if stored.SceneLayout.LayoutOrder != nil {
				for _, source := range stored.SceneLayout.LayoutOrder {
					if byID[source] != nil {
						members[source] = true
					}
				}
			}
		}
		video := make([]core.TrackID, 0, len(stored.Video))
		for index, source := range stored.Video {
			if byID[source] != nil {
				members[source] = true
			}
			if it := byID[source]; it != nil && it.video != "" {
				video = append(video, it.video)
			} else if byID[source] != nil {
				app.setPendingVideo(scene.ID, source, index)
			}
		}
		if len(video) > 0 {
			if _, err := session.SetSceneVideo(scene.ID, video...); err != nil {
				restoreErr = err
			}
		}
		for index, level := range stored.Audio {
			it := byID[level.Source]
			if it == nil {
				continue
			}
			members[level.Source] = true
			if it.audio == "" {
				copy := level
				app.setPendingAudio(scene.ID, level.Source, copy, index)
				continue
			}
			if _, err := session.SetSceneAudio(scene.ID, it.audio, sessionstore.ClampVolume(level.Volume), level.Muted); err != nil {
				restoreErr = err
			}
		}
	}
	if restoreErr != nil {
		app.lastErr = safeOpenError(restoreErr)
	}
	active := sceneIDs[snap.ActiveScene]
	if active == "" {
		active = first
	}
	app.activateSceneLayout(active)
	output, err := session.AddOutput(core.OutputDesktopWindow, app.scene)
	if err != nil {
		return nil, err
	}
	app.output = output.ID
	app.persistentSceneIDs = sceneIDs
	app.scenePersistentIDs = make(map[core.SceneID]string, len(sceneIDs))
	for persistent, runtime := range sceneIDs {
		app.scenePersistentIDs[runtime] = persistent
	}
	app.restorePersistentMetadata(sceneIDs)
	app.apply()
	return app, nil
}

// newAppStateFromStoreDeferred builds the saved scenes and placeholder rows
// without probing any media. The window can be shown before each source is
// inspected by startStoredSourceRestores.
func newAppStateFromStoreDeferred(loaded settings, snap storedSession, configs ...runtimeConfig) (*appState, error) {
	deferred := snap
	deferred.Sources = append([]storedSource(nil), snap.Sources...)
	for i := range deferred.Sources {
		deferred.Sources[i].URI = ""
		deferred.Sources[i].NeedsReselect = true
	}
	app, err := newAppStateFromStore(loaded, deferred, configs...)
	if err != nil {
		return nil, err
	}
	app.startupSources = append([]storedSource(nil), snap.Sources...)
	for _, stored := range snap.Sources {
		it := app.itemByPersistentID(stored.ID)
		if it == nil {
			continue
		}
		if stored.NeedsReselect || strings.TrimSpace(stored.URI) == "" {
			it.uri = ""
			it.openErr = errors.New("choose this source address again to reopen it")
			continue
		}
		it.uri = stored.URI
		it.openErr = nil
	}
	return app, nil
}
