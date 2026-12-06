package main

import (
	"testing"
	"time"
)

func TestSessionRestorePassesRuntimeConfigToShell(t *testing.T) {
	snap := storedSession{
		Scenes:  []storedScene{{ID: "stage-1"}},
		Sources: []storedSource{{ID: "camera", NeedsReselect: true}},
	}
	want := defaultRuntimeConfig()
	want.decodeProgram = "fixture-decoder"
	want.handoverWait = 17 * time.Millisecond

	app, err := newAppStateFromStore(defaultSettings(), snap, want)
	if err != nil {
		t.Fatal(err)
	}
	if app.runtimeConfig != want {
		t.Fatalf("runtime config = %+v, want %+v", app.runtimeConfig, want)
	}

	defaultApp, err := newAppStateFromStore(defaultSettings(), snap)
	if err != nil {
		t.Fatal(err)
	}
	if defaultApp.runtimeConfig != defaultRuntimeConfig() {
		t.Fatalf("two-argument restore changed the default config: %+v", defaultApp.runtimeConfig)
	}
}

func TestDeferredSessionRestorePassesRuntimeConfigToShell(t *testing.T) {
	snap := storedSession{
		Scenes:  []storedScene{{ID: "stage-1"}},
		Sources: []storedSource{{ID: "camera", URI: "https://example.test/camera.mp4"}},
	}
	want := defaultRuntimeConfig()
	want.wakeMode = "none"
	want.dvrMaxBytes = 1234

	app, err := newAppStateFromStoreDeferred(defaultSettings(), snap, want)
	if err != nil {
		t.Fatal(err)
	}
	if app.runtimeConfig != want {
		t.Fatalf("runtime config = %+v, want %+v", app.runtimeConfig, want)
	}
}
