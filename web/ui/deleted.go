package ui

import (
	"time"

	"github.com/rohanthewiz/element"

	"github.com/rohanthewiz/pbstudy/study"
)

// DeletedURL is the Recently deleted page.
const DeletedURL = "/deleted"

// DeletedPage is Recently deleted: every tombstoned note and sermon still in
// the database, each with a Restore button.
//
// Tombstones are what a delete leaves behind (see study/trash.go), so this page
// has nothing to keep of its own. It lists rows that already exist and posts a
// restore for one of them.
//
// Tags and cross-references are left out on purpose. A tag comes back by being
// typed into a note again (it keeps its old id), and a cross-reference is one
// line re-added from the verse hub. Neither loses work the way a deleted note
// or outline does.
type DeletedPage struct {
	Notes   []study.DeletedNote
	Sermons []study.DeletedSermon
	// RetentionDays is compaction's default retention, for the explanation
	// at the top. It is the default, not a promise: `pbstudy compact` takes a
	// shorter window if asked, which is why the copy says "by default".
	RetentionDays int
}

func (p DeletedPage) Render(b *element.Builder) (x any) {
	b.H1Class("page-title").T("Recently deleted")
	b.PClass("page-sub").R(
		b.T("Deleted notes and sermons stay here until "),
		b.Code().T("pbstudy compact"),
		b.F(" removes them, by default %s after the delete. ", Plural(p.RetentionDays, "day")),
		b.T("Restoring one brings it back as it was. With sync on, it comes back on "+
			"your other machines too."),
	)

	if len(p.Notes) == 0 && len(p.Sermons) == 0 {
		b.DivClass("notice").T("Nothing has been deleted.")
		return
	}

	p.renderNotes(b)
	p.renderSermons(b)
	return
}

// renderNotes lists deleted notes with what each would come back with.
func (p DeletedPage) renderNotes(b *element.Builder) (x any) {
	if len(p.Notes) == 0 {
		return
	}

	b.DivClass("result-group").R(
		b.H2Class("result-heading").R(
			b.T("Notes"),
			b.SpanClass("result-count").T(itoa(len(p.Notes))),
		),
		// The one way a restore is not a perfect undo, said before the click
		// rather than discovered after it. The chips on each row already show
		// only the surviving tags; this line says why one might be missing.
		b.PClass("page-sub").T(
			"A note comes back with its passages and with the tags that still exist. "+
				"A tag deleted since then stays deleted; type it into the note again "+
				"to bring it back."),
		b.DivClass("card").R(
			element.ForEach(p.Notes, func(n study.DeletedNote) {
				b.DivClass("note-row trash-row").R(
					b.DivClass("trash-main").R(
						// The title is not a link: a deleted note's own page
						// answers 404, so restoring is the only way in.
						b.SpanClass("note-title").T(esc(n.Title)),
						b.Wrap(func() {
							if len(n.Refs) == 0 && len(n.Tags) == 0 {
								return
							}
							b.DivClass("chip-row").R(
								element.ForEach(n.Refs, func(r study.NoteRef) {
									b.SpanClass("chip chip-ref").T(esc(r.Ref.String()))
								}),
								element.ForEach(n.Tags, func(t study.Tag) {
									b.SpanClass("chip chip-tag").T(esc(t.Name))
								}),
							)
						}),
						b.PClass("note-excerpt").T(esc(study.Excerpt(n.BodyMD, 200))),
						renderDeletedWhen(b, n.DeletedAt),
					),
					renderRestoreButton(b, NoteURL(n.ID)+"/restore", "Restore note"),
				)
			}),
		),
	)
	return
}

// renderSermons lists deleted sermons. A sermon's outline and draft are kept
// whole in its row, so there is nothing to warn about here.
func (p DeletedPage) renderSermons(b *element.Builder) (x any) {
	if len(p.Sermons) == 0 {
		return
	}

	b.DivClass("result-group").R(
		b.H2Class("result-heading").R(
			b.T("Sermons"),
			b.SpanClass("result-count").T(itoa(len(p.Sermons))),
		),
		b.DivClass("card").R(
			element.ForEach(p.Sermons, func(s study.DeletedSermon) {
				b.DivClass("note-row trash-row").R(
					b.DivClass("trash-main").R(
						b.SpanClass("note-title").T(esc(s.Title)),
						b.DivClass("chip-row").R(
							b.SpanClass("chip").T(Plural(s.SectionCount(), "section")),
							b.Wrap(func() {
								if s.HasDraft() {
									b.SpanClass("chip chip-tag").T("drafted")
								}
							}),
						),
						renderDeletedWhen(b, s.DeletedAt),
					),
					renderRestoreButton(b, SermonURL(s.ID)+"/restore", "Restore sermon"),
				)
			}),
		),
	)
	return
}

// renderDeletedWhen is the "Deleted 18 Nov 2026, 14:03" line. The datetime
// attribute is UTC, as stored. The visible text is local time, matching
// "Updated …" on a note.
func renderDeletedWhen(b *element.Builder, when time.Time) (x any) {
	b.PClass("trash-when").R(
		b.T("Deleted "),
		b.Time("datetime", when.UTC().Format("2006-01-02T15:04:05Z")).
			T(when.Local().Format("2 Jan 2006, 15:04")),
	)
	return
}

// renderRestoreButton is one POST form per row, like every other action in
// the app: no script, and a refresh after the redirect does not post again.
func renderRestoreButton(b *element.Builder, action, label string) (x any) {
	b.Form("method", "post", "action", action).R(
		b.ButtonClass("btn", "type", "submit").T(label),
	)
	return
}

// renderTrashLink is the pointer to Recently deleted at the foot of the notes
// and sermons lists. It is always there rather than only when something is
// deleted: knowing where a deleted note went matters most right after the
// delete, and checking first would cost each list a second query.
func renderTrashLink(b *element.Builder, what string) (x any) {
	b.PClass("page-sub trash-link").R(
		b.T("Deleted "+what+" can be brought back from "),
		b.A("href", DeletedURL).T("Recently deleted"),
		b.T("."),
	)
	return
}
