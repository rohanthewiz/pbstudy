package syncer

import (
	"testing"

	"github.com/rohanthewiz/pbstudy/bible"
	"github.com/rohanthewiz/pbstudy/study"
)

// TestRestorePropagates checks that an undelete travels the same way a delete
// does. The restore is made on the machine that only RECEIVED the delete, which
// is the harder direction: there the tombstone's stamp came from the other
// machine's clock, and the restore has to beat it in a file the other machine
// wrote.
func TestRestorePropagates(t *testing.T) {
	syncDir := t.TempDir()
	a := newHost(t, "A", syncDir)
	b := newHost(t, "B", syncDir)

	noteID, err := study.CreateNote(a.store.Study, study.NoteDraft{
		Title:    "Demonstrated, not declared",
		BodyMD:   "God showed his love.",
		Refs:     []bible.Ref{rom58},
		TagNames: []string{"Grace"},
	})
	if err != nil {
		t.Fatalf("A: CreateNote() error: %v", err)
	}
	sermonID, err := study.CreateSermon(a.store.Study, "The love of God")
	if err != nil {
		t.Fatalf("A: CreateSermon() error: %v", err)
	}
	if _, err := study.AppendSection(a.store.Study, sermonID,
		study.Section{Kind: study.KindPassage, Ref: john316}); err != nil {
		t.Fatalf("A: AppendSection() error: %v", err)
	}
	a.run(t)
	b.run(t)

	// --- deleted on A, and B learns of it ---------------------------------
	if err := study.DeleteNote(a.store.Study, noteID); err != nil {
		t.Fatalf("A: DeleteNote() error: %v", err)
	}
	if err := study.DeleteSermon(a.store.Study, sermonID); err != nil {
		t.Fatalf("A: DeleteSermon() error: %v", err)
	}
	a.run(t)
	b.run(t)

	if _, err := study.GetNote(b.store.Study, noteID); err == nil {
		t.Fatalf("B: note still live after the delete propagated")
	}
	deleted, err := study.DeletedNotes(b.store.Study, 0)
	if err != nil || len(deleted) != 1 {
		t.Fatalf("B: DeletedNotes() = %d, %v; want the imported tombstone", len(deleted), err)
	}

	// --- restored on B, and A gets it back -------------------------------
	if ok, err := study.RestoreNote(b.store.Study, noteID); err != nil || !ok {
		t.Fatalf("B: RestoreNote() = %v, %v", ok, err)
	}
	if ok, err := study.RestoreSermon(b.store.Study, sermonID); err != nil || !ok {
		t.Fatalf("B: RestoreSermon() = %v, %v", ok, err)
	}
	b.run(t)
	a.run(t)

	note, err := study.GetNote(a.store.Study, noteID)
	if err != nil {
		t.Fatalf("A: note did not come back: %v", err)
	}
	if len(note.Refs) != 1 || note.Refs[0].Ref != rom58 {
		t.Errorf("A: restored note refs = %+v, want [%v]", note.Refs, rom58)
	}
	if len(note.Tags) != 1 || note.Tags[0].Name != "Grace" {
		t.Errorf("A: restored note tags = %+v, want [Grace]", note.Tags)
	}
	sermon, err := study.GetSermon(a.store.Study, sermonID)
	if err != nil {
		t.Fatalf("A: sermon did not come back: %v", err)
	}
	if len(sermon.Outline) != 1 || sermon.Outline[0].Ref != john316 {
		t.Errorf("A: restored outline = %+v, want one passage at %v", sermon.Outline, john316)
	}

	// A settled state: one more pass each way moves nothing.
	if rep := a.run(t); rep.Imported() != 0 || rep.Exported() != 0 {
		t.Errorf("A: a pass after convergence moved %d in, %d out; want 0, 0",
			rep.Imported(), rep.Exported())
	}
}
