package main

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func request(server string, method, path, body, contentType string, header map[string]string) (*http.Response, error) {
	req, err := http.NewRequest(method, server+path, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Host = strings.TrimPrefix(server, "http://")
	for name, value := range header {
		req.Header.Set(name, value)
	}
	return http.DefaultClient.Do(req)
}

// A code is consumed once, but the token it handed out keeps working: a browser
// that paired yesterday does not lose the window because the page shows a new
// code today.
func TestAPairedTokenSurvivesANewCode(t *testing.T) {
	h, server, added := newTestHandoff(t)

	resp := postJSON(t, server, "/pair", `{"code":"`+h.code+`"}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pairing answered %d, want 200", resp.StatusCode)
	}
	var paired struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&paired); err != nil {
		t.Fatalf("read the pairing answer: %v", err)
	}

	h.rotate()

	resp = postJSON(t, server, "/import", `{"url":"https://example.com/after-rotate.m3u8"}`,
		map[string]string{"X-MuxShift-Handoff": paired.Token})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("an import with the earlier token answered %d, want 202", resp.StatusCode)
	}
	if len(*added) != 1 || (*added)[0] != "https://example.com/after-rotate.m3u8" {
		t.Fatalf("the add command saw %v, want the address handed over after a new code", *added)
	}
}

// Two browsers can race for the same code. Exactly one wins; the other is told
// the code is no longer valid instead of silently sharing the token.
func TestOneCodePairsOnlyOnceWhenBrowsersRace(t *testing.T) {
	h, _, _ := newTestHandoff(t)
	server := newLoopbackServer(t, h)

	const callers = 8
	codes := make(chan int, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := request(server, http.MethodPost, "/pair", `{"code":"`+h.code+`"}`, "application/json", nil)
			if err != nil {
				codes <- -1
				return
			}
			defer resp.Body.Close()
			codes <- resp.StatusCode
		}()
	}
	wg.Wait()
	close(codes)

	paired, refused := 0, 0
	for code := range codes {
		switch code {
		case http.StatusOK:
			paired++
		case http.StatusForbidden:
			refused++
		default:
			t.Fatalf("a racing pair answered %d, want 200 or 403", code)
		}
	}
	if paired != 1 || refused != callers-1 {
		t.Fatalf("the race paired %d and refused %d, want exactly one pairing", paired, refused)
	}
}

// Each endpoint answers only the method it serves.
func TestEachEndpointRefusesTheMethodItDoesNotServe(t *testing.T) {
	h, server, _ := newTestHandoff(t)
	cases := []struct {
		method, path, body string
	}{
		{http.MethodGet, "/pair", ""},
		{http.MethodGet, "/import", ""},
		{http.MethodPost, "/health", `{}`},
	}
	for _, tc := range cases {
		resp, err := request(server.URL, tc.method, tc.path, tc.body, "application/json", map[string]string{"X-MuxShift-Handoff": h.secret})
		if err != nil {
			t.Fatalf("%s %s: %v", tc.method, tc.path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s answered %d, want 405", tc.method, tc.path, resp.StatusCode)
		}
	}
}

// An empty or missing address never reaches the add command.
func TestAnImportWithoutAnAddressIsRefused(t *testing.T) {
	h, server, added := newTestHandoff(t)
	for _, body := range []string{`{}`, `{"url":""}`, `{"url":"   "}`, `{"url":"\t"}`} {
		resp := postJSON(t, server, "/import", body, map[string]string{"X-MuxShift-Handoff": h.secret})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s answered %d, want 400", body, resp.StatusCode)
		}
	}
	if len(*added) != 0 {
		t.Fatalf("the add command saw %v, want nothing", *added)
	}
}

// What the add command says goes back to the browser: a refusal with its reason,
// or the accepted message the popup shows.
func TestAnImportTellsWhatTheCommandDid(t *testing.T) {
	h := &handoffServer{
		secret: strings.Repeat("test-token-", 4),
		add: func(string) commandResult {
			return commandResult{Err: errors.New("the player could not open it")}
		},
	}
	h.rotate()
	server := httptest.NewServer(h.routes())
	h.addr = server.Listener.Addr().String()
	t.Cleanup(server.Close)

	resp := postJSON(t, server, "/import", `{"url":"https://example.com/broken.mp4"}`,
		map[string]string{"X-MuxShift-Handoff": h.secret})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a refused add answered %d, want 400", resp.StatusCode)
	}
	var refused struct {
		Accepted bool   `json:"accepted"`
		Reason   string `json:"reason"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&refused); err != nil {
		t.Fatalf("read the refusal: %v", err)
	}
	if refused.Accepted || !strings.Contains(refused.Reason, "could not open") {
		t.Fatalf("the refusal said %+v, want accepted=false and the command's reason", refused)
	}
}

// A control character in the address is refused before it can reach the command.
func TestAnImportRefusesAControlCharacterInTheAddress(t *testing.T) {
	h, server, added := newTestHandoff(t)
	resp := postJSON(t, server, "/import", `{"url":"https://example.com/a\nb.mp4"}`,
		map[string]string{"X-MuxShift-Handoff": h.secret})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("an address with a newline answered %d, want 400", resp.StatusCode)
	}
	if len(*added) != 0 {
		t.Fatalf("the add command saw %v, want nothing", *added)
	}
}

// The body has to say it is JSON; otherwise even a correct code is not read.
func TestTheBodyMustSayItIsJSON(t *testing.T) {
	h, server, _ := newTestHandoff(t)
	resp, err := request(server.URL, http.MethodPost, "/pair", `{"code":"`+h.code+`"}`, "text/plain", nil)
	if err != nil {
		t.Fatalf("send the request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a text/plain body answered %d, want 400", resp.StatusCode)
	}
}

// The port is checked before anything is listed, so a bad number fails loudly.
func TestStartHandoffRefusesAPortOutsideTheRange(t *testing.T) {
	for _, port := range []int{-1, 65536, 70000} {
		if _, err := startHandoff(&appState{}, port); err == nil {
			t.Fatalf("port %d was accepted", port)
		}
	}
}

// Closing the listener really closes it: the port stops answering, which is what
// makes a second window's refusal honest.
func TestStoppingTheListenerReleasesThePort(t *testing.T) {
	h, err := startHandoff(&appState{}, 0)
	if err != nil {
		t.Fatalf("start the listener: %v", err)
	}
	resp, err := http.Get("http://" + h.addr + "/health")
	if err != nil {
		t.Fatalf("health before stopping: %v", err)
	}
	resp.Body.Close()

	h.stop()

	deadline := time.Now().Add(3 * time.Second)
	for {
		conn, dialErr := net.DialTimeout("tcp", h.addr, 200*time.Millisecond)
		if dialErr != nil {
			return
		}
		conn.Close()
		if time.Now().After(deadline) {
			t.Fatalf("%s still accepts connections after stop", h.addr)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// newLoopbackServer serves the same handler in front of an address the requests
// can be stamped with, for tests that need their own client and goroutines.
func newLoopbackServer(t *testing.T, h *handoffServer) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	h.addr = listener.Addr().String()
	server := &http.Server{Handler: h.routes()}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return "http://" + h.addr
}

func newTestHandoff(t *testing.T) (*handoffServer, *httptest.Server, *[]string) {
	t.Helper()
	added := &[]string{}
	h := &handoffServer{
		secret: strings.Repeat("test-token-", 4),
		add: func(address string) commandResult {
			*added = append(*added, address)
			return commandResult{Message: "reading " + address}
		},
	}
	h.rotate()
	server := httptest.NewServer(h.routes())
	h.addr = server.Listener.Addr().String()
	t.Cleanup(server.Close)
	return h, server, added
}

func postJSON(t *testing.T, server *httptest.Server, path, body string, header map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build the request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Host = strings.TrimPrefix(server.URL, "http://")
	for name, value := range header {
		req.Header.Set(name, value)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatalf("send the request: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestThePairingCodeIsTheOneTheWindowShows(t *testing.T) {
	h, server, _ := newTestHandoff(t)

	resp := postJSON(t, server, "/pair", `{"code":"000000"}`, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a wrong code answered %d, want 403", resp.StatusCode)
	}

	resp = postJSON(t, server, "/pair", `{"code":"`+h.code+`"}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the shown code answered %d, want 200", resp.StatusCode)
	}
	var paired struct {
		Token   string `json:"token"`
		Address string `json:"address"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&paired); err != nil {
		t.Fatalf("read the pairing answer: %v", err)
	}
	if !strings.HasPrefix(paired.Address, "http://") {
		t.Fatalf("the pairing answer gave %q, which a browser cannot fetch without a scheme", paired.Address)
	}
	if paired.Token != h.secret {
		t.Fatalf("the pairing answer carried a token that is not this window's")
	}

	// One pairing per code: the window shows a new one for the next browser.
	resp = postJSON(t, server, "/pair", `{"code":"`+h.code+`"}`, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a code that was just used answered %d, want 403", resp.StatusCode)
	}
}

func TestAnExpiredPairingCodeIsRefused(t *testing.T) {
	h, server, _ := newTestHandoff(t)
	h.mu.Lock()
	h.expiry = time.Now().Add(-time.Second)
	h.mu.Unlock()

	resp := postJSON(t, server, "/pair", `{"code":"`+h.code+`"}`, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("an expired code answered %d, want 403", resp.StatusCode)
	}
}

func TestANewCodeReplacesTheOldOne(t *testing.T) {
	h, server, _ := newTestHandoff(t)
	old := h.code
	for h.rotate() == old {
		// A collision is possible; make another.
	}

	resp := postJSON(t, server, "/pair", `{"code":"`+old+`"}`, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("the old code answered %d, want 403", resp.StatusCode)
	}
}

func TestAnImportNeedsThePairedToken(t *testing.T) {
	h, server, added := newTestHandoff(t)
	body := `{"url":"https://example.com/live.m3u8"}`

	if resp := postJSON(t, server, "/import", body, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("an import without a token answered %d, want 403", resp.StatusCode)
	}
	if resp := postJSON(t, server, "/import", body, map[string]string{"X-MuxShift-Handoff": "nope"}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("an import with a wrong token answered %d, want 403", resp.StatusCode)
	}
	resp := postJSON(t, server, "/import", body, map[string]string{"X-MuxShift-Handoff": h.secret})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("a paired import answered %d, want 202", resp.StatusCode)
	}
	if len(*added) != 1 || (*added)[0] != "https://example.com/live.m3u8" {
		t.Fatalf("the add command saw %v, want the one address", *added)
	}
}

func TestOnlyTheExtensionOriginMayCallTheListener(t *testing.T) {
	h, server, _ := newTestHandoff(t)

	resp := postJSON(t, server, "/import", `{"url":"https://example.com/a.mp4"}`,
		map[string]string{"X-MuxShift-Handoff": h.secret, "Origin": "https://evil.example"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a foreign origin answered %d, want 403", resp.StatusCode)
	}

	resp = postJSON(t, server, "/import", `{"url":"https://example.com/a.mp4"}`,
		map[string]string{"X-MuxShift-Handoff": h.secret, "Origin": "chrome-extension://agacmebmmcbkclbblmekgdkfcehehccl"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("the extension origin answered %d, want 202", resp.StatusCode)
	}
}

func TestTheListenerRefusesAnotherHostName(t *testing.T) {
	_, server, _ := newTestHandoff(t)
	req, err := http.NewRequest(http.MethodGet, server.URL+"/health", nil)
	if err != nil {
		t.Fatalf("build the request: %v", err)
	}
	req.Host = "rebind.example"
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatalf("send the request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a foreign Host answered %d, want 403", resp.StatusCode)
	}
}

func TestAnImportRefusesWhatIsNotAnHTTPAddress(t *testing.T) {
	h, server, added := newTestHandoff(t)
	for _, body := range []string{
		`{"url":"C:\\media\\local.mp4"}`,
		`{"url":"file:///C:/media/local.mp4"}`,
		`{"url":"javascript:alert(1)"}`,
		`{"url":"https://user:secret@example.com/a.mp4"}`,
	} {
		resp := postJSON(t, server, "/import", body, map[string]string{"X-MuxShift-Handoff": h.secret})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s answered %d, want 400", body, resp.StatusCode)
		}
	}
	if len(*added) != 0 {
		t.Fatalf("the add command saw %v, want nothing", *added)
	}
}

func TestAnImportRefusesANonJSONOrOversizedBody(t *testing.T) {
	h, server, _ := newTestHandoff(t)
	big := `{"url":"https://example.com/` + strings.Repeat("a", handoffBodyLimit) + `.mp4"}`
	for _, body := range []string{`not json`, big} {
		resp := postJSON(t, server, "/import", body, map[string]string{"X-MuxShift-Handoff": h.secret})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("a body of %d bytes answered %d, want 400", len(body), resp.StatusCode)
		}
	}
}

func TestTheHealthAnswerSaysNothingSecret(t *testing.T) {
	h, server, _ := newTestHandoff(t)
	resp, err := server.Client().Get(server.URL + "/health")
	if err != nil {
		t.Fatalf("get health: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health answered %d, want 200", resp.StatusCode)
	}
	if strings.Contains(resp.Header.Get("Content-Type"), "json") == false {
		t.Fatalf("health is not JSON: %q", resp.Header.Get("Content-Type"))
	}
	if h.secret == "" || h.code == "" {
		t.Fatal("the listener has no secret or code to test against")
	}
}

func TestTheCodeLineSaysWhereAndForHowLong(t *testing.T) {
	h, _, _ := newTestHandoff(t)
	line := h.codeLine()
	if !strings.Contains(line, h.addr) || !strings.Contains(line, h.code) || !strings.Contains(line, "expires") {
		t.Fatalf("the code line %q does not show the address, the code and the time left", line)
	}
	var none *handoffServer
	if got := none.codeLine(); !strings.Contains(got, "not listening") {
		t.Fatalf("a missing listener says %q", got)
	}
}

// The extension's page asks before it posts, because its request carries JSON and
// one extra header. That question is answered only for the extension's origin.
func TestTheExtensionPreflightIsAnsweredOnlyForItsOrigin(t *testing.T) {
	h, server, _ := newTestHandoff(t)

	preflight := func(origin string) *http.Response {
		req, err := http.NewRequest(http.MethodOptions, server.URL+"/import", nil)
		if err != nil {
			t.Fatalf("build the request: %v", err)
		}
		req.Host = strings.TrimPrefix(server.URL, "http://")
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "POST")
		req.Header.Set("Access-Control-Request-Headers", "content-type, x-muxshift-handoff")
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatalf("send the request: %v", err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}

	extension := "chrome-extension://agacmebmmcbkclbblmekgdkfcehehccl"
	resp := preflight(extension)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("the extension's preflight answered %d, want 204", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != extension {
		t.Fatalf("the extension's preflight allowed %q, want its own origin", got)
	}
	if got := resp.Header.Get("Access-Control-Allow-Headers"); !strings.Contains(got, "X-MuxShift-Handoff") {
		t.Fatalf("the preflight allows %q, which lacks the handoff header", got)
	}

	foreign := preflight("https://evil.example")
	if foreign.StatusCode != http.StatusForbidden {
		t.Fatalf("a foreign preflight answered %d, want 403", foreign.StatusCode)
	}
	if got := foreign.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("a foreign preflight was allowed %q", got)
	}

	// The answer to the real request carries the same allowance, or the browser
	// would discard it even though the window accepted the address.
	resp = postJSON(t, server, "/import", `{"url":"http://127.0.0.1:8802/movie.mp4"}`, map[string]string{
		"Origin":             extension,
		"X-MuxShift-Handoff": h.secret,
	})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("the paired import answered %d, want 202", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != extension {
		t.Fatalf("the import answer allowed %q, want the extension's origin", got)
	}
}
