package syncer

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/rohanthewiz/pbstudy/bible"
	"github.com/rohanthewiz/pbstudy/cfg"
	"github.com/rohanthewiz/pbstudy/store"
	"github.com/rohanthewiz/pbstudy/study"
)

// TestSnapshotRecoversALostOfflineEdit is the case the daily snapshots exist
// for (N-008), followed through both ways back (N-030):
//
//	A and B both edit note N while offline; B's edit is later.
//	B syncs first. A starts: snapshot (holds A's text), then import → A loses its text.
//
//	whole-file restore on A  → the next import puts B's text straight back
//	per-note restore on A    → A's text, under a new clock, wins on A and on B
//
// The first half pins down why the browser exists; the second, that it works.
func TestSnapshotRecoversALostOfflineEdit(t *testing.T) {
	syncDir := t.TempDir()
	backups := filepath.Join(syncDir, "backups")

	confA := cfg.Config{DataDir: t.TempDir(), SyncDir: syncDir}
	a := openHostAt(t, "A", confA)
	b := newHost(t, "B", syncDir)

	id, err := study.CreateNote(a.store.Study, study.NoteDraft{
		Title: "Demonstrated, not declared", BodyMD: "first draft", Refs: []bible.Ref{rom58},
	})
	if err != nil {
		t.Fatalf("A: CreateNote() error: %v", err)
	}
	a.run(t)
	b.run(t)

	// --- both edit offline, B later -----------------------------------------
	edit := func(h *host, body string) {
		t.Helper()
		if err := study.UpdateNote(h.store.Study, id, study.NoteDraft{
			Title: "Demonstrated, not declared", BodyMD: body, Refs: []bible.Ref{rom58},
		}); err != nil {
			t.Fatalf("%s: UpdateNote() error: %v", h.name, err)
		}
	}
	edit(a, "A's offline edit")
	time.Sleep(2 * time.Millisecond) // B's clock must be strictly later
	edit(b, "B's offline edit")
	b.run(t)

	// --- A starts: snapshot first (as serve does), then the import ---------
	snapPath, err := a.store.BackupStudy(backups)
	if err != nil {
		t.Fatalf("A: BackupStudy() error: %v", err)
	}
	a.run(t)
	if got := noteBody(t, a, id); got != "B's offline edit" {
		t.Fatalf("A after import = %q; the scenario needs A's edit to have lost", got)
	}

	// --- way back 1: the whole file. Undone by the next import. ------------
	if err := a.store.Close(); err != nil {
		t.Fatalf("A: Close() error: %v", err)
	}
	if _, err := store.RestoreStudy(confA, snapPath, time.Now()); err != nil {
		t.Fatalf("RestoreStudy() error: %v", err)
	}
	a = openHostAt(t, "A", confA)
	if got := noteBody(t, a, id); got != "A's offline edit" {
		t.Fatalf("A right after the whole restore = %q, want its own edit", got)
	}
	a.run(t)
	if got := noteBody(t, a, id); got != "B's offline edit" {
		t.Errorf("A after the whole restore and a sync = %q; expected the newer file "+
			"to win again, which is why the per-note restore exists", got)
	}

	// --- way back 2: the one note, as a new edit ---------------------------
	snap, err := store.OpenSnapshot(snapPath)
	if err != nil {
		t.Fatalf("OpenSnapshot() error: %v", err)
	}
	defer func() { _ = snap.Close() }()

	versions, err := study.NoteVersions(snap.Study, a.store.Study)
	if err != nil {
		t.Fatalf("NoteVersions() error: %v", err)
	}
	if len(versions) != 1 || versions[0].State != study.VersionChanged {
		t.Fatalf("NoteVersions() = %+v, want the note listed as changed", versions)
	}
	if _, err := study.RestoreNoteVersion(a.store.Study, versions[0].Then, false); err != nil {
		t.Fatalf("RestoreNoteVersion() error: %v", err)
	}

	a.run(t)
	b.run(t)
	for _, h := range []*host{a, b} {
		if got := noteBody(t, h, id); got != "A's offline edit" {
			t.Errorf("%s after the per-note restore = %q, want A's edit back", h.name, got)
		}
	}
}

// openHostAt is newHost over a given data directory, so a test can close the
// store, restore its database, and open it again.
func openHostAt(t *testing.T, name string, conf cfg.Config) *host {
	t.Helper()

	st, err := store.Open(conf)
	if err != nil {
		t.Fatalf("%s: store.Open() error: %v", name, err)
	}
	t.Cleanup(func() { _ = st.Close() })

	s, err := New(st.Study, conf.SyncDir)
	if err != nil {
		t.Fatalf("%s: syncer.New() error: %v", name, err)
	}
	return &host{name: name, store: st, sync: s}
}

func noteBody(t *testing.T, h *host, id string) string {
	t.Helper()
	n, err := study.GetNote(h.store.Study, id)
	if err != nil {
		t.Fatalf("%s: GetNote() error: %v", h.name, err)
	}
	return n.BodyMD
}
