package win

import (
	"net/http"
	"net/url"
	"testing"
)

func TestPickProxyServers(t *testing.T) {
	cases := []struct {
		name  string
		value string
		http  string
		https string
	}{
		{"one address for everything", "127.0.0.1:9091", "127.0.0.1:9091", "127.0.0.1:9091"},
		{"padded address", "  127.0.0.1:9091  ", "127.0.0.1:9091", "127.0.0.1:9091"},
		{"protocol entries stay separate", "http=10.0.0.1:3128;https=10.0.0.2:3129", "10.0.0.1:3128", "10.0.0.2:3129"},
		{"https fills a missing http entry", "https=10.0.0.2:3129", "10.0.0.2:3129", "10.0.0.2:3129"},
		{"http fills a missing https entry", "http=10.0.0.1:3128;socks=10.0.0.3:1080", "10.0.0.1:3128", "10.0.0.1:3128"},
		{"nothing set", "", "", ""},
		{"spaces only", "   ", "", ""},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			gotHTTP, gotHTTPS := pickProxyServers(test.value)
			if gotHTTP != test.http || gotHTTPS != test.https {
				t.Fatalf("pickProxyServers(%q) = %q, %q, want %q, %q", test.value, gotHTTP, gotHTTPS, test.http, test.https)
			}
		})
	}
}

func TestRedactProxy(t *testing.T) {
	if got := redactProxy("user:secret@127.0.0.1:3128"); got != "127.0.0.1:3128" {
		t.Fatalf("redactProxy kept credentials: %q", got)
	}
	if got := redactProxy("127.0.0.1:9091"); got != "127.0.0.1:9091" {
		t.Fatalf("redactProxy changed an address without credentials: %q", got)
	}
}

func TestApplyProxyKeepsAnExistingSetting(t *testing.T) {
	// A proxy named in the environment is the more specific instruction, and
	// the one a person can set without touching Windows.
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")
	t.Setenv("HTTP_PROXY", "http://env.example:3128")
	if got := applyProxy(func() (string, string, string, bool) {
		return "win.example:3128", "win.example:3128", "", true
	}); got != "" {
		t.Fatalf("ApplyProxy overrode the environment with %q", got)
	}
}

func TestWinProxySupportsLowercaseEnvAndProxyOverride(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("http_proxy", "http://env.example:3128")
	t.Setenv("https_proxy", "")
	if got := applyProxy(func() (string, string, string, bool) {
		return "win.example:3128", "win.example:3128", "", true
	}); got != "" {
		t.Fatalf("ApplyProxy overrode lowercase HTTP_PROXY with %q", got)
	}

	rules := proxyOverrideRules("localhost; 127.*;192.168.*;10.*;172.16.*;*.local <local>")
	cases := []struct {
		host string
		want bool
	}{
		{"example.com", false},
		{"localhost", true},
		{"127.0.0.1", true},
		{"192.168.1.20", true},
		{"10.10.0.1", true},
		{"172.16.4.2", true},
		{"camera.local", true},
		{"intranet", true},
		{"2001:db8::1", false},
		{"example?.com", false},
	}
	for _, test := range cases {
		if got := proxyOverrideMatches(rules, test.host); got != test.want {
			t.Errorf("proxyOverrideMatches(%q) = %v, want %v", test.host, got, test.want)
		}
	}

	domainRules := proxyOverrideRules("example.com;*.example.net")
	for _, test := range []struct {
		host string
		want bool
	}{
		{"example.com", true},
		{"api.example.com", false},
		{"example.net", false},
		{"api.example.net", true},
	} {
		if got := proxyOverrideMatches(domainRules, test.host); got != test.want {
			t.Errorf("proxyOverrideMatches(%q) = %v, want %v", test.host, got, test.want)
		}
	}
}

func TestWinProxyReadsEachLowercaseEnvironmentKey(t *testing.T) {
	for _, test := range []struct {
		name     string
		primary  string
		fallback string
	}{
		{name: "http", primary: "HTTP_PROXY", fallback: "http_proxy"},
		{name: "https", primary: "HTTPS_PROXY", fallback: "https_proxy"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("HTTP_PROXY", "")
			t.Setenv("http_proxy", "")
			t.Setenv("HTTPS_PROXY", "")
			t.Setenv("https_proxy", "")
			const value = "http://env.example:3128"
			t.Setenv(test.fallback, value)
			if got := environmentValue(test.primary, test.fallback); got != value {
				t.Fatalf("environmentValue(%s, %s) = %q, want %q", test.primary, test.fallback, got, value)
			}
			if got := ApplyProxy(); got != "" {
				t.Fatalf("ApplyProxy overrode lowercase %s with %q", test.fallback, got)
			}
		})
	}
}

func TestWinProxyHonorsLowercaseNoProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("https_proxy", "http://env.example:3128")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "direct.example")

	transport := &http.Transport{}
	installWindowsProxyOverride(transport, "other.example")
	proxyFor := func(raw string) string {
		request, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		proxy, err := transport.Proxy(request)
		if err != nil {
			t.Fatal(err)
		}
		if proxy == nil {
			return ""
		}
		return proxy.String()
	}

	if got := proxyFor("https://direct.example/live.m3u8"); got != "" {
		t.Fatalf("lowercase no_proxy was ignored: %q", got)
	}
	if got := proxyFor("https://media.example/live.m3u8"); got != "http://env.example:3128" {
		t.Fatalf("lowercase https_proxy was ignored: %q", got)
	}
	if got := proxyFor("https://other.example/live.m3u8"); got != "" {
		t.Fatalf("ProxyOverride rule was ignored next to no_proxy: %q", got)
	}
}

func TestWindowsProxyOverrideUsesDefaultTransport(t *testing.T) {
	target, err := url.Parse("http://proxy.example:3128")
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{
		Proxy: func(*http.Request) (*url.URL, error) {
			return target, nil
		},
	}
	installWindowsProxyOverride(transport, "localhost;*.local;<local>")

	cases := []struct {
		raw  string
		want string
	}{
		{"http://example.com/stream.m3u8", "http://proxy.example:3128"},
		{"http://camera.local/stream.m3u8", ""},
		{"http://intranet/stream.m3u8", ""},
	}
	for _, test := range cases {
		req, err := http.NewRequest(http.MethodGet, test.raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := transport.Proxy(req)
		if err != nil {
			t.Fatal(err)
		}
		gotURL := ""
		if got != nil {
			gotURL = got.String()
		}
		if gotURL != test.want {
			t.Errorf("Proxy(%s) = %q, want %q", test.raw, gotURL, test.want)
		}
	}
}
