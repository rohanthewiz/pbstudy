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

	// A day and a minute later: due again. The real clock still names the
	// file, so this snapshot is usually stamped within the same second (or
	// millisecond) as the first. No wait is needed to keep the two apart:
	// that is the namer's job (TestBackupStudyTwiceInARow), and before it
	// existed this test had to sleep out the second.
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

// TestBackupStudyTwiceInARow is the case that raised N-039: two snapshots
// back to back used to share a whole-second name, and the second replaced the
// first. Both must now exist, under different names.
func TestBackupStudyTwiceInARow(t *testing.T) {
	st := openTestStore(t)
	dir := t.TempDir()

	first, err := st.BackupStudy(dir)
	if err != nil {
		t.Fatalf("first BackupStudy() error: %v", err)
	}
	second, err := st.BackupStudy(dir)
	if err != nil {
		t.Fatalf("second BackupStudy() error: %v", err)
	}
	if first == second {
		t.Fatalf("both snapshots were written to %s", first)
	}
	want := []string{filepath.Base(first), filepath.Base(second)}
	sort.Strings(want)
	if got := listDir(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("folder holds %v, want both snapshots %v", got, want)
	}
	for _, p := range []string{first, second} {
		if !backupNameRE.MatchString(filepath.Base(p)) {
			t.Errorf("%s is not a name pruning recognises", filepath.Base(p))
		}
	}
}

// TestBackupNamerNeverRepeats: a name is reserved when it is handed out, so a
// second call in the same millisecond gets the next one even though no file
// exists yet; and a clock stepped backwards does not reach back over names
// already used.
func TestBackupNamerNeverRepeats(t *testing.T) {
	var n backupNamer
	dir := t.TempDir()
	at := time.Date(2026, 11, 30, 12, 0, 0, 400_000, time.UTC) // 0.4 ms past the second

	var got []string
	for _, now := range []time.Time{at, at, at.Add(-time.Hour)} {
		p, err := n.next(dir, now)
		if err != nil {
			t.Fatalf("next(%v) error: %v", now, err)
		}
		got = append(got, filepath.Base(p))
	}
	want := []string{
		"study-20261130-120000.000.bytdb",
		"study-20261130-120000.001.bytdb",
		"study-20261130-120000.002.bytdb", // an hour back: still after the last
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("names = %v\nwant %v", got, want)
	}
}

// TestBackupNamerStepsPastUsedNames: a finished snapshot and a copy still
// streaming both hold their name, whoever wrote them (another process before
// this one, or another machine through sync).
func TestBackupNamerStepsPastUsedNames(t *testing.T) {
	dir := t.TempDir()
	touch(t, dir,
		"study-20261130-120000.000.bytdb",
		"study-20261130-120000.001.bytdb.backup-tmp",
	)

	var n backupNamer
	p, err := n.next(dir, time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("next() error: %v", err)
	}
	if got, want := filepath.Base(p), "study-20261130-120000.002.bytdb"; got != want {
		t.Errorf("next() = %s, want %s", got, want)
	}
}

// TestBackupNamesBothForms: snapshots named before milliseconds were added
// are still recognised and dated; near misses of either form are foreign.
func TestBackupNamesBothForms(t *testing.T) {
	cases := []struct {
		name string
		want time.Time // zero: not one of pbstudy's names
	}{
		{"study-20261130-120000.bytdb", time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)},
		{"study-20261130-120000.123.bytdb", time.Date(2026, 11, 30, 12, 0, 0, 123_000_000, time.UTC)},
		{"study-20261130-120000.12.bytdb", time.Time{}},
		{"study-20261130-120000.1234.bytdb", time.Time{}},
		{"study-20261130-120000,123.bytdb", time.Time{}},
		{"study-20261130-120000.123 2.bytdb", time.Time{}}, // conflict copy
		{"study-20261399-120000.123.bytdb", time.Time{}},   // digits, but no such day
	}
	for _, c := range cases {
		got, ok := SnapshotTaken(c.name)
		if ok != !c.want.IsZero() || !got.Equal(c.want) {
			t.Errorf("SnapshotTaken(%q) = %v, %v; want %v", c.name, got, ok, c.want)
		}
	}
}

// TestPruneBackupsOrdersMixedForms: in a folder holding both name forms,
// "oldest" means oldest by time. As text, the whole-second name of 12:00:00
// sorts after the millisecond name of 12:00:00.500 and would have been kept
// as the newest.
func TestPruneBackupsOrdersMixedForms(t *testing.T) {
	dir := t.TempDir()
	touch(t, dir,
		"study-20261129-090000.bytdb",
		"study-20261130-115959.999.bytdb",
		"study-20261130-120000.bytdb",
		"study-20261130-120000.500.bytdb",
	)

	taken, ok, err := NewestBackup(dir)
	if err != nil || !ok {
		t.Fatalf("NewestBackup() = ok %v, err %v", ok, err)
	}
	if want := time.Date(2026, 11, 30, 12, 0, 0, 500_000_000, time.UTC); !taken.Equal(want) {
		t.Errorf("newest = %v, want %v", taken, want)
	}

	removed, err := PruneBackups(dir, 1)
	if err != nil {
		t.Fatalf("PruneBackups() error: %v", err)
	}
	wantRemoved := []string{
		"study-20261129-090000.bytdb",
		"study-20261130-115959.999.bytdb",
		"study-20261130-120000.bytdb",
	}
	if !reflect.DeepEqual(removed, wantRemoved) {
		t.Errorf("removed %v\nwant %v", removed, wantRemoved)
	}
	if got := listDir(t, dir); !reflect.DeepEqual(got, []string{"study-20261130-120000.500.bytdb"}) {
		t.Errorf("folder holds %v, want only the newest", got)
	}
}

// TestPruneBackupsKeepsStreamingCopyAcrossForms: a millisecond-stamped copy
// started after a whole-second snapshot of the same second may still be
// streaming. As text its name sorts before the finished one, which would have
// marked it an orphan and deleted it mid-copy.
func TestPruneBackupsKeepsStreamingCopyAcrossForms(t *testing.T) {
	dir := t.TempDir()
	touch(t, dir,
		"study-20261130-120000.bytdb",
		"study-20261130-120000.500.bytdb.backup-tmp",
	)
	if _, err := PruneBackups(dir, BackupKeep); err != nil {
		t.Fatalf("PruneBackups() error: %v", err)
	}
	want := []string{"study-20261130-120000.500.bytdb.backup-tmp", "study-20261130-120000.bytdb"}
	if got := listDir(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("folder holds %v, want %v", got, want)
	}
}
