package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// TestGuardMutationRejectsAnotherOrigin checks that a state change without the
// bridge credential must carry an Origin for the exact scheme and host served.
func TestGuardMutationRejectsAnotherOrigin(t *testing.T) {
	cases := []struct {
		name   string
		origin string
		accept bool
		status int
	}{
		{"same origin", "http://127.0.0.1:8812", true, http.StatusOK},
		{"another host", "https://evil.example", false, http.StatusForbidden},
		{"another port", "http://127.0.0.1:9999", false, http.StatusForbidden},
		{"another scheme", "https://127.0.0.1:8812", false, http.StatusForbidden},
		{"null origin", "null", false, http.StatusForbidden},
		{"missing origin", "", false, http.StatusForbidden},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/scene", strings.NewReader("{}"))
			request.Host = "127.0.0.1:8812"
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Origin", test.origin)
			recorder := httptest.NewRecorder()

			if accepted := guardMutation(recorder, request, "bridge-token"); accepted != test.accept {
				t.Fatalf("accepted = %t, want %t", accepted, test.accept)
			}
			if !test.accept && recorder.Code != test.status {
				t.Fatalf("status = %d, want %d", recorder.Code, test.status)
			}
		})
	}
}

type writeDeadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (r *writeDeadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	r.deadline = deadline
	return nil
}

// TestGuardMutationAllowsBridgeWithoutOrigin checks the native host contract:
// the private bridge header is enough for a JSON mutation without a browser
// Origin, while a wrong bridge token still follows the same-origin rule.
func TestGuardMutationAllowsBridgeWithoutOrigin(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/import", strings.NewReader("{}"))
	request.Host = "127.0.0.1:8812"
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-MuxShift-Bridge", "bridge-token")
	recorder := httptest.NewRecorder()
	if !guardMutation(recorder, request, "bridge-token") {
		t.Fatalf("bridge mutation was refused with status %d", recorder.Code)
	}

	wrong := httptest.NewRequest(http.MethodPost, "/api/import", strings.NewReader("{}"))
	wrong.Host = "127.0.0.1:8812"
	wrong.Header.Set("Content-Type", "application/json")
	wrong.Header.Set("X-MuxShift-Bridge", "wrong-token")
	recorder = httptest.NewRecorder()
	if guardMutation(recorder, wrong, "bridge-token") {
		t.Fatal("a wrong bridge token and missing Origin were accepted")
	}
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("wrong bridge status = %d, want %d", recorder.Code, http.StatusForbidden)
	}
}

// TestGuardMutationRequiresJSON checks that a plain form post, which a
// cross-site page can send without a preflight, is refused before the body is
// read.
func TestGuardMutationRequiresJSON(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/scene", strings.NewReader("video=source-1"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	if guardMutation(recorder, request, "bridge-token") {
		t.Fatal("a form post was accepted")
	}
	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnsupportedMediaType)
	}
}

// TestChangeRejectsInvalidVolumeAndKeepsScene checks that an invalid request
// leaves the previous scene in place instead of half applying a change.
func TestChangeRejectsInvalidVolumeAndKeepsScene(t *testing.T) {
	state, err := newSessionState([]string{"/media/a/index.m3u8", "/media/b/index.m3u8"})
	if err != nil {
		t.Fatalf("newSessionState: %v", err)
	}
	before, err := state.snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	second := before.Sources[1]
	if _, err := state.change(changeScene{Video: second.ID, Audio: second.ID, Volume: 5}); err == nil {
		t.Fatal("a volume of 5 was accepted")
	}
	after, err := state.snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if after.Video != before.Video {
		t.Fatalf("video = %q, want %q", after.Video, before.Video)
	}
	check := func(view view) map[string]srcView {
		entries := map[string]srcView{}
		for _, entry := range view.Sources {
			entries[entry.ID] = entry
		}
		return entries
	}
	beforeSources, afterSources := check(before), check(after)
	if len(afterSources) != len(beforeSources) {
		t.Fatalf("sources = %d, want %d", len(afterSources), len(beforeSources))
	}
	for id, want := range beforeSources {
		got, ok := afterSources[id]
		if !ok {
			t.Fatalf("source %s disappeared", id)
		}
		if got != want {
			t.Fatalf("source %s = %+v, want %+v", id, got, want)
		}
	}
}

// TestAuthorizedAcceptsOnlyTheToken checks the query token used by bootstrap and
// native media requests, the header used by page fetches and hls.js, and that a
// cookie or a wrong token is refused.
func TestAuthorizedAcceptsOnlyTheToken(t *testing.T) {
	const token = "bridgetoken"
	request := httptest.NewRequest(http.MethodGet, "/api/session?token="+token, nil)
	if !authorized(request, token) {
		t.Fatal("a query token was refused")
	}
	wrong := httptest.NewRequest(http.MethodGet, "/api/session?token=other", nil)
	if authorized(wrong, token) {
		t.Fatal("a wrong query token was accepted")
	}
	header := httptest.NewRequest(http.MethodPost, "/api/import", nil)
	header.Header.Set("X-MuxShift-Token", token)
	if !authorized(header, token) {
		t.Fatal("a header token was refused")
	}
	cookie := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	cookie.AddCookie(&http.Cookie{Name: "muxshift_token", Value: token})
	if authorized(cookie, token) {
		t.Fatal("a cookie token was accepted")
	}
	empty := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	if authorized(empty, token) {
		t.Fatal("a request without a token was accepted")
	}
}

// TestAuthorizedBridgeIgnoresPageCredentials checks that a page token in any
// request form cannot reach the import endpoint. Only the bridge header is
// accepted.
func TestAuthorizedBridgeIgnoresPageCredentials(t *testing.T) {
	const page, bridge = "pagetoken", "bridgetoken"
	cookie := httptest.NewRequest(http.MethodPost, "/api/import", nil)
	cookie.AddCookie(&http.Cookie{Name: "muxshift_token", Value: page})
	cookie.Header.Set("X-MuxShift-Token", page)
	if authorizedBridge(cookie, bridge) {
		t.Fatal("the page credential was accepted for an import")
	}
	query := httptest.NewRequest(http.MethodPost, "/api/import?token="+bridge, nil)
	if authorizedBridge(query, bridge) {
		t.Fatal("a query token was accepted for an import")
	}
	header := httptest.NewRequest(http.MethodPost, "/api/import", nil)
	header.Header.Set("X-MuxShift-Bridge", bridge)
	if !authorizedBridge(header, bridge) {
		t.Fatal("the bridge header was refused")
	}
	wrong := httptest.NewRequest(http.MethodPost, "/api/import", nil)
	wrong.Header.Set("X-MuxShift-Bridge", page)
	if authorizedBridge(wrong, bridge) {
		t.Fatal("a wrong bridge token was accepted")
	}
}

// TestHandlerKeepsBootstrapAndBridgeContractsWithoutCookie checks the normal
// client entry and Bridge use after Cookie removal: the bootstrap query token
// opens media, page requests use the header, and a bridge import needs no
// browser Origin.
func TestHandlerKeepsBootstrapAndBridgeContractsWithoutCookie(t *testing.T) {
	const pageToken = "page-token"
	const bridgeToken = "bridge-token"
	mediaDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(mediaDir, "hls"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(mediaDir, "hls", "index.m3u8"), []byte("#EXTM3U\n"), 0o644); err != nil {
		t.Fatalf("write playlist: %v", err)
	}
	if err := os.WriteFile(filepath.Join(mediaDir, "hls", "part-001.ts"), []byte("segment"), 0o644); err != nil {
		t.Fatalf("write segment: %v", err)
	}
	mediaRoot, err := os.OpenRoot(mediaDir)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	t.Cleanup(func() { mediaRoot.Close() })
	state, err := newSessionState([]string{"/media/hls/index.m3u8"})
	if err != nil {
		t.Fatalf("newSessionState: %v", err)
	}
	pages := fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<!doctype html><title>MuxShift</title>")},
	}
	handler := newHandler(pages, state, mediaRoot, pageToken, bridgeToken)
	serve := func(request *http.Request) *httptest.ResponseRecorder {
		request.Host = "127.0.0.1:8812"
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	entry := serve(httptest.NewRequest(http.MethodGet, "/?token="+pageToken, nil))
	if entry.Code != http.StatusOK {
		t.Fatalf("client entry status = %d, want 200", entry.Code)
	}
	if cookie := entry.Header().Get("Set-Cookie"); cookie != "" {
		t.Fatalf("client entry set a cookie: %q", cookie)
	}

	session := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	session.Header.Set("X-MuxShift-Token", pageToken)
	if recorder := serve(session); recorder.Code != http.StatusOK {
		t.Fatalf("session header status = %d, want 200", recorder.Code)
	}

	media := serve(httptest.NewRequest(http.MethodGet, "/media/hls/index.m3u8?token="+pageToken, nil))
	if media.Code != http.StatusOK {
		t.Fatalf("bootstrap media status = %d, want 200", media.Code)
	}
	if got := media.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("media nosniff = %q, want nosniff", got)
	}
	headerMedia := httptest.NewRequest(http.MethodGet, "/media/hls/part-001.ts", nil)
	headerMedia.Header.Set("X-MuxShift-Token", pageToken)
	if recorder := serve(headerMedia); recorder.Code != http.StatusOK {
		t.Fatalf("hls.js media header status = %d, want 200", recorder.Code)
	}

	importRequest := httptest.NewRequest(
		http.MethodPost,
		"/api/import",
		strings.NewReader(`{"url":"https://example.net/live/second.m3u8"}`),
	)
	importRequest.Header.Set("Content-Type", "application/json")
	importRequest.Header.Set("X-MuxShift-Bridge", bridgeToken)
	if recorder := serve(importRequest); recorder.Code != http.StatusOK {
		t.Fatalf("bridge import status = %d, want 200", recorder.Code)
	}
}

func TestMediaResponseClearsServerWriteDeadline(t *testing.T) {
	const pageToken = "page-token"
	mediaDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(mediaDir, "clip.mp4"), []byte("media"), 0o644); err != nil {
		t.Fatalf("write media: %v", err)
	}
	mediaRoot, err := os.OpenRoot(mediaDir)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	t.Cleanup(func() { mediaRoot.Close() })
	state, err := newSessionState(nil)
	if err != nil {
		t.Fatalf("newSessionState: %v", err)
	}
	handler := newHandler(fstest.MapFS{}, state, mediaRoot, pageToken, "bridge-token")
	request := httptest.NewRequest(http.MethodGet, "/media/clip.mp4?token="+pageToken, nil)
	request.Host = "127.0.0.1:8812"
	recorder := &writeDeadlineRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		deadline:         time.Now().Add(time.Second),
	}

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("media status = %d, want 200", recorder.Code)
	}
	if !recorder.deadline.IsZero() {
		t.Fatalf("media write deadline = %v, want no deadline", recorder.deadline)
	}
}

// TestRedactAddressDropsQueryAndCredentials checks that a signed address is not
// written to the log with the part that carries its credential.
func TestRedactAddressDropsQueryAndCredentials(t *testing.T) {
	cases := map[string]string{
		"https://cdn.example.com/live/index.m3u8?token=secret&expires=1": "https://cdn.example.com/live/index.m3u8",
		"https://user:pass@example.com/a/b.m3u8":                         "https://example.com/a/b.m3u8",
		"http://127.0.0.1:8812/media/hls-vod/index.m3u8":                 "http://127.0.0.1:8812/media/hls-vod/index.m3u8",
		"not an address": "(unparsable address)",
	}
	for raw, want := range cases {
		if got := redactAddress(raw); got != want {
			t.Fatalf("redactAddress(%q) = %q, want %q", raw, got, want)
		}
	}
}

// TestListenAddressStaysOnLoopback checks that -addr cannot turn the session
// into a network listener.
func TestListenAddressStaysOnLoopback(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:0", "localhost:8812", "[::1]:0"} {
		if err := checkListenAddress(addr); err != nil {
			t.Fatalf("checkListenAddress(%q) = %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:8812", ":8812", "192.168.1.10:8812", "127.0.0.1"} {
		if err := checkListenAddress(addr); err == nil {
			t.Fatalf("checkListenAddress(%q) was accepted", addr)
		}
	}
	if !loopbackHost("127.0.0.1:8812") || !loopbackHost("localhost") {
		t.Fatal("a loopback host was refused")
	}
	if loopbackHost("evil.example") || loopbackHost("10.0.0.2:8812") {
		t.Fatal("a non-loopback host was accepted")
	}
	if !loopbackHost("[::1]") {
		t.Fatal("bracketed IPv6 loopback without a port was refused")
	}
}

// TestServeMediaStaysInsideRoot checks that neither a parent path nor a link
// inside the media root can read a file outside it.
func TestServeMediaStaysInsideRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "media")
	playlist := filepath.Join(root, "hls")
	if err := os.MkdirAll(playlist, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(playlist, "index.m3u8"), []byte("#EXTM3U\n"), 0o644); err != nil {
		t.Fatalf("write playlist: %v", err)
	}
	outside := filepath.Join(base, "secret.mp4")
	if err := os.WriteFile(outside, []byte("do not read me\n"), 0o644); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(playlist, "link.mp4")); err != nil {
		t.Logf("symlink unavailable on this machine: %v", err)
	}

	handle, err := os.OpenRoot(root)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer handle.Close()

	serve := func(path string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		serveMedia(recorder, httptest.NewRequest(http.MethodGet, path, nil), handle)
		return recorder
	}

	ok := serve("/media/hls/index.m3u8")
	if ok.Code != http.StatusOK {
		t.Fatalf("playlist status = %d, want 200", ok.Code)
	}
	if got := ok.Header().Get("Content-Type"); got != "application/vnd.apple.mpegurl" {
		t.Fatalf("content type = %q", got)
	}
	if got := ok.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("nosniff = %q, want nosniff", got)
	}
	for _, path := range []string{"/media/../secret.mp4", "/media/hls/../../secret.mp4", "/media/", "/media/hls"} {
		if recorder := serve(path); recorder.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", path, recorder.Code)
		}
	}
	if _, err := os.Lstat(filepath.Join(playlist, "link.mp4")); err == nil {
		if recorder := serve("/media/hls/link.mp4"); recorder.Code != http.StatusNotFound {
			t.Fatalf("a link out of the root returned %d, want 404", recorder.Code)
		}
	}
}

// TestServeMediaBlocksNonMediaExtensionsAndSetsNoSniff checks that every allowed
// media type has an explicit type and non-media files are not served.
func TestServeMediaBlocksNonMediaExtensionsAndSetsNoSniff(t *testing.T) {
	rootDir := t.TempDir()
	files := map[string]string{
		"index.m3u8":  "application/vnd.apple.mpegurl",
		"segment.ts":  "video/mp2t",
		"segment.m4s": "video/iso.segment",
		"clip.mp4":    "video/mp4",
		"page.html":   "",
		"script.js":   "",
		"payload.bin": "",
	}
	for name := range files {
		if err := os.WriteFile(filepath.Join(rootDir, name), []byte("data"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	handle, err := os.OpenRoot(rootDir)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer handle.Close()
	serve := func(name string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		serveMedia(recorder, httptest.NewRequest(http.MethodGet, "/media/"+name, nil), handle)
		return recorder
	}
	for name, kind := range files {
		recorder := serve(name)
		if kind == "" {
			if recorder.Code != http.StatusNotFound {
				t.Fatalf("%s status = %d, want 404", name, recorder.Code)
			}
			continue
		}
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", name, recorder.Code)
		}
		if got := recorder.Header().Get("Content-Type"); got != kind {
			t.Fatalf("%s content type = %q, want %q", name, got, kind)
		}
		if got := recorder.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s nosniff = %q, want nosniff", name, got)
		}
	}
}

// TestAddSourceTrimsWhitespaceBeforeDeduplication checks that the same address
// with surrounding whitespace is stored clean and refused the second time.
func TestAddSourceTrimsWhitespaceBeforeDeduplication(t *testing.T) {
	state, err := newSessionState(nil)
	if err != nil {
		t.Fatalf("newSessionState: %v", err)
	}
	const address = "https://example.net/live/index.m3u8"
	added, err := state.add("  " + address + "  ")
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if added.URI != address {
		t.Fatalf("stored URI = %q, want %q", added.URI, address)
	}
	if _, err := state.add(address); err == nil {
		t.Fatal("the same address without whitespace was added twice")
	}
	snapshot, err := state.snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snapshot.Sources) != 1 {
		t.Fatalf("sources = %d, want 1", len(snapshot.Sources))
	}
}

// TestServerUsesTimeoutsAndCloseRemovesBridgeFile checks the HTTP limits and the
// bridge publication lifecycle used by the command-line entry.
func TestServerUsesTimeoutsAndCloseRemovesBridgeFile(t *testing.T) {
	bridgePath := filepath.Join(t.TempDir(), "bridge.json")
	server := newServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	if err := server.publishBridge(bridgePath, bridgeFile{URL: "http://127.0.0.1:8812", Token: "first"}); err != nil {
		t.Fatalf("write bridge: %v", err)
	}
	if server.httpServer.ReadHeaderTimeout != 5*time.Second ||
		server.httpServer.ReadTimeout != 15*time.Second ||
		server.httpServer.WriteTimeout != 30*time.Second ||
		server.httpServer.IdleTimeout != 60*time.Second {
		t.Fatal("HTTP server timeouts do not match the configured limits")
	}
	if err := server.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(bridgePath); !os.IsNotExist(err) {
		t.Fatalf("bridge file still exists or stat failed: %v", err)
	}
}

func TestClosingOldServerKeepsNewBridgeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bridge.json")
	oldServer, newInstance := newServer(nil), newServer(nil)
	t.Cleanup(func() { _ = oldServer.Close(); _ = newInstance.Close() })
	if err := oldServer.publishBridge(path, bridgeFile{URL: "http://127.0.0.1:8812", Token: "first"}); err != nil {
		t.Fatal(err)
	}
	want := bridgeFile{URL: "http://127.0.0.1:8813", Token: "second"}
	if err := newInstance.publishBridge(path, want); err != nil {
		t.Fatal(err)
	}
	if err := oldServer.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got bridgeFile
	if err := json.Unmarshal(data, &got); err != nil || got != want {
		t.Fatalf("the published bridge does not belong to the new server: %v", err)
	}
}

// TestWriteBridgeFileReplacesWithoutLeavingTemporaryFiles checks the normal
// bridge publication lifecycle used by the command-line entry.
func TestWriteBridgeFileReplacesWithoutLeavingTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bridge.json")
	first := bridgeFile{URL: "http://127.0.0.1:8812", Token: "first"}
	second := bridgeFile{URL: "http://127.0.0.1:8813", Token: "second"}
	if err := writeBridgeFile(path, first); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if err := writeBridgeFile(path, second); err != nil {
		t.Fatalf("replacement write: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read bridge: %v", err)
	}
	var got bridgeFile
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode bridge: %v", err)
	}
	if got != second {
		t.Fatalf("bridge = %+v, want %+v", got, second)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read directory: %v", err)
	}
	if len(entries) != 2 || entries[0].Name() != "bridge.json" || entries[1].Name() != "bridge.json.lock" {
		t.Fatalf("temporary bridge files remain: %v", entries)
	}
}

func TestWriteBridgeFileReplacesExistingBridge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bridge.json")
	first := bridgeFile{URL: "http://127.0.0.1:8812", Token: "first"}
	second := bridgeFile{URL: "http://127.0.0.1:8813", Token: "second"}
	if err := writeBridgeFile(path, first); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if err := writeBridgeFile(path, second); err != nil {
		t.Fatalf("replace existing bridge: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read bridge: %v", err)
	}
	var got bridgeFile
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode bridge: %v", err)
	}
	if got != second {
		t.Fatalf("bridge = %+v, want %+v", got, second)
	}
}

// TestSourceURLKeepsAbsoluteAddresses checks that an imported address is not
// wrapped in /media/ again, which is what made hls.js load the wrong path.
func TestSourceURLKeepsAbsoluteAddresses(t *testing.T) {
	if got := sourceURL("/media/hls/index.m3u8"); got != "/media/hls/index.m3u8" {
		t.Fatalf("served path = %q", got)
	}
	const imported = "https://example.net/live/index.m3u8"
	if got := sourceURL(imported); got != imported {
		t.Fatalf("imported address = %q, want %q", got, imported)
	}
}
