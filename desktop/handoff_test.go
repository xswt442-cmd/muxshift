package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHandoffHealthReportsPairedStateWithToken(t *testing.T) {
	h := handoffServer{secret: "current-session"}
	for _, tc := range []struct {
		name  string
		token []string
		want  string
	}{
		{name: "legacy", want: `{"app":"muxshift"}`},
		{name: "current", token: []string{h.secret}, want: `{"app":"muxshift","paired":true}`},
		{name: "expired", token: []string{"previous-session"}, want: `{"app":"muxshift","paired":false}`},
		{name: "empty", token: []string{""}, want: `{"app":"muxshift","paired":false}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/health", nil)
			for _, token := range tc.token {
				req.Header.Add("X-MuxShift-Handoff", token)
			}
			got := httptest.NewRecorder()
			h.health(got, req)
			if got.Code != http.StatusOK || strings.TrimSpace(got.Body.String()) != tc.want {
				t.Fatalf("health = %d %q, want %s", got.Code, got.Body.String(), tc.want)
			}
		})
	}
}

func TestHandoffPinnedOriginMatchesExtensionManifest(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "extension", "manifest.json"))
	if err != nil {
		t.Fatalf("read the extension manifest: %v", err)
	}
	var manifest struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("parse the extension manifest: %v", err)
	}
	publicKey, err := base64.StdEncoding.DecodeString(manifest.Key)
	if err != nil {
		t.Fatalf("decode the extension public key: %v", err)
	}
	sum := sha256.Sum256(publicKey)
	id := make([]byte, 32)
	for i := 0; i < 16; i++ {
		id[i*2] = 'a' + (sum[i] >> 4)
		id[i*2+1] = 'a' + (sum[i] & 0x0f)
	}
	if got := "chrome-extension://" + string(id); got != pinnedExtensionOrigin {
		t.Fatalf("the manifest derives %q, but handoff pins %q", got, pinnedExtensionOrigin)
	}
}

func TestHandoffPinsExtensionOriginAndLocksPairAfter5Failures(t *testing.T) {
	h, server, _ := newTestHandoff(t)

	resp := postJSON(t, server, "/pair", `{"code":"`+h.code+`"}`, map[string]string{
		"Origin": "chrome-extension://" + strings.Repeat("b", 32),
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("an unpinned extension origin answered %d, want 403", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("an unpinned extension origin received CORS access to %q", got)
	}

	wrong := "000000"
	if wrong == h.code {
		wrong = "111111"
	}
	for attempt := 1; attempt <= handoffPairFailureLimit; attempt++ {
		resp = postJSON(t, server, "/pair", `{"code":"`+wrong+`"}`, map[string]string{
			"Origin": pinnedExtensionOrigin,
		})
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("failure %d answered %d, want 403", attempt, resp.StatusCode)
		}
		if got := resp.Header.Get("Access-Control-Allow-Origin"); got != pinnedExtensionOrigin {
			t.Fatalf("the pinned origin received CORS access to %q", got)
		}
	}

	resp = postJSON(t, server, "/pair", `{"code":"`+h.code+`"}`, map[string]string{
		"Origin": pinnedExtensionOrigin,
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("the fifth failure left the current code usable: got %d", resp.StatusCode)
	}
	code, err := h.rotatePairCode()
	if err != nil {
		t.Fatal(err)
	}
	resp = postJSON(t, server, "/pair", `{"code":"`+code+`"}`, map[string]string{"Origin": pinnedExtensionOrigin})
	defer resp.Body.Close()
	var paired struct{ Token string }
	if err := json.NewDecoder(resp.Body).Decode(&paired); resp.StatusCode != http.StatusOK || err != nil || paired.Token != h.secret {
		t.Fatalf("a fresh code from the pinned origin should pair: status %d, decode error %v", resp.StatusCode, err)
	}
}

func TestHandoffRandomFailureFailsClosed(t *testing.T) {
	originalRead := handoffRandomRead
	handoffRandomRead = func([]byte) (int, error) {
		return 0, errors.New("random source unavailable")
	}
	t.Cleanup(func() {
		handoffRandomRead = originalRead
	})

	h := &handoffServer{}
	if code := h.rotate(); code != "" {
		t.Fatalf("a failed rotation returned a fallback code %q", code)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.code != "" || !h.expiry.IsZero() || h.pairFailures != 0 {
		t.Fatalf("a failed rotation left code=%q expiry=%v failures=%d", h.code, h.expiry, h.pairFailures)
	}
}

func TestHandoffImportRejectsClosedAppAndMalformedHost(t *testing.T) {
	app := &appState{playerLifecycle: playerLifecycle{
		closed:    true,
		closeDone: make(chan struct{}),
	}}
	h := &handoffServer{
		secret: strings.Repeat("test-token-", 4),
		add:    app.handoffAdd,
	}
	server := httptest.NewServer(h.routes())
	h.addr = server.Listener.Addr().String()
	t.Cleanup(server.Close)

	resp := postJSON(t, server, "/import", `{"url":"https://example.com/closed.mp4"}`,
		map[string]string{"X-MuxShift-Handoff": h.secret})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a closed app answered %d, want 400", resp.StatusCode)
	}
	var rejected struct {
		Accepted bool   `json:"accepted"`
		Reason   string `json:"reason"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rejected); err != nil {
		t.Fatalf("read the closed-app refusal: %v", err)
	}
	if rejected.Accepted || !strings.Contains(rejected.Reason, "window closed") {
		t.Fatalf("the closed-app refusal was %+v", rejected)
	}

	closed := make(chan struct{})
	added := false
	waiting := &handoffServer{
		secret:    strings.Repeat("test-token-", 4),
		closeDone: closed,
		onMain: func(func()) {
			close(closed)
		},
		add: func(string) commandResult {
			added = true
			return commandResult{}
		},
	}
	waitingServer := httptest.NewServer(waiting.routes())
	waiting.addr = waitingServer.Listener.Addr().String()
	t.Cleanup(waitingServer.Close)

	resp = postJSON(t, waitingServer, "/import", `{"url":"https://example.com/closed.mp4"}`,
		map[string]string{"X-MuxShift-Handoff": waiting.secret})
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("an import during shutdown answered %d, want 503", resp.StatusCode)
	}
	if added {
		t.Fatal("an import during shutdown reached the add command")
	}

	h, server, addedAddresses := newTestHandoff(t)
	resp = postJSON(t, server, "/import", `{"url":"http://:80/not-a-host"}`,
		map[string]string{"X-MuxShift-Handoff": h.secret})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("an address without a host answered %d, want 400", resp.StatusCode)
	}
	if len(*addedAddresses) != 0 {
		t.Fatalf("an address without a host reached the add command: %v", *addedAddresses)
	}
}

func TestHandoffImportRetryReusesAcceptedResult(t *testing.T) {
	h, server, addresses := newTestHandoff(t)
	headers := map[string]string{"X-MuxShift-Handoff": h.secret}
	const body = `{"url":"https://example.test/video.mp4","requestId":"42"}`
	for range 2 {
		resp := postJSON(t, server, "/import", body, headers)
		resp.Body.Close()
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("import returned %d, want 202", resp.StatusCode)
		}
	}
	resp := postJSON(t, server, "/import", `{"url":"https://example.test/other.mp4","requestId":"42"}`, headers)
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict || len(*addresses) != 1 {
		t.Fatalf("reuse with another address: status %d, add count %d", resp.StatusCode, len(*addresses))
	}
}

func TestHandoffImportRetryAfterCanceledResponse(t *testing.T) {
	started := make(chan struct{})
	finish := make(chan struct{})
	var adds atomic.Int32
	h := handoffServer{
		addr:   "127.0.0.1:8731",
		secret: "fixture-session",
		onMain: func(run func()) { go run() },
		add: func(string) commandResult {
			if adds.Add(1) == 1 {
				close(started)
			}
			<-finish
			return commandResult{Message: "accepted"}
		},
	}
	handler := h.routes()
	send := func(ctx context.Context) *httptest.ResponseRecorder {
		const body = `{"url":"https://example.test/video.mp4","requestId":"42"}`
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "http://"+h.addr+"/import", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-MuxShift-Handoff", h.secret)
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		return resp
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	returned := make(chan struct{})
	go func() {
		send(ctx)
		close(returned)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		close(finish)
		t.Fatal("the import did not start")
	}
	cancel()
	select {
	case <-returned:
	case <-time.After(time.Second):
		close(finish)
		t.Fatal("the canceled request kept waiting")
	}
	close(finish)
	retryCtx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if resp := send(retryCtx); resp.Code != http.StatusAccepted || adds.Load() != 1 {
		t.Fatalf("retry returned %d after %d adds, want 202 and one add", resp.Code, adds.Load())
	}
}
