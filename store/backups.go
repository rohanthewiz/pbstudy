package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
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

// backupStampLayout is the UTC timestamp in a snapshot's name, to the
// millisecond: study-20261130-120000.123.bytdb. BackupStudy mints it (through
// snapshotNamer); NewestBackup, PruneBackups and SnapshotTaken read it back.
//
// # Why milliseconds
//
// The stamp used to stop at the second, so two snapshots taken in the same
// second got the same name. btypedb's Backup renames its finished copy over
// whatever is at the destination, so the second silently replaced the first
// (seen running `pbstudy backup` twice in a row). On one machine that loses
// nothing, since both are copies of the same database moments apart. But the
// backups folder is shared: two machines writing the same name each have a
// different file under it, the sync daemon keeps one of them as a conflict
// copy ("study-… 2.bytdb"), and pruning, which only deletes names it minted,
// never removes that copy.
//
// Two measures close that, each for one side:
//
//   - On this machine the name is never reused: snapshotNamer hands out
//     strictly increasing stamps and steps past any name already in the
//     folder (see backupNamer.next).
//   - Across machines nothing can be checked (the other one's file has not
//     synced yet), so the narrower stamp is what makes a clash unlikely: both
//     would have to start a snapshot in the same millisecond. If that happens
//     anyway the cost is the one conflict copy described above, not a lost
//     snapshot.
//
// A host tag in the name was considered and not taken: it would rule out the
// cross-machine case completely, but it puts a free-form, renamable string
// into a name that pruning must match exactly. The millisecond keeps the
// name fixed-width digits.
const backupStampLayout = "20060102-150405.000"

// legacyStampLayout is the whole-second stamp pbstudy minted before
// milliseconds were added. Those snapshots stay in people's backups folders,
// so they must still be dated, listed and pruned: a name pruning stopped
// recognising would never age out of the shared folder.
const legacyStampLayout = "20060102-150405"

// backupNameRE matches exactly the names BackupStudy writes, now or before
// milliseconds were added, and nothing else. Pruning deletes files from a
// folder the user can also put things in, so anything it did not name itself
// is left alone: a renamed keepsake ("study-before-reorg.bytdb"), a sync
// daemon's conflict copy ("study-20261101-120000 2.bytdb"), a lock sidecar.
//
// The fraction is exactly three digits or absent. ".12" or ".1234" were never
// written by pbstudy, so they are foreign files like any other.
var backupNameRE = regexp.MustCompile(`^study-(\d{8}-\d{6}(?:\.\d{3})?)\.bytdb$`)

// parseBackupStamp reads the stamp captured by backupNameRE in either form.
//
// The layout is chosen by length rather than by leaning on time.Parse's
// tolerance of an unlisted fractional second after the seconds field: the
// regex has already fixed the stamp to one of exactly two shapes, and naming
// both keeps the two layouts' relationship visible here.
func parseBackupStamp(stamp string) (time.Time, error) {
	layout := backupStampLayout
	if len(stamp) == len(legacyStampLayout) {
		layout = legacyStampLayout
	}
	return time.ParseInLocation(layout, stamp, time.UTC)
}

// snapshotSortKey returns a name's stamp in the millisecond form, which
// orders snapshots by when they were taken. name must match backupNameRE.
//
// The names themselves no longer sort by time once both forms share a folder.
// A legacy name and a new one from the same second differ first where the
// legacy name ends:
//
//	study-20261130-120000.bytdb        taken 12:00:00
//	study-20261130-120000.500.bytdb    taken 12:00:00.500
//	                      ^ '.' == '.', then 'b' > '5'
//
// so the older file sorts last and would be taken for the newest. Padding the
// legacy stamp to ".000" restores the time order. Both forms are fixed-width
// UTC digits, so a plain string comparison of the keys is a chronological one
// and no parsing is needed to sort.
func snapshotSortKey(name string) string {
	stamp := backupNameRE.FindStringSubmatch(name)[1]
	if len(stamp) == len(legacyStampLayout) {
		stamp += ".000"
	}
	return stamp
}

// snapshotNamer mints every snapshot name in this process. It is shared
// process-wide because both of serve's writers (the hourly
// EnsureRecentBackup check and the settings page's button) can run at the
// same moment and must never be handed the same name. The data directory
// lock already keeps a second pbstudy process off this database.
var snapshotNamer backupNamer

// backupNamer hands out snapshot destinations whose names are unique on this
// machine. The zero value is ready to use.
type backupNamer struct {
	mu sync.Mutex
	// last is the stamp most recently handed out. A name is reserved from the
	// moment it is minted, not from the moment its file appears: Backup only
	// creates its temp file after next has returned, and a second call in
	// that gap must not see an empty folder and pick the same name.
	last time.Time
}

// maxNameSteps bounds how far next walks forward past names already in use:
// one second's worth of milliseconds. Reaching it means a thousand snapshots
// stamped within a second of now, which pbstudy does not produce; an error is
// more useful there than an unbounded loop.
const maxNameSteps = 1000

// next returns the path for a new snapshot in dir, stamped with now to the
// millisecond.
//
// The stamp is moved forward one millisecond at a time while it is not free:
//
//	now            12:00:00.0004  →  candidate 12:00:00.000
//	last minted    12:00:00.000   →  candidate 12:00:00.001   (never reuse)
//	in the folder  …120000.001.bytdb.backup-tmp
//	                               →  candidate 12:00:00.002   (free: returned)
//
// Both a finished snapshot and a temp copy under the name count as in use. A
// temp copy is a snapshot still streaming (or the remains of one that died);
// Backup creates its temp file by truncating, so reusing the name would
// destroy that copy too.
//
// Starting after last also covers a clock stepped backwards (an NTP
// correction): the stamp runs slightly ahead of the wall clock until the
// clock catches up, rather than going back over names already minted.
//
// What next cannot prevent is a file that arrives under the chosen name after
// the check, from another machine through sync, before Backup's rename. That
// needs the same millisecond on both machines and is the residual case
// described at backupStampLayout.
func (n *backupNamer) next(dir string, now time.Time) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	t := now.UTC().Truncate(time.Millisecond)
	if !t.After(n.last) {
		t = n.last.Add(time.Millisecond)
	}

	for step := 0; step < maxNameSteps; step++ {
		path := filepath.Join(dir, "study-"+t.Format(backupStampLayout)+".bytdb")
		used, err := snapshotNameUsed(path)
		if err != nil {
			return "", err
		}
		if !used {
			n.last = t
			return path, nil
		}
		t = t.Add(time.Millisecond)
	}
	return "", serr.New("no free snapshot name near the current time",
		"dir", dir, "now", now.UTC().Format(backupStampLayout))
}

// snapshotNameUsed reports whether a snapshot or an in-progress copy of one
// already sits at path. Lstat, so a symlink planted under the name counts as
// used rather than being followed and overwritten through.
//
// An error other than "not there" is returned rather than guessed at: the
// folder could not be read, and Backup into it would fail the same way.
func snapshotNameUsed(path string) (bool, error) {
	for _, p := range []string{path, path + backupTmpSuffix} {
		_, err := os.Lstat(p)
		switch {
		case err == nil:
			return true, nil
		case !errors.Is(err, fs.ErrNotExist):
			return false, serr.Wrap(err, "cannot check snapshot name", "path", p)
		}
	}
	return false, nil
}

// backupTmpSuffix is what btypedb's Backup appends to the destination while
// it streams the copy (btypedb backup.go), renaming it away on success. A
// process killed mid-copy (os.Exit skips btypedb's deferred cleanup) leaves
// study-<stamp>.bytdb.backup-tmp behind, in a folder that syncs everywhere.
const backupTmpSuffix = ".backup-tmp"

// snapshotNames lists pbstudy's own snapshot names in dir, oldest first, and
// separately the names of orphaned in-progress copies (see backupTmpSuffix).
//
// The order comes from the names alone (snapshotSortKey), so no stat call is
// needed. A missing folder is not an error: it is the state before the first
// snapshot.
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
	// By time, then by name: a legacy stamp and a millisecond one can tie
	// (12:00:00 and 12:00:00.000), and the tie-break keeps the order, and so
	// which of the two pruning removes first, the same on every run.
	sort.Slice(names, func(i, j int) bool {
		ki, kj := snapshotSortKey(names[i]), snapshotSortKey(names[j])
		if ki != kj {
			return ki < kj
		}
		return names[i] < names[j]
	})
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
	taken, perr := parseBackupStamp(stamp)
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
	//	study-20261127-090000.000.bytdb              finished
	//	study-20261126-090000.000.bytdb.backup-tmp   older than a finished one → orphan, removed
	//	study-20261128-090000.000.bytdb.backup-tmp   newer than every finished one → maybe live, kept
	//
	// "Older" compares sort keys, not names, for the same reason the list is
	// sorted by key: a millisecond-stamped copy still streaming would
	// otherwise look older than a legacy snapshot from the same second.
	//
	// With no finished snapshot at all, nothing is known to be newer, so
	// nothing is removed; the next successful snapshot settles it.
	if len(names) > 0 {
		newestKey := snapshotSortKey(names[len(names)-1])
		for _, tmp := range tmps {
			if snapshotSortKey(strings.TrimSuffix(tmp, backupTmpSuffix)) < newestKey {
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
