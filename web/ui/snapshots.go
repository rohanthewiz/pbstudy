package ui

import (
	"strings"
	"time"

	"github.com/rohanthewiz/element"

	"github.com/rohanthewiz/pbstudy/bible"
	"github.com/rohanthewiz/pbstudy/study"
)

// The snapshot browser's views. The handlers and the reasoning behind
// restoring one row rather than a whole file are in web/handlers_snapshots.go.
//
// Page map:
//
//	Settings ─▶ SnapshotList ─▶ SnapshotPage ─┬─▶ SnapshotNote   ─▶ POST restore ─▶ the live note
//	(5 newest)   (all of them)   (what differs) └─▶ SnapshotSermon ─▶ POST restore ─▶ the live sermon

// SnapshotsURL lists every snapshot.
const SnapshotsURL = "/snapshots"

// SnapshotURL is one snapshot compared with now. The name is path-escaped:
// pbstudy's own names are URL-safe, but a renamed keepsake or a sync daemon's
// conflict copy ("study-… 2.bytdb") need not be.
func SnapshotURL(name string) string { return SnapshotsURL + "/" + pathSeg(name) }

// SnapshotNoteURL is one note as a snapshot held it.
func SnapshotNoteURL(name, noteID string) string {
	return SnapshotURL(name) + "/notes/" + pathSeg(noteID)
}

// SnapshotSermonURL is one sermon as a snapshot held it.
func SnapshotSermonURL(name, sermonID string) string {
	return SnapshotURL(name) + "/sermons/" + pathSeg(sermonID)
}

// Label is how a snapshot is named on a page: when it was taken, in local
// time, or its file name when the name carries no stamp.
func (f BackupFile) Label() string {
	if f.Taken.IsZero() {
		return f.Name
	}
	return f.Taken.Local().Format("2 Jan 2006, 15:04")
}

// --- the list ----------------------------------------------------------------

// SnapshotList is /snapshots: every snapshot in the sync folder's backups.
type SnapshotList struct {
	// Enabled is false with sync off, when there is no backups folder.
	Enabled bool
	Dir     string
	Files   []BackupFile
}

func (l SnapshotList) Render(b *element.Builder) (x any) {
	b.H1Class("page-title").T("Snapshots")

	if !l.Enabled {
		b.DivClass("notice").R(
			b.T("Sync is off, so pbstudy keeps no snapshot folder of its own. A snapshot "),
			b.T("written with "),
			b.Code().T("pbstudy backup <dir>"),
			b.T(" can be put back whole: stop pbstudy and run "),
			b.Code().T("pbstudy restore <file>"),
			b.T("."),
		)
		return
	}

	b.PClass("page-sub").R(
		b.T("Every snapshot in "),
		b.Code().T(esc(l.Dir)),
		b.T(", newest first. Open one to see what has changed since, and to bring back "),
		b.T("a single note or sermon as it was."),
	)

	if len(l.Files) == 0 {
		b.DivClass("notice").T("No snapshots yet. One is taken each day pbstudy runs.")
		return
	}

	b.DivClass("card").R(
		b.UlClass("plain-list").R(
			element.ForEach(l.Files, func(f BackupFile) {
				renderSnapshotItem(b, f)
			}),
		),
	)
	renderWholeRestoreHint(b, "<name>")
	return
}

// renderSnapshotItem is one snapshot in a list: a link by when it was taken,
// with the file name and size beside it. Shared with the settings page.
func renderSnapshotItem(b *element.Builder, f BackupFile) (x any) {
	b.Li().R(
		b.A("href", SnapshotURL(f.Name)).T(esc(f.Label())),
		b.Wrap(func() {
			// The file name is what `pbstudy restore` takes, so it is shown
			// whenever the link text is a date rather than the name itself.
			if !f.Taken.IsZero() {
				b.SpanClass("muted").R(b.T(" · "), b.Code().T(esc(f.Name)))
			}
		}),
		b.SpanClass("muted").T(" · "+humanSize(f.Size)),
	)
	return
}

// renderWholeRestoreHint says how to put a whole snapshot back, and what that
// does and does not do with sync on.
func renderWholeRestoreHint(b *element.Builder, name string) (x any) {
	b.PClass("page-sub").R(
		b.T("To put a whole snapshot back instead, stop pbstudy and run "),
		b.Code().T("pbstudy restore "+esc(name)),
		b.T(". With sync on, that rebuilds a lost or damaged database but does not undo "),
		b.T("anything: the next sync re-applies every change made since the snapshot."),
	)
	return
}

// --- one snapshot, compared ------------------------------------------------

// SnapshotPage is one snapshot compared with the live database.
type SnapshotPage struct {
	File    BackupFile
	Notes   []study.NoteVersion
	Sermons []study.SermonVersion
}

func (p SnapshotPage) Render(b *element.Builder) (x any) {
	b.H1Class("page-title").T("Snapshot of " + esc(p.File.Label()))
	b.PClass("page-sub").R(
		b.T("A read-only copy of the study database as it was then. Opening it changes "),
		b.T("nothing. Bringing back a note or sermon saves that version as a new edit, so "),
		b.T("with sync on it reaches your other machines too."),
	)

	if len(p.Notes) == 0 && len(p.Sermons) == 0 {
		b.DivClass("notice").T("This snapshot holds no notes or sermons.")
		renderWholeRestoreHint(b, p.File.Name)
		return
	}

	p.renderNotes(b)
	p.renderSermons(b)
	renderWholeRestoreHint(b, p.File.Name)
	return
}

// renderNotes lists the snapshot's notes in three groups: changed since,
// deleted since, and (folded away) unchanged. The unchanged ones are still
// listed because "copy a paragraph out of last week's version" is a reason to
// open a snapshot too, and the version is reachable only from here.
func (p SnapshotPage) renderNotes(b *element.Builder) (x any) {
	if len(p.Notes) == 0 {
		return
	}
	changed, deleted, same := splitNoteVersions(p.Notes)

	b.DivClass("result-group").R(
		b.H2Class("result-heading").R(
			b.T("Notes"),
			b.SpanClass("result-count").T(itoa(len(p.Notes))),
		),
		b.Wrap(func() {
			if len(changed) == 0 && len(deleted) == 0 {
				b.PClass("page-sub").T("Every note in this snapshot is unchanged.")
			}
		}),
		renderNoteGroup(b, p.File.Name, "Changed since", changed),
		renderNoteGroup(b, p.File.Name, "Deleted since", deleted),
		b.Wrap(func() {
			if len(same) == 0 {
				return
			}
			b.DetailsClass("quick-add").R(
				b.Summary().T(Plural(len(same), "unchanged note")),
				renderNoteGroup(b, p.File.Name, "", same),
			)
		}),
	)
	return
}

// renderSermons is renderNotes for sermons.
func (p SnapshotPage) renderSermons(b *element.Builder) (x any) {
	if len(p.Sermons) == 0 {
		return
	}
	changed, deleted, same := splitSermonVersions(p.Sermons)

	b.DivClass("result-group").R(
		b.H2Class("result-heading").R(
			b.T("Sermons"),
			b.SpanClass("result-count").T(itoa(len(p.Sermons))),
		),
		b.Wrap(func() {
			if len(changed) == 0 && len(deleted) == 0 {
				b.PClass("page-sub").T("Every sermon in this snapshot is unchanged.")
			}
		}),
		renderSermonGroup(b, p.File.Name, "Changed since", changed),
		renderSermonGroup(b, p.File.Name, "Deleted since", deleted),
		b.Wrap(func() {
			if len(same) == 0 {
				return
			}
			b.DetailsClass("quick-add").R(
				b.Summary().T(Plural(len(same), "unchanged sermon")),
				renderSermonGroup(b, p.File.Name, "", same),
			)
		}),
	)
	return
}

// renderNoteGroup is one titled card of note rows. An empty heading leaves
// the title out (the unchanged group is titled by its disclosure instead).
func renderNoteGroup(b *element.Builder, name, heading string, vs []study.NoteVersion) (x any) {
	if len(vs) == 0 {
		return
	}
	b.DivClass("card").R(
		b.Wrap(func() {
			if heading != "" {
				b.H2().T(heading)
			}
		}),
		element.ForEach(vs, func(v study.NoteVersion) {
			b.DivClass("note-row").R(
				b.AClass("note-title", "href", SnapshotNoteURL(name, v.Then.ID)).T(esc(v.Then.Title)),
				b.Wrap(func() {
					if len(v.Diffs) == 0 {
						return
					}
					b.DivClass("chip-row").R(
						element.ForEach(v.Diffs, func(d string) {
							b.SpanClass("chip").T(esc(d) + " changed")
						}),
					)
				}),
				b.PClass("note-excerpt").T(esc(study.Excerpt(v.Then.BodyMD, 160))),
				renderVersionWhen(b, v.State, noteNow(v)),
			)
		}),
	)
	return
}

// renderSermonGroup is renderNoteGroup for sermons.
func renderSermonGroup(b *element.Builder, name, heading string, vs []study.SermonVersion) (x any) {
	if len(vs) == 0 {
		return
	}
	b.DivClass("card").R(
		b.Wrap(func() {
			if heading != "" {
				b.H2().T(heading)
			}
		}),
		element.ForEach(vs, func(v study.SermonVersion) {
			b.DivClass("note-row").R(
				b.AClass("note-title", "href", SnapshotSermonURL(name, v.Then.ID)).T(esc(v.Then.Title)),
				b.DivClass("chip-row").R(
					b.SpanClass("chip").T(Plural(len(v.Then.Outline), "section")),
					b.Wrap(func() {
						if strings.TrimSpace(v.Then.DraftMD) != "" {
							b.SpanClass("chip chip-tag").T("drafted")
						}
					}),
					element.ForEach(v.Diffs, func(d string) {
						b.SpanClass("chip").T(esc(d) + " changed")
					}),
				),
				renderVersionWhen(b, v.State, sermonNow(v)),
			)
		}),
	)
	return
}

// liveStamp is what renderVersionWhen needs from a live row: when it was last
// written and, if it is a tombstone, when it was deleted. present is false
// when the row is gone altogether.
type liveStamp struct {
	present   bool
	updatedAt time.Time
	deletedAt time.Time
}

func noteNow(v study.NoteVersion) liveStamp {
	if v.Now == nil {
		return liveStamp{}
	}
	s := liveStamp{present: true, updatedAt: v.Now.UpdatedAt}
	if v.Now.DeletedAt != nil {
		s.deletedAt = *v.Now.DeletedAt
	}
	return s
}

func sermonNow(v study.SermonVersion) liveStamp {
	if v.Now == nil {
		return liveStamp{}
	}
	s := liveStamp{present: true, updatedAt: v.Now.UpdatedAt}
	if v.Now.DeletedAt != nil {
		s.deletedAt = *v.Now.DeletedAt
	}
	return s
}

// renderVersionWhen is the small line under a row saying what happened to it
// since the snapshot, and when.
func renderVersionWhen(b *element.Builder, state study.VersionState, now liveStamp) (x any) {
	switch {
	case state == study.VersionChanged:
		// The group heading already says "Changed since"; the line says when.
		b.PClass("trash-when").R(b.T("Last saved "), renderStamp(b, now.updatedAt))
	case state == study.VersionDeleted && !now.present:
		b.PClass("trash-when").T("Deleted since, and removed for good by compaction")
	case state == study.VersionDeleted:
		b.PClass("trash-when").R(b.T("Deleted "), renderStamp(b, now.deletedAt))
	}
	return
}

// renderStamp is a <time> in the app's usual form: the attribute in UTC, the
// text in local time.
func renderStamp(b *element.Builder, t time.Time) (x any) {
	b.Time("datetime", t.UTC().Format("2006-01-02T15:04:05Z")).
		T(t.Local().Format("2 Jan 2006, 15:04"))
	return
}

func splitNoteVersions(vs []study.NoteVersion) (changed, deleted, same []study.NoteVersion) {
	for _, v := range vs {
		switch v.State {
		case study.VersionChanged:
			changed = append(changed, v)
		case study.VersionDeleted:
			deleted = append(deleted, v)
		default:
			same = append(same, v)
		}
	}
	return
}

func splitSermonVersions(vs []study.SermonVersion) (changed, deleted, same []study.SermonVersion) {
	for _, v := range vs {
		switch v.State {
		case study.VersionChanged:
			changed = append(changed, v)
		case study.VersionDeleted:
			deleted = append(deleted, v)
		default:
			same = append(same, v)
		}
	}
	return
}

// --- one note --------------------------------------------------------------

// SnapshotNote is one note as a snapshot held it, with the way to bring it
// back.
type SnapshotNote struct {
	File    BackupFile
	Version study.NoteVersion
	// ThenHTML is the snapshot's body, rendered by study.RenderMarkdown.
	ThenHTML string
	// NowHTML is the live body, rendered the same way; set only when the note
	// has changed since, for the comparison at the foot of the page.
	NowHTML string
	// LostTags are the snapshot's tags that a restore will not bring back,
	// because they have been deleted since (study.LostTags).
	LostTags    []string
	Translation string
}

func (n SnapshotNote) Render(b *element.Builder) (x any) {
	v := n.Version
	b.H1Class("page-title").T(esc(v.Then.Title))
	b.PClass("page-sub").R(
		b.T("As it was in the "),
		b.A("href", SnapshotURL(n.File.Name)).T("snapshot of "+esc(n.File.Label())),
		b.T(" · last saved then "),
		renderStamp(b, v.Then.UpdatedAt),
	)

	n.renderState(b)

	renderSnapshotRefs(b, v.Then.Refs, n.Translation)
	b.Wrap(func() {
		if len(v.Then.Tags) == 0 {
			return
		}
		b.DivClass("chip-row").R(
			element.ForEach(v.Then.Tags, func(name string) {
				b.SpanClass("chip chip-tag").T(esc(name))
			}),
		)
	})

	b.DivClass("card note-body").R(
		renderMarkdownBody(b, n.ThenHTML),
	)

	n.renderActions(b)
	n.renderCurrent(b)
	return
}

// renderState says what has happened to the note since, with a way to the
// live version when there is one.
func (n SnapshotNote) renderState(b *element.Builder) (x any) {
	v := n.Version
	switch {
	case v.State == study.VersionSame:
		b.DivClass("notice").R(
			b.T("Unchanged since this snapshot. "),
			b.A("href", NoteURL(v.Then.ID)).T("Open the note"),
		)
	case v.State == study.VersionChanged:
		b.DivClass("notice").R(
			b.Strong().T("Changed since: "),
			b.T(esc(strings.Join(v.Diffs, ", "))),
			b.T(". The current version was last saved "),
			renderStamp(b, v.Now.UpdatedAt),
			b.T(". "),
			b.A("href", NoteURL(v.Then.ID)).T("Open the current version"),
		)
	case v.Now == nil:
		b.DivClass("notice").R(
			b.Strong().T("Deleted since, "),
			b.T("and since removed for good by "),
			b.Code().T("pbstudy compact"),
			b.T(". This snapshot is the only copy left."),
		)
	default:
		b.DivClass("notice").R(
			b.Strong().T("Deleted since, "),
			b.T("on "),
			renderStamp(b, *v.Now.DeletedAt),
			b.T("."),
		)
	}
	return
}

// renderActions offers the restore. Replacing is offered for a changed note,
// restoring for a deleted one, and a copy for a changed one, so both versions
// can be kept and merged by hand. An unchanged note gets no buttons.
func (n SnapshotNote) renderActions(b *element.Builder) (x any) {
	v := n.Version
	if v.State == study.VersionSame {
		return
	}
	action := SnapshotNoteURL(n.File.Name, v.Then.ID) + "/restore"

	b.DivClass("card").R(
		b.H2().T("Bring it back"),
		b.Wrap(func() {
			if v.State == study.VersionChanged {
				b.PClass("page-sub").T(
					"Replacing saves this version over the current one as a new edit. " +
						"The current version is not kept, except in snapshots taken while it " +
						"was there. To keep both and merge them by hand, restore this one as a " +
						"new note instead.")
			} else {
				b.PClass("page-sub").T("The note comes back under its own id, as this version.")
			}
		}),
		b.Wrap(func() {
			if len(n.LostTags) == 0 {
				return
			}
			b.PClass("page-sub").R(
				b.T("Tags deleted since stay deleted, so these will not come back: "),
				b.T(esc(strings.Join(n.LostTags, ", "))),
				b.T(". Type one into the note again to revive it."),
			)
		}),
		b.DivClass("link-row").R(
			b.FormClass("inline-form", "method", "post", "action", action).R(
				b.ButtonClass("btn btn-primary", "type", "submit").T(
					restoreLabel(v.State, "note")),
			),
			b.Wrap(func() {
				if v.State != study.VersionChanged {
					return
				}
				b.FormClass("inline-form", "method", "post", "action", action).R(
					b.Input("type", "hidden", "name", "as", "value", "copy"),
					b.ButtonClass("btn", "type", "submit").T("Restore as a new note"),
				)
			}),
		),
	)
	return
}

// renderCurrent shows the live version of a changed note, folded away, so
// the two can be compared before one replaces the other.
func (n SnapshotNote) renderCurrent(b *element.Builder) (x any) {
	v := n.Version
	if v.State != study.VersionChanged || v.Now == nil {
		return
	}
	b.DetailsClass("quick-add").R(
		b.Summary().T("Compare with the current version"),
		b.PClass("note-title").T(esc(v.Now.Title)),
		renderSnapshotRefs(b, v.Now.Refs, n.Translation),
		b.Wrap(func() {
			if len(v.Now.Tags) == 0 {
				return
			}
			b.DivClass("chip-row").R(
				element.ForEach(v.Now.Tags, func(name string) {
					b.SpanClass("chip chip-tag").T(esc(name))
				}),
			)
		}),
		b.DivClass("card note-body").R(
			renderMarkdownBody(b, n.NowHTML),
		),
	)
	return
}

// renderSnapshotRefs renders a record's anchors as links into scripture.
// renderRefChips takes study.NoteRef; a record carries bare bible.Refs.
func renderSnapshotRefs(b *element.Builder, refs []bible.Ref, translation string) (x any) {
	if len(refs) == 0 {
		return
	}
	b.DivClass("chip-row").R(
		element.ForEach(refs, func(r bible.Ref) {
			b.AClass("chip chip-ref", "href", refHref(r, translation)).T(esc(r.String()))
		}),
	)
	return
}

func restoreLabel(state study.VersionState, noun string) string {
	if state == study.VersionDeleted {
		return "Restore this " + noun
	}
	return "Replace the current version"
}

// --- one sermon ------------------------------------------------------------

// SnapshotSermon is one sermon as a snapshot held it.
type SnapshotSermon struct {
	File    BackupFile
	Version study.SermonVersion
	// Rows is the snapshot's outline, resolved for display by the handler.
	Rows []OutlineRow
	// DraftHTML is the snapshot's draft, rendered.
	DraftHTML string
	// Drafting is set while the live sermon is being drafted, which blocks a
	// replace (see handleSnapshotSermonRestore).
	Drafting bool
}

func (s SnapshotSermon) Render(b *element.Builder) (x any) {
	v := s.Version
	b.H1Class("page-title").T(esc(v.Then.Title))
	b.PClass("page-sub").R(
		b.T("As it was in the "),
		b.A("href", SnapshotURL(s.File.Name)).T("snapshot of "+esc(s.File.Label())),
		b.T(" · last saved then "),
		renderStamp(b, v.Then.UpdatedAt),
	)

	s.renderState(b)

	b.Wrap(func() {
		if len(s.Rows) == 0 {
			b.DivClass("notice").T("The outline was empty.")
			return
		}
		b.DivClass("card").R(
			element.ForEach(s.Rows, func(row OutlineRow) {
				b.DivClass("outline-row").R(
					b.SpanClass("chip chip-kind").T(kindLabel(row.Section.Kind)),
					b.DivClass("outline-label").R(
						b.Wrap(func() {
							switch {
							case row.Missing:
								b.EmClass("empty").T(esc(row.Label))
							case row.Href != "":
								b.A("href", row.Href).T(esc(row.Label))
							default:
								b.T(esc(row.Label))
							}
						}),
					),
				)
			}),
		)
	})

	b.Wrap(func() {
		if s.DraftHTML == "" {
			return
		}
		b.DivClass("card").R(
			b.H2().T("Draft"),
			b.DivClass("draft-body").R(renderMarkdownBody(b, s.DraftHTML)),
		)
	})

	s.renderActions(b)
	return
}

func (s SnapshotSermon) renderState(b *element.Builder) (x any) {
	v := s.Version
	switch {
	case v.State == study.VersionSame:
		b.DivClass("notice").R(
			b.T("Unchanged since this snapshot. "),
			b.A("href", SermonURL(v.Then.ID)).T("Open the sermon"),
		)
	case v.State == study.VersionChanged:
		b.DivClass("notice").R(
			b.Strong().T("Changed since: "),
			b.T(esc(strings.Join(v.Diffs, ", "))),
			b.T(". The current version was last saved "),
			renderStamp(b, v.Now.UpdatedAt),
			b.T(". "),
			b.A("href", SermonURL(v.Then.ID)).T("Open the current version"),
		)
	case v.Now == nil:
		b.DivClass("notice").R(
			b.Strong().T("Deleted since, "),
			b.T("and since removed for good by "),
			b.Code().T("pbstudy compact"),
			b.T(". This snapshot is the only copy left."),
		)
	default:
		b.DivClass("notice").R(
			b.Strong().T("Deleted since, "),
			b.T("on "),
			renderStamp(b, *v.Now.DeletedAt),
			b.T("."),
		)
	}
	return
}

func (s SnapshotSermon) renderActions(b *element.Builder) (x any) {
	v := s.Version
	if v.State == study.VersionSame {
		return
	}
	action := SnapshotSermonURL(s.File.Name, v.Then.ID) + "/restore"

	b.DivClass("card").R(
		b.H2().T("Bring it back"),
		b.Wrap(func() {
			switch {
			case s.Drafting:
				b.PClass("page-sub").T(
					"This sermon is being drafted right now. Replacing it would be undone " +
						"when the draft is saved, so only a copy can be restored until it finishes.")
			case v.State == study.VersionChanged:
				b.PClass("page-sub").T(
					"Replacing saves this outline, draft and title over the current ones as a " +
						"new edit. To keep both, restore this one as a new sermon instead.")
			default:
				b.PClass("page-sub").T("The sermon comes back under its own id, as this version.")
			}
		}),
		b.DivClass("link-row").R(
			b.Wrap(func() {
				if s.Drafting {
					return
				}
				b.FormClass("inline-form", "method", "post", "action", action).R(
					b.ButtonClass("btn btn-primary", "type", "submit").T(
						restoreLabel(v.State, "sermon")),
				)
			}),
			b.Wrap(func() {
				if v.State != study.VersionChanged && !s.Drafting {
					return
				}
				b.FormClass("inline-form", "method", "post", "action", action).R(
					b.Input("type", "hidden", "name", "as", "value", "copy"),
					b.ButtonClass("btn", "type", "submit").T("Restore as a new sermon"),
				)
			}),
		),
	)
	return
}
