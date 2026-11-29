package web

import (
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/rohanthewiz/logger"
	"github.com/rohanthewiz/pbstudy/cfg"
	"github.com/rohanthewiz/rweb"
)

// This file shuts out DNS rebinding.
//
// # The problem
//
// The origin check (origin.go) trusts the browser to say where a request came
// from, and the browser decides that by comparing origins, which are names. A
// page at http://evil.example:8000 can have its DNS answer flipped, after load,
// to 127.0.0.1. From then on the page's own fetches reach this server, yet the
// browser counts them as same-origin, so Sec-Fetch-Site says "same-origin" and
// Origin matches Host. Unlike an ordinary cross-site request, the page can
// also read the responses, which means every note.
//
//	evil.example ──DNS──▶ 1.2.3.4   page loads from the attacker
//	evil.example ──DNS──▶ 127.0.0.1 page's fetch() now lands here, with
//	                                Host: evil.example:8000
//
// # The check
//
// The one thing the attacker cannot change is the name in the Host header: it
// has to be a name they control, or the trick does not work. So the server
// answers only to names it knows are its own:
//
//	Host empty           ──▶ allow (not a browser; HTTP/1.0, raw sockets)
//	Host an IP literal   ──▶ allow (no name, so nothing to rebind)
//	Host on the list     ──▶ allow: localhost, this machine's host name
//	                         (bare and .local), and PBSTUDY_HOSTS
//	else                 ──▶ 421 Misdirected Request
//
// Allowing every IP literal, not just the bound one, keeps a phone that typed
// http://192.168.1.5:8000 working without this code having to enumerate the
// machine's interfaces, and costs nothing: rebinding needs a name.
//
// The port is ignored. Rebinding is about the name, and comparing ports would
// only break a reverse proxy or port forward for no gain.
//
// Unlike the origin guard this applies to every method, GET included. The
// harm here is reading, and reading is what GET does.

// hostAllowlist is the set of names, lowercased and without a trailing dot,
// that the server answers to besides IP literals. Built once at startup.
type hostAllowlist map[string]struct{}

// newHostAllowlist builds the list from the built-in names, the machine's
// host name, and the configured extras.
//
// os.Hostname is asked once here, not per request. A failure leaves it out
// rather than failing startup: the app still works by localhost or by IP, and
// the name can be added through PBSTUDY_HOSTS.
func newHostAllowlist(extra []string) hostAllowlist {
	allow := hostAllowlist{"localhost": {}}
	add := func(h string) {
		h = normalizeHostName(h)
		if h != "" {
			allow[h] = struct{}{}
		}
	}

	if name, err := os.Hostname(); err == nil {
		name = normalizeHostName(name)
		add(name)
		// macOS reports "Ro-MacBook.local" on some setups and "Ro-MacBook" on
		// others, while a phone reaches it by mDNS as "ro-macbook.local".
		// Accept both spellings whichever one the OS gave.
		if base, ok := strings.CutSuffix(name, ".local"); ok {
			add(base)
		} else {
			add(name + ".local")
		}
	}

	for _, h := range extra {
		add(h)
	}
	return allow
}

// normalizeHostName lowercases a name and drops a trailing dot. "LOCALHOST."
// and "localhost" are the same name to a resolver, so they are the same name
// here; otherwise the dot would be a way around the list (or, more likely, a
// way for a legitimate request to be refused).
func normalizeHostName(h string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
}

// allows reports whether a Host header value names this server.
//
// Pure, over a plain string, so the rule can be tested as a table.
func (a hostAllowlist) allows(hostHeader string) bool {
	hostHeader = strings.TrimSpace(hostHeader)
	if hostHeader == "" {
		return true
	}

	// Strip the port. SplitHostPort fails when there is none ("localhost",
	// "[::1]"), in which case the whole value is the host; brackets around an
	// IPv6 literal are removed either way.
	host := hostHeader
	if h, _, err := net.SplitHostPort(hostHeader); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")

	if net.ParseIP(host) != nil {
		return true
	}
	_, ok := a[normalizeHostName(host)]
	return ok
}

// guardHost refuses a request addressed to a name this server does not know.
//
// The refusal is plain text, not the app's error page: the layout is not
// worth rendering for a request that is probably a script on a hostile page,
// and a bare body guarantees nothing from the app leaks into it.
func (s *Server) guardHost(ctx rweb.Context) error {
	req := ctx.Request()
	// Read the header itself; Request.Host() is derived from the request line
	// and does not reflect what the browser asked for (see origin.go).
	host := req.Header("Host")

	if !s.hosts.allows(host) {
		logger.Warn("refused a request for an unknown host name",
			"host", host, "method", req.Method(), "path", req.Path())
		ctx.SetStatus(http.StatusMisdirectedRequest)
		return ctx.WriteText("pbstudy does not answer to the name \"" + host + "\".\n" +
			"Open it at http://localhost or by IP address, or add the name to " +
			cfg.EnvHosts + ".\n")
	}
	return ctx.Next()
}
