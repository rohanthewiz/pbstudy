package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/rohanthewiz/serr"
)

// Snapshot retention for the sync folder's backups directory.
//
// A snapshot is only a safety net if one exists and is recent, and the folder
// it lives in is synced to every machine, so an unbounded pile of them costs
// every machine's disk and every upload. The policy is therefore two rules:
//
//   - serve takes one when the newest in the folder is at least
//     BackupMaxAge old (at startup, and while it keeps running), and
//   - after any snapshot into that folder, only the newest BackupKeep
//     files that carry pbstudy's own name survive.
//
// The folder is shared, so both rules count every machine's snapshots
// together. With one machine BackupKeep covers about two weeks of daily
// snapshots; with two machines taking one a day each, about one. A snapshot
// from the other machine still serves this one: restoring it and letting the
// next sync import run brings back everything newer.
//
// Manual snapshots (the settings button, `pbstudy backup`) are pruned by the
// same rule. One name scheme and one rule is easier to reason about than a
// protected class of files that can only grow; a snapshot meant to be kept
// for good should be copied out of the sync folder.
const (
	BackupKeep   = 14
	BackupMaxAge = 24 * time.Hour
)

// backupStampLayout is the UTC timestamp in a snapshot's name; BackupStudy
// mints it and NewestBackup parses it back.
const backupStampLayout = "20060102-150405"

// backupNameRE matches exactly the names BackupStudy writes, and nothing
// else. Pruning deletes files from a folder the user can also put things in,
// so anything it did not name itself is left alone: a renamed keepsake
// ("study-before-reorg.bytdb"), a sync daemon's conflict copy
// ("study-20261101-120000 2.bytdb"), a lock sidecar.
var backupNameRE = regexp.MustCompile(`^study-(\d{8}-\d{6})\.bytdb$`)

// backupTmpSuffix is what btypedb's Backup appends to the destination while
// it streams the copy (btypedb backup.go), renaming it away on success. A
// process killed mid-copy (os.Exit skips btypedb's deferred cleanup) leaves
// study-<stamp>.bytdb.backup-tmp behind, in a folder that syncs everywhere.
const backupTmpSuffix = ".backup-tmp"

// snapshotNames lists pbstudy's own snapshot names in dir, oldest first, and
// separately the names of orphaned in-progress copies (see backupTmpSuffix).
//
// The stamp is fixed-width UTC, so a lexical sort is a chronological one and
// no stat call is needed. A missing folder is not an error: it is the state
// before the first snapshot.
func snapshotNames(dir string) (names, tmps []string, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, serr.Wrap(err, "cannot list backups", "dir", dir)
	}

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		switch {
		case backupNameRE.MatchString(name):
			names = append(names, name)
		case strings.HasSuffix(name, backupTmpSuffix) &&
			backupNameRE.MatchString(strings.TrimSuffix(name, backupTmpSuffix)):
			tmps = append(tmps, name)
		}
	}
	sort.Strings(names)
	return names, tmps, nil
}

// NewestBackup reports when the newest snapshot in dir was taken, read from
// its name rather than its mtime: a sync daemon delivering the file sets the
// mtime to the moment it arrived, which would make a week-old snapshot from
// the other machine look fresh. ok is false when dir holds none.
func NewestBackup(dir string) (taken time.Time, ok bool, err error) {
	names, _, err := snapshotNames(dir)
	if err != nil || len(names) == 0 {
		return time.Time{}, false, err
	}
	newest := names[len(names)-1]
	stamp := backupNameRE.FindStringSubmatch(newest)[1]

	// The regex only checks digits, so 20261399-... still reaches here. Such a
	// name was not written by BackupStudy; treating it as "no usable
	// snapshot" errs toward taking a fresh one, which is the safe side.
	taken, perr := time.ParseInLocation(backupStampLayout, stamp, time.UTC)
	if perr != nil {
		return time.Time{}, false, nil
	}
	return taken, true, nil
}

// PruneBackups deletes all but the newest keep snapshots in dir and returns
// the names it removed.
//
// It keeps going past a file it cannot remove, so one stuck file (held open
// by a sync daemon on some platforms) does not stop the rest of the folder
// from being trimmed; the first such failure is returned after the pass.
// A keep below 1 is treated as 1: pruning must never be able to delete the
// snapshot that was just written.
func PruneBackups(dir string, keep int) (removed []string, err error) {
	if keep < 1 {
		keep = 1
	}
	names, tmps, err := snapshotNames(dir)
	if err != nil {
		return nil, err
	}

	var firstErr error
	remove := func(name, what string) {
		path := filepath.Join(dir, name)
		// Already gone counts as done: the other machine's serve may have
		// pruned the same file, and its delete synced here first.
		if rerr := os.Remove(path); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			if firstErr == nil {
				firstErr = serr.Wrap(rerr, "cannot remove "+what, "path", path)
			}
			return
		}
		removed = append(removed, name)
	}

	if len(names) > keep {
		for _, name := range names[:len(names)-keep] { // oldest first
			remove(name, "old backup")
			// A sidecar left by an older pbstudy (before BackupStudy removed
			// its own, or after a removal that failed) belongs to this
			// snapshot and goes with it. Best-effort: it is clutter, not data.
			_ = removeLockSidecar(filepath.Join(dir, name))
		}
	}

	// An orphaned temp copy is removed only when a finished snapshot newer
	// than it exists. A copy that is still streaming (on this machine, or on
	// the other one and arriving through sync) was started after every
	// finished snapshot, so its stamp is the newest in the folder and it is
	// left alone:
	//
	//	study-20261127-090000.bytdb              finished
	//	study-20261126-090000.bytdb.backup-tmp   older than a finished one → orphan, removed
	//	study-20261128-090000.bytdb.backup-tmp   newer than every finished one → maybe live, kept
	//
	// With no finished snapshot at all, nothing is known to be newer, so
	// nothing is removed; the next successful snapshot settles it.
	if len(names) > 0 {
		newest := names[len(names)-1]
		for _, tmp := range tmps {
			if strings.TrimSuffix(tmp, backupTmpSuffix) < newest {
				remove(tmp, "orphaned backup temp file")
			}
		}
	}
	return removed, firstErr
}

// EnsureRecentBackup takes a snapshot into dir when the newest one there is
// at least maxAge old (or there is none), then prunes dir to BackupKeep.
//
// It returns the path written, or "" when the newest snapshot was recent
// enough. now is passed in so tests do not depend on the wall clock.
//
// A newest snapshot stamped in the future (the other machine's clock runs
// ahead) counts as recent. That skips at most one day's snapshot per unit of
// skew, which is better than taking one on every check until the clocks
// agree.
func (s *Store) EnsureRecentBackup(dir string, maxAge time.Duration, now time.Time) (string, error) {
	if dir == "" {
		return "", nil
	}
	taken, ok, err := NewestBackup(dir)
	if err != nil {
		return "", err
	}
	if ok && now.Sub(taken) < maxAge {
		return "", nil
	}

	path, err := s.BackupStudy(dir)
	if err != nil {
		return "", err
	}
	if _, err := PruneBackups(dir, BackupKeep); err != nil {
		// The snapshot is written; failing to trim older ones is reported but
		// does not turn a successful backup into a failed one.
		return path, err
	}
	return path, nil
}
