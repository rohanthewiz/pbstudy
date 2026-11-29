# pbstudy — N-007 declined: no automatic compaction

Session id: `6ee12440-381b-4e86-951d-405efe104154`

One Next-list item, pasted in by the user.

---

## N-007: tombstone churn between machines, declined

**The item.** Compaction is per machine. A machine that has not compacted
re-exports its tombstone files, and the others import and remove them again
on their next pass.

**Premise re-checked; still exact.**

- `syncer/compact.go`'s file comment ("What is still true afterwards")
  describes the same behaviour.
- The mechanism: machine A compacts and removes the row and `<id>.json`. B's
  export sees a local row with no file and writes it back. A's import treats
  the file as a record with no local row and creates a tombstone row. A's
  next compaction removes the row and file again. If A's import has not run
  first, the orphan branch removes the file anyway.
- `TestCompactRemovesExpiredTombstones` (`syncer/compact_test.go`, the
  "convergence" block) drives this end to end. B runs, A runs, B compacts, A
  compacts, and then neither machine imports or exports anything.
  `go test ./syncer -run TestCompact` passes.

**Why declined.**

- The churn is bounded by the stale machine's expired tombstones. It never
  brings back live data, because what returns is a tombstone, and every read
  in `study/` filters those out. It stops when that machine compacts.
- The only fix that removes it is compacting without being asked, for
  example on `serve` startup. N-011 already declined a compaction button for
  the same reason: the retention window is the user's call.
- Automatic compaction adds a hazard for a user who never compacts. A
  machine that was offline longer than the retention window comes back
  holding a row that was deleted elsewhere and exports it as live. A user
  who never runs `compact` never meets that hazard today.
- Considered and rejected: skipping old tombstone files with no local row on
  import. That stops the row from coming back, but the file is still
  rewritten by B and removed by A's orphan branch every cycle, so nothing
  that matters gets better.

Moved from Open to Non-goals in `ai_docs/todo/next-list.md`, with the
reasoning, in the `raised … · declined <date>, <stem>` format N-003 uses. No
code changed.

---

## Next

Closed: None. Declined: N-007. Raised: None.
Deferred: None. Promoted: None. Moved: None.
Updated: None. Full list: `ai_docs/todo/next-list.md`.
