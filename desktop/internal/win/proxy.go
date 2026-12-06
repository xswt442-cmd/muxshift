package win

// Go's HTTP client reads proxy addresses from the environment but does not read
// the Windows Internet Settings that a browser follows. ApplyProxy copies the
// Windows settings before the first request, so the streams a person can watch
// in their browser are the ones this window can open. The registry read lives
// in proxy_windows.go; on other platforms windowsProxy reports no settings.

import (
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"unicode"
)

// ApplyProxy copies the Windows proxy into the environment and returns the
// address it used, with any credentials removed, or "" when nothing was set.
// An environment that already names a proxy is left alone: it is the more
// specific instruction.
func ApplyProxy() string {
	return applyProxy(windowsProxy)
}

func applyProxy(readWindowsProxy func() (string, string, string, bool)) string {
	if proxyFromEnvironment() != "" {
		return ""
	}
	httpProxy, httpsProxy, override, ok := readWindowsProxy()
	if !ok {
		return ""
	}
	if httpProxy != "" {
		if err := os.Setenv("HTTP_PROXY", proxyURL(httpProxy)); err != nil {
			log.Printf("proxy: set HTTP_PROXY: %v", err)
			return ""
		}
	}
	if httpsProxy != "" {
		if err := os.Setenv("HTTPS_PROXY", proxyURL(httpsProxy)); err != nil {
			log.Printf("proxy: set HTTPS_PROXY: %v", err)
			return ""
		}
	}
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		log.Printf("proxy: the default HTTP transport is not an *http.Transport")
		return redactProxy(httpProxy)
	}
	installWindowsProxyOverride(transport, override)
	return redactProxy(httpProxy)
}

func proxyFromEnvironment() string {
	for _, pair := range [][2]string{
		{"HTTP_PROXY", "http_proxy"},
		{"HTTPS_PROXY", "https_proxy"},
	} {
		if value := environmentValue(pair[0], pair[1]); value != "" {
			return value
		}
	}
	return ""
}

func environmentValue(primary, fallback string) string {
	if value := os.Getenv(primary); value != "" {
		return value
	}
	return os.Getenv(fallback)
}

// proxyURL adds the missing scheme to a Windows proxy address; an address that
// already names one is kept as written.
func proxyURL(server string) string {
	if strings.Contains(server, "://") {
		return server
	}
	return "http://" + server
}

// pickProxyServers reads both protocol entries. Windows permits a different
// proxy for HTTP and HTTPS, so collapsing them to one address would send one
// protocol through the other protocol's proxy.
func pickProxyServers(value string) (string, string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", ""
	}
	if !strings.Contains(value, "=") {
		return value, value
	}
	httpProxy, httpsProxy := "", ""
	for _, entry := range strings.Split(value, ";") {
		name, address, found := strings.Cut(entry, "=")
		if !found {
			continue
		}
		address = strings.TrimSpace(address)
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "http":
			if httpProxy == "" {
				httpProxy = address
			}
		case "https":
			if httpsProxy == "" {
				httpsProxy = address
			}
		}
	}
	if httpProxy == "" {
		httpProxy = httpsProxy
	}
	if httpsProxy == "" {
		httpsProxy = httpProxy
	}
	return httpProxy, httpsProxy
}

// installWindowsProxyOverride applies WinINet's ProxyOverride rules to the
// default transport. NO_PROXY cannot represent an exact hostname without also
// excluding its subdomains, so the rules stay on the transport's proxy function.
func installWindowsProxyOverride(transport *http.Transport, value string) {
	rules := proxyOverrideRules(value)
	if len(rules) == 0 {
		return
	}
	proxy := transport.Proxy
	if proxy == nil {
		proxy = http.ProxyFromEnvironment
	}
	transport.Proxy = func(req *http.Request) (*url.URL, error) {
		if proxyOverrideMatches(rules, req.URL.Hostname()) {
			return nil, nil
		}
		return proxy(req)
	}
}

func proxyOverrideRules(value string) []string {
	var rules []string
	for _, entry := range strings.FieldsFunc(value, func(r rune) bool {
		return r == ';' || unicode.IsSpace(r)
	}) {
		rules = append(rules, strings.ToLower(entry))
	}
	return rules
}

func proxyOverrideMatches(rules []string, host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	for _, rule := range rules {
		if rule == "<local>" {
			if net.ParseIP(host) == nil && !strings.Contains(host, ".") {
				return true
			}
			continue
		}
		if proxyWildcardMatch(rule, host) {
			return true
		}
	}
	return false
}

func proxyWildcardMatch(pattern, value string) bool {
	patternIndex, valueIndex := 0, 0
	starIndex, starValueIndex := -1, 0
	for valueIndex < len(value) {
		if patternIndex < len(pattern) && pattern[patternIndex] == value[valueIndex] {
			patternIndex++
			valueIndex++
			continue
		}
		if patternIndex < len(pattern) && pattern[patternIndex] == '*' {
			starIndex = patternIndex
			patternIndex++
			starValueIndex = valueIndex
			continue
		}
		if starIndex >= 0 {
			patternIndex = starIndex + 1
			starValueIndex++
			valueIndex = starValueIndex
			continue
		}
		return false
	}
	for patternIndex < len(pattern) && pattern[patternIndex] == '*' {
		patternIndex++
	}
	return patternIndex == len(pattern)
}

// redactProxy drops the credentials of a proxy address so a log line cannot
// carry them.
func redactProxy(server string) string {
	if at := strings.LastIndex(server, "@"); at >= 0 {
		return server[at+1:]
	}
	return server
}
