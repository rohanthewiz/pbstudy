package web

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/rohanthewiz/pbstudy/study"
	"github.com/rohanthewiz/pbstudy/web/ui"
)

// TestDraftDownloadEndToEnd drives GET /sermons/:id/draft.md through a real
// server. The route sits beside POST /sermons/:id/draft and GET
// /sermons/:id/draft/stream, so this is also the check that the router tells
// "draft.md" apart from "draft" rather than handing one to the other.
func TestDraftDownloadEndToEnd(t *testing.T) {
	h := newDraftHarness(t, 0, func(w http.ResponseWriter) {})

	get := func(path string) (*http.Response, string) {
		t.Helper()
		resp, err := http.Get(h.baseURL + path)
		if err != nil {
			t.Fatalf("GET %s error: %v", path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp, string(raw)
	}

	// No draft yet: a 404 that says so, not an empty file.
	resp, body := get(ui.DraftMDURL(h.sermonID))
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(body, "no draft yet") {
		t.Errorf("no draft: status %d; want 404 explaining there is no draft", resp.StatusCode)
	}
	if strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Error("a sermon with no draft was offered as a download")
	}

	// A sermon that does not exist is the same 404 every other sermon route gives.
	if resp, _ := get(ui.DraftMDURL("no-such-sermon")); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown sermon: status %d, want 404", resp.StatusCode)
	}

	// Trailing whitespace and a CRLF are kept to prove the body is the stored
	// text byte for byte, not something re-rendered or trimmed on the way out.
	draft := "## God loved first\n\n> We love him, because he first loved us.\r\n\nA paragraph.  \n"
	if err := study.SetDraft(h.store.Study, h.sermonID, draft, study.StatusDrafted); err != nil {
		t.Fatalf("SetDraft() error: %v", err)
	}

	resp, body = get(ui.DraftMDURL(h.sermonID))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("with a draft: status %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/markdown") {
		t.Errorf("Content-Type = %q, want text/markdown", got)
	}
	// "-draft" keeps it from colliding with the outline export's "<slug>.md".
	wantCD := `attachment; filename="the-love-of-god-draft.md"`
	if got := resp.Header.Get("Content-Disposition"); got != wantCD {
		t.Errorf("Content-Disposition = %q, want %q", got, wantCD)
	}
	if body != draft {
		t.Errorf("body = %q, want the stored draft %q", body, draft)
	}

	// The outline export is untouched by the shared helper: still the outline,
	// still under the plain slug.
	resp, body = get(ui.SermonURL(h.sermonID) + "/export.md")
	if got := resp.Header.Get("Content-Disposition"); got != `attachment; filename="the-love-of-god.md"` {
		t.Errorf("outline export Content-Disposition = %q", got)
	}
	if !strings.Contains(body, "God loved first") || strings.Contains(body, "A paragraph.") {
		t.Errorf("outline export is not the outline:\n%s", body)
	}

	// And the builder page links to it.
	_, body = get(ui.SermonURL(h.sermonID))
	mustContain(t, "builder", body, `href="`+ui.DraftMDURL(h.sermonID)+`"`)
}
