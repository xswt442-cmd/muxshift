package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/core/hls"
)

func TestAFinishedImportAsksForAFrame(t *testing.T) {
	app, err := newAppState(nil)
	if err != nil {
		t.Fatalf("the app state was not built: %v", err)
	}
	frames := 0
	app.requestFrame = func() { frames++ }
	app.importing = "reading"
	missing := filepath.Join(t.TempDir(), "not-there.mp4")

	app.landImport(0, missing, hls.Stream{}, importLocal, false, errors.New("read playlist: connection refused"))

	if frames == 0 {
		t.Fatal("an import that failed left the page without a frame to draw")
	}
	if app.importing != "" {
		t.Fatalf("the import is still marked in flight as %q", app.importing)
	}
	if app.lastErr == nil {
		t.Fatal("the failed import left no error to show")
	}
	if got, want := app.lastCommand.Message, "could not import not-there.mp4"; got != want {
		t.Fatalf("the status line says %q, want %q", got, want)
	}
	app.lastCommand = commandResult{Command: command{Kind: commandMute}}
	if app.importFailureURI != missing || app.importFailureErr == nil {
		t.Fatalf("unrelated command erased the import failure: uri=%q err=%v", app.importFailureURI, app.importFailureErr)
	}
}

// TestACancelledReadDoesNotDrawTwice guards the early return: a landing from the
// read that Cancel stopped must not add a source or ask for a frame, because
// Cancel already cleared the busy state and said so.
func TestACancelledReadDoesNotDrawTwice(t *testing.T) {
	app, err := newAppState(nil)
	if err != nil {
		t.Fatalf("the app state was not built: %v", err)
	}
	frames := 0
	app.requestFrame = func() { frames++ }
	app.importToken = 3

	app.landImport(2, filepath.Join(t.TempDir(), "late.mp4"), hls.Stream{}, importLocal, false, nil)

	if frames != 0 {
		t.Fatalf("a cancelled read asked for %d frame(s)", frames)
	}
	if len(app.items) != 0 {
		t.Fatalf("a cancelled read added %d source(s)", len(app.items))
	}
}

var errNoPlayer = errors.New("the player refused the media")

func TestAFailedOpenLeavesNoSourceBehind(t *testing.T) {
	app, err := newAppState(nil)
	if err != nil {
		t.Fatalf("new app state: %v", err)
	}
	file := filepath.Join(t.TempDir(), "there.mp4")
	if err := os.WriteFile(file, []byte("not really a video"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.openPlayerForImport = func(string) (*ui.VideoPlayer, error) { return nil, errNoPlayer }
	app.landImport(0, file, hls.Stream{}, importLocal, false, nil)

	if got := len(app.session.Sources()); got != 0 {
		t.Fatalf("a failed open left %d source(s) in the session", got)
	}
	if got := len(app.session.Tracks()); got != 0 {
		t.Fatalf("a failed open left %d track(s) in the session", got)
	}
	if len(app.items) != 0 {
		t.Fatalf("a failed open added %d item(s)", len(app.items))
	}
	if app.lastErr == nil || !strings.Contains(app.lastErr.Error(), "refused the media") {
		t.Fatalf("the failure was not reported: %v", app.lastErr)
	}
	if !strings.Contains(app.lastCommand.Message, "could not import") {
		t.Fatalf("the message does not say the import failed: %q", app.lastCommand.Message)
	}
}

func TestAFailedOpenRollsBackTheProbedTracks(t *testing.T) {
	app, err := newAppState(nil)
	if err != nil {
		t.Fatalf("new app state: %v", err)
	}
	stream := hls.Stream{
		URI: "https://example.test/live/index.m3u8",
		Tracks: []hls.TrackInfo{
			{Index: 0, Kind: core.MediaVideo, Codec: "h264"},
			{Index: 1, Kind: core.MediaAudio, Codec: "mpeg4-audio"},
		},
	}
	app.openPlayerForImport = func(string) (*ui.VideoPlayer, error) { return nil, errNoPlayer }
	app.landImport(0, stream.URI, stream, importProbed, false, nil)

	if got := len(app.session.Sources()); got != 0 {
		t.Fatalf("a failed open left %d source(s)", got)
	}
	if got := len(app.session.Tracks()); got != 0 {
		t.Fatalf("a failed open left %d track(s)", got)
	}
	if len(app.items) != 0 {
		t.Fatalf("a failed open added %d item(s)", len(app.items))
	}
}

func TestAMediaThatCannotOpenIsNotKeptEither(t *testing.T) {
	app, err := newAppState(nil)
	if err != nil {
		t.Fatalf("new app state: %v", err)
	}
	file := filepath.Join(t.TempDir(), "there.mp4")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.openPlayerForImport = func(string) (*ui.VideoPlayer, error) { return nil, errNoPlayer }
	if _, err := app.addFrom(file, originCommandLine); err == nil {
		t.Fatal("addFrom accepted a file whose player could not open")
	}
	if got := len(app.session.Sources()); got != 0 {
		t.Fatalf("addFrom left %d source(s) behind", got)
	}
	if got := len(app.session.Tracks()); got != 0 {
		t.Fatalf("addFrom left %d track(s) behind", got)
	}
}

func TestALandingAfterTheWindowClosedAddsNothing(t *testing.T) {
	app, err := newAppState(nil)
	if err != nil {
		t.Fatalf("new app state: %v", err)
	}
	file := filepath.Join(t.TempDir(), "there.mp4")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.openPlayerForImport = func(string) (*ui.VideoPlayer, error) { return newStubVideoPlayer(t), nil }
	app.importing = "there.mp4"
	done := make(chan struct{})
	app.importDone = done
	app.closed = true
	app.landImport(0, file, hls.Stream{}, importLocal, false, nil)

	if len(app.items) != 0 {
		t.Fatalf("a landing after close added %d item(s)", len(app.items))
	}
	if got := len(app.session.Sources()); got != 0 {
		t.Fatalf("a landing after close left %d source(s)", got)
	}
	if app.importing != "" {
		t.Fatalf("a landing after close kept importing=%q", app.importing)
	}
	select {
	case <-done:
	default:
		t.Fatal("a landing after close left the repaint loop running")
	}
}

// The engine error that decides whether an import worked arrives after the open
// returns, so the rule is separate from the loop that reads it.
func TestAnImportIsGivenBackOnlyWhenThePlayerErroredWithoutReady(t *testing.T) {
	cases := []struct {
		name  string
		ready bool
		err   error
		want  bool
	}{
		{"no error, not ready yet", false, nil, false},
		{"ready with no error", true, nil, false},
		{"ready despite an old error", true, errNoPlayer, false},
		{"error before any frame", false, errNoPlayer, true},
	}
	for _, c := range cases {
		if got := shouldAbandonImport(c.ready, c.err); got != c.want {
			t.Errorf("%s: shouldAbandonImport(%v, %v) = %v, want %v", c.name, c.ready, c.err, got, c.want)
		}
	}
}

// A player read off the drawing thread reports live only while the item still
// owns that generation.
func TestThePlayerStateIsReadOnlyWhileTheGenerationIsOwned(t *testing.T) {
	app, err := newAppState(nil)
	if err != nil {
		t.Fatalf("new app state: %v", err)
	}
	app.onMain = func(fn func()) { fn() }
	player, err := ui.NewVideoPlayer(&lifecycleDecoder{closed: make(chan struct{})})
	if err != nil {
		t.Fatalf("new video player: %v", err)
	}
	t.Cleanup(player.Close)
	it := &item{player: player, generation: 2}
	it.source.ID = "source-1"
	app.items = append(app.items, it)

	_, _, live := app.playerState(it, 2)
	if !live {
		t.Fatal("the current player was not readable")
	}
	if _, _, live := app.playerState(it, 1); live {
		t.Fatal("a player from an older generation was still readable")
	}
	app.closed = true
	if _, _, live := app.playerState(it, 2); live {
		t.Fatal("a closed window still handed out a player")
	}
}

func TestASuccessfulImportStillAddsOneSource(t *testing.T) {
	app, err := newAppState(nil)
	if err != nil {
		t.Fatalf("new app state: %v", err)
	}
	file := filepath.Join(t.TempDir(), "there.mp4")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.openPlayerForImport = func(string) (*ui.VideoPlayer, error) { return newStubVideoPlayer(t), nil }
	app.landImport(0, file, hls.Stream{}, importLocal, false, nil)

	if got := len(app.session.Sources()); got != 1 {
		t.Fatalf("a good import left %d source(s), want 1", got)
	}
	if len(app.items) != 1 {
		t.Fatalf("a good import left %d item(s), want 1", len(app.items))
	}
	if app.selected != app.items[0].source.ID {
		t.Fatalf("the imported source is not selected")
	}
}

func servePlaylists(t *testing.T, routes map[string]string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestInspectPlaylistKeepsAMediaPlaylist(t *testing.T) {
	server := servePlaylists(t, map[string]string{
		"/live.m3u8": "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\nseg1.ts\n#EXT-X-ENDLIST\n",
	})
	role, err := inspectPlaylist(context.Background(), server.URL+"/live.m3u8")
	if err != nil {
		t.Fatalf("inspectPlaylist: %v", err)
	}
	if role.address != server.URL+"/live.m3u8" {
		t.Fatalf("address = %q, want the handed-over playlist", role.address)
	}
	if role.live {
		t.Fatal("a playlist that ends was reported as live")
	}
}

func TestInspectPlaylistReportsALivePlaylist(t *testing.T) {
	server := servePlaylists(t, map[string]string{
		"/live.m3u8": "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\nseg1.ts\n",
	})
	role, err := inspectPlaylist(context.Background(), server.URL+"/live.m3u8")
	if err != nil {
		t.Fatalf("inspectPlaylist: %v", err)
	}
	if !role.live {
		t.Fatal("a playlist without EXT-X-ENDLIST was not reported as live")
	}
}

func TestInspectPlaylistChoosesThePictureVariant(t *testing.T) {
	server := servePlaylists(t, map[string]string{
		"/master.m3u8": strings.Join([]string{
			"#EXTM3U",
			`#EXT-X-STREAM-INF:BANDWIDTH=128000,CODECS="mp4a.40.2"`,
			"sound.m3u8",
			`#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=1280x720,CODECS="avc1.4d401f,mp4a.40.2"`,
			"720.m3u8",
			`#EXT-X-STREAM-INF:BANDWIDTH=3000000,RESOLUTION=1920x1080,CODECS="avc1.4d4028,mp4a.40.2"`,
			"1080.m3u8",
			"",
		}, "\n"),
		"/sound.m3u8": "#EXTM3U\n#EXTINF:2,\na.aac\n",
		"/720.m3u8":   "#EXTM3U\n#EXTINF:2,\nb.ts\n",
		"/1080.m3u8":  "#EXTM3U\n#EXTINF:2,\nc.ts\n",
	})
	role, err := inspectPlaylist(context.Background(), server.URL+"/master.m3u8")
	if err != nil {
		t.Fatalf("inspectPlaylist: %v", err)
	}
	if want := server.URL + "/1080.m3u8"; role.address != want {
		t.Fatalf("address = %q, want %q", role.address, want)
	}
	if !role.live {
		t.Fatal("a variant without EXT-X-ENDLIST was not reported as live")
	}
}

func TestInspectPlaylistFallsBackToBandwidthWithoutResolutions(t *testing.T) {
	server := servePlaylists(t, map[string]string{
		"/master.m3u8": strings.Join([]string{
			"#EXTM3U",
			"#EXT-X-STREAM-INF:BANDWIDTH=600000",
			"low.m3u8",
			"#EXT-X-STREAM-INF:BANDWIDTH=2400000",
			"high.m3u8",
			"",
		}, "\n"),
		"/low.m3u8":  "#EXTM3U\n#EXTINF:2,\na.ts\n",
		"/high.m3u8": "#EXTM3U\n#EXTINF:2,\nb.ts\n#EXT-X-ENDLIST\n",
	})
	role, err := inspectPlaylist(context.Background(), server.URL+"/master.m3u8")
	if err != nil {
		t.Fatalf("inspectPlaylist: %v", err)
	}
	if want := server.URL + "/high.m3u8"; role.address != want {
		t.Fatalf("address = %q, want %q", role.address, want)
	}
	if role.live {
		t.Fatal("the chosen variant ends, so the stream must not be reported as live")
	}
}

func TestInspectPlaylistRefusesAProtectedStream(t *testing.T) {
	server := servePlaylists(t, map[string]string{
		"/drm.m3u8": "#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"skd://key\"\n#EXTINF:2,\na.ts\n",
	})
	_, err := inspectPlaylist(context.Background(), server.URL+"/drm.m3u8")
	if !errors.Is(err, errProtectedPlaylist) {
		t.Fatalf("err = %v, want a protected stream refusal", err)
	}
	if err == nil || !strings.Contains(err.Error(), "SAMPLE-AES") {
		t.Fatalf("the refusal should name the method it cannot read, got %v", err)
	}
}

func TestInspectPlaylistRefusesAProtectedVariant(t *testing.T) {
	server := servePlaylists(t, map[string]string{
		"/master.m3u8": "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=1280x720\n720.m3u8\n",
		"/720.m3u8":    "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"key.bin\"\n#EXTINF:2,\na.ts\n",
	})
	_, err := inspectPlaylist(context.Background(), server.URL+"/master.m3u8")
	if !errors.Is(err, errProtectedPlaylist) {
		t.Fatalf("err = %v, want a protected stream refusal", err)
	}
}

func TestInspectPlaylistRejectsSomethingThatIsNotAPlaylist(t *testing.T) {
	server := servePlaylists(t, map[string]string{
		"/page.m3u8": "<!doctype html><title>not a stream</title>",
	})
	_, err := inspectPlaylist(context.Background(), server.URL+"/page.m3u8")
	if err == nil || !strings.Contains(err.Error(), "not a playlist") {
		t.Fatalf("err = %v, want a refusal naming the body", err)
	}
}

func TestInspectPlaylistReportsABadStatus(t *testing.T) {
	server := servePlaylists(t, map[string]string{})
	_, err := inspectPlaylist(context.Background(), server.URL+"/nothing.m3u8")
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("err = %v, want the status the origin answered", err)
	}
}

func TestProtectedMethodIgnoresNONEE(t *testing.T) {
	text := "#EXTM3U\n#EXT-X-KEY:METHOD=NONE\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n"
	if got := protectedMethod(text); got != "AES-128" {
		t.Fatalf("protectedMethod = %q, want AES-128", got)
	}
	if got := protectedMethod("#EXTM3U\n#EXT-X-KEY:METHOD=NONE\n"); got != "" {
		t.Fatalf("protectedMethod = %q, want no method", got)
	}
}

func TestAnAddressIsClassifiedByWhatItServes(t *testing.T) {
	mp4 := append([]byte{0, 0, 0, 0x18}, []byte("ftypisom")...)
	cases := []struct {
		name        string
		contentType string
		body        []byte
		want        addressKind
		wantErr     string
	}{
		{"a playlist by its body", "application/octet-stream", []byte("#EXTM3U\r\n#EXT-X-VERSION:3\r\n"), addressPlaylist, ""},
		{"a playlist by its type", "application/vnd.apple.mpegurl; charset=utf-8", []byte("not obviously a playlist\n"), addressPlaylist, ""},
		{"a playlist with a byte order mark", "text/plain", []byte("\xef\xbb\xbf#EXTM3U\n"), addressPlaylist, ""},
		{"an mp4 by its box", "application/octet-stream", mp4, addressDirect, ""},
		{"an mp4 by its type", "video/mp4", []byte("anything"), addressDirect, ""},
		{"a transport stream by its sync byte", "application/octet-stream", transportStream(), addressDirect, ""},
		{"a web page by its type", "text/html; charset=utf-8", []byte("<p>hello</p>"), 0, "web page"},
		{"a web page by its body", "application/octet-stream", []byte("<!DOCTYPE html><html></html>"), 0, "web page"},
		{"a json body", "application/json", []byte(`{"ok":true}`), 0, "does not know how to play"},
		{"an untyped unknown body", "", []byte("\x00\x01\x02\x03"), 0, "states no content type"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			kind, err := classifyAddress(c.contentType, c.body)
			if c.wantErr != "" {
				if err == nil {
					t.Fatalf("%q was accepted as a kind", c.contentType)
				}
				if !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("the refusal says %q, want it to mention %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("the address was refused: %v", err)
			}
			if kind != c.want {
				t.Fatalf("the address was read as %v, want %v", kind, c.want)
			}
		})
	}
}

// TestSniffReadsOnlyTheFirstBytes checks the request and the refusals around it:
// a small ranged read, no credentials, and the server's own status when it says
// no.
func TestSniffReadsOnlyTheFirstBytes(t *testing.T) {
	var rangeHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rangeHeader = r.Header.Get("Range")
		switch r.URL.Path {
		case "/playlist.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n")
		case "/movie.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			w.Write(append([]byte{0, 0, 0, 0x18}, []byte("ftypisom")...))
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<!doctype html><html><body>not media</body></html>")
		case "/broken":
			http.Error(w, "the origin is having a bad day", http.StatusInternalServerError)
		case "/to-page":
			http.Redirect(w, r, "/page", http.StatusFound)
		case "/to-nothing":
			http.Redirect(w, r, "/nothing", http.StatusTemporaryRedirect)
		case "/to-file":
			w.Header().Set("Location", "file:///C:/Windows/win.ini")
			w.WriteHeader(http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	kind, err := sniffAddress(context.Background(), server.URL+"/playlist.m3u8")
	if err != nil {
		t.Fatalf("a playlist was refused: %v", err)
	}
	if kind != addressPlaylist {
		t.Fatalf("the playlist was read as %v", kind)
	}
	if !strings.HasPrefix(rangeHeader, "bytes=0-") {
		t.Fatalf("the read asked for %q, want a small leading range", rangeHeader)
	}

	kind, err = sniffAddress(context.Background(), server.URL+"/movie.mp4")
	if err != nil {
		t.Fatalf("an mp4 was refused: %v", err)
	}
	if kind != addressDirect {
		t.Fatalf("the mp4 was read as %v", kind)
	}

	if _, err := sniffAddress(context.Background(), server.URL+"/page"); err == nil || !strings.Contains(err.Error(), "web page") {
		t.Fatalf("a web page was not refused as one: %v", err)
	}
	if _, err := sniffAddress(context.Background(), server.URL+"/nothing"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("a missing address did not report the server's status: %v", err)
	}
	if _, err := sniffAddress(context.Background(), "http://user:secret@"+strings.TrimPrefix(server.URL, "http://")+"/movie.mp4"); err == nil || !strings.Contains(err.Error(), "user name") {
		t.Fatalf("an address with credentials was not refused: %v", err)
	}
	if _, err := sniffAddress(context.Background(), server.URL+"/broken"); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("a 500 did not report the server's status: %v", err)
	}
	if _, err := sniffAddress(context.Background(), server.URL+"/to-page"); err == nil || !strings.Contains(err.Error(), "web page") {
		t.Fatalf("a redirect to a web page was not refused as one: %v", err)
	}
	if _, err := sniffAddress(context.Background(), server.URL+"/to-nothing"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("a redirect to a missing address did not report the status: %v", err)
	}
	// The http client itself refuses the scheme before this package sees the
	// response; either wording is a refusal, and nothing below http is read.
	if _, err := sniffAddress(context.Background(), server.URL+"/to-file"); err == nil ||
		(!strings.Contains(err.Error(), "not an http or https address") && !strings.Contains(err.Error(), "unsupported protocol scheme")) {
		t.Fatalf("a redirect away from http was not refused: %v", err)
	}
}

// TestADirectAddressIsRecordedLikeAFile checks that a plain media address gives
// the session the same two labelled streams a local file gets, rather than a
// guessed track list.
func TestADirectAddressIsRecordedLikeAFile(t *testing.T) {
	app, err := newAppState(nil)
	if err != nil {
		t.Fatalf("the app state was not built: %v", err)
	}
	it := &item{uri: "http://127.0.0.1:1/movie.mp4"}
	if err := app.addDirect(it); err != nil {
		t.Fatalf("a direct address was refused: %v", err)
	}
	if it.source.ID == "" {
		t.Fatal("the address produced no source")
	}
	var tracks []core.Track
	for _, track := range app.session.Tracks() {
		if track.Source == it.source.ID {
			tracks = append(tracks, track)
		}
	}
	if len(tracks) != 2 {
		t.Fatalf("the address produced %d tracks, want 2", len(tracks))
	}
	for _, track := range tracks {
		if !strings.Contains(track.Label, "does not enumerate") {
			t.Fatalf("%s is labelled %q, which does not say where it came from", track.ID, track.Label)
		}
	}
}
