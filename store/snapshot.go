package store

import (
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/rohanthewiz/serr"

	"github.com/rohanthewiz/pbstudy/cfg"
)

// This file is the way back from a snapshot: reading one beside the live
// database, and putting one in its place.
//
// # Two kinds of restore, because sync changes what "restore" means
//
// With sync on, a whole-file restore does not roll anything back. The restored
// database is older than the files in the sync folder, so the next import
// (at the next serve, or `pbstudy sync`) re-applies every record that changed
// since the snapshot:
//
//	snapshot taken   note N at T1  ──────────────┐
//	note N edited    note N at T2, file at T2     │
//	restore          study.bytdb has N at T1  ◀───┘
//	next import      file T2 > row T1  →  N is back at T2
//
// That is exactly right after losing or damaging the database (the snapshot
// is a base, and the sync folder brings it up to date) and exactly wrong for
// undoing one bad change that has already synced. The second case needs the
// opposite: read the snapshot without disturbing anything, and copy one row
// out of it into the live database as a NEW edit, whose fresh clock wins
// everywhere. RestoreStudy is the first; OpenSnapshot (and study's
// RestoreNoteVersion) is the second.

// ErrNoSnapshot means a snapshot name was refused or names no file. The web
// layer maps it to a 404; anything else from OpenSnapshot is a failure to
// read a file that exists.
var ErrNoSnapshot = errors.New("no such snapshot")

// SnapshotInfo is one file in a snapshot folder.
type SnapshotInfo struct {
	Name string
	Size int64
	// Taken is read from a name BackupStudy minted; zero for any other name
	// (a renamed keepsake, a conflict copy), whose age is not knowable: the
	// mtime is reset by a sync daemon on delivery (see NewestBackup).
	Taken time.Time
}

// ListSnapshots lists every *.bytdb file in dir: pbstudy's own snapshots
// newest first, then anything else alphabetically.
//
// Broader than snapshotNames on purpose. Pruning must only ever touch names it
// minted, but reading is harmless, and a snapshot the user renamed to keep it
// ("study-before-reorg.bytdb") is precisely one they may want to open. Lock
// sidecars and in-progress temp copies do not end in .bytdb and are skipped.
//
// A missing folder is an empty list, not an error: it is the state before the
// first snapshot.
func ListSnapshots(dir string) ([]SnapshotInfo, error) {
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, serr.Wrap(err, "cannot list snapshots", "dir", dir)
	}

	var out []SnapshotInfo
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".bytdb" {
			continue
		}
		info := SnapshotInfo{Name: e.Name()}
		if fi, err := e.Info(); err == nil {
			info.Size = fi.Size()
		}
		info.Taken, _ = SnapshotTaken(e.Name())
		out = append(out, info)
	}

	// Stamped names first, newest first; then the rest by name, which is the
	// only order a hand-named file has.
	//
	// Stamped names are ordered by Taken, not by name: a folder holding both
	// whole-second names and millisecond ones does not sort by time as text
	// (see snapshotSortKey). Equal times (12:00:00 and 12:00:00.000) fall
	// back to the name so the order is stable.
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Taken.IsZero() != b.Taken.IsZero() {
			return !a.Taken.IsZero()
		}
		if !a.Taken.IsZero() {
			if !a.Taken.Equal(b.Taken) {
				return a.Taken.After(b.Taken)
			}
			return a.Name > b.Name
		}
		return a.Name < b.Name
	})
	return out, nil
}

// SnapshotTaken reads when a snapshot was taken from a name BackupStudy
// minted. ok is false for any other name, including one whose digits do not
// make a real time.
func SnapshotTaken(name string) (taken time.Time, ok bool) {
	m := backupNameRE.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, false
	}
	t, err := parseBackupStamp(m[1])
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// SnapshotPath resolves a snapshot name inside dir, refusing anything that is
// not a plain *.bytdb file directly in it.
//
// The name arrives in a URL, so this is the check that keeps a request from
// opening an arbitrary file: no separators, no "..", nothing that is not a
// regular file in dir itself. A symlink in dir is followed (Stat, not Lstat):
// it was put there by the user, who can already read whatever it points at.
func SnapshotPath(dir, name string) (string, error) {
	if dir == "" || name == "" || name != filepath.Base(name) ||
		strings.ContainsAny(name, `/\`) || name == "." || name == ".." ||
		filepath.Ext(name) != ".bytdb" {
		return "", ErrNoSnapshot
	}
	path := filepath.Join(dir, name)
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return "", ErrNoSnapshot
	}
	return path, nil
}

// Snapshot is an open, private copy of a snapshot file. Reads go to Study;
// nothing written to it reaches the original or the live database.
type Snapshot struct {
	// Study is the copy, open and brought up to the current schema.
	Study *sql.DB
	// Path is the snapshot file the copy was taken from.
	Path string

	dir string // the temporary directory holding the copy
}

// OpenSnapshot copies the snapshot at path into a temporary directory and
// opens the copy. Close removes it.
//
// # Why a copy, and never the file itself
//
// bytdb (v0.21) has no read-only open, and opening a file writes beside and
// into it: a <name>.lock sidecar, a truncated torn tail if recovery finds one,
// and the schema bootstrap below. The snapshot lives in the sync folder, so
// any of those would be uploaded to every machine, and a snapshot that changes
// after it was taken is no longer a record of anything. A copy also makes the
// bootstrap safe to run: a snapshot written by an older pbstudy is brought up
// to the current schema, so the study queries can read it, without touching
// the original.
//
// The copy is opened with sync=never. It is thrown away on Close, so an fsync
// per write would buy durability for a file nobody keeps.
func OpenSnapshot(path string) (*Snapshot, error) {
	dir, err := os.MkdirTemp("", "pbstudy-snapshot-")
	if err != nil {
		return nil, serr.Wrap(err, "cannot create a directory for the snapshot copy")
	}
	snap := &Snapshot{Path: path, dir: dir}

	copyPath := filepath.Join(dir, "study.bytdb")
	if err := copyFile(path, copyPath); err != nil {
		_ = snap.Close()
		return nil, err
	}

	db, err := sql.Open("bytdb", copyPath+"?sync=never")
	if err != nil {
		_ = snap.Close()
		return nil, serr.Wrap(err, "cannot open snapshot", "path", path)
	}
	snap.Study = db

	if err := requireStudyTables(db); err != nil {
		_ = snap.Close()
		return nil, serr.Wrap(err, "cannot open snapshot", "path", path)
	}
	if err := bootstrapStudy(db); err != nil {
		_ = snap.Close()
		return nil, serr.Wrap(err, "snapshot is not a readable study database", "path", path)
	}
	return snap, nil
}

// Close closes the copy and deletes it. Both steps are attempted; the first
// failure is returned.
func (s *Snapshot) Close() error {
	var firstErr error
	if s.Study != nil {
		if err := s.Study.Close(); err != nil {
			firstErr = serr.Wrap(err, "cannot close snapshot copy")
		}
		s.Study = nil
	}
	if s.dir != "" {
		if err := os.RemoveAll(s.dir); err != nil && firstErr == nil {
			firstErr = serr.Wrap(err, "cannot remove snapshot copy", "dir", s.dir)
		}
		s.dir = ""
	}
	return firstErr
}

// SnapshotCounts is what a snapshot holds, counted for the restore command's
// report. Tombstoned rows are not counted.
type SnapshotCounts struct {
	Notes, Tags, Xrefs, Sermons int
}

// Count reads the live-row counts from the snapshot.
func (s *Snapshot) Count() (SnapshotCounts, error) {
	var c SnapshotCounts
	for _, q := range []struct {
		table string
		into  *int
	}{
		{"notes", &c.Notes},
		{"tags", &c.Tags},
		{"cross_refs", &c.Xrefs},
		{"sermons", &c.Sermons},
	} {
		// The table name is one of four constants above, never input.
		row := s.Study.QueryRow(`SELECT COUNT(*) FROM ` + q.table + ` WHERE deleted_at IS NULL`)
		if err := row.Scan(q.into); err != nil {
			return c, serr.Wrap(err, "cannot count snapshot rows", "table", q.table)
		}
	}
	return c, nil
}

// RestoreResult reports what RestoreStudy did.
type RestoreResult struct {
	// Snapshot is the file restored from.
	Snapshot string
	// SetAside is where the replaced study.bytdb was copied, or "" when there
	// was none to replace.
	SetAside string
	// Counts is what the restored database holds.
	Counts SnapshotCounts
}

// RestoreStudy replaces the study database in conf's data directory with the
// snapshot at src. The database being replaced is copied aside first, never
// deleted.
//
// It must run with pbstudy stopped, and it does not open the live database:
// the usual reason to restore is that the live file is damaged, and a restore
// that needed it to open would fail exactly when it is wanted. The
// data-directory lock is taken instead, which refuses a running serve with
// the same message any second process gets.
//
// # Order of operations
//
//  1. The snapshot is copied into the data directory under a temporary name
//     and opened there. A file that will not open, or is not a study
//     database, is refused before anything live is touched. The open also
//     brings an older snapshot up to the current schema.
//  2. The live study.bytdb is copied to study.bytdb.before-restore-<stamp>.
//     Copied rather than renamed so that there is no moment without a
//     study.bytdb: a crash between two renames would leave none, and the
//     next start would create an empty one.
//  3. The checked copy is renamed over study.bytdb. A rename within one
//     directory is atomic, so the path holds either the old database or the
//     new one, never half of either.
//
// What happens next with sync on is described at the top of this file: the
// next import brings back everything newer than the snapshot.
func RestoreStudy(conf cfg.Config, src string, now time.Time) (RestoreResult, error) {
	res := RestoreResult{}

	abs, err := filepath.Abs(src)
	if err != nil {
		return res, serr.Wrap(err, "cannot resolve snapshot path", "path", src)
	}
	res.Snapshot = abs

	fi, err := os.Stat(abs)
	if err != nil {
		return res, serr.Wrap(err, "cannot read snapshot", "path", abs)
	}
	if !fi.Mode().IsRegular() {
		return res, serr.New("snapshot is not a regular file", "path", abs)
	}

	live := conf.StudyDBPath()
	if liveFi, err := os.Stat(live); err == nil && os.SameFile(fi, liveFi) {
		return res, serr.New("that is the live database, not a snapshot", "path", abs)
	}

	lock, err := acquireDirLock(conf.DataDir)
	if err != nil {
		return res, err
	}
	defer func() { _ = lock.release() }()

	// --- 1. copy in and check --------------------------------------------
	staged := live + ".restoring"
	// A leftover from an earlier restore that died mid-way is stale by
	// definition (the lock is ours now), so it is simply replaced.
	_ = os.Remove(staged)
	_ = os.Remove(staged + ".lock")
	if err := copyFile(abs, staged); err != nil {
		return res, err
	}
	// From here until the final rename, any failure removes the staged copy.
	cleanup := func() {
		_ = os.Remove(staged)
		_ = os.Remove(staged + ".lock")
	}

	counts, err := checkStudyFile(staged)
	if err != nil {
		cleanup()
		return res, serr.Wrap(err, "the snapshot was not restored; the live database is unchanged",
			"snapshot", abs)
	}
	res.Counts = counts

	// --- 2. keep the old one ----------------------------------------------
	if _, err := os.Stat(live); err == nil {
		// Stamped like a snapshot so the two read alike, but the name does
		// not end in .bytdb: nothing that lists databases should take the
		// set-aside copy for one. The millisecond in the stamp also keeps two
		// restores in the same second from writing the same set-aside name,
		// where the second copy would replace the database the first restore
		// put aside.
		aside := live + ".before-restore-" + now.UTC().Format(backupStampLayout)
		if err := copyFile(live, aside); err != nil {
			cleanup()
			return res, serr.Wrap(err, "could not keep a copy of the current database, so nothing "+
				"was restored", "dest", aside)
		}
		res.SetAside = aside
	} else if !errors.Is(err, fs.ErrNotExist) {
		cleanup()
		return res, serr.Wrap(err, "cannot read the current database", "path", live)
	}

	// --- 3. swap -----------------------------------------------------------
	if err := os.Rename(staged, live); err != nil {
		cleanup()
		return res, serr.Wrap(err, "cannot put the snapshot in place", "path", live)
	}
	// The staged file's own lock sidecar belongs to a name that no longer
	// exists. study.bytdb's sidecar is unrelated and stays.
	_ = os.Remove(staged + ".lock")
	syncDir(filepath.Dir(live))

	return res, nil
}

// checkStudyFile opens a study database file, brings its schema up to date,
// counts its rows, and closes it again. Any failure means the file is not
// something to put in place of the live database.
func checkStudyFile(path string) (SnapshotCounts, error) {
	db, err := sql.Open("bytdb", path)
	if err != nil {
		return SnapshotCounts{}, serr.Wrap(err, "cannot open snapshot")
	}
	snap := &Snapshot{Study: db, Path: path}
	defer func() { _ = snap.Close() }()

	if err := requireStudyTables(db); err != nil {
		return SnapshotCounts{}, err
	}
	if err := bootstrapStudy(db); err != nil {
		return SnapshotCounts{}, serr.Wrap(err, "not a readable study database")
	}
	return snap.Count()
}

// requireStudyTables refuses a file that was not already a study database
// before anything was written to it.
//
// Opening a file is not evidence that it is one. bytdb reads a file whose
// bytes it cannot parse as a log with a torn tail, truncates to the last good
// record, which for a file that never was a database is the empty start, and
// opens that without an error. The bootstrap would then create every table,
// and a restore would swap the user's database for an empty one while
// reporting success. The same goes for bible.bytdb named by mistake: it opens
// fine and has no notes table.
//
// So the check runs before the bootstrap and asks for the one table every
// study database has had since the schema was first shipped whole (see
// schema.go): a real snapshot always has it, and neither of those does.
func requireStudyTables(db *sql.DB) error {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM notes`).Scan(&n); err != nil {
		return serr.Wrap(err, "not a pbstudy study database (it has no notes table)")
	}
	return nil
}

// copyFile copies src to dst (created or truncated) and fsyncs it, so a
// rename that follows publishes a file whose bytes are on disk.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return serr.Wrap(err, "cannot open file to copy", "path", src)
	}
	defer func() { _ = in.Close() }()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return serr.Wrap(err, "cannot create copy", "path", dst)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return serr.Wrap(err, "cannot copy file", "from", src, "to", dst)
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return serr.Wrap(err, "cannot flush copy to disk", "path", dst)
	}
	if err := out.Close(); err != nil {
		return serr.Wrap(err, "cannot close copy", "path", dst)
	}
	return nil
}

// syncDir fsyncs a directory so a rename inside it survives a power cut.
// Best-effort: some platforms refuse to fsync a directory, and the rename has
// already happened as far as every running process is concerned.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
