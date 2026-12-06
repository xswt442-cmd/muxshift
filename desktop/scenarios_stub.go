//go:build !scenarios

package main

import (
	"flag"
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type Panel struct{}

type canvasProbe struct{}

func (*canvasProbe) view(*ui.Context) {}

func logf(scope, format string, args ...any) {
	log.Printf(scope+": "+format, args...)
}

func registerScenarioFlags(*flag.FlagSet) {}

func scenarioActive() bool {
	return false
}

func scenarioName() string {
	return ""
}

func validateScenarioRun(*runtimeConfig) error {
	return nil
}

func scenarioSessionPath() (string, error) {
	return "", nil
}

func scenarioWindowHeight(height, _ int) int {
	return height
}

func mountWebPanelIfEnabled(*appState) {}

func mountScenarioWebViewIfEnabled(*appState, *mygo.Window) {}

func startScenarioIfRequested(*appState, *mygo.Window) {}

func broadcastWebPanel(*appState) {}

func finishScenarioRun() {}
