package study

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rohanthewiz/pbstudy/bible"
)

// TestCompareNotes covers each state and the order they are listed in, from
// hand-built records so every case is explicit.
func TestCompareNotes(t *testing.T) {
	t0 := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	gone := t0.Add(48 * time.Hour)
	rom58 := bible.Ref{BookNum: 45, Chapter: 5, VerseStart: 8, VerseEnd: 8}

	base := func(id, title string) NoteRecord {
		return NoteRecord{ID: id, Title: title, BodyMD: "body", Refs: []bible.Ref{rom58},
			Tags: []string{"Grace"}, UpdatedAt: t0}
	}

	then := []NoteRecord{
		base("same", "Unchanged"),
		base("text", "Text edited"),
		base("tags", "Tags edited"),
		base("tomb", "Deleted since"),
		base("purged", "Purged since"),
		// Already a tombstone in the snapshot: nothing to recover here.
		func() NoteRecord { r := base("old-tomb", "Old"); r.DeletedAt = &t0; return r }(),
	}

	nowText := base("text", "Text edited")
	nowText.BodyMD = "rewritten"
	nowText.UpdatedAt = t0.Add(3 * time.Hour)
	nowTags := base("tags", "Tags edited")
	nowTags.Tags = []string{"Faith", "Grace"}
	nowTags.UpdatedAt = t0.Add(5 * time.Hour) // newer than the text edit: listed first
	nowTomb := base("tomb", "Deleted since")
	nowTomb.DeletedAt = &gone
	nowTomb.UpdatedAt = gone
	// Same content under a newer clock (a no-op save, or the other
	// machine's identical copy arriving): still "same".
	nowSame := base("same", "Unchanged")
	nowSame.UpdatedAt = t0.Add(time.Hour)

	now := []NoteRecord{nowSame, nowText, nowTags, nowTomb, base("created", "Created since")}

	got := CompareNotes(then, now)

	type row struct {
		id    string
		state VersionState
		diffs []string
	}
	var rows []row
	for _, v := range got {
		rows = append(rows, row{v.Then.ID, v.State, v.Diffs})
	}
	want := []row{
		{"tags", VersionChanged, []string{"tags"}},
		{"text", VersionChanged, []string{"text"}},
		{"tomb", VersionDeleted, nil},   // live tombstone, newer stamp first
		{"purged", VersionDeleted, nil}, // no live row at all
		{"same", VersionSame, nil},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("CompareNotes() =\n  %+v\nwant\n  %+v", rows, want)
	}
	for _, v := range got {
		if v.Then.ID == "purged" && v.Now != nil {
			t.Errorf("purged note has a live record: %+v", v.Now)
		}
	}
}

// TestRestoreNoteVersionReplaces is the case the snapshot browser exists for:
// a note was overwritten, the snapshot still has the old text, and replacing
// puts the old text back under a clock newer than the overwrite, so sync
// carries it out. A tag deleted since stays deleted.
func TestRestoreNoteVersionReplaces(t *testing.T) {
	db := openSyncTestDB(t)

	rom58 := bible.Ref{BookNum: 45, Chapter: 5, VerseStart: 8, VerseEnd: 8}
	id := seedNote(t, db, NoteDraft{
		Title:    "Demonstrated, not declared",
		BodyMD:   "The text that will be lost.",
		Refs:     []bible.Ref{rom58},
		TagNames: []string{"Grace", "Faith"},
	})
	then := exportedNote(t, db, id) // what a snapshot taken now would hold

	if err := UpdateNote(db, id, NoteDraft{
		Title:    "Demonstrated, not declared",
		BodyMD:   "The text that replaced it.",
		Refs:     []bible.Ref{rom58},
		TagNames: []string{"Grace", "Faith"},
	}); err != nil {
		t.Fatalf("UpdateNote() error: %v", err)
	}
	if err := DeleteTag(db, tagIDByName(t, db, "Faith")); err != nil {
		t.Fatalf("DeleteTag() error: %v", err)
	}
	overwritten := exportedNote(t, db, id)

	lost, err := LostTags(db, then.Tags)
	if err != nil || !reflect.DeepEqual(lost, []string{"Faith"}) {
		t.Fatalf("LostTags() = %v, %v; want [Faith]", lost, err)
	}

	gotID, err := RestoreNoteVersion(db, then, false)
	if err != nil {
		t.Fatalf("RestoreNoteVersion() error: %v", err)
	}
	if gotID != id {
		t.Errorf("replace wrote id %s, want the note's own %s", gotID, id)
	}

	after := exportedNote(t, db, id)
	if after.BodyMD != "The text that will be lost." {
		t.Errorf("body = %q, want the snapshot's", after.BodyMD)
	}
	if !after.UpdatedAt.After(overwritten.UpdatedAt) {
		t.Errorf("restored clock %v is not newer than the overwrite %v; sync would undo it",
			after.UpdatedAt, overwritten.UpdatedAt)
	}
	if !after.CreatedAt.Equal(then.CreatedAt) {
		t.Errorf("created_at moved from %v to %v on a replace", then.CreatedAt, after.CreatedAt)
	}
	if !reflect.DeepEqual(after.Tags, []string{"Grace"}) {
		t.Errorf("tags = %v, want [Grace]: a tag deleted since must stay deleted", after.Tags)
	}
	if !reflect.DeepEqual(after.Refs, []bible.Ref{rom58}) {
		t.Errorf("refs = %v, want [%v]", after.Refs, rom58)
	}
	var deleted bool
	if err := db.QueryRow(`SELECT deleted_at IS NOT NULL FROM tags WHERE name = 'Faith'`).
		Scan(&deleted); err != nil || !deleted {
		t.Errorf("Faith was revived by the restore (deleted=%v, err=%v)", deleted, err)
	}
}

// TestRestoreNoteVersionUndeletes: a note deleted since comes back under its
// own id, and one purged since (no row at all) is inserted.
func TestRestoreNoteVersionUndeletes(t *testing.T) {
	db := openSyncTestDB(t)

	id := seedNote(t, db, NoteDraft{Title: "Kept", BodyMD: "kept"})
	then := exportedNote(t, db, id)
	if err := DeleteNote(db, id); err != nil {
		t.Fatalf("DeleteNote() error: %v", err)
	}
	if _, err := RestoreNoteVersion(db, then, false); err != nil {
		t.Fatalf("RestoreNoteVersion() error: %v", err)
	}
	if n, err := GetNote(db, id); err != nil || n.BodyMD != "kept" {
		t.Errorf("GetNote() after undelete = %+v, %v", n, err)
	}

	// Purged: the snapshot's record is all that is left.
	purged := then
	purged.ID = "00000000-0000-4000-8000-000000000001"
	if _, err := RestoreNoteVersion(db, purged, false); err != nil {
		t.Fatalf("RestoreNoteVersion(purged) error: %v", err)
	}
	if _, err := GetNote(db, purged.ID); err != nil {
		t.Errorf("purged note was not inserted: %v", err)
	}
}

// TestRestoreNoteVersionAsCopy: a copy is a second note; the live one is
// untouched.
func TestRestoreNoteVersionAsCopy(t *testing.T) {
	db := openSyncTestDB(t)

	id := seedNote(t, db, NoteDraft{Title: "Original", BodyMD: "old"})
	then := exportedNote(t, db, id)
	if err := UpdateNote(db, id, NoteDraft{Title: "Original", BodyMD: "new"}); err != nil {
		t.Fatalf("UpdateNote() error: %v", err)
	}

	then.Title = "Original (snapshot 1 Nov 2026)"
	copyID, err := RestoreNoteVersion(db, then, true)
	if err != nil {
		t.Fatalf("RestoreNoteVersion(copy) error: %v", err)
	}
	if copyID == id || copyID == "" {
		t.Fatalf("copy id = %q, want a fresh one", copyID)
	}

	live, _ := GetNote(db, id)
	cp, err := GetNote(db, copyID)
	if err != nil {
		t.Fatalf("GetNote(copy) error: %v", err)
	}
	if live.BodyMD != "new" {
		t.Errorf("live body = %q; a copy must leave it alone", live.BodyMD)
	}
	if cp.BodyMD != "old" || !strings.Contains(cp.Title, "snapshot") {
		t.Errorf("copy = %q / %q, want the snapshot body under the given title", cp.Title, cp.BodyMD)
	}
}

// TestCompareAndRestoreSermon: the sermon half, end to end on one database.
func TestCompareAndRestoreSermon(t *testing.T) {
	db := openSyncTestDB(t)

	id, err := CreateSermon(db, "The love of God")
	if err != nil {
		t.Fatalf("CreateSermon() error: %v", err)
	}
	if _, err := AppendSection(db, id, Section{Kind: KindPoint, Text: "God loved first"}); err != nil {
		t.Fatalf("AppendSection() error: %v", err)
	}
	if err := SetDraft(db, id, "The draft that will be lost.", StatusDrafted); err != nil {
		t.Fatalf("SetDraft() error: %v", err)
	}
	then, err := ExportSermons(db)
	if err != nil {
		t.Fatalf("ExportSermons() error: %v", err)
	}

	if err := SetDraft(db, id, "A worse draft.", StatusDrafted); err != nil {
		t.Fatalf("SetDraft() error: %v", err)
	}
	now, err := ExportSermons(db)
	if err != nil {
		t.Fatalf("ExportSermons() error: %v", err)
	}

	vs := CompareSermons(then, now)
	if len(vs) != 1 || vs[0].State != VersionChanged || !reflect.DeepEqual(vs[0].Diffs, []string{"draft"}) {
		t.Fatalf("CompareSermons() = %+v, want one changed in [draft]", vs)
	}

	if _, err := RestoreSermonVersion(db, vs[0].Then, false); err != nil {
		t.Fatalf("RestoreSermonVersion() error: %v", err)
	}
	got, err := GetSermon(db, id)
	if err != nil {
		t.Fatalf("GetSermon() error: %v", err)
	}
	if got.DraftMD != "The draft that will be lost." || len(got.Outline) != 1 {
		t.Errorf("restored sermon = %q with %d sections", got.DraftMD, len(got.Outline))
	}
	if !got.UpdatedAt.After(vs[0].Now.UpdatedAt) {
		t.Errorf("restored clock %v is not newer than %v", got.UpdatedAt, vs[0].Now.UpdatedAt)
	}
}
