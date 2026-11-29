package store

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"
)

// touch creates empty files in dir. Pruning and age checks work from names
// alone, so a placeholder stands in for a real snapshot.
func touch(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatalf("WriteFile(%s) error: %v", n, err)
		}
	}
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir() error: %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// TestPruneBackupsKeepsNewestAndLeavesForeignFiles: only names BackupStudy
// mints are counted or deleted; everything else in the folder is the user's
// or the sync daemon's and must survive.
func TestPruneBackupsKeepsNewestAndLeavesForeignFiles(t *testing.T) {
	dir := t.TempDir()
	touch(t, dir,
		"study-20261101-090000.bytdb",
		"study-20261102-090000.bytdb",
		"study-20261102-090000.bytdb.lock", // stale sidecar of a pruned file
		"study-20261103-090000.bytdb",
		"study-20261104-090000.bytdb",
		"study-before-reorg.bytdb",      // renamed keepsake
		"study-20261101-090000 2.bytdb", // sync conflict copy
		"notes.txt",
	)

	removed, err := PruneBackups(dir, 2)
	if err != nil {
		t.Fatalf("PruneBackups() error: %v", err)
	}
	wantRemoved := []string{"study-20261101-090000.bytdb", "study-20261102-090000.bytdb"}
	if !reflect.DeepEqual(removed, wantRemoved) {
		t.Errorf("removed %v, want %v", removed, wantRemoved)
	}

	want := []string{
		"notes.txt",
		"study-20261101-090000 2.bytdb",
		"study-20261103-090000.bytdb",
		"study-20261104-090000.bytdb",
		"study-before-reorg.bytdb",
	}
	if got := listDir(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("folder holds %v, want %v", got, want)
	}
}

// TestPruneBackupsNeverDropsBelowOne: a keep of 0 must not delete the
// snapshot that was just written.
func TestPruneBackupsNeverDropsBelowOne(t *testing.T) {
	dir := t.TempDir()
	touch(t, dir, "study-20261101-090000.bytdb", "study-20261102-090000.bytdb")

	if _, err := PruneBackups(dir, 0); err != nil {
		t.Fatalf("PruneBackups() error: %v", err)
	}
	if got := listDir(t, dir); !reflect.DeepEqual(got, []string{"study-20261102-090000.bytdb"}) {
		t.Errorf("folder holds %v, want only the newest", got)
	}
}

// TestPruneBackupsSweepsOnlyOrphanedTemps: a .backup-tmp older than a
// finished snapshot is a dead copy; one newer than all of them may still be
// streaming and is left alone.
func TestPruneBackupsSweepsOnlyOrphanedTemps(t *testing.T) {
	dir := t.TempDir()
	touch(t, dir,
		"study-20261126-090000.bytdb.backup-tmp",
		"study-20261127-090000.bytdb",
		"study-20261128-090000.bytdb.backup-tmp",
	)

	if _, err := PruneBackups(dir, BackupKeep); err != nil {
		t.Fatalf("PruneBackups() error: %v", err)
	}
	want := []string{"study-20261127-090000.bytdb", "study-20261128-090000.bytdb.backup-tmp"}
	if got := listDir(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("folder holds %v, want %v", got, want)
	}
}

func TestPruneBackupsMissingDir(t *testing.T) {
	removed, err := PruneBackups(filepath.Join(t.TempDir(), "absent"), BackupKeep)
	if err != nil || len(removed) != 0 {
		t.Errorf("PruneBackups(missing) = %v, %v; want nothing, nil", removed, err)
	}
}

// TestNewestBackupReadsTheName: the age comes from the stamp, not the mtime,
// which a sync daemon resets on delivery.
func TestNewestBackupReadsTheName(t *testing.T) {
	dir := t.TempDir()
	if _, ok, err := NewestBackup(dir); ok || err != nil {
		t.Fatalf("empty folder: ok=%v err=%v, want false, nil", ok, err)
	}

	touch(t, dir, "study-20261101-090000.bytdb", "study-20261103-153000.bytdb", "study-zzz.bytdb")
	taken, ok, err := NewestBackup(dir)
	if err != nil || !ok {
		t.Fatalf("NewestBackup() = ok %v, err %v", ok, err)
	}
	if want := time.Date(2026, 11, 3, 15, 30, 0, 0, time.UTC); !taken.Equal(want) {
		t.Errorf("newest = %v, want %v", taken, want)
	}
}

// TestEnsureRecentBackup walks the policy with a real database: none yet →
// take one; one fresh → skip; the newest older than the max age → take one.
func TestEnsureRecentBackup(t *testing.T) {
	st := openTestStore(t)
	dir := t.TempDir()

	// No snapshot yet: one is taken.
	path, err := st.EnsureRecentBackup(dir, BackupMaxAge, time.Now())
	if err != nil || path == "" {
		t.Fatalf("first EnsureRecentBackup() = %q, %v; want a snapshot", path, err)
	}

	// Just taken: nothing to do.
	path, err = st.EnsureRecentBackup(dir, BackupMaxAge, time.Now())
	if err != nil || path != "" {
		t.Fatalf("second EnsureRecentBackup() = %q, %v; want a skip", path, err)
	}

	// A day and a minute later: due again. The real clock is what names the
	// file, so the new snapshot lands in the same second as the first only
	// if the test is fast; wait out the second to keep the names distinct.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	path, err = st.EnsureRecentBackup(dir, BackupMaxAge, time.Now().Add(BackupMaxAge+time.Minute))
	if err != nil || path == "" {
		t.Fatalf("overdue EnsureRecentBackup() = %q, %v; want a snapshot", path, err)
	}
	if n := len(listDir(t, dir)); n != 2 {
		t.Errorf("folder holds %d files, want 2 snapshots", n)
	}
}

// TestEnsureRecentBackupPrunes: the automatic snapshot trims the folder to
// BackupKeep, counting the one it just wrote.
func TestEnsureRecentBackupPrunes(t *testing.T) {
	st := openTestStore(t)
	dir := t.TempDir()

	// BackupKeep old snapshots, all well over a day old.
	base := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	for i := 0; i < BackupKeep; i++ {
		touch(t, dir, "study-"+base.AddDate(0, 0, i).Format(backupStampLayout)+".bytdb")
	}

	path, err := st.EnsureRecentBackup(dir, BackupMaxAge, time.Now())
	if err != nil || path == "" {
		t.Fatalf("EnsureRecentBackup() = %q, %v; want a snapshot", path, err)
	}
	got := listDir(t, dir)
	if len(got) != BackupKeep {
		t.Fatalf("folder holds %d files, want %d", len(got), BackupKeep)
	}
	if got[0] == "study-"+base.Format(backupStampLayout)+".bytdb" {
		t.Errorf("oldest snapshot survived pruning")
	}
	if got[len(got)-1] != filepath.Base(path) {
		t.Errorf("newest file is %s, want the snapshot just written (%s)", got[len(got)-1], filepath.Base(path))
	}
}
