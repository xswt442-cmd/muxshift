// Session persistence maps the live desktop state to the storage package.
package main

import (
	"github.com/xswt442-cmd/muxshift/desktop/internal/mediauri"
	"github.com/xswt442-cmd/muxshift/desktop/internal/sessionstore"
)

type storedSession = sessionstore.Session
type storedStageEdits = sessionstore.StageEdits
type storedBox = sessionstore.Box
type storedTrackRef = sessionstore.TrackRef
type storedSyncGroup = sessionstore.SyncGroup
type storedShift = sessionstore.Shift
type storedScene = sessionstore.Scene
type storedSceneLayout = sessionstore.SceneLayout
type storedAudio = sessionstore.Audio
type storedSource = sessionstore.Source

var (
	sessionStorePath = sessionstore.Path
	lockSessionStore = sessionstore.Lock
	saveSessionStore = sessionstore.Save
	loadSessionStore = sessionstore.Load
	persistentURI    = mediauri.PersistentURI
)
