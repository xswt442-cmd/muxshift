// Package sessionstore defines and persists MuxShift desktop session snapshots.
package sessionstore

// Session is one run's arrangement, as written to disk.
type Session struct {
	ActiveScene string       `json:"activeScene,omitempty"`
	Layout      string       `json:"layout,omitempty"`
	LayoutOrder []string     `json:"layoutOrder,omitempty"`
	Scenes      []Scene      `json:"scenes,omitempty"`
	Sources     []Source     `json:"sources,omitempty"`
	StageEdits  []StageEdits `json:"stageEdits,omitempty"`
	SyncGroups  []SyncGroup  `json:"syncGroups,omitempty"`
	Shifts      []Shift      `json:"shifts,omitempty"`
}

type StageEdits struct {
	Scene  string   `json:"scene,omitempty"`
	Boxes  []Box    `json:"boxes,omitempty"`
	Order  []string `json:"order,omitempty"`
	Locked []string `json:"locked,omitempty"`
}

type Box struct {
	Source string `json:"source,omitempty"`
	Box    Rect   `json:"box"`
}

// Rect is one picture's rectangle on the stage, in fractions of the stage.
type Rect struct {
	X float32
	Y float32
	W float32
	H float32
}

type TrackRef struct {
	Source string `json:"source,omitempty"`
	Kind   string `json:"kind,omitempty"`
}

type SyncGroup struct {
	Reference TrackRef   `json:"reference"`
	Tracks    []TrackRef `json:"tracks,omitempty"`
}

type Shift struct {
	Track  TrackRef `json:"track"`
	Offset int64    `json:"offsetNanos"`
}

// Scene is one scene's name and the sources it shows and hears. The track ids
// are not stable across a restart, so each entry names the source instead.
type Scene struct {
	ID      string   `json:"id,omitempty"`
	Name    string   `json:"name,omitempty"`
	Video   []string `json:"video,omitempty"`
	Audio   []Audio  `json:"audio,omitempty"`
	Members []string `json:"members"`
	SceneLayout
}

type SceneLayout struct {
	Layout      string   `json:"layout,omitempty"`
	LayoutOrder []string `json:"layoutOrder,omitempty"`
}

// Audio is one audio source's level in a scene.
type Audio struct {
	Source string  `json:"source,omitempty"`
	Volume float64 `json:"volume"`
	Muted  bool    `json:"muted,omitempty"`
}

// Source records how to reopen one source and how it was set up. The URI is the
// address already in memory; no credentials are stored.
type Source struct {
	ID             string  `json:"id,omitempty"`
	URI            string  `json:"uri,omitempty"`
	Name           string  `json:"name,omitempty"`
	Volume         float64 `json:"volume"`
	Muted          bool    `json:"muted,omitempty"`
	Shown          bool    `json:"shown,omitempty"`
	NeedsReselect  bool    `json:"needsReselect,omitempty"`
	StageOnly      bool    `json:"stageOnly,omitempty"`
	PlaylistMaster string  `json:"playlistMaster,omitempty"`
}
