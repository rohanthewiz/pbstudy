# pbstudy — Next list

The project's one living list of follow-ups. Sessions edit this file in place
(`/sess-save`) instead of copying a Next section forward from the previous
session doc, so an item that leaves the list does so as a visible edit in git
history rather than by being left out of a paste. `/next-list` re-checks every
item's premise against the code and restores anything that lapsed.

Seeded 2026-10-12 from all seven session docs (`2026-0805-1823` through
`2026-0807-0954`), whose Next sections were titled "Carried forward".

## Conventions

- **IDs are permanent and never reused.** `N-###`, one sequence for the whole
  file. A closed or declined item keeps its ID.
- **`raised`** is the stem of the session doc an item first appeared in, even
  if a later doc reworded it.
- **Age is computed, never stored:** the number of session docs since `raised`
  (an item raised in the newest doc has age 0). It counts sessions, not days.
- **Value** is the payoff of doing the item, not the effort:
  - `high`: something is being worked around today, or a second independent
    consumer has arrived
  - `medium`: it blocks one named thing, or it is a visible defect nobody has
    to route around yet
  - `low`: a gap nobody has bumped into, or contingent on something that does
    not exist
- **Sections:**
  - **Open** is the next build work: code to write, a defect to fix, a
    decision to make.
  - **Validate** is the next testing: run, look, hear, measure, or write or
    repair a test. No product change is planned unless the check finds a
    defect.
  - **Roadmap** is wanted, but later.
  - **Non-goals** is likely never, kept so the decision stays visible.
- **Nothing leaves Open, Validate or Roadmap without a line in another
  section** (Closed, Non-goals, or a move between the three).
- **Open, Validate and Roadmap stay in ID order.** Never renumber.

**Next ID:** N-041

## Open

_Nothing open._

## Validate

Items whose remaining work is purely testing: run, look, hear, measure, or
write or repair a test. No product change is planned unless the check finds a
defect.

- **N-004** · raised `2026-0805-2012-phase4-sermon-builder-ai` · value medium
  A successful live AI draft has never been observed (no `ANTHROPIC_API_KEY`
  in any session so far). The request shape, the streaming parse, the framing
  and every error path are covered offline, and the real API took the request
  as far as rejecting the key. The happy path against the real model wants
  one run with a real key. Since N-019 the model is `claude-sonnet-5-5`, so
  that run observes the model that ships: confirm a thinking status appears
  before the first prose and the draft saves.

- **N-040** · raised `2026-1130-1404-n037-safari-mac-n040-ios` · value low
  The unsaved-text warning (closed N-037) has never been seen on an iPhone.
  Chrome is covered by `tools/browsercheck`, and Safari on the Mac was
  checked by hand. iOS Safari is not expected to show a `beforeunload`
  prompt at all. The README invites reading on a phone (start the server
  with `PBSTUDY_BIND=0.0.0.0`) and says "The editor warns before you leave
  a page with unsaved typing in it" without naming a browser. To check:
  open `/notes/new` on the phone, type in the note body and tap the Read
  nav link. If nothing asks, reword that README line to say desktop
  browsers. The iOS Simulator in Xcode (iOS 26.5 is installed) can stand
  in for a phone: its `127.0.0.1` is the Mac's, so no `PBSTUDY_BIND` is
  needed. Keeping unsaved typing alive on iOS (a draft in browser storage,
  say) would be a separate Open item, not part of this check.

## Roadmap

Wanted, but deferred. Parked, not declined. No session doc has deferred an
item yet; items move here from Open when the user decides they are "later".

## Non-goals

- **N-003** · raised `2026-0805-1917-phase2-notes-tags-xrefs` · declined
  2026-11-23, `2026-1123-0033-n003-n036-recently-deleted-restore` — A per-chapter cache for `ChapterMarks`, which the reader calls
  on every chapter render (`web/handlers_read.go:143`) to draw the indicator
  dots. Measured 2026-11-18
  (`2026-1118-1346-deep-look-reliability-performance-usability`) with every
  note in the database anchored in the one chapter, the worst case for a
  query filtered by book and chapter: 1.2 ms at 500 notes, 5.8 ms at 2000.
  A cache would need invalidating on every study write (note, anchor and
  xref edits, and each sync import) to save a few milliseconds nobody would
  notice. Neither `study/marks.go` nor the handler has changed since the
  measurement. If a render ever does feel slow, the fix is still that cache,
  not a schema change.
- **N-005** · raised `2026-0805-2048-phase5-sync` · declined 2026-11-27 —
  Redundant tag files in the sync folder, one per machine that minted its
  own id for a name. Rarer than first described: it happens only when two
  machines each create the same tag name before either has synced. A tag
  created on one machine and synced reaches the other under the same id,
  because `ApplyTag` inserts the incoming id when no local tag has that
  name. The cost is bounded: one small file per such name per minting
  machine, plus one no-op `ApplyTag` per sync pass for each (the name
  matches, the clock is not newer, nothing is written). It does not grow,
  and once the tag is deleted the compaction orphan branch
  (`syncer/compact.go`) removes the file. Deleting the file while the tag
  is live cannot work: the minting machine still has the row and exports
  it again (premise corrected 2026-10-14,
  `2026-1014-0741-work-next-list-n019-n005-n001`). The only fix that
  converges is **id convergence**: every machine adopts one deterministic id
  for a name. That costs more than it first looked. The unique index on
  `tags.name` (`store/schema.go`) rules out keeping the losing id as a
  tombstone row next to the winner, so the losing machine would have to
  delete its row, insert the winning id, re-point `note_tags` and remove
  its file in one transaction. A third machine that had already imported
  the losing id keeps exporting it until it switches too. That is new code
  in the subtlest part of sync, needing multi-machine tests, to remove a
  handful of small files. **Reopen with tag renaming:** `UpdateTagDescrip`'s
  comment already calls a rename "a merge operation … with the sync
  engine", and that work would need id convergence anyway.
- **N-007** · raised `2026-0805-2238-compaction` · declined 2026-11-28,
  `2026-1128-2059-n007-decline-auto-compaction` —
  Compaction is per machine, so until every machine has run it, one that has
  not keeps re-exporting the tombstone files the others removed. The others
  import each one back as a tombstone row, and their next compaction removes
  it again. Re-checked 2026-11-28: still exactly as documented in
  `syncer/compact.go`, and `TestCompactRemovesExpiredTombstones` covers it
  end to end (B re-exports, A re-imports, both settle with nothing moving
  once both have compacted). The churn is bounded by the stale machine's
  expired tombstones, never brings back live data, and stops when that
  machine compacts. The one fix that removes it is compacting without being
  asked (say, on `serve` startup), and N-011 already turned that down: the
  retention window is the user's call. Automatic compaction would also
  expose a user who never compacts to the offline-past-retention hazard
  that the manual command keeps away from them. Skipping old tombstone
  files with no local row on import would stop the row coming back, but the
  file would still churn through the orphan branch, so it buys nothing.
- **N-008** · declined `2026-0805-2048-phase5-sync` — Two machines editing the
  same note while both are offline still loses one side (last write wins).
  Accepted for a single user; the snapshots are the net. Since N-030 the net
  is reachable: the losing machine's startup snapshot (taken before the import
  that lost the edit) holds its version, and the settings page's snapshot
  browser writes it back as a new edit that wins on every machine.
- **N-009** · declined `2026-0805-2048-phase5-sync` — Translation download
  buttons on the settings page. Downloading 66 books from a web handler needs
  its own progress stream and concurrency guard, and `pbstudy download`
  already does the job.
- **N-010** · declined `2026-0805-2012-phase4-sermon-builder-ai` — JavaScript
  reorder for outline sections. The up/down buttons are plain POST forms that
  work with JS disabled and are keyboard-accessible for free.
- **N-011** · declined `2026-0805-2238-compaction` — A compaction button in the
  settings page. Compaction is neither additive nor reversible, and the
  retention window that makes it safe is one only the user can choose; it
  stays a command.
- **N-012** · declined `2026-0805-2238-compaction` — A database-only
  compaction mode. bytdb's file is append-only, so `DELETE` reclaims nothing on
  disk; the saving is in the sync folder. A smaller database is
  `pbstudy backup`. *Premise loosened 2026-10-12:* bytdb v0.19+ has `VACUUM`
  (`Engine.Compact`), which does shrink the file on demand, and btypedb
  auto-compacts the log once it has grown enough. The decision may deserve a
  second look. Since 2026-10-14 (N-017), `compact` ends every real pass by
  compacting the file, but it still requires a sync directory, so there is
  no database-only mode.
- **N-020** · raised `2026-1014-0741-work-next-list-n019-n005-n001` ·
  declined 2026-11-28, `2026-1128-2105-n020-decline-refusal-fallback` —
  Server-side refusal fallback for sermon drafts
  (beta `server-side-fallback-2026-07-01` with `fallbacks: "default"`).
  Declined by the user. For Sonnet 5.5, the
  `"default"` form retries only `cyber` and `frontier_llm` declines (on
  Sonnet 5). A sermon draft is almost never either. It does not retry
  `general_harms`, `bio` or `reasoning_extraction`, and `general_harms` is
  the one category a sermon could plausibly trip, for example on a passage
  about violence. So the fallback does not cover the refusal this app could
  actually see. Meanwhile the beta header would sit on a hand-rolled client
  whose `anthropic-version` is pinned so behaviour cannot change without a
  code change, and a retired beta would 400 every draft. A refusal stays what
  `ai/draft.go` makes it today: a user-facing error, not an empty draft.
  **Reopen if** drafts are ever declined in `cyber` or `frontier_llm`, or if
  the `"default"` routing for Sonnet 5.5 grows to cover `general_harms`.

## Closed

Closures before this file existed are recorded in the session docs' bodies.
The entries below are the ones found done while seeding the file.

- **N-037** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-30, `2026-1130-1404-n037-safari-mac-n040-ios` —
  Forms marked `data-guard-unsaved` (the note editor and the verse hub's
  quick note) ask before a page with unsaved typing is left, and
  Cmd/Ctrl+S saves (`assets/js/app.js`). Chrome's real dialog is covered by
  `tools/browsercheck` (`cd tools/browsercheck && go run .`, since
  `2026-1130-1346-n037-browsercheck-chrome-dialog`). It runs 21 checks:
  a nav-link click, Back, closing the tab, Cmd+S, the rejected-save page and
  the quick note. With the handler's prompt lines commented out, 13 fail.
  The user checked Safari 26.2 on the Mac by hand on 2026-11-30, against a
  throwaway local server. Leaving before any typing gave no prompt. After
  typing, a nav-link click prompted (Cancel kept the text), Cmd+W prompted,
  and Cmd+S saved without a prompt or a Save As sheet. The iPhone check
  became N-040.

- **N-039** · raised `2026-1128-2126-n029-snapshot-retention` · closed 2026-11-30, `2026-1130-1327-n039-snapshot-name-collisions` —
  Snapshot names now carry milliseconds (`study-20261130-120000.123.bytdb`),
  and a process never hands out the same name twice. `backupNamer.next`
  reserves each stamp under a mutex as it mints it, before Backup's temp
  file exists, and steps a millisecond at a time past any finished snapshot
  or `.backup-tmp` already in the folder. A clock stepped backwards does not
  reuse names either. Across machines nothing can be checked before sync
  delivers, so a clash needs the same millisecond, and its cost is one
  unpruned conflict copy. A host tag was considered and not taken: it would
  put a free-form string into a name pruning must match exactly. Whole-second
  names from before are still dated, listed and pruned (`legacyStampLayout`).
  Mixed folders are ordered by `snapshotSortKey`, which pads a legacy stamp
  to `.000`: as text, `…120000.bytdb` sorts after `…120000.500.bytdb`.
  `ListSnapshots` orders by `Taken`. The restore set-aside name gained the
  millisecond too, so two restores in one second no longer share it. Three
  `pbstudy backup` runs within one second wrote three files.

- **N-038** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-30, `2026-1130-1320-n038-draft-download` —
  `GET /sermons/:id/draft.md` (`handleSermonDraftMD`) serves `draft_md`
  byte for byte as `<slug>-draft.md`. The suffix keeps it from colliding
  with the outline export's `<slug>.md`. No title line is prepended,
  because the draft keeps the outline's headings and would double it. A
  sermon with no draft gets a 404 that says so, not an empty file. The
  builder shows "Download draft (Markdown)" above the draft whenever
  `HasDraft()`. That includes drafting being off and a draft that failed
  to render. Both Markdown downloads share `writeMarkdownAttachment`.

- **N-034** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-30, `2026-1130-1313-n034-list-cap-notice` —
  When a list stops at its cap and more rows exist, the notes and sermons
  lists say so: "Showing the 500 most recently edited of 612 notes. Show
  all 612, or search for an older one." The sermons notice has no search
  link. `web.listTotal` runs `CountNotes`/`CountSermons` only when a list
  comes back full, so a list of exactly 500 makes no claim and an ordinary
  page makes no extra query. "Show all" (`?all=1`, `study.NoLimit`) was
  added beyond the item's text, because sermons are not searchable and
  sermon 501 had no other way in. The builder's picker now uses the
  titles-only `study.NoteTitles` and is uncapped, which matches the
  handler's existing comment that it "offers every live note".

- **N-032** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-30, `2026-1130-1301-n032-batched-first-import` —
  The import now applies each entity folder in one transaction instead of
  one commit per record. `syncEntity` makes the clock comparison for the
  whole folder first, then `applyBatch` applies the winners with a savepoint
  per record. `ROLLBACK TO` undoes a failed or no-op record and clears the
  aborted block, so one bad record still fails alone. Imports are counted
  only after COMMIT. A folder with nothing due opens no transaction. `study`
  gained `ApplyNoteTx`/`ApplyTagTx`/`ApplyXrefTx`/`ApplySermonTx`. The old
  `Apply*(db, rec)` forms are now wrappers with one commit each. First
  import: 1.49 s → 65 ms at 500 notes, 6.04 s → 250 ms at 2000
  (`BenchmarkFirstImport`).

- **N-031** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-30, `2026-1130-1241-n031-symlink-safe-dir-check` —
  `cfg.checkDirsDisjoint` compared cleaned paths without resolving symlinks.
  On this Mac, resolving symlinks alone was also not enough: `~/PROJS` and
  `~/projs` (case-insensitive volume) and `/System/Volumes/Data/Users/x` and
  `/Users/x` (firmlink) are one directory under two spellings. Both paths
  are now resolved through `filepath.EvalSymlinks` (`resolveDir`: the
  deepest existing ancestor, then the missing tail re-appended) and compared
  twice: by path segment (`segmentRelation`, the old logic) and by file
  identity up each path (`identityRelation`, `os.SameFile`). A dangling link
  or an unresolvable sync dir is refused at startup. A sync dir spelled
  inside the data dir but led out by a link is now allowed. The error shows
  the resolved path, or a note on a case/firmlink alias. README "Syncing
  across machines" says so.

- **N-030** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-30, `2026-1130-1152-n030-snapshot-restore` —
  Restoring a snapshot was undocumented, and with sync on a whole-file
  restore is undone by the next import. The user chose all three parts. (1)
  README "Restoring a snapshot": the two ways back and what each does with
  sync on. (2) `pbstudy restore [snapshot]` (new `store/snapshot.go`
  `RestoreStudy`): runs without opening the live database, takes the data-dir
  lock (refused while serve runs), stages and checks the snapshot in the data
  dir (must already have a `notes` table: bytdb opens garbage as an empty
  database), copies the live file to `study.bytdb.before-restore-<ts>`, then
  renames the checked copy into place. With no name it lists snapshots; a bare
  name is looked up in `<sync>/backups`. (3) Snapshot browser
  (`web/handlers_snapshots.go`, `web/ui/snapshots.go`, `study/versions.go`):
  `/snapshots`, `/snapshots/:name` lists notes and sermons changed (with which
  parts) or deleted since, by content not clock; a note or sermon page shows
  the snapshot's version beside the current one with Replace or Restore as a
  new copy, written through the sync apply path under a fresh clock. Each
  request opens a private temp copy (`OpenSnapshot`), so the file in the sync
  folder is never touched. A tag deleted since stays deleted, and a sermon
  being drafted cannot be replaced (409). The error page now names
  `pbstudy restore`. Tests: store (listing, name checks, copy left alone,
  garbage and `bible.bytdb` refused, restore/refusals/undo), study (compare
  states, replace, undelete, copy, sermon), syncer (N-008 end to end: a whole
  restore is undone by the next import, the per-note restore wins on both
  machines), web (every page and action, 409, path escapes 404, conflict-copy
  name with a space, snapshot bytes unchanged) and the escape backstop. Real
  binary at 2000 notes: compare page ~70 ms, note page ~55 ms.
- **N-029** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-28, `2026-1128-2126-n029-snapshot-retention` —
  Snapshots were written only on demand and never removed. The user chose to
  prune automatically, keep 14, prune manual snapshots by the same rule, and
  check at startup and while running. New `store/backups.go`:
  `EnsureRecentBackup` snapshots when the newest `study-<stamp>.bytdb` is at
  least `BackupMaxAge` (24h) old, judged by the stamp in the name and not
  the mtime (a sync daemon resets mtime). `PruneBackups` keeps the newest
  `BackupKeep` (14), touches only names matching BackupStudy's own pattern,
  and removes `.backup-tmp` orphans older than a finished snapshot. `serve`
  runs the policy before the startup sync import, then hourly. The settings
  button and a default-folder `pbstudy backup` prune afterwards. An explicit
  `pbstudy backup <dir>` never prunes. The settings page and README state the
  retention. Tests cover foreign files left alone, keep floor of 1, temp
  orphans, a missing folder, name-based age and the full take/skip/take/prune
  cycle on a real store. Real binary: 16 old placeholders + 1 new → 14, second
  start skipped, explicit dir untouched.
- **N-027** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-28, `2026-1128-2116-n027-loopback-bind-host-allowlist` —
  The server bound every interface with no login. The user chose (a): it now
  listens on `127.0.0.1` by default. `PBSTUDY_BIND` (an IP literal, or
  `localhost`) opens it up, e.g. `0.0.0.0` for a phone on the LAN. Startup
  logs which mode is on, and warns when it is not loopback. The settings page
  shows the full listen address. The user also chose the Host allowlist: new
  `web/host.go` runs before the origin guard on every method. It answers 421
  unless `Host` is empty, an IP literal, `localhost`, the machine's host name
  (bare and `.local`), or a name in the new `PBSTUDY_HOSTS`. Tests: tables
  for `parseBind`, `Address`/`LoopbackOnly`, `Load` and the allowlist, plus a
  real-server test (GET and POST with a foreign Host get 421, by IP and by
  localhost get through), which fails with the middleware removed. Real binary:
  listens on `127.0.0.1` only by default, LAN IP refused; with `0.0.0.0` the LAN
  IP and host name answer and a foreign Host gets 421.
- **N-036** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-23, `2026-1123-0033-n003-n036-recently-deleted-restore` —
  A deleted note or sermon could not be brought back. New `/deleted`
  ("Recently deleted") lists every tombstone, most recently deleted first,
  each with a Restore button (`POST /notes/:id/restore`,
  `/sermons/:id/restore`) that lands on the restored item; a repeat click
  lands there too, and an id with nothing behind it is a 404.
  `study.RestoreNote`/`RestoreSermon` (`study/trash.go`) clear `deleted_at`
  and bump `updated_at`, so the next export beats the tombstone file. A
  sermon deleted mid-draft comes back `drafted` or `outline`, by the rule
  sync import already applied (now `settledStatus`). The open detail,
  decided: a restored note keeps only the tags that still exist. A tag
  deleted since stays deleted, because its delete was its own decision; the
  page says so and shows each note's surviving tags, and typing the tag
  back in revives it with its old id. Linked from the notes and sermons
  lists, both delete boxes, and a builder row whose note is deleted. Tests:
  `TestRestoreNoteBringsItBackWhole`,
  `TestRestoredNoteLeavesADeletedTagDeleted`, `TestRestoreSermon`,
  `TestSettledStatus`, `TestRestorePropagates` (deleted on A, restored on
  B, back on A), `TestRecentlyDeletedEndToEnd`. With the clock bump removed,
  the stamp check and the two-machine test both fail. Checked in Chrome on
  a scratch server: two notes and a sermon listed; Restore opened the note
  with its passage and both tags.
- **N-035** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-18, `2026-1118-1346-deep-look-reliability-performance-usability` —
  An outline section could not be edited. Heading, point and passage rows
  now carry a pencil that reopens the page with `?edit=<section id>`, which
  renders that row as a form; `POST /sermons/:id/sections/:sectionId/edit`
  saves through the new `study.UpdateSection`, which keeps the section's id,
  kind and position. A rejected reference comes back with the row still open
  on what was typed. No JavaScript. Checked in Chrome: fixed "The problm" in
  place and landed back on the row. That check found that Chrome skips
  `autofocus` when the URL has a fragment, so the edit link carries none.
  Tests: `TestUpdateSection`, `TestSermonBuilderSectionEditing`,
  `TestSectionEditEndToEnd`.
- **N-033** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-18, `2026-1118-1346-deep-look-reliability-performance-usability` —
  `/js/*` had no validator. `serveJS` now sends an ETag (hash of the bytes)
  and answers `If-None-Match` with 304. The scratch server's log showed
  `GET "/js/app.js" -> 304` on every page after the first.
  `TestScriptsRevalidate` pins it.
- **N-028** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-18, `2026-1118-1346-deep-look-reliability-performance-usability` —
  `pbstudy download` failed on the first bad response. Each book is now
  tried up to three times (waits of 1 s and 4 s) on a network error, a 5xx,
  a 429 or a truncated body; any other 4xx fails at once. Tested against a
  local stand-in server (`bible/download_test.go`). Not run against
  getbible.net.
- **N-026** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-18, `2026-1118-1346-deep-look-reliability-performance-usability` —
  No cross-origin guard on POST. New `web/origin.go`: a middleware refuses
  any non-GET request whose `Sec-Fetch-Site` is not `same-origin`/`none`, or
  whose `Origin` host differs from the `Host` header; requests with neither
  header pass. The draft stream (a GET that spends money) makes the same
  check. Tests cover the rule as a table and through a real server; in
  Chrome the app's own forms still save. A cross-site page was not built to
  attack it for real. Who may reach the port at all is N-027.
- **N-025** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-18, `2026-1118-1346-deep-look-reliability-performance-usability` —
  Conflict copies were read as records. The failing test showed the older
  copy winning on the first pass ("Loser"), and a stray copy bringing a
  compacted note back as a row. Now a `.json` file not named for the id it
  carries is never imported, never counts as the file's stamp for export,
  and is named as a problem on every pass until removed (`strayCopy` in
  `syncer/files.go`). Not merged even when newer, because it outlives the
  record and would resurrect it after compaction. `serve` now also prints
  the problem lines at startup, not only their count.
- **N-024** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-18, `2026-1118-1346-deep-look-reliability-performance-usability` —
  An unclean exit stranded the last edit. SIGHUP now runs the shutdown
  flush, and `serve` schedules one debounced export after its startup
  import. Checked on a scratch server: closing the pty it ran under left the
  note's file written and exit status 0; after `kill -9` inside the debounce
  the file was missing, and 3.5 s into the next start it was there with no
  edit made.
- **N-023** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-18, `2026-1118-1346-deep-look-reliability-performance-usability` —
  A finished AI draft was not exported. `saveDraft` now calls
  `Syncer.Touch`. `TestSaveDraftSchedulesSyncExport` checks the pending flag
  through the new exported `Syncer.Pending`.
- **N-022** · raised `2026-1118-1346-deep-look-reliability-performance-usability` · closed 2026-11-18, `2026-1118-1346-deep-look-reliability-performance-usability` —
  A draft stream that stopped without a stop reason was saved as finished.
  `readStream` now returns an error (with the partial text, which is still
  saved) unless it saw a `stop_reason` or `message_stop`.
  `TestDraftStreamCutShort` failed before the fix. Not seen against the real
  API; N-004's live run is the chance.
- **N-021** · raised `2026-1014-0741-work-next-list-n019-n005-n001` · closed 2026-10-14, `2026-1014-0741-work-next-list-n019-n005-n001` —
  Found by N-001's check: the ScriptTagger config never took effect. The
  tagger replaces `BLB.Tagger` with its defaults on load, so the inline
  object emitted *before* the script tag was discarded: popups quoted NKJV,
  `HyperLinks` stayed `"none"` (it takes `"all"/"none"/"hover"`, not a
  bool), and `blb-no-tag` was never excluded, so scripture containers were
  tagged too (a control page in Chrome tagged a `blb-no-tag` div). Now a
  deferred `/js/blb-tagger.js` runs right after the tagger, reads
  translation and exclusion class from data attributes, and sets the
  documented properties. Checked in Chrome on the real app: `Translation`
  KJV, `HyperLinks` "all", `NoSearchClasses` includes `blb-no-tag`, popup
  reads "Romans 8:28 (KJV)". `TestTaggerConfigFollowsTagger` pins the order.
- **N-001** · raised `2026-0805-1823-phase1-skeleton-reader` · closed
  2026-10-14, `2026-1014-0741-work-next-list-n019-n005-n001` — ScriptTagger hover popups in a real browser, inside
  note bodies. Chrome (via the extension) now reaches localhost. On a
  scratch server, a note body's "John 3:16", "Romans 8:28" and "Eph 2:8-9"
  were all tagged, and hovering one opened the BLB popup with the verse
  text. The app's own reference chip and the scripture card were not tagged.
  The check also found that the tagger config was being ignored, raised and
  fixed as N-021. After the fix the popup quotes KJV.
- **N-019** · raised `2026-1012-0131-bytdb-v0212-upgrade-next-list-seed` ·
  closed 2026-10-14, `2026-1014-0741-work-next-list-n019-n005-n001` — `DefaultModel` is now
  `claude-sonnet-5-5` (same price as `claude-sonnet-5`). Re-checked against
  Sonnet 5.5's rules: the request sends no sampling params, no `thinking`
  and no `tool_choice` (each would 400), and adaptive thinking still streams
  thinking blocks, so the status event is unchanged. `TestDraftRequestShape`
  now also bans `tool_choice`; `ai` and `web` tests green. Not observed live;
  that is N-004.
- **N-017** · raised `2026-1012-0131-bytdb-v0212-upgrade-next-list-seed` ·
  closed 2026-10-14, `2026-1014-0734-n002-n006-n017-n018-escape-backstop-sigterm-vacuum-sidecar` — `pbstudy compact` grew the file it purged. New
  `Store.CompactStudy` calls `Engine.Compact` (the native form of `VACUUM`,
  no transaction), and every non-dry-run `compact` ends with it and prints
  `Study database  before → after bytes`. Checked on a scratch data dir:
  deleting 4 of 6 notes left `study.bytdb` at 16,595 bytes after the purge,
  and 5,346 after compaction. `TestCompactStudyShrinksAfterDeletes` pins the
  shrink and that the surviving row reads back through the same handle.
  README and usage text updated.
- **N-018** · raised `2026-1012-0131-bytdb-v0212-upgrade-next-list-seed` ·
  closed 2026-10-14, `2026-1014-0734-n002-n006-n017-n018-escape-backstop-sigterm-vacuum-sidecar` — Backup left a `.lock` sidecar in the synced backups
  folder. `BackupStudy` now removes it once `Backup` returns
  (`removeLockSidecar`, symlink-resolved the way btypedb names it). The
  sidecar race btypedb guards against needs a second opener of the same path,
  and nothing opens a freshly minted snapshot. `store/store_test.go` checks
  that only the `*.bytdb` file remains, directly and through a symlinked
  folder; both tests fail with the removal disabled.
- **N-006** · raised `2026-0805-2048-phase5-sync` · closed 2026-10-14, `2026-1014-0734-n002-n006-n017-n018-escape-backstop-sigterm-vacuum-sidecar` —
  No signal handler without sync. `installShutdownFlush` now takes a nil
  syncer (skips the flush, still closes the store) and `cmdServe` installs it
  unconditionally. Checked on a scratch server with no `PBSTUDY_SYNC_DIR`:
  `SIGTERM` printed "Stopping (terminated) ..." and the process exited through
  `st.Close()`.
- **N-002** · raised `2026-0805-1917-phase2-notes-tags-xrefs` · closed
  2026-10-14, `2026-1014-0734-n002-n006-n017-n018-escape-backstop-sigterm-vacuum-sidecar` — No framework backstop for the escaping rule. Added
  `web/ui/escape_test.go`: it walks every view struct with reflection,
  poisons every exported string it can reach with `"'><script>`, renders,
  and fails on any raw payload. Fields that are constrained upstream (validated
  translations, `NormalizeScope`, handler-built URLs, sync-report counts) are
  listed in `trustedFields`, each with where the constraint lives. A new field
  is poisoned automatically. The first run found four sinks, all fixed:
  `ErrorPage` heading/detail (echo URL path segments; latent because browsers
  percent-encode `<` in paths, but reproduced with a raw request on a scratch
  server), Settings `kv()` (environment paths), `kindLabel`'s fallback (a
  sync-file kind), and record ids in hrefs/actions (sync import accepts any
  non-empty id). Ids now go through `pathSeg()` (`url.PathEscape`) in
  `NoteURL`/`TagURL`/`SermonURL`, section buttons and xref delete; that is a
  no-op on UUIDs.
- **N-013** · raised `2026-0805-1823-phase1-skeleton-reader` · closed
  2026-10-12 — Confirm the exact model ID for the AI draft rather than
  trusting `claude-sonnet-5` from `PLAN.md`. Checked against the current model
  list: `claude-sonnet-5` (`ai/draft.go:41`, `DefaultModel`) is a valid,
  still-served ID. It is no longer the newest Sonnet; see the session report.
- **N-014** · raised `2026-0805-1917-phase2-notes-tags-xrefs` · closed
  `2026-0807-0954-bytdb-v091-workaround-removal` — bytdb's `DISTINCT` +
  qualified `ORDER BY` constraint. Fixed upstream in bytdb v0.9.1; the
  workaround was removed, and `study/queries_test.go` guards it.
- **N-015** · raised `2026-0805-2048-phase5-sync` · closed
  `2026-0805-2238-compaction` — Nothing prunes tombstones. `pbstudy compact`
  removes expired tombstones from the database and the sync folder.
- **N-016** · raised `2026-0805-2012-phase4-sermon-builder-ai` · closed
  `2026-0805-2048-phase5-sync` — `status` can stick at `drafting` if the
  process dies mid-draft; sync must not treat it as meaningful. Import
  normalizes it (`study/sync.go:558`): `drafting` becomes `drafted` or
  `outline`. Locally the stuck value stays harmless. No UI shows sermon status
  and nothing gates on it; the draft lock is in memory (`s.drafts.begin`).
