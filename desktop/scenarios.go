//go:build scenarios

package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
)

var (
	activeScenario     string
	scenarioDir        string
	replayProbeURL     string
	retryProbeMode     string
	retryProbePause    bool
	retryProbeBoundary string
	retryProbeRetry    string
	extraMedia         string
	scenarioDecoder    string
	outageMode         = "server"
)

func registerScenarioFlags(fs *flag.FlagSet) {
	fs.StringVar(&activeScenario, "scenario", "", "run a scripted check: "+scenarioNames())
	fs.StringVar(&scenarioDir, "dir", "", "directory the scenario writes its PNGs into")
	fs.StringVar(&replayProbeURL, "replay-url", "", "recorded playlist the replayprobe scenario opens")
	fs.StringVar(&retryProbeMode, "retry-probe", "both", "retryprobe phase order: direct, after or both")
	fs.BoolVar(&retryProbePause, "retry-probe-pause", false, "retryprobe: pause the stage before each request")
	fs.StringVar(&retryProbeBoundary, "retry-probe-boundary", "0", "retryprobe: offset the boundary request asks for")
	fs.StringVar(&retryProbeRetry, "retry-probe-retry", "5", "retryprobe: offset the direct and retry requests ask for")
	fs.StringVar(&extraMedia, "scenario-extra", "", "with -scenario sourcememory: the address the check adds by hand")
	fs.StringVar(&scenarioDecoder, "scenario-decoder", "", "with -scenario probeclose: the program a comparison starts instead of ffmpeg")
	fs.StringVar(&outageMode, "scenario-outage", outageMode, "with -scenario offline: whether the check arranged a stopped server or a stopped publisher")
	fs.DurationVar(&syncAt, "at", 10*time.Second, "syncmap: the shared event time to measure")
	fs.DurationVar(&syncOffset, "offset", 0, "syncmap: the offset applied to the measured source")
	fs.DurationVar(&commonShift, "common-shift", commonShift,
		"common: the timestamp shift the second fixture was built with; 0 for two identical fixtures")
}

func scenarioActive() bool {
	return activeScenario != ""
}

func scenarioName() string {
	return activeScenario
}

func validateScenarioRun(runtime *runtimeConfig) error {
	if !scenarioActive() {
		var supplied bool
		flag.CommandLine.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "dir", "replay-url", "retry-probe", "retry-probe-pause", "retry-probe-boundary", "retry-probe-retry",
				"scenario-extra", "scenario-decoder", "scenario-outage", "at", "offset", "common-shift":
				supplied = true
			}
		})
		if supplied {
			return fmt.Errorf("scenario-only options require -scenario")
		}
		return nil
	}
	if extraMedia != "" && activeScenario != "sourcememory" {
		return fmt.Errorf("-scenario-extra only goes with -scenario sourcememory")
	}
	if scenarioDecoder != "" {
		if activeScenario != "probeclose" {
			return fmt.Errorf("-scenario-decoder only goes with -scenario probeclose")
		}
		runtime.decodeProgram = scenarioDecoder
	}
	if outageMode != "server" && outageMode != "publisher" {
		return fmt.Errorf("-scenario-outage is server or publisher, not %q", outageMode)
	}
	if outageMode != "server" && activeScenario != "offline" {
		return fmt.Errorf("-scenario-outage only goes with -scenario offline")
	}
	if scenarioDir == "" {
		return fmt.Errorf("-dir is required with -scenario")
	}
	if _, ok := scenarios[activeScenario]; !ok {
		return fmt.Errorf("unknown scenario %q, want %s", activeScenario, scenarioNames())
	}
	if err := os.MkdirAll(scenarioDir, 0o755); err != nil {
		return fmt.Errorf("cannot create %s: %w", scenarioDir, err)
	}
	return nil
}

func scenarioSessionPath() (string, error) {
	if !scenarioActive() {
		return "", nil
	}
	isolated, err := os.MkdirTemp(scenarioDir, "session-")
	if err != nil {
		return "", fmt.Errorf("cannot isolate the scenario session: %w", err)
	}
	return filepath.Join(isolated, "session.json"), nil
}

func scenarioWindowHeight(height, sources int) int {
	switch activeScenario {
	case "":
		return height
	case "webview":
		return 1080 + 70*sources
	default:
		return 700 + 70*sources
	}
}

func mountWebPanelIfEnabled(a *appState) {
	if activeScenario != "webview" {
		return
	}
	if _, err := startPanelFrontend(a); err != nil {
		log.Fatalf("muxshift-desktop: panel frontend: %v", err)
	}
}

func mountScenarioWebViewIfEnabled(a *appState, window *mygo.Window) {
	if activeScenario != "webview" {
		return
	}
	view, err := window.NewWebView(mygo.WebViewOptions{URL: "/panel.html?selftest=1"})
	if err != nil {
		log.Fatalf("muxshift-desktop: web view: %v", err)
	}
	a.webView = view
	window.Invalidate()
}

func startScenarioIfRequested(a *appState, window *mygo.Window) {
	if scenarioActive() {
		scenarios[activeScenario](window, a, scenarioDir)
	}
}

func broadcastWebPanel(a *appState) {
	a.broadcastPanel()
}

func finishScenarioRun() {
	if scenarioActive() && scenarioFailed.Load() {
		log.Fatalf("%s: scenario assertions failed", activeScenario)
	}
}
