# pbstudy — N-031: the data/sync separation check judges real locations

Session id: `925e12c9-c9ef-4f0f-89d5-b280ff4ed96f`

The user pasted in one Next-list item. This session follows N-030
(`2026-1130-1152-n030-snapshot-restore`, `1a7d55f`).

---

## The item

`cfg.checkDirsDisjoint` is the one check that keeps the live, unlocked,
append-only databases out of the sync daemon's folder. It compared cleaned
path strings, so a data dir reached through a symlink into the sync folder
(or the reverse, e.g. `~/iCloud` → `~/Library/Mobile Documents/...`) passed.
The proposed fix was to resolve both through `filepath.EvalSymlinks` (the
deepest existing ancestor for a sync dir that is not created yet) before
comparing.

## What was found first

A probe on this Mac showed that resolving symlinks would not close the hole
by itself. `EvalSymlinks` leaves both of these alone, though `os.SameFile`
says each pair is one directory:

- `~/PROJS` and `~/projs`: APFS is case-insensitive by default
- `/System/Volumes/Data/Users/x` and `/Users/x`: a firmlink, not a symlink

So the fix goes further than the item: it also compares by file identity.
This was decided without asking. It closes the same defect the item
describes, on the platform this app runs on.

## What changed

`cfg/cfg.go`. `checkDirsDisjoint` is now three steps:

1. **`resolveDir`** for both paths. Clean, then `EvalSymlinks`. On "does not
   exist" it climbs to the deepest ancestor that exists, resolves that, and
   re-appends the missing tail. The tail has no links, since none of it
   exists, and `os.MkdirAll` later creates it as plain directories. It
   climbs only on not-exist:
   - a **dangling symlink** (Lstat finds it, but it can't be followed) is
     an error, because its target could later be created inside the data
     dir
   - any other failure (permission, a loop, ENOTDIR) is returned
2. **`segmentRelation`**: the old prefix comparison, now run on resolved
   paths. It is the only comparison that works for a sync dir not created
   yet. `withTrailingSep` fixes a latent bug: a root path already ends in a
   separator, so `"/"+"/"` = `"//"` never matched anything.
3. **`identityRelation`**: runs only when the segment comparison finds
   nothing. Each step compares with `os.SameFile` (device and inode):
   - the existing self-and-parents of `sync` against `data`: equal, or sync
     inside data
   - the parents of `data` against `sync` (only when sync exists): data
     inside sync

   This needs resolved paths. Unresolved, the parents of `/a/link/data` are
   `/a` and `/`, never the parents of the link's target.

The result is a `dirRelation` enum (`dirsDisjoint`, `dirsSame`,
`syncInsideData`, `dataInsideSync`). The three refusal messages are
unchanged. The error fields now hold the configured paths, plus
`data_dir_resolved` / `sync_dir_resolved` when resolving changed them. A
`note` is added when only the identity comparison found the nesting (letter
case or a firmlink), so a refusal of two unrelated-looking paths doesn't
read as a bug. `logger.LogErr` prints all of these at startup.

Behaviour changes:
- **Refused at startup now:**
  - a sync path through a dangling link
  - a sync dir that can't be resolved (permission denied, for example).
    Before, serve started and the exports failed.
- **Allowed now:** a sync dir spelled inside the data dir where a symlink
  leads out of it (e.g. `~/.pbstudy/out/pb` with `out` → `~/cloud`). The
  files really land in `~/cloud`, so physical location decides in this
  direction too. This is the one place the check got less strict.

`README.md`, "Syncing across machines": one paragraph. The two folders must
be separate trees. pbstudy refuses to start if one is inside the other, and
it judges this by where the folders are on disk (a symlink, letter case or
a `/System/Volumes/Data` path still counts as nested).

## Verification

- `cfg/cfg_test.go`:
  - `TestCheckDirsDisjoint`: the original table, unchanged in cases, now
    rooted in an empty temp dir. Its `/home/x/...` paths had begun to go
    through the macOS `/home` automounter on every lookup, about 0.2 s a
    case. The trailing-slash case still reaches the function with a
    trailing slash.
  - `TestDirAtRoot`: `segmentRelation` with `/` both ways, and the full
    check with a data dir of `/`.
  - `TestCheckDirsDisjointOnDisk`, real dirs and links:
    - data through a link into sync
    - data through a link that points two levels inside sync (pins why
      resolution comes before identity)
    - the iCloud shape (sync through a link, data under its target)
    - sync not created yet through a link into data
    - sync is a link to data
    - separate trees with sync through a link (allowed)
    - sync spelled inside data but led out by a link (allowed)
    - a dangling link (refused)
  - `TestCheckDirsDisjointCaseInsensitive`: same dir in other case, sync
    inside data not yet created, data inside sync. Each must carry the
    `note` field. Skipped on a case-sensitive volume.
  - `TestResolveDir`: missing tail re-appended under the resolved ancestor.
  - `TestLoadRefusesLinkedSyncDir`: `Load` end to end.
- Mutation checks:
  - Resolution and identity both off: every symlink case fails.
  - Identity off only: the case-insensitive test fails.
  - Resolution off only: these fail:
    - the deep-link case
    - the led-out case
    - the dangling case
    - `TestResolveDir`

  The file was restored after each run and compared byte for byte.
- `gofmt -l`, `go vet` clean. `go test ./...` passes.
- Real binary, scratch dirs:
  - The iCloud shape refused with `data dir must not be inside the sync
    dir` and `sync_dir_resolved` shown.
  - `Study` vs `STUDY/sync` refused with the note.
  - A valid sync dir through a link (`pbstudy sync`) created
    `notes/ tags/ xrefs/ sermons/ backups/` through the link and exited 0.

## Not done, on purpose

- No case-folding string compare. The identity comparison covers letter
  case on whatever volume is in use, and gives no false positives on a
  case-sensitive one.
- No firmlink test. A test can't create a firmlink. The same identity path
  is covered by the case test.

## Next

Closed: N-031. Declined: None. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: None.
Full list: `ai_docs/todo/next-list.md`.
