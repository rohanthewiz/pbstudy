package syncer

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rohanthewiz/pbstudy/study"
)

// These tests pin what applyBatch promises in exchange for applying a folder
// in one transaction (N-032): the per-record behaviour of the old
// one-commit-per-record import is unchanged, and the writer lock is taken only
// when there is something to write.

// TestApplyBatchIsolatesEachRecord drives applyBatch with hand-written apply
// functions, so each branch of the savepoint dance is exercised on purpose:
//
//	bad    writes a row, then runs a statement that fails at execution, which
//	       leaves the block aborted (a parse error would not)
//	after  must still land, which it can only do if the savepoint rollback
//	       cleared the aborted state
//	noop   writes a row and reports it changed nothing; the row must not stay
//	good   lands
//
// The records are applied in slice order, so "after" deliberately follows
// "bad": a failure at the end of the batch would prove nothing about recovery.
func TestApplyBatchIsolatesEachRecord(t *testing.T) {
	h := newHost(t, "A", t.TempDir())
	db := h.store.Study

	insert := func(tx *sql.Tx, id string) error {
		_, err := tx.Exec(
			`INSERT INTO notes (id, title, body_md, created_at, updated_at)
			 VALUES ($1, $2, '', $3, $3)`, id, "title "+id, time.Now().UTC())
		return err
	}

	recs := []study.NoteRecord{{ID: "bad"}, {ID: "after"}, {ID: "noop"}, {ID: "good"}}
	apply := func(tx *sql.Tx, rec study.NoteRecord) (applied, error) {
		if err := insert(tx, rec.ID); err != nil {
			return applied{}, err
		}
		switch rec.ID {
		case "bad":
			_, err := tx.Exec(`INSERT INTO no_such_table (id) VALUES ($1)`, rec.ID)
			if err == nil {
				t.Fatal("the failing statement succeeded; the test no longer exercises an aborted block")
			}
			return applied{}, err
		case "noop":
			return applied{}, nil
		}
		return applied{Yes: true, Note: "applied " + rec.ID}, nil
	}

	var rep EntityReport
	applyBatch(db, "notes", recs, apply, &rep)

	if rep.Imported != 2 || rep.Skipped != 1 || len(rep.Problems) != 1 {
		t.Fatalf("imported %d, skipped %d, problems %v; want 2, 1, one problem",
			rep.Imported, rep.Skipped, rep.Problems)
	}
	if !strings.Contains(rep.Problems[0], "no such table") {
		t.Errorf("problem = %q; want the failing record's own error", rep.Problems[0])
	}
	if got := strings.Join(rep.Notes, "; "); got != "applied after; applied good" {
		t.Errorf("notes = %q; want one per record that landed, in order", got)
	}

	for id, want := range map[string]bool{"bad": false, "after": true, "noop": false, "good": true} {
		if got := noteExists(t, db, id); got != want {
			t.Errorf("note %q exists = %v; want %v", id, got, want)
		}
	}
}

// TestApplyBatchReportsAnUnfinishedBatch covers the one way a batch is lost
// whole: a statement of the batch's own (here a savepoint) fails, so nothing
// already staged may be committed or counted.
//
// The failure is forced by having an apply function release the savepoint
// itself, so applyBatch's own RELEASE names one that no longer exists, which
// fails the block.
func TestApplyBatchReportsAnUnfinishedBatch(t *testing.T) {
	h := newHost(t, "A", t.TempDir())
	db := h.store.Study

	apply := func(tx *sql.Tx, rec study.NoteRecord) (applied, error) {
		if _, err := tx.Exec(
			`INSERT INTO notes (id, title, body_md, created_at, updated_at)
			 VALUES ($1, '', '', $2, $2)`, rec.ID, time.Now().UTC()); err != nil {
			return applied{}, err
		}
		if rec.ID == "second" {
			if _, err := tx.Exec("RELEASE SAVEPOINT " + savepoint); err != nil {
				return applied{}, errors.New("test setup: " + err.Error())
			}
		}
		return applied{Yes: true}, nil
	}

	var rep EntityReport
	applyBatch(db, "notes", []study.NoteRecord{{ID: "first"}, {ID: "second"}}, apply, &rep)

	if rep.Imported != 0 || len(rep.Problems) != 1 {
		t.Fatalf("imported %d, problems %v; want 0 and one problem", rep.Imported, rep.Problems)
	}
	if !strings.Contains(rep.Problems[0], "None of them were imported") {
		t.Errorf("problem = %q; want it to say the batch was not imported", rep.Problems[0])
	}
	if noteExists(t, db, "first") {
		t.Error(`note "first" was committed although its batch was abandoned`)
	}
}

// TestImportSQLFailureFailsAlone is the same isolation through the real
// import path, with a failure the real apply functions can hit: an incoming
// tag renamed to a name another local tag already holds, which the unique
// index on tags.name rejects at execution.
func TestImportSQLFailureFailsAlone(t *testing.T) {
	syncDir := t.TempDir()
	h := newHost(t, "A", syncDir)
	db := h.store.Study

	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, rec := range []study.TagRecord{
		{ID: "t0-grace", Name: "Grace", UpdatedAt: old},
		{ID: "t1-hope", Name: "Hope", UpdatedAt: old},
	} {
		if _, err := study.ApplyTag(db, rec); err != nil {
			t.Fatalf("seeding tag %s: %v", rec.Name, err)
		}
	}

	// Files apply in name order: the colliding rename first, then a new tag
	// that has to land after the block failed underneath it.
	tagDir := filepath.Join(syncDir, "tags")
	for _, rec := range []study.TagRecord{
		{ID: "t1-hope", Name: "Grace", UpdatedAt: old.Add(time.Hour)},
		{ID: "t2-faith", Name: "Faith", UpdatedAt: old.Add(time.Hour)},
	} {
		rec.Kind, rec.V = study.SyncKindTag, study.SyncVersion
		if err := writeRecord(tagDir, rec); err != nil {
			t.Fatal(err)
		}
	}

	rep, err := h.sync.ImportAll()
	if err != nil {
		t.Fatalf("ImportAll() error: %v", err)
	}
	tags := entity(t, rep, study.SyncKindTag)
	if tags.Imported != 1 || len(tags.Problems) != 1 {
		t.Fatalf("tags imported %d, problems %v; want 1 and the rename's failure",
			tags.Imported, tags.Problems)
	}

	if tag, err := study.GetTag(db, "t1-hope"); err != nil || tag.Name != "Hope" {
		t.Errorf("t1-hope = %+v, %v; want it still named Hope", tag, err)
	}
	if tag, err := study.GetTag(db, "t2-faith"); err != nil || tag.Name != "Faith" {
		t.Errorf("t2-faith = %+v, %v; want it imported", tag, err)
	}
}

// TestImportTakesTheWriterLockOnlyWhenDue pins the claim that an import with
// nothing to write never opens a transaction, so the routine startup import
// cannot hold up a save. bytdb runs one writable transaction at a time, so a
// transaction the test holds open blocks any import that tries to write.
//
// The second half is the control: once a file is newer, the import must wait
// for that same held transaction. Without it, the first half would also pass
// if holding a transaction stopped blocking writers, and would then prove
// nothing.
func TestImportTakesTheWriterLockOnlyWhenDue(t *testing.T) {
	syncDir := t.TempDir()
	h := newHost(t, "A", syncDir)
	db := h.store.Study

	id, err := study.CreateNote(db, study.NoteDraft{Title: "Current", BodyMD: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.sync.ExportAll(); err != nil {
		t.Fatal(err)
	}

	blocker, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blocker.Rollback() }()

	importAsync := func() <-chan Report {
		done := make(chan Report, 1)
		go func() {
			rep, err := h.sync.ImportAll()
			if err != nil {
				t.Errorf("ImportAll() error: %v", err)
			}
			done <- rep
		}()
		return done
	}

	// Nothing due: must finish although the writer lock is held elsewhere.
	select {
	case rep := <-importAsync():
		if n := entity(t, rep, study.SyncKindNote); n.Skipped != 1 || n.Imported != 0 {
			t.Errorf("notes skipped %d, imported %d; want 1, 0", n.Skipped, n.Imported)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("an import with nothing due waited on the writer lock")
	}

	// Something due: must wait for the held transaction, then land.
	recs, err := study.ExportNotes(db)
	if err != nil || len(recs) != 1 {
		t.Fatalf("ExportNotes() = %d records, %v", len(recs), err)
	}
	rec := recs[0]
	rec.Title, rec.UpdatedAt = "Edited elsewhere", rec.UpdatedAt.Add(time.Minute)
	if err := writeRecord(filepath.Join(syncDir, "notes"), rec); err != nil {
		t.Fatal(err)
	}

	done := importAsync()
	select {
	case <-done:
		t.Fatal("an import with a record due did not wait for the held transaction; " +
			"the first half of this test no longer proves anything")
	case <-time.After(200 * time.Millisecond):
	}
	if err := blocker.Rollback(); err != nil {
		t.Fatal(err)
	}
	select {
	case rep := <-done:
		if n := entity(t, rep, study.SyncKindNote); n.Imported != 1 {
			t.Errorf("notes imported %d once the lock was free; want 1", n.Imported)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the import did not finish after the writer lock was released")
	}
	if note, err := study.GetNote(db, id); err != nil || note.Title != "Edited elsewhere" {
		t.Errorf("note = %q, %v; want the incoming edit", note.Title, err)
	}
}

// noteExists reports whether a notes row with this id is present.
func noteExists(t *testing.T, db *sql.DB, id string) bool {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM notes WHERE id = $1`, id).Scan(&n); err != nil {
		t.Fatalf("counting note %q: %v", id, err)
	}
	return n > 0
}

// entity picks one entity's line out of a report.
func entity(t *testing.T, rep Report, kind string) EntityReport {
	t.Helper()
	for _, e := range rep.Entities {
		if e.Kind == kind {
			return e
		}
	}
	t.Fatalf("report has no %s entity", kind)
	return EntityReport{}
}
