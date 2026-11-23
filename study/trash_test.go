package study

import (
	"database/sql"
	"testing"

	"github.com/rohanthewiz/pbstudy/bible"
)

// TestRestoreNoteBringsItBackWhole covers the round trip the Recently deleted
// page offers: a deleted note is listed with what it will come back with, a
// restore makes it visible on every read again, anchors and tags included, and
// its clock moves past the delete so sync carries the restore.
func TestRestoreNoteBringsItBackWhole(t *testing.T) {
	db := openSyncTestDB(t)

	rom58 := bible.Ref{BookNum: 45, Chapter: 5, VerseStart: 8, VerseEnd: 8}
	id := seedNote(t, db, NoteDraft{
		Title:    "Demonstrated, not declared",
		BodyMD:   "God showed his love.",
		Refs:     []bible.Ref{rom58},
		TagNames: []string{"Grace"},
	})
	if err := DeleteNote(db, id); err != nil {
		t.Fatalf("DeleteNote() error: %v", err)
	}

	// The tombstone as the export sees it. Its updated_at is the delete's
	// time, which is the stamp the restore has to beat.
	tomb := exportedNote(t, db, id)
	if tomb.DeletedAt == nil {
		t.Fatalf("exported record after delete has no deletedAt")
	}

	deleted, err := DeletedNotes(db, 0)
	if err != nil {
		t.Fatalf("DeletedNotes() error: %v", err)
	}
	if len(deleted) != 1 || deleted[0].ID != id {
		t.Fatalf("DeletedNotes() = %+v, want just %s", deleted, id)
	}
	if d := deleted[0]; len(d.Refs) != 1 || len(d.Tags) != 1 || d.DeletedAt.IsZero() {
		t.Errorf("deleted note listed with refs %d, tags %d, deletedAt %v; "+
			"want 1, 1 and a time", len(d.Refs), len(d.Tags), d.DeletedAt)
	}

	restored, err := RestoreNote(db, id)
	if err != nil || !restored {
		t.Fatalf("RestoreNote() = %v, %v; want true, nil", restored, err)
	}

	note, err := GetNote(db, id)
	if err != nil {
		t.Fatalf("GetNote() after restore error: %v", err)
	}
	if len(note.Refs) != 1 || note.Refs[0].Ref != rom58 {
		t.Errorf("restored note refs = %+v, want [%v]", note.Refs, rom58)
	}
	if len(note.Tags) != 1 || note.Tags[0].Name != "Grace" {
		t.Errorf("restored note tags = %+v, want [Grace]", note.Tags)
	}
	if hits, err := NotesForVerse(db, 45, 5, 8); err != nil || len(hits) != 1 {
		t.Errorf("NotesForVerse() after restore = %d notes, %v; want 1", len(hits), err)
	}

	live := exportedNote(t, db, id)
	if live.DeletedAt != nil {
		t.Errorf("exported record after restore still has deletedAt %v", live.DeletedAt)
	}
	if !live.UpdatedAt.After(tomb.UpdatedAt) {
		t.Errorf("restore stamp %v is not after the delete stamp %v; "+
			"the tombstone would win on the other machine", live.UpdatedAt, tomb.UpdatedAt)
	}

	if deleted, _ := DeletedNotes(db, 0); len(deleted) != 0 {
		t.Errorf("DeletedNotes() after restore = %d, want 0", len(deleted))
	}

	// Restoring again, or restoring an id that was never there, is "nothing
	// to do", not a failure.
	if restored, err := RestoreNote(db, id); err != nil || restored {
		t.Errorf("second RestoreNote() = %v, %v; want false, nil", restored, err)
	}
	if restored, err := RestoreNote(db, "no-such-note"); err != nil || restored {
		t.Errorf("RestoreNote(unknown) = %v, %v; want false, nil", restored, err)
	}
}

// TestRestoredNoteLeavesADeletedTagDeleted pins the one way a restore is not a
// full undo, and the way out of it. DeleteTag unlinks the tag from deleted
// notes too, so the note comes back without it; the page shows that before
// the click; and typing the tag back in revives the same tag row.
func TestRestoredNoteLeavesADeletedTagDeleted(t *testing.T) {
	db := openSyncTestDB(t)

	id := seedNote(t, db, NoteDraft{
		Title: "Two tags", BodyMD: "x", TagNames: []string{"Grace", "Hope"},
	})
	grace := tagIDByName(t, db, "Grace")

	if err := DeleteNote(db, id); err != nil {
		t.Fatalf("DeleteNote() error: %v", err)
	}
	if err := DeleteTag(db, grace); err != nil {
		t.Fatalf("DeleteTag() error: %v", err)
	}

	deleted, err := DeletedNotes(db, 0)
	if err != nil || len(deleted) != 1 {
		t.Fatalf("DeletedNotes() = %d, %v; want 1", len(deleted), err)
	}
	if tags := deleted[0].Tags; len(tags) != 1 || tags[0].Name != "Hope" {
		t.Errorf("listed tags = %+v, want only Hope (Grace was deleted since)", tags)
	}

	if restored, err := RestoreNote(db, id); err != nil || !restored {
		t.Fatalf("RestoreNote() = %v, %v", restored, err)
	}
	note, err := GetNote(db, id)
	if err != nil {
		t.Fatalf("GetNote() error: %v", err)
	}
	if len(note.Tags) != 1 || note.Tags[0].Name != "Hope" {
		t.Errorf("restored tags = %+v, want only Hope", note.Tags)
	}
	if tags, _ := ListTags(db); len(tags) != 1 {
		t.Errorf("live tags after restore = %d, want 1: a restore must not revive Grace", len(tags))
	}

	// What the page tells the user to do: type it back in.
	if err := UpdateNote(db, id, NoteDraft{
		Title: note.Title, BodyMD: note.BodyMD, TagNames: []string{"Grace", "Hope"},
	}); err != nil {
		t.Fatalf("UpdateNote() error: %v", err)
	}
	if got := tagIDByName(t, db, "Grace"); got != grace {
		t.Errorf("Grace came back as %s, want its old id %s", got, grace)
	}
}

// TestRestoreSermon covers the sermon path, including a sermon deleted while
// it was being drafted: no generator is running for it after a restore, so it
// must not come back looking busy.
func TestRestoreSermon(t *testing.T) {
	db := openSyncTestDB(t)

	cases := []struct {
		name  string
		draft string
		want  string
	}{
		{"deleted mid-draft, no text yet", "", StatusOutline},
		{"deleted mid-draft, with an older draft", "An earlier draft.", StatusDrafted},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			id, err := CreateSermon(db, c.name)
			if err != nil {
				t.Fatalf("CreateSermon() error: %v", err)
			}
			if _, err := AppendSection(db, id, Section{Kind: KindPoint, Text: "One point"}); err != nil {
				t.Fatalf("AppendSection() error: %v", err)
			}
			if c.draft != "" {
				if err := SetDraft(db, id, c.draft, StatusDrafted); err != nil {
					t.Fatalf("SetDraft() error: %v", err)
				}
			}
			if err := SetStatus(db, id, StatusDrafting); err != nil {
				t.Fatalf("SetStatus() error: %v", err)
			}
			if err := DeleteSermon(db, id); err != nil {
				t.Fatalf("DeleteSermon() error: %v", err)
			}

			deleted, err := DeletedSermons(db, 0)
			if err != nil {
				t.Fatalf("DeletedSermons() error: %v", err)
			}
			if len(deleted) != 1 || deleted[0].ID != id || deleted[0].SectionCount() != 1 {
				t.Fatalf("DeletedSermons() = %+v, want just %s with its one section", deleted, id)
			}

			if restored, err := RestoreSermon(db, id); err != nil || !restored {
				t.Fatalf("RestoreSermon() = %v, %v; want true, nil", restored, err)
			}
			s, err := GetSermon(db, id)
			if err != nil {
				t.Fatalf("GetSermon() after restore error: %v", err)
			}
			if s.Status != c.want || s.DraftMD != c.draft || len(s.Outline) != 1 {
				t.Errorf("restored sermon status %q, draft %q, %d sections; want %q, %q, 1",
					s.Status, s.DraftMD, len(s.Outline), c.want, c.draft)
			}

			if restored, err := RestoreSermon(db, id); err != nil || restored {
				t.Errorf("second RestoreSermon() = %v, %v; want false, nil", restored, err)
			}
		})
	}
}

// TestSettledStatus pins the rule shared by a sync import and a restore.
func TestSettledStatus(t *testing.T) {
	cases := []struct{ status, draft, want string }{
		{StatusDrafting, "", StatusOutline},
		{StatusDrafting, "text", StatusDrafted},
		{StatusDrafting, "  \n", StatusOutline},
		{"", "text", StatusDrafted},
		{StatusOutline, "", StatusOutline},
		// A settled status is trusted even if the text disagrees; only
		// "drafting" (and a missing status) is second-guessed.
		{StatusDrafted, "", StatusDrafted},
	}
	for _, c := range cases {
		if got := settledStatus(c.status, c.draft); got != c.want {
			t.Errorf("settledStatus(%q, %q) = %q, want %q", c.status, c.draft, got, c.want)
		}
	}
}

// exportedNote is the note's sync record, as the next export would write it.
// Read through ExportNotes rather than the table, so the stamps compared are
// the ones the syncer compares.
func exportedNote(t *testing.T, db *sql.DB, id string) NoteRecord {
	t.Helper()
	recs, err := ExportNotes(db)
	if err != nil {
		t.Fatalf("ExportNotes() error: %v", err)
	}
	for _, r := range recs {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("ExportNotes() has no record for %s", id)
	return NoteRecord{}
}

// tagIDByName finds a tag row by name, tombstoned or not, so a test can check
// that a revived tag kept its id.
func tagIDByName(t *testing.T, db *sql.DB, name string) string {
	t.Helper()
	var id string
	if err := db.QueryRow(`SELECT id FROM tags WHERE name = $1`, name).Scan(&id); err != nil {
		t.Fatalf("no tag named %q: %v", name, err)
	}
	return id
}
