# pbstudy — N-037: Chrome's real "Leave site?" dialog, and `tools/browsercheck`

Session id: `74e49a88-1d20-452c-a737-9053e65f01c0`

The user pasted in one Next-list item. This session follows N-039
(`2026-1130-1327-n039-snapshot-name-collisions`, `21577aa`).

---

## The item

N-037 (Validate) was the unsaved-text guard in `assets/js/app.js`: forms
marked `data-guard-unsaved` (the note editor and the verse hub's quick note)
ask before the page is left with unsaved typing, and Cmd/Ctrl+S saves. On
2026-11-18 it was checked in Chrome with a synthetic `beforeunload` event
only. Still to see were the browser's real dialog on an actual navigation
and the same in Safari. The earlier check couldn't trigger the real dialog
through the Chrome extension, because a modal dialog blocks it.

## Approach

Drive a **separate headless Chrome over the DevTools protocol**, not the
user's browser through the extension. DevTools reports a beforeunload dialog
as `Page.javascriptDialogOpening{type: "beforeunload"}` and can answer it
(`Page.handleJavaScriptDialog`), so the modal doesn't block anything.
go-rod v0.116.2 was already in the module cache.

Two details decide whether such a check means anything:

- **Trusted input only.** Chrome shows a beforeunload dialog only to a page
  the user has interacted with (sticky activation). Clicks and keys go in as
  `Input.dispatchMouseEvent` / `dispatchKeyEvent`. Script-made `el.click()`
  would not count.
- **A dialog can hold renderer calls.** A link click's input event may not
  return until its dialog is answered. Every action that might raise one
  runs in a goroutine, and the script waits on a channel fed by
  `EachEvent`. URL reads go through `Target.getTargetInfo` (browser side),
  which works with a dialog open.

## Result in Chrome (158.0.8127.37, headless)

| Scenario | Result |
|---|---|
| Fresh editor, nothing typed, click the Read nav link | no dialog, left |
| Type, click Read, Cancel; click again, Leave | dialog both times; Cancel kept the page and text; Leave left |
| Type, Back (`Page.navigateToHistoryEntry`), Cancel | dialog; text intact |
| Type, Cmd+S | no dialog; landed on `/notes/<id>` showing the text |
| Save with ref `Xyzzy 99`, then click Read with nothing typed | server refused; dialog; text intact |
| Verse hub quick note (`/verse/43/3/16?t=kjv`): open `<details>`, type, click Read, Leave | dialog; left |
| Type, close tab (`Page.close`), Cancel; close again, Leave | dialog both times; Cancel kept the tab |

21 checks, 0 failures. Headless Chrome opens the dialog but doesn't draw it.
`-show` (below) runs a visible window for anyone who wants to see it.

**The check can fail.** With the two prompt lines in the beforeunload
handler (`ev.preventDefault()`, `ev.returnValue = ""`) commented out, the
run reports 13 FAILs: every dialog assertion. The two scenarios that expect
no dialog (nothing typed, Cmd+S) still pass, as they should. `app.js` was
restored from a copy and `git status` showed no diff.

## `tools/browsercheck` (made permanent at the user's request)

The scratch script became `tools/browsercheck/main.go`, its own module
(`github.com/rohanthewiz/pbstudy/tools/browsercheck`, with `go.mod` and
`go.sum`).

- **Own module.** go-rod and the `ysmood/*` packages stay out of pbstudy's
  `go.mod`. `go list ./...` at the root lists nothing under `tools/`, so
  `go build ./...` and `go vet ./...` there are unaffected.
- **Starts its own server.** It runs `go build` at the repository root
  (found by walking up to the go.mod whose module line is pbstudy's), then
  starts the binary on a free localhost port against an empty data dir in a
  temp directory. It strips every `PBSTUDY_*` variable and
  `ANTHROPIC_API_KEY` from the inherited environment, so an exported
  `PBSTUDY_SYNC_DIR` can't route the Cmd+S test note into the real sync
  folder, and `PBSTUDY_BIND` can't open it to the network. It takes no URL
  for the same reason. On exit it interrupts the server (kills it after 5s),
  closes Chrome and removes the temp dir. All of this lives in defers in
  `run`, so they also fire while a panic unwinds.
- **Never downloads a browser.** `findChrome` uses the installed Google
  Chrome (macOS path, then `launcher.LookPath`) and errors with a hint to
  pass `-chrome`. rod's automatic Chromium download is not used. Leakless is
  off (an unsigned helper unpacked to a temp dir; the defers cover cleanup).
- **Flags:** `-show` (visible window, 1.5s pause before answering each
  dialog), `-chrome`, `-repo`.
- **Failures report instead of hanging.** The first breakage run hung.
  After a missed dialog the tab was on `/read`, and `MustElement` waited
  forever for the note textarea. Fixed three ways:
  - each tab carries a 30s deadline (`tabDeadline`);
  - `value` looks up with a 2s timeout and returns a description of what
    was there instead;
  - `checker.scenario` recovers a panic into a FAIL line, so later
    scenarios still run.

  The hung run's own processes (its server, Chrome and binary) were stopped
  by PID and its temp dir removed. Chrome processes from another project's
  session were left alone.
- Ctrl+S off macOS, Cmd+S on it (`runtime.GOOS`), as a person there would
  press it.

`README.md` Development section now names the tool and how to run it.

## Safari: still open

Not automated: driving Safari needs its Remote Automation setting switched
on by hand, so a person has to look. The N-037 text now lists the steps:
type and click a nav link (prompt), Cmd+W (prompt), Cmd+S (save, no prompt,
no Save As sheet).

An iPhone check was also added. The README invites reading on a phone, and
iOS Safari is not expected to show a beforeunload prompt at all. That is not
verified here. If it's confirmed, the README's line about the warning should
say "desktop browsers".

A scratch server from this session was left running for the Safari check:
`http://127.0.0.1:8791`, PID 86899, data in the session scratchpad. Stop it
with `kill 86899`.

## Verification

- `go build ./... && go vet ./...` at the root pass; `go list ./...` has no
  `tools/` package.
- `cd tools/browsercheck && go vet . && go run .`: 21 PASS, 0 failures, no
  leftover `pbstudy-browsercheck-*` processes or temp dirs.
- Breakage run as above: 13 FAILs, finished on its own, cleaned up.

## Next

Closed: None. Declined: None. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: N-037 (Chrome half done via
`tools/browsercheck`; Safari on the Mac and iPhone remain).
Full list: `ai_docs/todo/next-list.md`.
