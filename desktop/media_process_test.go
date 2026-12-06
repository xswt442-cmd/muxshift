package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
)

func TestAlignFfmpegArgsIncludeProtocolWhitelist(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		protocols string
	}{
		{name: "absolute file", input: filepath.Join(t.TempDir(), "capture 01.mkv"), protocols: "file"},
		{name: "relative file", input: filepath.Join("media", "capture.m3u8"), protocols: "file"},
		{name: "relative colon path", input: "take:2.wav", protocols: "file"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			args, err := decodeCommandArgs(test.input, 0, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			protocolAt := argumentIndex(args, "-protocol_whitelist")
			if protocolAt < 0 || protocolAt+1 >= len(args) || args[protocolAt+1] != test.protocols {
				t.Fatalf("protocol whitelist args = %q, want %q", args, test.protocols)
			}
			inputAt := argumentIndex(args, "-i")
			if protocolAt < 0 || inputAt < 0 || protocolAt > inputAt {
				t.Fatalf("protocol whitelist must precede input: %q", args)
			}
			wantInput, err := filepath.Abs(test.input)
			if err != nil {
				t.Fatal(err)
			}
			if inputAt < 0 || inputAt+1 >= len(args) || args[inputAt+1] != wantInput {
				t.Fatalf("decoder args = %q, want input %q", args, wantInput)
			}
		})
	}
}

func TestAlignmentDecoderRefusesNetworkAddresses(t *testing.T) {
	for _, input := range []string{"http://127.0.0.1/private.m3u8", "https://media.example/live.m3u8"} {
		if _, err := decodeCommandArgs(input, 0, time.Second); err == nil {
			t.Errorf("network input %q was accepted by the alignment decoder", input)
		}
	}
}

func TestErrorRedactionAcrossPlayerBackgroundAndSync(t *testing.T) {
	err := errors.New(`Get "https://media.example.test/live.m3u8?token=secret#private": HTTP 403`)

	state := engineStateFrom(fakePlayer{err: err})
	if strings.Contains(state.Err, "secret") || strings.Contains(state.Err, "private") {
		t.Fatalf("player state exposed an address secret: %q", state.Err)
	}
	if !strings.Contains(state.Err, "403") {
		t.Fatalf("player state lost the failure reason: %q", state.Err)
	}

	text := status(&item{player: &fakePlayer{err: err}})
	if strings.Contains(text, "secret") || strings.Contains(text, "private") {
		t.Fatalf("status exposed an address secret: %q", text)
	}
	if !strings.Contains(text, "403") {
		t.Fatalf("status lost the failure reason: %q", text)
	}

	a := &appState{}
	a.noteBackgroundFailure("loading a source", err)
	_, last := a.backgroundFailures()
	if strings.Contains(last.line(), "secret") || strings.Contains(last.line(), "private") {
		t.Fatalf("background ledger exposed an address secret: %q", last.line())
	}
	if !strings.Contains(last.line(), "403") {
		t.Fatalf("background ledger lost the failure reason: %q", last.line())
	}

	session := core.NewSession("desktop")
	scene, sceneErr := session.AddScene("")
	if sceneErr != nil {
		t.Fatal(sceneErr)
	}
	source, sourceErr := session.AddSource("https://media.example.test/live.m3u8?token=secret#private")
	if sourceErr != nil {
		t.Fatal(sourceErr)
	}
	video, trackErr := session.AddTrack(source.ID, core.MediaVideo, "video")
	if trackErr != nil {
		t.Fatal(trackErr)
	}
	if _, sceneErr = session.SetSceneVideo(scene.ID, video.ID); sceneErr != nil {
		t.Fatal(sceneErr)
	}
	stored, sourceErr := session.Source(source.ID)
	if sourceErr != nil {
		t.Fatal(sourceErr)
	}
	app := &appState{
		stageState: stageState{
			session: session,
			scene:   scene.ID,
			sync:    newSyncState(),
			items: []*item{{
				source: stored,
				video:  video.ID,
				player: &errorTransportPlayer{err: err},
			}},
		},
	}
	problems := app.pauseAll()
	if len(problems) != 1 {
		t.Fatalf("sync problems = %q, want one", problems)
	}
	if strings.Contains(problems[0], "secret") || strings.Contains(problems[0], "private") {
		t.Fatalf("sync problem exposed an address secret: %q", problems[0])
	}
	if !strings.Contains(problems[0], "403") {
		t.Fatalf("sync problem lost the failure reason: %q", problems[0])
	}
}

type errorTransportPlayer struct {
	stageTransportPlayer
	err error
}

func (p *errorTransportPlayer) Err() error { return p.err }

func argumentIndex(args []string, want string) int {
	for index, arg := range args {
		if arg == want {
			return index
		}
	}
	return -1
}
