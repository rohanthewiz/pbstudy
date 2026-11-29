# pbstudy — N-029: daily snapshots and retention in the sync folder

Session id: `0f03af90-4143-4319-bbfd-a341f17158ea`

The user pasted in one Next-list item. This session follows N-027
(`2026-1128-2116-n027-loopback-bind-host-allowlist`, `ddd4860`).

---

## The item

Snapshots are the safety net for N-008 (offline edits on two machines, where
one side's edit is lost). A snapshot was written only when the user pressed
the button or ran `pbstudy backup`, and none was ever removed. So the synced
`<sync>/backups` folder either stayed empty or grew without limit. The
proposal: `serve` writes a snapshot when the newest is more than a day old,
and keeps the newest N files with pbstudy's own name.

## Decisions (asked with AskUserQuestion)

1. **Pruning:** yes, **keep 14** (recommended). The folder is shared, so 14
   is about two weeks with one machine and about one week with two.
2. **Manual snapshots:** pruned by the same rule, not protected
   (recommended). There is one naming scheme. To keep a snapshot for good,
   copy it out of the sync folder.
3. **When to check:** **at startup and while running** (recommended), not
   at startup only. `serve` can stay up for weeks.

## What changed

### `store/backups.go` (new)
- `BackupKeep = 14` and `BackupMaxAge = 24h`. The doc comment gives the
  policy and why it counts every machine's snapshots together.
- `backupNameRE` (`^study-(\d{8}-\d{6})\.bytdb$`) matches only names
  `BackupStudy` mints. Pruning works in a folder the user can also write to,
  so renamed keepsakes, sync conflict copies (`... 2.bytdb`) and sidecars are
  never counted or deleted.
- `snapshotNames` lists snapshot names, oldest first. The stamp is
  fixed-width UTC, so a lexical sort is chronological. It also lists orphaned
  `<name>.backup-tmp` files.
- `NewestBackup` reads the age from the name, not the mtime, because a sync
  daemon resets the mtime when it delivers a file. A name that does not parse
  counts as "no snapshot", which errs toward taking a fresh one.
- `PruneBackups(dir, keep)` deletes all but the newest `keep` snapshots
  (minimum 1, so the snapshot just written always survives). It removes a
  stale `.lock` sidecar with each pruned file. It carries on past a file it
  cannot remove and returns the first error. A file that is already gone
  counts as done, since the other machine may have pruned it first. It also
  sweeps `.backup-tmp` orphans, but only those older than the newest finished
  snapshot. A copy still streaming is newer than all of them and is left
  alone.
- `(*Store).EnsureRecentBackup(dir, maxAge, now)` takes a snapshot if none
  exists or the newest is at least `maxAge` old, then prunes. A snapshot
  stamped in the future (clock skew) counts as recent. A prune failure is
  returned alongside the path that was written.

### `store/store.go`
- `BackupStudy` uses the shared `backupStampLayout` instead of an inline
  layout string.

### `main.go`
- `cmdServe` calls `autoBackup` **before** the startup `ImportAll`. The
  import is where N-008's loss happens, so a snapshot taken after it would
  already hold the loss. Only when sync is configured.
- `backupWhileRunning` runs `autoBackup` every `backupCheckEvery` (1h). The
  check runs hourly rather than every 24h for two reasons: tickers drift
  across laptop sleep, and a snapshot the other machine took mid-day should
  reset this machine's wait as well. There is no stop channel: the
  `os.Exit` in `installShutdownFlush` ends the goroutine.
- `autoBackup` logs and swallows failures. A failed snapshot is no reason to
  stop serving.
- `cmdBackup` prunes only when it falls back to the default
  `conf.SyncBackupsDir()`. A directory given on the command line is the
  user's own and is never pruned.

### `web/handlers_sync.go`, `web/ui/pages.go`
- The Backup button prunes after a successful snapshot. A prune failure is
  logged, not shown, because the snapshot the user asked for was written.
- New `SyncStatus.BackupsKept` passes `store.BackupKeep` to the view, so
  `ui` does not import `store`. The snapshots section now says one is taken
  each day, the newest N are kept counting every machine's, and to copy one
  out to keep it.

### `README.md`
- A new paragraph in the sync section describes the automatic snapshot, the
  retention, what is never deleted, and that `pbstudy backup <dir>` folders
  are not pruned.

## Verification

- `store/backups_test.go`:
  - pruning keeps the newest and leaves foreign files alone (keepsake,
    conflict copy, `notes.txt`), and removes a pruned file's stale sidecar
  - the keep floor of 1
  - orphaned temp files: the older one is swept, the newer one kept
  - a missing folder
  - `NewestBackup` reads the stamp
  - `EnsureRecentBackup` takes, skips, then takes again on a real store
  - `EnsureRecentBackup` prunes to `BackupKeep`, newest kept
- `go build ./...`, `go vet ./...` and `go test ./...` all pass.
- Real binary with temporary data and sync directories:
  - With 16 placeholder snapshots, the first `serve` wrote one and pruned to
    14. The two oldest were gone and the newest was the new one.
  - The settings page shows the retention text.
  - The second `serve` took no snapshot (still 14).
  - `pbstudy backup <elsewhere>` left a planted old snapshot alone.
- Found along the way: the two `pbstudy backup` runs in the same second wrote
  the same name, and the second replaced the first. This happened before
  this change too; it is raised as N-039.

## Next

Closed: N-029. Declined: None. Raised: N-039. Deferred: None.
Promoted: None. Moved: None. Updated: None.
Full list: `ai_docs/todo/next-list.md`.
