# pbstudy — N-003 declined, N-036 built: Recently deleted with Restore

Session id: `3f6e6933-dcd9-4ef7-9d91-651f64fc53e7`

Two Next-list items, each pasted in by the user.

---

## N-003: `ChapterMarks` cache, declined (`14dc1ad`)

The 2026-11-18 measurement (`2026-1118-1346-deep-look-reliability-performance-usability`)
had already answered it: with every note in the database anchored in the one
chapter, the worst case for a query filtered by book and chapter,
`ChapterMarks` took 1.2 ms at 500 notes and 5.8 ms at 2000. Re-checked
before deciding: `web/handlers_read.go:143` is still the call, and neither
`study/marks.go` nor the handler has changed since the measurement.

A per-chapter cache would have to be invalidated on every study write (note,
anchor and xref edits, and each sync import) to save a few milliseconds
nobody would notice. Moved from Open to Non-goals, keeping the fallback: if a
chapter ever loads slowly, the fix is that cache, not a schema change.

Format note: the entry is written `raised … · declined <date>, <stem>`, like
the Closed entries. The older Non-goals entries say only `declined <stem>`.

---

## N-036: Recently deleted, with Restore

### The premise held

Every delete in `study/` already set `deleted_at` and bumped `updated_at`,
leaving the row, and a note's anchors and tag links, in place until
`pbstudy compact` purged them (90 days by default, `syncer.DefaultRetention`).
`DeleteNote`'s own comment noted that an undelete would be "a one-column
UPDATE away". So no new storage was needed: the page lists tombstones and a
restore runs the delete's UPDATE in the other direction.

### Data layer: `study/trash.go` (new)

- `DeletedNotes(db, limit)` and `DeletedSermons(db, limit)`: tombstoned rows,
  most recently deleted first, wrapped as `DeletedNote{Note, DeletedAt}` and
  `DeletedSermon{Sermon, DeletedAt}`. Notes get their anchors and tags from
  the same batched `attachRefsAndTags` a live list uses. That helper keys on
  note id only, so a tombstone's children load normally. `attachTags`
  already filters out deleted tags, so the listed tags are exactly what the
  note would come back with.
- `RestoreNote(db, id) (bool, error)`: `deleted_at = NULL`,
  `updated_at = now`, only `WHERE deleted_at IS NOT NULL`. It returns false
  with no error when nothing was in the bin under that id: already restored,
  compacted, or never a note.
- `RestoreSermon(db, id) (bool, error)`: same, in a transaction, which also
  settles the status. A sermon deleted while drafting is stored as
  `drafting`, because the generator's final save is refused once the row is a
  tombstone. It comes back `drafted` if it has draft text and `outline` if
  not.
- `settledStatus(status, draftMD)` in `study/sermons.go`: that rule, pulled
  out of `ApplySermon` (`study/sync.go`), which had it inline for the same
  reason. Sync import and restore now share one function.

**The sync clock.** Last writer wins on `updated_at`. The delete wrote a
tombstone file stamped T1; the restore stamps T2 > T1, so the next export
overwrites the file with the live record and every other machine brings the
row back. Without the bump the restore would never leave this machine.

### The open detail: tags, decided

The item flagged it: a note's tag links survive the note's own delete, but
not the later delete of the tag (`DeleteTag` physically removes every link,
deleted notes' links included). Decision: **a restored note comes back with
only the tags that still exist.** A tag deleted in the meantime stays
deleted, because its delete was its own decision and a restore should not
quietly undo it. The page says this above the notes list and shows each
note's surviving tags. Typing the tag back into the note revives it with its
old id (`ensureTag`'s existing revive path). `DeleteTag` is unchanged.

### Web

- `GET /deleted` (`web/handlers_deleted.go`, `web/ui/deleted.go`): "Recently
  deleted", with a Notes group (title, passage and tag chips, excerpt,
  deleted time) and a Sermons group (title, section count, drafted chip,
  deleted time), each row with a Restore button. Titles are not links, since
  a deleted note's own page is a 404. The page has no nav tab, because it
  belongs to Notes and Sermons both. The header copy reads the retention
  from `syncer.DefaultRetention` and says "by default", since `compact` takes
  a shorter window if asked.
- `POST /notes/:id/restore` and `POST /sermons/:id/restore` redirect (303)
  to the restored item. If nothing was restored but the item is live (a
  second click, another tab), they redirect there as well. Otherwise they
  answer 404, naming compaction as the likely reason. Being POSTs,
  `syncOnWrite` schedules the export.
- Links to the page: the bottom of the Notes and Sermons lists (shown even
  when empty, since deleting the last note is when someone asks where it
  went), both delete boxes' text, and the builder's "This note has been
  deleted." row.
- CSS: `.trash-row` (grid, Restore on the right), `.trash-main`,
  `.trash-when`, `.trash-link` in `assets/styles/app.styl`.
- Left out on purpose: tags (retyping one revives it) and cross-references
  (one line to re-add). Neither loses work the way a note or an outline
  does.

### Tests

| Test | Pins |
| --- | --- |
| `TestRestoreNoteBringsItBackWhole` | listing; refs, tags and verse lookup back; export stamp after the tombstone's; repeat and unknown id give `false, nil` |
| `TestRestoredNoteLeavesADeletedTagDeleted` | the tag decision; retyping revives the old tag id |
| `TestRestoreSermon` | mid-draft delete comes back `outline` / `drafted` with outline and draft intact |
| `TestSettledStatus` | the shared rule |
| `TestRestorePropagates` (`syncer/`) | deleted on A, synced, restored on B, back on A with refs, tags and outline; one more pass moves nothing |
| `TestRecentlyDeletedEndToEnd` (`web/`) | real server: routes, page contents, 303 targets, repeat click, 404, list links, builder row |

Mutation checks: with the clock bump removed from `RestoreNote`, the stamp
assertion and the two-machine test both fail. With `settledStatus` removed
from `RestoreSermon`, both sermon cases fail. Full suite, `go vet` and
`gofmt` are clean.

### Checked in Chrome

On a scratch server (data dir in the session scratchpad, port 8471): two
notes and a sermon were created and deleted over HTTP, and the page listed
all three with chips and times. Clicking Restore on a note opened it with its
passage and both tags (log: `POST …/restore -> 303`). The note's delete box
shows the new text with the link. The server was then stopped by PID and the
tab closed.

Seen in passing, not touched: on pages shorter than the window, the area
below the footer is dark. It shows on the existing note page too.

---

## State at end of session

- `main`: `14dc1ad` (N-003) plus one commit for N-036 and this doc, pushed.
  Build, `go vet` and all tests pass.
- Scratch server stopped by PID. The Chrome tab is closed. Scratch data lives
  only in the session scratchpad.

## Next

Closed: N-036. Declined: N-003. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: None.
Full list: `ai_docs/todo/next-list.md`.
