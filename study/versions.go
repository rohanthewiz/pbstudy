package study

import (
	"database/sql"
	"slices"
	"sort"
	"strings"

	"github.com/rohanthewiz/serr"
)

// This file compares a snapshot's notes and sermons with the live ones, and
// brings one back from a snapshot as a new edit.
//
// # Why a new edit, and not the snapshot's own clock
//
// Sync is last writer wins on updated_at. A row put back with the clock it had
// in the snapshot is older than the file the sync folder already holds for it,
// so the next import would overwrite it again, and the other machines would
// never hear of it. Stamping it now makes it the newest version anywhere: the
// next export writes it out, and every machine takes it on import. This is the
// same reason RestoreNote bumps the clock (see trash.go).
//
//	snapshot           N at T1  "the text that was lost"
//	live, and synced   N at T2  "the text that replaced it"
//	restore version    N at T3  "the text that was lost"    T3 > T2 → it wins
//
// # Records, not rows
//
// Both sides are read with the sync export functions, so a version is a
// NoteRecord or SermonRecord: everything that travels between machines, which
// is also everything worth comparing and everything a restore has to write.
// The write is the sync import path (ApplyNote, ApplySermon), already proven
// to replace a row whole, children included.

// VersionState says how a snapshot's row relates to the live one.
type VersionState string

const (
	// VersionChanged: the live row exists, and some part of it differs.
	VersionChanged VersionState = "changed"
	// VersionDeleted: the live row is a tombstone, or is gone altogether
	// (purged by compaction).
	VersionDeleted VersionState = "deleted"
	// VersionSame: nothing that a person can see differs.
	VersionSame VersionState = "same"
)

// stateRank orders the states for listing: what can be recovered first.
var stateRank = map[VersionState]int{VersionChanged: 0, VersionDeleted: 1, VersionSame: 2}

// NoteVersion pairs a note as a snapshot held it with the live note.
type NoteVersion struct {
	Then NoteRecord
	// Now is the live record, tombstone included; nil when the row is gone.
	Now   *NoteRecord
	State VersionState
	// Diffs names the parts that differ, in reading order: "title", "text",
	// "passages", "tags". Empty unless State is VersionChanged.
	Diffs []string
}

// SermonVersion pairs a sermon as a snapshot held it with the live sermon.
type SermonVersion struct {
	Then  SermonRecord
	Now   *SermonRecord
	State VersionState
	// Diffs: "title", "outline", "draft".
	Diffs []string
}

// NoteVersions reads every note in both databases and compares them.
func NoteVersions(snap, live *sql.DB) ([]NoteVersion, error) {
	then, err := ExportNotes(snap)
	if err != nil {
		return nil, serr.Wrap(err, "cannot read the snapshot's notes")
	}
	now, err := ExportNotes(live)
	if err != nil {
		return nil, err
	}
	return CompareNotes(then, now), nil
}

// SermonVersions reads every sermon in both databases and compares them.
func SermonVersions(snap, live *sql.DB) ([]SermonVersion, error) {
	then, err := ExportSermons(snap)
	if err != nil {
		return nil, serr.Wrap(err, "cannot read the snapshot's sermons")
	}
	now, err := ExportSermons(live)
	if err != nil {
		return nil, err
	}
	return CompareSermons(then, now), nil
}

// CompareNotes pairs each note that was live in the snapshot with its live
// counterpart.
//
// A note that was already deleted when the snapshot was taken is left out:
// the snapshot holds nothing for it that Recently deleted does not. A note
// created since is left out too: there is nothing to recover.
//
// Content is compared, not clocks. A clock moves on every save, including a
// save that changed nothing a person can see, and on a sync import of the
// other machine's identical copy; the question here is "is what I had then
// still what I have now".
//
// The result is ordered by state (changed, deleted, same), then by when the
// live row last changed (newest first), then by title.
func CompareNotes(then, now []NoteRecord) []NoteVersion {
	live := make(map[string]*NoteRecord, len(now))
	for i := range now {
		live[now[i].ID] = &now[i]
	}

	out := make([]NoteVersion, 0, len(then))
	for _, t := range then {
		if t.DeletedAt != nil {
			continue
		}
		v := NoteVersion{Then: t, Now: live[t.ID]}
		switch {
		case v.Now == nil || v.Now.DeletedAt != nil:
			v.State = VersionDeleted
		default:
			v.Diffs = noteDiffs(t, *v.Now)
			v.State = VersionSame
			if len(v.Diffs) > 0 {
				v.State = VersionChanged
			}
		}
		out = append(out, v)
	}

	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		return versionLess(a.State, b.State, noteStamp(a.Now), noteStamp(b.Now),
			a.Then.Title, b.Then.Title)
	})
	return out
}

// CompareSermons is CompareNotes for sermons, on the same terms.
func CompareSermons(then, now []SermonRecord) []SermonVersion {
	live := make(map[string]*SermonRecord, len(now))
	for i := range now {
		live[now[i].ID] = &now[i]
	}

	out := make([]SermonVersion, 0, len(then))
	for _, t := range then {
		if t.DeletedAt != nil {
			continue
		}
		v := SermonVersion{Then: t, Now: live[t.ID]}
		switch {
		case v.Now == nil || v.Now.DeletedAt != nil:
			v.State = VersionDeleted
		default:
			v.Diffs = sermonDiffs(t, *v.Now)
			v.State = VersionSame
			if len(v.Diffs) > 0 {
				v.State = VersionChanged
			}
		}
		out = append(out, v)
	}

	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		return versionLess(a.State, b.State, sermonStamp(a.Now), sermonStamp(b.Now),
			a.Then.Title, b.Then.Title)
	})
	return out
}

// noteDiffs names what differs between two versions of one note.
//
// Refs and tags are compared as ordered lists. Both sides come from
// ExportNotes, which orders anchors canonically and tags by name, so equal
// sets always arrive in the same order.
func noteDiffs(a, b NoteRecord) []string {
	var d []string
	if a.Title != b.Title {
		d = append(d, "title")
	}
	if a.BodyMD != b.BodyMD {
		d = append(d, "text")
	}
	if !slices.Equal(a.Refs, b.Refs) {
		d = append(d, "passages")
	}
	if !slices.Equal(a.Tags, b.Tags) {
		d = append(d, "tags")
	}
	return d
}

// sermonDiffs names what differs between two versions of one sermon. The
// status is left out: it follows from the draft (see settledStatus).
func sermonDiffs(a, b SermonRecord) []string {
	var d []string
	if a.Title != b.Title {
		d = append(d, "title")
	}
	if !slices.Equal(a.Outline, b.Outline) {
		d = append(d, "outline")
	}
	if a.DraftMD != b.DraftMD {
		d = append(d, "draft")
	}
	return d
}

func noteStamp(r *NoteRecord) (t int64) {
	if r != nil {
		t = r.UpdatedAt.UnixMicro()
	}
	return t
}

func sermonStamp(r *SermonRecord) (t int64) {
	if r != nil {
		t = r.UpdatedAt.UnixMicro()
	}
	return t
}

// versionLess is the shared listing order: state, then newest live change,
// then title (case-folded, so "grace" does not sort after "Zeal").
func versionLess(sa, sb VersionState, ta, tb int64, titleA, titleB string) bool {
	if stateRank[sa] != stateRank[sb] {
		return stateRank[sa] < stateRank[sb]
	}
	if ta != tb {
		return ta > tb
	}
	return strings.ToLower(titleA) < strings.ToLower(titleB)
}

// LostTags returns the names in names that a restore would NOT bring back:
// those with no live tag of that name here, because the tag was deleted after
// the snapshot (a tombstone, or purged by compaction since).
//
// This is the same rule a restore from Recently deleted follows (see
// trash.go): deleting a tag was its own decision, and bringing a note back
// should not quietly undo it. Typing the tag into the note again does.
// Matching is case-folded, as it is everywhere tags are matched by name.
func LostTags(db *sql.DB, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	rows, err := db.Query(`SELECT name FROM tags WHERE deleted_at IS NULL`)
	if err != nil {
		return nil, serr.Wrap(err, "cannot read tags")
	}
	defer rows.Close()

	alive := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, serr.Wrap(err, "cannot scan tag row")
		}
		alive[strings.ToLower(name)] = true
	}
	if err := rows.Err(); err != nil {
		return nil, serr.Wrap(err, "cannot iterate tag rows")
	}

	var lost []string
	for _, n := range names {
		if !alive[strings.ToLower(n)] {
			lost = append(lost, n)
		}
	}
	return lost, nil
}

// RestoreNoteVersion writes rec, a note as a snapshot held it, into db as a
// new edit, and returns the id it was written under.
//
// With asCopy false it replaces the live note of the same id (bringing it back
// if it was deleted, or inserting it if compaction purged it). With asCopy
// true it becomes a new note beside the live one, with a fresh id and creation
// time; the caller sets rec.Title to tell the two apart.
//
// Tags in LostTags are dropped before writing, so a tag deleted since the
// snapshot stays deleted. Without that, ApplyNote's tag linking (ensureTag)
// would revive it.
func RestoreNoteVersion(db *sql.DB, rec NoteRecord, asCopy bool) (string, error) {
	lost, err := LostTags(db, rec.Tags)
	if err != nil {
		return "", err
	}
	if len(lost) > 0 {
		rec.Tags = slices.DeleteFunc(slices.Clone(rec.Tags), func(n string) bool {
			return slices.Contains(lost, n)
		})
	}

	now := nowUTC()
	if asCopy {
		rec.ID = newID()
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now
	rec.DeletedAt = nil

	if err := ApplyNote(db, rec); err != nil {
		return "", serr.Wrap(err, "cannot restore note version", "note", rec.ID)
	}
	return rec.ID, nil
}

// RestoreSermonVersion is RestoreNoteVersion for a sermon: outline, draft and
// title as the snapshot held them, under a fresh clock.
//
// A note section in the outline points at a note by id. If that note is gone
// here, the builder says so in place, exactly as it does for a note deleted
// after it was added; nothing is dropped from the outline.
func RestoreSermonVersion(db *sql.DB, rec SermonRecord, asCopy bool) (string, error) {
	now := nowUTC()
	if asCopy {
		rec.ID = newID()
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now
	rec.DeletedAt = nil

	// ApplySermon settles a "drafting" status that was caught mid-draft in the
	// snapshot, since no generator is running for the restored row.
	if err := ApplySermon(db, rec); err != nil {
		return "", serr.Wrap(err, "cannot restore sermon version", "sermon", rec.ID)
	}
	return rec.ID, nil
}
