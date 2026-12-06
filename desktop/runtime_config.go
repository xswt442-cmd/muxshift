package main

import "time"

// runtimeConfig holds the per-instance values that control how this app opens
// and replays media. A scenario or test changes these on its own appState, so
// concurrently running apps do not share command-line state.
type runtimeConfig struct {
	dvrRetention      time.Duration
	dvrMaxBytes       int64
	dvrRecordingBytes int64
	decodeProgram     string
	wakeMode          string
	handoverWait      time.Duration
}

func defaultRuntimeConfig() runtimeConfig {
	return runtimeConfig{
		dvrRetention:      60 * time.Second,
		dvrRecordingBytes: 256 << 20,
		decodeProgram:     "ffmpeg",
		wakeMode:          "once",
		handoverWait:      10 * time.Second,
	}
}
