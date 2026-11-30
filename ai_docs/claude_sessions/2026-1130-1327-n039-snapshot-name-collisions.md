# pbstudy — N-039: snapshot names no longer collide

Session id: `ec5d8dc3-40d6-4bf8-b842-d5a3aa7e0180`

The user pasted in one Next-list item. This session follows N-038
(`2026-1130-1320-n038-draft-download`, `41f5333`).

---

## The item

Snapshot names stopped at the second (`study-20261130-120000.bytdb`), so two
snapshots in the same second got the same name and the second replaced the
first (seen running `pbstudy backup` twice in a row). Two machines sharing
the backups folder could collide too, and the sync daemon's conflict copy
would never be pruned. The suggested fixes were to refuse an existing
destination and retry, or to add sub-second digits or a host tag to the name.

## What was found first

- **btypedb's `Backup` overwrites.** It streams to `<dest>.backup-tmp`, then
  renames over whatever is at `dest` (btypedb v0.9.0 `backup.go`). So it
  can't refuse an existing destination; the check has to come before the
  call. `Create` on the temp path truncates it, so a name whose
  `.backup-tmp` is present is in use too.
- **One pbstudy process per data directory.** The data-directory lock is
  `LOCK_EX|LOCK_NB`, so `pbstudy backup` can't run beside `serve`. Inside
  `serve`, the hourly `EnsureRecentBackup` and the settings button
  (`handleBackup`) can run at the same moment.
- **The test suite already worked around the bug.** `TestEnsureRecentBackup`
  slept out the current second "to keep the names distinct".
- **Plain text sorting breaks once both name forms share a folder.**
  `…120000.bytdb` sorts after `…120000.500.bytdb` ('b' > '5') although it was
  taken first. Pruning and the orphaned-temp sweep both compared names as
  text.
- **Go's `time.Parse` accepts an unlisted fractional second** after the
  seconds field. It wasn't relied on: the layout is picked by length instead,
  which keeps the two forms explicit.

## Design

- **Milliseconds, not a host tag.** A host tag would rule out cross-machine
  clashes completely. But it puts a free-form, renamable string into a name
  that pruning must match exactly. Milliseconds keep the name fixed-width
  digits. A cross-machine clash now needs both machines to start a snapshot
  in the same millisecond, before either file has synced. Its cost is one
  unpruned conflict copy, not a lost snapshot.
- **On this machine a name is never reused.** A process-wide
  `backupNamer` mints every name under a mutex. A name counts as used from
  the moment it is handed out, before Backup's temp file exists, so two
  concurrent callers can't both see an empty folder. Stamps only move
  forward, so a clock stepped backwards doesn't reuse names. The namer then
  steps a millisecond at a time past any finished snapshot or `.backup-tmp`
  already in the folder (another process earlier, or another machine via
  sync). It gives up with an error after 1000 steps rather than looping.
- **Legacy names stay first-class.** Old whole-second names are still in
  people's folders. If pruning stopped recognising them, they would never
  age out of the shared folder.

## What changed

- **`store/backups.go`**
  - `backupStampLayout` is now `20060102-150405.000`; `legacyStampLayout`
    keeps the old `20060102-150405`. The long comment on the layout records
    why milliseconds, and why not a host tag.
  - `backupNameRE` accepts an optional fraction of exactly three digits.
    `.12`, `.1234` and `,123` are foreign files.
  - New `parseBackupStamp` (layout chosen by length) and `snapshotSortKey`
    (pads a legacy stamp to `.000`, so the keys sort by time as text).
  - New `backupNamer` / `snapshotNamer` / `next` / `snapshotNameUsed`, as
    described above. `snapshotNameUsed` uses `Lstat`, so a symlink under the
    name counts as used rather than being written through.
  - `snapshotNames` sorts by key, then by name for ties (`12:00:00` against
    `12:00:00.000`), so pruning is deterministic.
  - `PruneBackups` compares a temp copy's key with the newest finished key.
    A millisecond copy still streaming is no longer taken for an orphan of a
    legacy snapshot from the same second.
  - `NewestBackup` parses through `parseBackupStamp`.
- **`store/store.go`**: `BackupStudy` gets its destination from
  `snapshotNamer.next(destDir, time.Now())`. Comments on `BackupStudy` and
  `removeLockSidecar` updated to match.
- **`store/snapshot.go`**
  - `SnapshotTaken` parses through `parseBackupStamp`.
  - `ListSnapshots` orders stamped names by `Taken`, then by name.
  - The restore set-aside name (`study.bytdb.before-restore-<stamp>`) now
    carries the millisecond too. Before, two restores in one second would
    have written the same set-aside name, and the second would have replaced
    the database the first one set aside.
- **`README.md`**: the snapshots paragraph gives the name format and says
  older whole-second names are pruned the same way. The `pbstudy restore`
  example uses a millisecond name.

## Verification

- **New tests in `store/backups_test.go`**
  - `TestBackupStudyTwiceInARow`: the reported case, with a real store. Two
    back-to-back snapshots both exist under different, recognised names.
  - `TestBackupNamerNeverRepeats`: the same millisecond twice gives `.000`
    then `.001`; a clock an hour back gives `.002`.
  - `TestBackupNamerStepsPastUsedNames`: a finished `.000` and a `.001`
    temp copy make the namer return `.002`.
  - `TestBackupNamesBothForms`: both forms are dated; near misses, a
    conflict copy and an impossible date are not.
  - `TestPruneBackupsOrdersMixedForms`: `NewestBackup` is `12:00:00.500`,
    and pruning to 1 keeps that one, not the legacy `12:00:00`.
  - `TestPruneBackupsKeepsStreamingCopyAcrossForms`: a `.500` temp copy
    beside a legacy finished snapshot from the same second survives.
- **Updated tests**
  - `TestEnsureRecentBackup` no longer sleeps out the second, so it
    exercises the namer.
  - `TestListSnapshots` adds a millisecond name in the same second as a
    legacy one and checks the order and both `Taken` values.
  - `TestRestoreStudy` expects the `.000` set-aside name.
- **The tests catch the bug.** With sorting temporarily switched back to
  plain text, the two mixed-form pruning tests failed. Restored afterwards.
- **Real binary.** Three `pbstudy backup` runs in a scratch data and sync
  folder, all within one second, wrote `.599`, `.628` and `.665`.
  `pbstudy restore` listed them newest first.
- `gofmt -l` is clean, `go vet` is clean, `go test ./...` passes.

## Not done, on purpose

- **No host tag**, for the reason under Design.
- **Pruning still ignores conflict copies.** A cross-machine clash in the
  same millisecond would leave one. Deleting files pbstudy didn't name
  stays off the table.
- **No change to the age check.** `EnsureRecentBackup` compares with
  `BackupMaxAge` (a day), where a millisecond doesn't matter.

## Next

Closed: N-039. Declined: None. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: None.
Full list: `ai_docs/todo/next-list.md`.
