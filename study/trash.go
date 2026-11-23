package study

import (
	"database/sql"
	"time"

	"github.com/rohanthewiz/serr"
)

// This file is the way back from a delete: listing what is sitting in the
// tombstone state, and clearing a tombstone.
//
// # Why this works without new storage
//
// A delete in this package never removes a row. It sets deleted_at (and bumps
// updated_at, so sync carries the delete), and a note's anchors and tag links
// stay where they were. So "Recently deleted" is just the tombstoned rows, read
// back, and a restore is the same one-row UPDATE run in the other direction. It
// works until `pbstudy compact` purges the tombstone, which by default happens
// 90 days after the delete (syncer.DefaultRetention).
//
// # The sync clock
//
// A restore bumps updated_at to now, the same as any edit. The syncer is last
// writer wins on updated_at, so the restored row is newer than the tombstone
// file the delete wrote. The next export overwrites that file with the live
// record, and every other machine brings the row back on import. Without the
// bump, the other machines would keep a tombstone that looks as new as the
// restored row, and the restore would never reach them.
//
//	delete   deleted_at = T1, updated_at = T1   -> file says "deleted at T1"
//	restore  deleted_at = NULL, updated_at = T2 -> T2 > T1, the live record wins
//
// # What a restored note comes back with
//
// Its body, its anchors, and those of its tag links whose tag still exists.
// DeleteTag removes a tag's links from every note, deleted notes included, so a
// tag deleted after the note was deleted does not come back with it. That is on
// purpose: the tag's own delete was a separate decision, and a restore should not
// quietly undo it. Typing the tag back into the note revives it, with its old id
// (see ensureTag).

// DefaultDeletedLimit caps the Recently deleted lists, matching the live lists.
const DefaultDeletedLimit = 500

// DeletedNote is a tombstoned note, as listed for restoring.
//
// Note.Tags holds only the tags that still exist, which is exactly what the
// note would come back with (attachTags filters out deleted tags), so the page
// shows the truth about a restore before it is clicked.
type DeletedNote struct {
	Note
	DeletedAt time.Time
}

// DeletedSermon is a tombstoned sermon, as listed for restoring.
type DeletedSermon struct {
	Sermon
	DeletedAt time.Time
}

// DeletedNotes returns tombstoned notes, most recently deleted first, with
// their anchors and their surviving tags.
//
// Most recently deleted first, because a restore is almost always "undo what I
// just did".
func DeletedNotes(db *sql.DB, limit int) ([]DeletedNote, error) {
	if limit <= 0 {
		limit = DefaultDeletedLimit
	}

	rows, err := db.Query(
		`SELECT id, title, body_md, created_at, updated_at, deleted_at FROM notes
		  WHERE deleted_at IS NOT NULL
		  ORDER BY deleted_at DESC
		  LIMIT $1`, limit)
	if err != nil {
		return nil, serr.Wrap(err, "cannot list deleted notes")
	}

	// Scanned here rather than through scanNotes, which reads the five columns
	// every live-note query selects. The extra deleted_at is kept in a slice
	// that lines up index for index with the notes.
	var notes []Note
	var when []time.Time
	err = func() error {
		defer rows.Close()
		for rows.Next() {
			var n Note
			var deleted sql.NullTime
			if err := rows.Scan(&n.ID, &n.Title, &n.BodyMD, &n.CreatedAt,
				&n.UpdatedAt, &deleted); err != nil {
				return serr.Wrap(err, "cannot scan deleted note row")
			}
			notes = append(notes, n)
			when = append(when, deleted.Time)
		}
		if err := rows.Err(); err != nil {
			return serr.Wrap(err, "cannot iterate deleted note rows")
		}
		return nil
	}()
	if err != nil {
		return nil, err
	}

	// The same two batched queries a live list uses. They key on note id
	// alone and never look at the note's own deleted_at, so a tombstone's
	// children load like anyone else's.
	if err := attachRefsAndTags(db, notes); err != nil {
		return nil, err
	}

	out := make([]DeletedNote, len(notes))
	for i, n := range notes {
		out[i] = DeletedNote{Note: n, DeletedAt: when[i]}
	}
	return out, nil
}

// DeletedSermons returns tombstoned sermons, most recently deleted first.
func DeletedSermons(db *sql.DB, limit int) ([]DeletedSermon, error) {
	if limit <= 0 {
		limit = DefaultDeletedLimit
	}

	rows, err := db.Query(
		`SELECT id, title, outline, draft_md, status, created_at, updated_at, deleted_at
		   FROM sermons
		  WHERE deleted_at IS NOT NULL
		  ORDER BY deleted_at DESC
		  LIMIT $1`, limit)
	if err != nil {
		return nil, serr.Wrap(err, "cannot list deleted sermons")
	}
	defer rows.Close()

	var out []DeletedSermon
	for rows.Next() {
		var s DeletedSermon
		var outline, draft sql.NullString
		var deleted sql.NullTime
		if err := rows.Scan(&s.ID, &s.Title, &outline, &draft, &s.Status,
			&s.CreatedAt, &s.UpdatedAt, &deleted); err != nil {
			return nil, serr.Wrap(err, "cannot scan deleted sermon row")
		}
		s.DraftMD = draft.String
		s.DeletedAt = deleted.Time
		// As in ListSermons: one unreadable outline must not hide the rest of
		// the list. The row still has a title and can still be restored.
		s.Outline, _ = decodeOutline(outline)
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, serr.Wrap(err, "cannot iterate deleted sermon rows")
	}
	return out, nil
}

// RestoreNote clears a note's tombstone and bumps its clock.
//
// It reports false, with no error, when no deleted note has that id: the note
// is already live (a second click, or a restore from another tab), or
// compaction has removed it, or the id was never a note. The caller tells
// those apart if it needs to; none of them is a database failure.
//
// The anchors and tag links are not touched. They were never removed by the
// delete, so the note comes back exactly as it was, less any tag deleted in
// the meantime (see the top of this file).
func RestoreNote(db *sql.DB, id string) (bool, error) {
	// The cleared tombstone travels as a bound nil, the same way ensureTag
	// revives a tag.
	res, err := db.Exec(
		`UPDATE notes SET deleted_at = $1, updated_at = $2
		  WHERE id = $3 AND deleted_at IS NOT NULL`, nil, nowUTC(), id)
	if err != nil {
		return false, serr.Wrap(err, "cannot restore note", "note", id)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, serr.Wrap(err, "cannot confirm note restore", "note", id)
	}
	return n > 0, nil
}

// RestoreSermon clears a sermon's tombstone and bumps its clock, on the same
// terms as RestoreNote.
//
// A sermon deleted while a draft was being generated is still stored with
// status "drafting": the generator's final save is refused once the row is a
// tombstone. Nothing is generating for it now, so the status is settled on the
// way back (see settledStatus), the same rule a sync import applies.
//
// A transaction because the new status depends on the row as it stands: the
// read and the write must see the same draft.
func RestoreSermon(db *sql.DB, id string) (bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return false, serr.Wrap(err, "cannot begin transaction")
	}
	defer func() { _ = tx.Rollback() }()

	var status string
	var draft sql.NullString
	err = tx.QueryRow(
		`SELECT status, draft_md FROM sermons
		  WHERE id = $1 AND deleted_at IS NOT NULL`, id).Scan(&status, &draft)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, serr.Wrap(err, "cannot read deleted sermon", "sermon", id)
	}

	if _, err := tx.Exec(
		`UPDATE sermons SET deleted_at = $1, updated_at = $2, status = $3
		  WHERE id = $4 AND deleted_at IS NOT NULL`,
		nil, nowUTC(), settledStatus(status, draft.String), id); err != nil {
		return false, serr.Wrap(err, "cannot restore sermon", "sermon", id)
	}

	if err := tx.Commit(); err != nil {
		return false, serr.Wrap(err, "cannot commit sermon restore", "sermon", id)
	}
	return true, nil
}
