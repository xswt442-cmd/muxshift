package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestNativeMessagingFrameRoundTrip(t *testing.T) {
	payload, err := json.Marshal(request{Type: "ping"})
	if err != nil {
		t.Fatal(err)
	}
	frame := make([]byte, 4+len(payload))
	binary.LittleEndian.PutUint32(frame[:4], uint32(len(payload)))
	copy(frame[4:], payload)

	var got request
	if err := readMessage(bytes.NewReader(frame), &got); err != nil {
		t.Fatalf("readMessage: %v", err)
	}
	if got.Type != "ping" || got.URL != "" {
		t.Fatalf("decoded request = %+v", got)
	}

	var encoded bytes.Buffer
	writtenRequest := request{Type: "import", URL: "https://example.test/live.m3u8"}
	writeMessage(&encoded, writtenRequest)
	writtenPayload, err := json.Marshal(writtenRequest)
	if err != nil {
		t.Fatal(err)
	}
	wantFrame := make([]byte, 4+len(writtenPayload))
	binary.LittleEndian.PutUint32(wantFrame[:4], uint32(len(writtenPayload)))
	copy(wantFrame[4:], writtenPayload)
	if !bytes.Equal(encoded.Bytes(), wantFrame) {
		t.Fatalf("writeMessage frame = %x, want %x", encoded.Bytes(), wantFrame)
	}
	var written request
	if err := readMessage(&encoded, &written); err != nil {
		t.Fatalf("readMessage(writeMessage output): %v", err)
	}
	if written.Type != "import" || written.URL != "https://example.test/live.m3u8" {
		t.Fatalf("round-tripped request = %+v", written)
	}
}

func TestNativeMessagingRejectsInvalidLengthsAndTruncatedPayload(t *testing.T) {
	oversize := make([]byte, 4)
	binary.LittleEndian.PutUint32(oversize, maxMessage+1)
	var target request
	if err := readMessage(bytes.NewReader(oversize), &target); err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Fatalf("oversize frame error = %v", err)
	}

	for _, test := range []struct {
		name string
		data []byte
	}{
		{name: "truncated header", data: []byte{1, 0}},
		{name: "truncated payload", data: []byte{5, 0, 0, 0, '{'}},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := readMessage(bytes.NewReader(test.data), &target)
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("readMessage error = %v, want io.ErrUnexpectedEOF", err)
			}
		})
	}
}

func writeBridgeFixture(t *testing.T, address, token string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bridge.json")
	raw, err := json.Marshal(bridgeFile{URL: address, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write bridge fixture: %v", err)
	}
	t.Setenv("MUXSHIFT_BRIDGE_FILE", path)
	return path
}

func TestLoadBridgeAcceptsLoopbackHTTP(t *testing.T) {
	for _, address := range []string{
		"http://127.0.0.1:8812",
		"http://[::1]:8812",
	} {
		t.Run(address, func(t *testing.T) {
			path := writeBridgeFixture(t, address, "fixture-token")
			got, err := loadBridge()
			if err != nil {
				t.Fatalf("loadBridge(%s): %v", path, err)
			}
			if got.URL != address || got.Token != "fixture-token" {
				t.Fatalf("bridge = %+v", got)
			}
		})
	}
}

func TestLoadBridgeRejectsUnsafeAddressesAndMalformedJSON(t *testing.T) {
	for _, test := range []struct {
		name    string
		address string
	}{
		{name: "remote host", address: "http://example.test:8812"},
		{name: "literal localhost", address: "http://localhost:8812"},
		{name: "https", address: "https://127.0.0.1:8812"},
		{name: "credentials", address: "http://user:secret@127.0.0.1:8812"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := writeBridgeFixture(t, test.address, "fixture-token")
			if _, err := loadBridge(); err == nil {
				t.Fatalf("loadBridge accepted %s", path)
			}
		})
	}

	path := filepath.Join(t.TempDir(), "bridge.json")
	if err := os.WriteFile(path, []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUXSHIFT_BRIDGE_FILE", path)
	if _, err := loadBridge(); err == nil || !strings.Contains(err.Error(), "not readable JSON") {
		t.Fatalf("malformed bridge error = %v", err)
	}
}

func TestImportSourceForwardsBridgeRequest(t *testing.T) {
	var mu sync.Mutex
	var gotMethod, gotPath, gotBridge, gotType string
	var gotBody map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotBridge = r.Header.Get("X-MuxShift-Bridge")
		gotType = r.Header.Get("Content-Type")
		gotBody = body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"source-1","uri":"https://example.test/live.m3u8"}`)
	}))
	defer server.Close()

	writeBridgeFixture(t, server.URL, "fixture-token")
	got := importSource("https://example.test/live.m3u8")
	if !got.OK || got.Reason != "" || got.Source == nil {
		t.Fatalf("importSource response = %+v", got)
	}
	if got.Source.ID != "source-1" || got.Source.URI != "https://example.test/live.m3u8" {
		t.Fatalf("source = %+v", *got.Source)
	}

	mu.Lock()
	defer mu.Unlock()
	if gotMethod != http.MethodPost || gotPath != "/api/import" {
		t.Fatalf("bridge request = %s %s", gotMethod, gotPath)
	}
	if gotBridge != "fixture-token" {
		t.Fatalf("bridge header = %q", gotBridge)
	}
	if gotType != "application/json" {
		t.Fatalf("content type = %q", gotType)
	}
	if gotBody["url"] != "https://example.test/live.m3u8" {
		t.Fatalf("bridge request body = %v", gotBody)
	}
}

func TestImportSourceRefusesRedirects(t *testing.T) {
	var targetCalls atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetCalls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/accepted", http.StatusFound)
	}))
	defer redirect.Close()

	writeBridgeFixture(t, redirect.URL, "fixture-token")
	got := importSource("https://example.test/live.m3u8")
	if got.OK {
		t.Fatal("importSource accepted a redirect")
	}
	if !strings.Contains(got.Reason, "302 Found") {
		t.Fatalf("redirect refusal = %q", got.Reason)
	}
	if calls := targetCalls.Load(); calls != 0 {
		t.Fatalf("redirect target received %d request(s)", calls)
	}
}

func TestImportSourceDoesNotLeakBridgeToken(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	const token = "fixture-bridge-token-must-not-leak"
	writeBridgeFixture(t, "http://"+address, token)

	got := importSource("https://example.test/live.m3u8")
	if got.OK {
		t.Fatal("importSource succeeded without a service")
	}
	if strings.Contains(got.Reason, token) {
		t.Fatalf("error exposed the bridge token: %q", got.Reason)
	}
	if !strings.Contains(got.Reason, "the local service is not answering") {
		t.Fatalf("connection error = %q", got.Reason)
	}
}
