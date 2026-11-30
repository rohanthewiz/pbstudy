# pbstudy — N-032: the first import applies each folder in one transaction

Session id: `f8ae723c-bd50-46fa-8ac4-d53db097333c`

The user pasted in one Next-list item. This session follows N-031
(`2026-1130-1241-n031-symlink-safe-dir-check`, `e64ab49`).

---

## The item

A new machine's first sync imports every record in the folder before the
first page is served. Each record was its own transaction, and each commit
is an fsync (the study database keeps bytdb's default sync). That cost about
3 ms per note: 1.5 s for 500 notes and 6.1 s for 2000. The proposed fix was
to apply each entity's files inside one transaction.

## What was found first

- **Baseline reproduced.** A new benchmark, `BenchmarkFirstImport`, matches
  the 2026-11-18 survey's shape: two anchors and two tags per note. It
  measured 2.99 ms/note at 500 and 3.02 ms/note at 2000.
- **A plain transaction would lose a guarantee.** The import promises that
  one bad record is named and every other record still lands. In bytdb, as
  in Postgres, a failed statement leaves the transaction block aborted, and
  every later statement is refused until it ends.
- **bytdb (v0.21.2) has savepoints, reachable as statements through
  `database/sql`.** `ROLLBACK TO SAVEPOINT` rewinds the staged writes and
  clears the aborted state (`sql/session.go`, `savepointControl`). A savepoint
  is an O(1) copy-on-write snapshot. A parse error does not abort a block,
  but an execution error does.
- **A long transaction blocks other writers.** In the default single-writer
  mode, a writable block holds the engine's writer lock from BEGIN to COMMIT.
  Reads are not blocked, because they run on snapshots.

## What changed

- **`study/sync.go`**
  - Each apply function now has a Tx form: `ApplyNoteTx`, `ApplyTagTx`,
    `ApplyXrefTx`, `ApplySermonTx`. Each writes through the caller's
    `*sql.Tx` and neither commits nor rolls back.
  - `ApplyNote`, `ApplyTag`, `ApplyXref` and `ApplySermon` keep their
    signatures. They are now wrappers that use the new `inTx` helper, with one
    commit per record. Restoring a version (`versions.go`) and the existing
    tests still use these.
  - `ApplyXref` and `ApplySermon` used to run their UPDATE and their fallback
    INSERT as two autocommit statements. Each is now one transaction.
  - A block comment explains the two forms, the fsync cost, and why a Tx form
    must never write through the `*sql.DB`: that write would wait behind the
    transaction's own writer lock, and bytdb refuses it with an error.
- **`syncer/syncer.go`**
  - `syncEntity` makes the clock comparison for the whole folder first, then
    hands the records that win (`due`) to the new `applyBatch`. Apply
    functions now take `(*sql.Tx, T)`.
  - `applyBatch` runs one BEGIN … COMMIT. Each record runs under
    `SAVEPOINT sync_record`.
    - Success: `RELEASE`.
    - Failure: the record's error is reported, then `ROLLBACK TO` and
      `RELEASE`.
    - No-op (`applied{Yes: false}`, a tag already current under another id):
      `ROLLBACK TO` and `RELEASE`, so "skipped" always means nothing was
      written.
    - Imports, notes and no-op skips are counted only after COMMIT succeeds.
    - If a savepoint statement or the commit fails, one problem line says
      none of the batch was imported and the next sync will try again. Both
      outcomes are safe: a row that did not land is still older than its
      file, and a row that did land is skipped next time.
    - With nothing due, no transaction is opened, so the usual startup
      import, where every file is already current, never takes the writer
      lock.
    - The doc comment has the savepoint diagram and the measured lock hold
      (about 0.2 s for 2000 incoming notes).
- **`syncer/syncer_test.go`**: `newHost` takes `testing.TB` so the benchmark
  can use it.

## Results

| First import | Before | After |
| --- | --- | --- |
| 500 notes | 1.49 s | ~65 ms |
| 2000 notes | 6.04 s | ~250 ms |

These are three runs each, with `-benchtime=1x`. Temporary timing inside
`applyBatch` put the batch at about 210 ms of the 250 ms and the single
commit at 3–5 ms. The rest is reading and decoding the files. The temporary
timing was removed, and the file was restored from a copy.

A CPU profile showed only about 40 ms of CPU in `ImportAll`. The first
post-change run measured 953 ms. It was a cold outlier, taken just after the
fixture had written 2000 files, and later runs were steady at about 250 ms.

## Verification

- **`syncer/batch_test.go` (new)**
  - `TestApplyBatchIsolatesEachRecord` drives `applyBatch` with hand-written
    apply functions:
    - `bad` writes a row, then runs an INSERT into a missing table, which
      aborts the block.
    - `after` must still land.
    - `noop` writes a row, then reports no change. The row must not stay.
    - `good` lands.

    It checks the counts, the problem text, and that the notes appear in
    order.
  - `TestApplyBatchReportsAnUnfinishedBatch` has an apply release the
    savepoint itself, so `applyBatch`'s own RELEASE fails. It checks that
    nothing is committed, nothing is counted, and the message says so.
  - `TestImportSQLFailureFailsAlone` goes through `ImportAll`. A tag file
    renames `t1-hope` to `Grace`, which another local tag already holds, so
    the unique index rejects it. A later file `t2-faith` must still import,
    and `t1-hope` must still be named `Hope`.
  - `TestImportTakesTheWriterLockOnlyWhenDue`:
    - With a write transaction held open, an import with nothing due must
      finish.
    - Control: with a newer file, the import must wait at least 200 ms, then
      land once the held transaction rolls back. Without this step, the
      first check would also pass if a held transaction stopped blocking
      writers.
- **`syncer/import_bench_test.go` (new)**: `BenchmarkFirstImport` at 500 and
  2000 notes. It writes the fixture with `writeRecord`, because building it
  through `CreateNote` would pay the per-commit cost being measured. Each
  iteration opens a fresh store.
- **Mutation check.** With `ROLLBACK TO SAVEPOINT` removed, both isolation
  tests fail with "current transaction is aborted". The file was restored.
- `gofmt -l` and `go vet ./...` are clean. `go test -race ./...` passes.
- The real binary was not run. The tests and the benchmark use the real
  `store.Open` and the real syncer against bytdb files on disk.

## Not done, on purpose

- **No chunking of large batches.** Each entity commits once. At 2000
  incoming notes the writer lock is held for about 0.2 s, and only during an
  import with records due. Chunking would add a limit and a loop for a cost
  nobody sees.
- **The stamps are still read before BEGIN.** `export(s.db)` reads them
  outside the transaction, so a local edit could land between that read and
  BEGIN. That window was much wider before: up to the whole 6 s pass for the
  last record. Closing it would mean passing the Export functions a
  transaction. Not raised as an item.

## Next

Closed: N-032. Declined: None. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: None.
Full list: `ai_docs/todo/next-list.md`.
