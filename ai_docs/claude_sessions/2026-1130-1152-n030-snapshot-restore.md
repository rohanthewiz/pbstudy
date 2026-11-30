# pbstudy — N-030: restoring a snapshot, whole or one row at a time

The user pasted in one Next-list item. This session follows N-029
(`2026-1128-2126-n029-snapshot-retention`, `2c22723`).

---

## The item

Restoring a snapshot was undocumented. The error page said "restore the most
recent snapshot" without saying how. With sync on, a restored database is
older than the files in the sync folder, so the next import re-applies every
newer record and undoes the restore for those rows. Recovering one lost note
needs the opposite: read a snapshot beside the live database and copy one row
out. Wanted: a README section at least, and possibly `pbstudy restore <file>`
or a read-only "open snapshot" mode.

## Decision (asked with AskUserQuestion)

**Scope: docs + command + browser** (recommended), not docs + command, and
not docs only. The reason given in the question: N-008's lost offline edit is
the case the daily snapshots exist for, and only the per-row copy recovers it.

Decided without asking:
- **Whole restore with sync on merges, it does not rewind.** The command puts
  the file in place and says plainly that the next import brings back every
  later change. A "snapshot wins everywhere" mode would roll back the other
  machine's work too; it was not built.
- **A restored version is a new edit** (fresh `updated_at`), the same rule as
  Recently deleted, so it wins on every machine.
- **Two actions on a changed note or sermon:** Replace, or Restore as a new
  copy titled "… (snapshot 28 Nov 2026)", so both versions can be kept and
  merged by hand. A deleted one gets a single Restore under its own id.
- **Tags deleted since stay deleted**, as in Recently deleted. The page names
  them before the click.
- **Tags and cross-references are not browsable**, for the same reason
  Recently deleted leaves them out.
- **No cache.** Each request opens its own temp copy. Measured fast enough
  (below).

## What changed

### `store/snapshot.go` (new)
- File comment: the two kinds of restore, with the clock diagram showing why
  a whole-file restore is undone by the next import.
- `ListSnapshots(dir)`: every `*.bytdb` file (keepsakes and conflict copies
  included, since reading is harmless). pbstudy-stamped ones come first,
  newest first, then the rest by name. `SnapshotTaken(name)` parses the stamp.
- `SnapshotPath(dir, name)`: the URL guard. It takes only a plain `*.bytdb`
  regular file directly in dir (no separators, no `..`), else
  `ErrNoSnapshot`.
- `OpenSnapshot(path)`: copies the file into a `MkdirTemp` dir, opens the copy
  with `sync=never`, requires a `notes` table, bootstraps the schema. `Close`
  closes it and removes the dir. Why a copy: bytdb has no read-only open, and
  opening writes a lock sidecar, may truncate a torn tail, and the bootstrap
  writes. None of that may reach a file in the sync folder.
- `requireStudyTables`: **found during testing.** bytdb opens a file of
  garbage without an error: it treats the unparseable bytes as a torn tail
  and starts empty. The bootstrap would then create the tables, and a restore
  would swap in an empty database and report success. `bible.bytdb` also
  opens fine. So the check runs before the bootstrap and requires the `notes`
  table, which every study database has had from the start.
- `RestoreStudy(conf, src, now)`. It never opens the live database (the usual
  reason to restore is that it won't open). It refuses the live file itself
  and takes the data-dir lock, so it is refused while serve runs. Then:
  1. Copy the snapshot to `study.bytdb.restoring` and check it there.
  2. Copy (not rename) the live file to `study.bytdb.before-restore-<stamp>`,
     so there is never a moment without a `study.bytdb`.
  3. Atomically rename the checked copy over `study.bytdb`, then fsync the
     directory.
  Any failure before the rename removes the staged copy and leaves the live
  file untouched.
- `(*Snapshot).Count` for the command's report. `copyFile` fsyncs.
- `store.go`: package doc and the `removeLockSidecar` comment updated (a
  restore no longer means renaming the snapshot in place).

### `study/versions.go` (new)
- `NoteVersion` / `SermonVersion` hold `Then`, `Now` (nil if purged), a
  `State` (changed / deleted / same) and `Diffs`.
- `CompareNotes` / `CompareSermons` compare **content, not clocks**:
  - notes: title, text, passages, tags
  - sermons: title, outline, draft
  They skip rows that were already tombstones in the snapshot. Order: changed,
  then deleted, then same; within each, newest live change first, then title.
- `NoteVersions` / `SermonVersions` read both sides with the sync export
  functions.
- `LostTags`: snapshot tag names with no live, undeleted tag.
- `RestoreNoteVersion(db, rec, asCopy)`:
  - drops the lost tags
  - for a copy, mints a new id and creation time
  - stamps `updated_at` now and clears `deleted_at`
  - writes through `ApplyNote`
  `RestoreSermonVersion` is the same through `ApplySermon`, which also settles
  a "drafting" status caught in the snapshot.

### `web/handlers_snapshots.go` (new), `web/server.go`
- Routes: `GET /snapshots`, `GET /snapshots/:name`,
  `GET|POST /snapshots/:name/notes/:id[/restore]` and
  `GET|POST /snapshots/:name/sermons/:id[/restore]`. A form field
  `as=copy` selects the copy.
- `withSnapshot` gives a 404 with sync off or for a bad name, and a 500 for a
  file that won't open. It defers `Close`. The `:name` segment is
  `PathUnescape`d, so a conflict copy with a space works.
- Replacing a sermon that `drafts.running` reports is refused with a 409. The
  generator would save its draft over the restore a minute later. A copy is
  still allowed. New `draftJobs.running` in `web/drafts.go`.
- In a snapshot sermon, note sections link to the snapshot's note page.

### `web/ui/snapshots.go` (new), `web/ui/pages.go`, `web/handlers_sync.go`
- Views `SnapshotList`, `SnapshotPage`, `SnapshotNote`, `SnapshotSermon`.
- `BackupFile` gains `Taken` and `Label()`.
- The settings page's recent snapshots are now links with a date, plus "All
  N snapshots" when there are more than 5. The paragraph that told users to
  rename a file into the data directory is replaced by the browser and
  `pbstudy restore` hint.
- `recentBackups` now uses `store.ListSnapshots` and returns the total.

### `main.go`
- `restore` is dispatched **before** `store.Open`. `cmdRestore` lists
  snapshots when given no argument. A bare name is looked up in the backups
  folder, and a missing one gets a "no snapshot by that name" error that names
  both places it looked.
- After restoring, the command prints the counts and the set-aside path (with
  how to go back). With sync on it prints the paragraph on what the next
  import will do. Usage text updated.

### `web/support.go`
- The study-unavailable error now says to stop pbstudy and run
  `pbstudy restore`, which lists the snapshots and then takes a name.

### `README.md`
- Usage block, the `/snapshots` entry in Getting around, a link from the
  N-008 caveat, and the new "Restoring a snapshot" section before Compacting.

## Verification

- New tests:
  - `store/snapshot_test.go`: listing order and filtering, `SnapshotPath`
    refusals, open leaves the file byte-identical with no sidecar and the
    temp dir gone, garbage and `bible.bytdb` refused, and `RestoreStudy`:
    - refused while the store is open, for garbage, and for the live file
    - the real restore, then undoing it from the set-aside copy
  - `study/versions_test.go`: states, order and diffs; replace (clock newer,
    deleted tag stays deleted, created_at kept); undelete and purged insert;
    copy; sermon compare and restore.
  - `syncer/snapshot_restore_test.go`: N-008 end to end on two hosts.
    1. A's edit loses to B's.
    2. A whole restore on A is undone by the next sync.
    3. The per-note restore wins on both A and B.
  - `web/snapshots_test.go` (end to end on a real server with sync on):
    - settings links and the `/snapshots` list
    - the compare page groups, and both actions on the note page
    - replace (with the export scheduled), copy, and undelete
    - the sermon page, the 409 while drafting, then the sermon replace
    - 404s for `nope.bytdb`, `..%2F`, `../../etc/passwd`, `.lock`, and an
      unknown note or sermon
    - 200 for a conflict copy whose name has a space
    - the snapshot's bytes unchanged, with nothing beside it
  - Sync-off: the list explains why there is nothing, and a snapshot URL is a
    404.
- `web/ui/escape_test.go`:
  - the four new views are registered
  - `ThenHTML` and `NowHTML` are raw-HTML fields
  - `NoteVersion.State` and `SermonVersion.State` are pinned to "changed",
    the branch that renders the most
  - It caught the diff chips written unescaped; they are now `esc()`'d.
- `go build`, `go vet`, `gofmt -l` clean. `go test -race ./...` passes.
- Real binary, scratch data and sync dirs, 2000 notes created over HTTP:
  - Snapshot is 4.3 MB. The compare page is 66–86 ms (644 KB, almost all of
    it the 1998 folded unchanged rows). The note page is 55–70 ms, a replace
    62 ms. Settings and list pages are about 1 ms.
  - The restored note's file was exported with the new clock.
  - `pbstudy restore` listed both snapshots, and was refused with serve
    running (the holding PID named).
  - After stopping serve, the restore reported 2000 notes and the set-aside
    path. `pbstudy sync` then brought in 2 changes (the restored note's newer
    version and the re-deleted note), exactly as the README describes.
  - Garbage, `bible.bytdb` and a missing name were all refused, with nothing
    left in the data dir.
- Looked at in Chrome:
  - The compare page reads well.
  - Fixed: the per-row "Changed since; last saved" repeated the heading, and
    is now "Last saved".
  - Fixed: the current version's title in the comparison was in small caps,
    and is now a plain note title.
  - The settings snapshots list and hint render as intended.

## Not done, on purpose

- No "snapshot wins everywhere" whole restore with sync on (it would roll back
  the other machine's work as well).
- No browser for snapshots outside `<sync>/backups`: a URL must not name an
  arbitrary path. With sync off, `pbstudy restore <file>` is the way back.
- Tags and cross-references are not restorable from a snapshot.

## Next

Closed: N-030. Declined: None. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: N-008 (the snapshot net is now
reachable from the settings page).
Full list: `ai_docs/todo/next-list.md`.
