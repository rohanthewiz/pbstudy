package web

import (
	"database/sql"
	"net/http"
	"strings"

	"github.com/rohanthewiz/logger"
	"github.com/rohanthewiz/rweb"

	"github.com/rohanthewiz/pbstudy/study"
)

// listLimit reads ?all=1 off an index page's request and returns the limit
// to list with: the page's default cap, or study.NoLimit when the user asked
// for everything.
//
// The cap is there so an index renders quickly by default, not to hide rows.
// When it bites, the page says so and links here with ?all=1, which is a
// plain GET so the uncapped list can be bookmarked, and is the only way to
// reach the older sermons, which search does not cover.
func listLimit(ctx rweb.Context, capped int) int {
	if ctx.Request().QueryParam("all") == "1" {
		return study.NoLimit
	}
	return capped
}

// listTotal returns how many live rows an index page is a window onto, so
// the page can say "showing the newest 500 of 612".
//
// The count is taken only when the list came back full. A shorter list is
// already everything, so the common page pays for one query, not two. A
// list that is exactly at the cap might be complete or might not, and only
// the count can tell those apart; guessing "there may be more" is what the
// search page has to do, but here the count is cheap enough to ask.
//
// A failed count is logged and treated as "nothing hidden": the list itself
// loaded, and the notice is a courtesy, not a reason to fail the page.
//
//	shown < limit     -> shown (complete, no query)
//	limit == NoLimit  -> shown (asked for everything, got everything)
//	shown == limit    -> count(db), which may equal shown or exceed it
func (s *Server) listTotal(shown, limit int, count func(*sql.DB) (int, error), what string) int {
	if limit < 0 || shown < limit {
		return shown
	}
	n, err := count(s.store.Study)
	if err != nil {
		logger.LogErr(err, "cannot count "+what+" for the list notice")
		return shown
	}
	// A row written between the list and the count can make n differ from
	// shown by a few; only "more than shown" matters, and the view tests
	// exactly that.
	return n
}

// studyUnavailable is the common failure page for a study-database read.
//
// Its own helper rather than a repeated renderError call because it is the one
// error the user can actually act on — the study database is the irreplaceable
// half of the storage, so the message points at a backup rather than
// suggesting a retry. It names the command rather than describing a file
// swap: `pbstudy restore` checks the snapshot first and keeps the damaged file,
// which a hand-made copy does neither of. Running it without a name lists the
// snapshots, because the settings page that also lists them may be the next
// thing that fails to render.
func (s *Server) studyUnavailable(ctx rweb.Context, err error) error {
	return s.renderError(ctx, http.StatusInternalServerError,
		"Cannot read your study database",
		"The notes database could not be queried. If this persists, stop pbstudy and run "+
			"`pbstudy restore` to list the snapshots, then `pbstudy restore <name>` to put "+
			"the most recent one back. The current file is kept beside it.", err)
}

// safeReturn validates a caller-supplied redirect target and falls back when
// it is not a plain local path.
//
// The "return" field on every form is attacker-controllable in principle —
// this is a local app, but a link someone is sent still arrives as a request —
// and handing it to Redirect unchecked is an open redirect. Three rules, each
// closing a specific hole:
//
//	""                        -> fallback (nothing was asked for)
//	"//evil.example/x"        -> fallback (protocol-relative URL: a browser
//	                             reads this as a host, not a path)
//	"https://evil.example/x"  -> fallback (absolute URL, caught by the same
//	                             "must start with a single slash" rule)
//
// Anything that survives is a path on this server, which is the only thing a
// form on this server has business asking for.
func safeReturn(raw, fallback string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return fallback
	}
	// A backslash is treated as a path separator by some browsers, so
	// "/\evil.example" would resolve off-site. Reject rather than rewrite.
	if strings.ContainsAny(raw, "\\\r\n") {
		return fallback
	}
	return raw
}
