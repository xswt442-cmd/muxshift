package main

import (
	"testing"
	"time"
)

func TestRuntimeConfigsAreIndependent(t *testing.T) {
	changed := defaultRuntimeConfig()
	unchanged := defaultRuntimeConfig()

	changed.dvrRetention = 90 * time.Second
	changed.dvrMaxBytes = 1 << 30
	changed.dvrRecordingBytes = 32 << 20
	changed.decodeProgram = "helper-decoder"
	changed.wakeMode = "none"
	changed.handoverWait = 250 * time.Millisecond

	if want := defaultRuntimeConfig(); unchanged != want {
		t.Fatalf("changing one runtime config also changed another: got %+v, want %+v", unchanged, want)
	}
}

func TestAppFactoryUsesTheRuntimeConfigPassedToIt(t *testing.T) {
	want := defaultRuntimeConfig()
	want.dvrRetention = 90 * time.Second
	want.decodeProgram = "helper-decoder"
	want.wakeMode = "none"

	app, err := newAppStateWithSettings(nil, defaultSettings(), want)
	if err != nil {
		t.Fatal(err)
	}
	if app.runtimeConfig != want {
		t.Fatalf("factory stored %+v, want %+v", app.runtimeConfig, want)
	}
}
