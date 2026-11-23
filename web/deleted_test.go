package web

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/rohanthewiz/pbstudy/bible"
	"github.com/rohanthewiz/pbstudy/study"
)

// TestRecentlyDeletedEndToEnd drives delete and restore through a real server:
// the routes exist, the page lists what was deleted, a restore lands back on
// the item, a second restore is harmless, and the pages that lose something to
// a delete point at where it went.
func TestRecentlyDeletedEndToEnd(t *testing.T) {
	h := newDraftHarness(t, 0, func(w http.ResponseWriter) {})

	noteID, err := study.CreateNote(h.store.Study, study.NoteDraft{
		Title:    "Demonstrated, not declared",
		BodyMD:   "God showed his love.",
		Refs:     []bible.Ref{{BookNum: 45, Chapter: 5, VerseStart: 8, VerseEnd: 8}},
		TagNames: []string{"Grace"},
	})
	if err != nil {
		t.Fatalf("CreateNote() error: %v", err)
	}
	if _, err := study.AppendSection(h.store.Study, h.sermonID,
		study.Section{Kind: study.KindNote, NoteID: noteID}); err != nil {
		t.Fatalf("AppendSection() error: %v", err)
	}

	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	do := func(method, path string) (status int, location, body string) {
		t.Helper()
		req, err := http.NewRequest(method, h.baseURL+path, nil)
		if err != nil {
			t.Fatalf("NewRequest(%s %s) error: %v", method, path, err)
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s error: %v", method, path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Location"), string(raw)
	}

	// --- delete both, through the app's own routes ------------------------
	if status, _, _ := do(http.MethodPost, "/notes/"+noteID+"/delete"); status != http.StatusSeeOther {
		t.Fatalf("note delete: status %d, want 303", status)
	}

	// The builder's row for the deleted note says where it went.
	_, _, body := do(http.MethodGet, "/sermons/"+h.sermonID)
	if !strings.Contains(body, "This note has been deleted.") || !strings.Contains(body, `href="/deleted"`) {
		t.Errorf("builder row for a deleted note does not point at Recently deleted")
	}

	if status, _, _ := do(http.MethodPost, "/sermons/"+h.sermonID+"/delete"); status != http.StatusSeeOther {
		t.Fatalf("sermon delete: status %d, want 303", status)
	}

	// Both empty lists still offer the way back.
	for _, list := range []string{"/notes", "/sermons"} {
		if _, _, body := do(http.MethodGet, list); !strings.Contains(body, `href="/deleted"`) {
			t.Errorf("%s has no link to Recently deleted", list)
		}
	}

	// --- the page lists them ----------------------------------------------
	status, _, body := do(http.MethodGet, "/deleted")
	if status != http.StatusOK {
		t.Fatalf("GET /deleted: status %d, want 200", status)
	}
	for _, want := range []string{
		"Demonstrated, not declared",
		"The love of God",
		`action="/notes/` + noteID + `/restore"`,
		`action="/sermons/` + h.sermonID + `/restore"`,
		"Romans 5:8", // the note's anchor, so the user can tell notes apart
		"Grace",      // and the tag it will come back with
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /deleted does not contain %q", want)
		}
	}

	// --- restore ----------------------------------------------------------
	status, location, _ := do(http.MethodPost, "/notes/"+noteID+"/restore")
	if status != http.StatusSeeOther || location != "/notes/"+noteID {
		t.Errorf("note restore: status %d, Location %q; want 303 to the note", status, location)
	}
	if status, _, _ := do(http.MethodGet, "/notes/"+noteID); status != http.StatusOK {
		t.Errorf("restored note page: status %d, want 200", status)
	}

	// A second click (or another tab) lands on the note, not on an error.
	status, location, _ = do(http.MethodPost, "/notes/"+noteID+"/restore")
	if status != http.StatusSeeOther || location != "/notes/"+noteID {
		t.Errorf("repeat restore: status %d, Location %q; want 303 to the note", status, location)
	}
	// An id with nothing behind it is a 404, not a 500.
	if status, _, _ := do(http.MethodPost, "/notes/no-such-note/restore"); status != http.StatusNotFound {
		t.Errorf("restore of an unknown note: status %d, want 404", status)
	}

	status, location, _ = do(http.MethodPost, "/sermons/"+h.sermonID+"/restore")
	if status != http.StatusSeeOther || location != "/sermons/"+h.sermonID {
		t.Errorf("sermon restore: status %d, Location %q; want 303 to the builder", status, location)
	}

	// The note section in the restored sermon resolves again.
	_, _, body = do(http.MethodGet, "/sermons/"+h.sermonID)
	if strings.Contains(body, "This note has been deleted.") {
		t.Errorf("restored sermon still shows its note as deleted")
	}

	if _, _, body := do(http.MethodGet, "/deleted"); !strings.Contains(body, "Nothing has been deleted.") {
		t.Errorf("GET /deleted after restoring everything is not empty")
	}
}
