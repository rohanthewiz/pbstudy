package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rohanthewiz/pbstudy/cfg"
)

// TestListSnapshots: pbstudy's own names newest first, then anything else by
// name; sidecars, temp copies and folders are not snapshots.
func TestListSnapshots(t *testing.T) {
	dir := t.TempDir()
	touch(t, dir,
		"study-20261101-090000.bytdb",
		"study-20261103-090000.bytdb",
		"study-20261102-090000.bytdb",
		"study-20261103-090000.250.bytdb", // millisecond form, same second as a legacy name
		"study-before-reorg.bytdb",
		"study-20261101-090000 2.bytdb",
		"study-20261103-090000.bytdb.lock",
		"study-20261104-090000.bytdb.backup-tmp",
		"notes.txt",
	)
	if err := os.Mkdir(filepath.Join(dir, "old.bytdb"), 0o700); err != nil {
		t.Fatal(err)
	}

	got, err := ListSnapshots(dir)
	if err != nil {
		t.Fatalf("ListSnapshots() error: %v", err)
	}
	var names []string
	for _, f := range got {
		names = append(names, f.Name)
	}
	want := []string{
		"study-20261103-090000.250.bytdb",
		"study-20261103-090000.bytdb",
		"study-20261102-090000.bytdb",
		"study-20261101-090000.bytdb",
		"study-20261101-090000 2.bytdb",
		"study-before-reorg.bytdb",
	}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("ListSnapshots() = %v\nwant %v", names, want)
	}
	if !got[0].Taken.Equal(time.Date(2026, 11, 3, 9, 0, 0, 250_000_000, time.UTC)) {
		t.Errorf("Taken = %v, want the stamp in the name", got[0].Taken)
	}
	if !got[1].Taken.Equal(time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("legacy Taken = %v, want the stamp in the name", got[1].Taken)
	}
	if !got[4].Taken.IsZero() {
		t.Errorf("a conflict copy's Taken = %v, want zero", got[4].Taken)
	}

	if files, err := ListSnapshots(filepath.Join(dir, "missing")); err != nil || files != nil {
		t.Errorf("ListSnapshots(missing) = %v, %v; want nil, nil", files, err)
	}
}

// TestSnapshotPathRefusesEscapes: the name comes from a URL, so anything but a
// plain *.bytdb file directly in the folder is refused.
func TestSnapshotPathRefusesEscapes(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "backups")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	touch(t, dir, "study-20261101-090000.bytdb", "study-20261101-090000 2.bytdb", "notes.txt")
	touch(t, root, "outside.bytdb")
	if err := os.Mkdir(filepath.Join(dir, "sub.bytdb"), 0o700); err != nil {
		t.Fatal(err)
	}

	for _, ok := range []string{"study-20261101-090000.bytdb", "study-20261101-090000 2.bytdb"} {
		if _, err := SnapshotPath(dir, ok); err != nil {
			t.Errorf("SnapshotPath(%q) error: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", ".", "..", "../outside.bytdb", "sub.bytdb", "notes.txt",
		"missing.bytdb", `..\outside.bytdb`, "/etc/passwd", filepath.Join(root, "outside.bytdb"),
	} {
		if _, err := SnapshotPath(dir, bad); !errors.Is(err, ErrNoSnapshot) {
			t.Errorf("SnapshotPath(%q) error = %v, want ErrNoSnapshot", bad, err)
		}
	}
	if _, err := SnapshotPath("", "study-20261101-090000.bytdb"); !errors.Is(err, ErrNoSnapshot) {
		t.Errorf("SnapshotPath with no folder error = %v, want ErrNoSnapshot", err)
	}
}

// TestOpenSnapshotLeavesTheFileAlone: opening a snapshot must not change it
// or leave anything beside it, since it sits in a synced folder.
func TestOpenSnapshotLeavesTheFileAlone(t *testing.T) {
	st := openTestStore(t)
	insertNote(t, st, "n1", "First")

	dir := t.TempDir()
	path, err := st.BackupStudy(dir)
	if err != nil {
		t.Fatalf("BackupStudy() error: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	snap, err := OpenSnapshot(path)
	if err != nil {
		t.Fatalf("OpenSnapshot() error: %v", err)
	}
	counts, err := snap.Count()
	if err != nil || counts.Notes != 1 {
		t.Errorf("Count() = %+v, %v; want 1 note", counts, err)
	}
	// A write to the copy stays in the copy.
	if _, err := snap.Study.Exec(`DELETE FROM notes`); err != nil {
		t.Fatalf("write to the copy failed: %v", err)
	}
	copyDir := snap.dir
	if err := snap.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("the snapshot file changed while open")
	}
	if got := listDir(t, dir); !reflect.DeepEqual(got, []string{filepath.Base(path)}) {
		t.Errorf("backups folder holds %v, want only the snapshot", got)
	}
	if _, err := os.Stat(copyDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the private copy %s survived Close (err=%v)", copyDir, err)
	}
}

// TestOpenSnapshotRefusesGarbage: a file that is not a database is an error,
// and the temporary copy does not outlive it.
func TestOpenSnapshotRefusesGarbage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "study-20261101-090000.bytdb")
	if err := os.WriteFile(path, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if snap, err := OpenSnapshot(path); err == nil {
		_ = snap.Close()
		t.Fatalf("OpenSnapshot() of garbage succeeded")
	}

	// A real bytdb file that is not a study database: the scripture cache,
	// named by mistake. It opens; it must still be refused.
	st := openTestStore(t)
	if snap, err := OpenSnapshot(st.cfg.BibleDBPath()); err == nil {
		_ = snap.Close()
		t.Errorf("OpenSnapshot(bible.bytdb) succeeded")
	}
}

// TestRestoreStudy runs the whole command path on real files: the snapshot
// replaces the database, the old one is kept and can itself be restored, a
// running store blocks it, and a bad snapshot changes nothing.
func TestRestoreStudy(t *testing.T) {
	conf := cfg.Config{DataDir: t.TempDir()}
	st, err := Open(conf)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	insertNote(t, st, "n1", "In the snapshot")
	snapPath, err := st.BackupStudy(t.TempDir())
	if err != nil {
		t.Fatalf("BackupStudy() error: %v", err)
	}
	insertNote(t, st, "n2", "Added after")

	// --- refused while the data directory is in use -----------------------
	if _, err := RestoreStudy(conf, snapPath, time.Now()); err == nil {
		t.Fatalf("RestoreStudy() succeeded while the store was open")
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	// --- refused: not a database; the live file is untouched ---------------
	liveBefore, _ := os.ReadFile(conf.StudyDBPath())
	garbage := filepath.Join(t.TempDir(), "garbage.bytdb")
	if err := os.WriteFile(garbage, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreStudy(conf, garbage, time.Now()); err == nil {
		t.Fatalf("RestoreStudy(garbage) succeeded")
	}
	if liveAfter, _ := os.ReadFile(conf.StudyDBPath()); !bytes.Equal(liveBefore, liveAfter) {
		t.Errorf("a refused restore changed the live database")
	}
	// --- refused: the live file itself -------------------------------------
	if _, err := RestoreStudy(conf, conf.StudyDBPath(), time.Now()); err == nil {
		t.Errorf("RestoreStudy(live file) succeeded")
	}
	for _, name := range listDir(t, conf.DataDir) {
		if strings.Contains(name, "restoring") || strings.Contains(name, "before-restore") {
			t.Errorf("a refused restore left %s in the data directory", name)
		}
	}

	// --- the real thing ----------------------------------------------------
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	res, err := RestoreStudy(conf, snapPath, now)
	if err != nil {
		t.Fatalf("RestoreStudy() error: %v", err)
	}
	if res.Counts.Notes != 1 {
		t.Errorf("Counts.Notes = %d, want 1", res.Counts.Notes)
	}
	wantAside := conf.StudyDBPath() + ".before-restore-20261130-100000.000"
	if res.SetAside != wantAside {
		t.Errorf("SetAside = %q, want %q", res.SetAside, wantAside)
	}
	for _, name := range listDir(t, conf.DataDir) {
		if strings.Contains(name, "restoring") {
			t.Errorf("the staged copy %s was left behind", name)
		}
	}

	st, err = Open(conf)
	if err != nil {
		t.Fatalf("Open() after restore error: %v", err)
	}
	if got := noteTitles(t, st); !reflect.DeepEqual(got, []string{"In the snapshot"}) {
		t.Errorf("after restore, notes = %v; want only the snapshot's", got)
	}
	_ = st.Close()

	// --- and back again, from the copy it kept ----------------------------
	if _, err := RestoreStudy(conf, res.SetAside, now.Add(time.Minute)); err != nil {
		t.Fatalf("RestoreStudy(set-aside) error: %v", err)
	}
	st, err = Open(conf)
	if err != nil {
		t.Fatalf("Open() after second restore error: %v", err)
	}
	defer func() { _ = st.Close() }()
	if got := noteTitles(t, st); !reflect.DeepEqual(got, []string{"Added after", "In the snapshot"}) {
		t.Errorf("after undoing the restore, notes = %v; want both", got)
	}
}

func insertNote(t *testing.T, st *Store, id, title string) {
	t.Helper()
	now := time.Now().UTC()
	if _, err := st.Study.Exec(
		`INSERT INTO notes (id, title, body_md, created_at, updated_at) VALUES ($1, $2, '', $3, $3)`,
		id, title, now); err != nil {
		t.Fatalf("insert note %s: %v", id, err)
	}
}

func noteTitles(t *testing.T, st *Store) []string {
	t.Helper()
	rows, err := st.Study.Query(`SELECT title FROM notes ORDER BY title`)
	if err != nil {
		t.Fatalf("query notes: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
