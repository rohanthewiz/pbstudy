package ui

import (
	"strings"
	"testing"

	"github.com/rohanthewiz/element"

	"github.com/rohanthewiz/pbstudy/study"
)

// TestNoteEditorOptsIntoTheUnsavedGuard pins the contract between the editor
// and app.js: the form carries data-guard-unsaved, and a form re-rendered after
// a rejected save says its text is already unsaved. Without the second half, a
// user who was just told "Not saved" could leave the page with no warning,
// because nothing has been typed into that copy of the page yet.
func TestNoteEditorOptsIntoTheUnsavedGuard(t *testing.T) {
	render := func(e NoteEditor) string {
		b := element.NewBuilder()
		e.Render(b)
		return b.String()
	}

	fresh := render(NoteEditor{Action: "/notes", Heading: "New note"})
	if !strings.Contains(fresh, `data-guard-unsaved="1"`) {
		t.Errorf("a fresh editor is not guarded:\n%s", fresh)
	}

	rejected := render(NoteEditor{Action: "/notes", Heading: "New note",
		BodyMD: "an hour of typing", Problem: "Could not read 1 reference"})
	if !strings.Contains(rejected, `data-guard-unsaved="dirty"`) {
		t.Errorf("an editor re-rendered after a rejected save does not start out unsaved:\n%s", rejected)
	}
}

// TestListCapNotice: an index page says it is showing only the newest rows
// exactly when Total says more exist, and links to all of them. A list that is
// complete, including one whose length happens to equal the cap (Total ==
// len), keeps its ordinary line and offers no link. The notes notice also
// points at search; the sermons one cannot, since search does not cover them.
func TestListCapNotice(t *testing.T) {
	render := func(c element.Component) string {
		b := element.NewBuilder()
		c.Render(b)
		return b.String()
	}
	notes := []study.Note{{ID: "a", Title: "A"}, {ID: "b", Title: "B"}}
	sermons := []study.Sermon{{ID: "a", Title: "A"}, {ID: "b", Title: "B"}}

	capped := render(NotesList{Notes: notes, Total: 612, Translation: "kjv"})
	for _, want := range []string{
		"Showing the 2 most recently edited of 612 notes.",
		`href="` + NotesAllURL + `"`, "Show all 612",
		`href="` + SearchURL("", ScopeNotes, "kjv") + `"`,
	} {
		if !strings.Contains(capped, want) {
			t.Errorf("capped notes list does not contain %q:\n%s", want, capped)
		}
	}

	whole := render(NotesList{Notes: notes, Total: 2, Translation: "kjv"})
	if !strings.Contains(whole, "2 notes, most recently edited first.") {
		t.Errorf("complete notes list lost its count line:\n%s", whole)
	}
	if strings.Contains(whole, NotesAllURL) || strings.Contains(whole, "Showing the") {
		t.Errorf("complete notes list claims to be capped:\n%s", whole)
	}

	cappedSermons := render(SermonsList{Sermons: sermons, Total: 520})
	for _, want := range []string{
		"Showing the 2 most recently edited of 520 sermons.",
		`href="` + SermonsAllURL + `"`,
	} {
		if !strings.Contains(cappedSermons, want) {
			t.Errorf("capped sermons list does not contain %q:\n%s", want, cappedSermons)
		}
	}
	if strings.Contains(cappedSermons, "/search?") {
		t.Errorf("sermons notice links to search, which does not cover sermons:\n%s", cappedSermons)
	}

	wholeSermons := render(SermonsList{Sermons: sermons, Total: 2})
	if strings.Contains(wholeSermons, SermonsAllURL) {
		t.Errorf("complete sermons list claims to be capped:\n%s", wholeSermons)
	}
}
