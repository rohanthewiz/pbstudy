package web

import (
	"net/http"
	"testing"
)

// TestHostAllowlist is the rule as a table. The list is built by hand rather
// than by newHostAllowlist, so the result does not depend on the machine's
// host name.
func TestHostAllowlist(t *testing.T) {
	allow := hostAllowlist{"localhost": {}, "ro-mac": {}, "ro-mac.local": {}, "mac.lan": {}}

	cases := []struct {
		host string
		want bool
	}{
		{"localhost:8000", true},
		{"localhost", true},
		{"LocalHost:8000", true},
		{"localhost.:8000", true}, // trailing dot: same name to a resolver
		{"127.0.0.1:8000", true},
		{"[::1]:8000", true},
		{"[::1]", true},
		{"192.168.1.5:8000", true}, // a phone on the LAN, by IP
		{"ro-mac.local:8000", true},
		{"mac.lan:8000", true},
		{"", true}, // HTTP/1.0 or a raw socket; no browser sends this

		// DNS rebinding: an attacker's name, now resolving here.
		{"evil.example:8000", false},
		{"evil.example", false},
		// Names that merely contain an allowed one.
		{"localhost.evil.example:8000", false},
		{"evil-localhost:8000", false},
	}
	for _, c := range cases {
		if got := allow.allows(c.host); got != c.want {
			t.Errorf("allows(%q) = %v, want %v", c.host, got, c.want)
		}
	}
}

// TestNewHostAllowlist: localhost and the configured extras are always on the
// list, normalised the same way the Host header is.
func TestNewHostAllowlist(t *testing.T) {
	allow := newHostAllowlist([]string{"Mac.LAN.", ""})
	for _, h := range []string{"localhost:8000", "mac.lan:8000"} {
		if !allow.allows(h) {
			t.Errorf("allows(%q) = false, want true", h)
		}
	}
}

// TestUnknownHostIsRefused drives the guard through a real server, for a GET
// (rebinding is about reading) and a POST, and checks that a request by IP or
// by localhost still gets through.
func TestUnknownHostIsRefused(t *testing.T) {
	h := newDraftHarness(t, 0, func(w http.ResponseWriter) {})
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	do := func(method, host string) int {
		t.Helper()
		req, err := http.NewRequest(method, h.baseURL+"/sermons", nil)
		if err != nil {
			t.Fatalf("cannot build request: %v", err)
		}
		if host != "" {
			req.Host = host // what goes on the wire as the Host header
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s /sermons error: %v", method, err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	for _, m := range []string{http.MethodGet, http.MethodPost} {
		if got := do(m, "evil.example:8000"); got != http.StatusMisdirectedRequest {
			t.Errorf("%s with a foreign Host: status %d, want 421", m, got)
		}
	}
	if got := do(http.MethodGet, ""); got != http.StatusOK { // 127.0.0.1:port
		t.Errorf("GET by IP: status %d, want 200", got)
	}
	if got := do(http.MethodGet, "localhost:8000"); got != http.StatusOK {
		t.Errorf("GET by localhost: status %d, want 200", got)
	}
}
