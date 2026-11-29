# pbstudy — N-027: loopback by default, and a Host allowlist

Session id: `14b0a328-356a-4a14-864a-610dd5b04a35`

One Next-list item, pasted in by the user. This follows the N-020 session
(`2026-1128-2105-n020-decline-refusal-fallback`, `4bf0788`).

---

## The item

The server bound every interface (`cfg.Address` returned `":port"`) with no
authentication, on purpose, so a phone on the LAN could read the notes. On a
shared network anyone could therefore read and delete the notes, and spend
the API key through the draft endpoint. The N-026 origin guard does not help
here: these are direct requests, not a browser being steered. N-027 asked for
the default: (a) loopback, with opt-in to the LAN; (b) keep all interfaces,
with opt-in to loopback; or (c) leave it. A related idea was a name-based
`Host` allowlist to shut out DNS rebinding.

## Decisions (asked with AskUserQuestion)

1. **Default bind:** the user chose **(a)**, loopback with opt-in to the LAN
   (recommended).
2. **Host allowlist:** the user chose **yes** (recommended).

## What changed

### `cfg/cfg.go`
- New `EnvBind = "PBSTUDY_BIND"` and `EnvHosts = "PBSTUDY_HOSTS"`, and
  `DefaultBind = "127.0.0.1"`. The comment on `DefaultBind` gives the
  reasoning: there is no login, and a laptop carries its defaults onto every
  network it joins.
- New fields `Config.Bind` and `Config.ExtraHosts`, both filled by `Load`.
- `parseBind` accepts an IP literal (brackets allowed for IPv6) or
  `localhost`, which maps to `DefaultBind`. A host name is refused rather
  than resolved, so the interface that gets bound is never a guess and a
  typo cannot resolve to something else.
- `parseHosts` splits on commas, then trims, lowercases and drops a trailing
  dot from each name. Empty entries are dropped.
- `Address()` is now `net.JoinHostPort(bind, port)`. A Config with no Bind
  (tests build these by hand) falls back to loopback, never to every
  interface.
- New `LoopbackOnly()`, used by the startup log.

### `web/host.go` (new) — DNS rebinding guard
- The file header explains the attack with a diagram. The DNS answer for an
  attacker's domain is switched to 127.0.0.1 after their page loads. The
  browser still treats the page as same-origin, so it passes the origin
  check and can read the responses. The one thing the attacker cannot
  change is the name in `Host`.
- The rule: an empty Host, an IP literal, `localhost`, the machine's
  `os.Hostname()` (bare and `.local`) or a `PBSTUDY_HOSTS` name passes.
  Anything else gets a **421** with a plain-text body (no app layout, so
  nothing leaks).
- Every IP literal is allowed, not only the bound one. Rebinding needs a
  name, and this keeps `http://192.168.x.x:8000` working without listing
  the machine's interfaces. The port is not checked, for the same reason
  and so a proxy or port forward keeps working.
- It applies to **every method**, GET included. Unlike the CSRF case, the
  harm here is reading.
- `hostAllowlist` is built once in `web.New`. `guardHost` is registered
  after `rweb.RequestInfo` and before `guardCrossOrigin`.
- `PBSTUDY_HOSTS` was not asked for. Without it, a user who reaches the
  machine by a router or Tailscale name would have no way back in.

### `web/server.go`, `web/ui/pages.go`, `web/handlers_read.go`, `main.go`
- `Run` logs one of two lines. In loopback mode it is an info line on how to
  open the app to the LAN. Otherwise it is a warning, on every start, that
  the app is reachable from the network with no login.
- The settings page shows "Listen address" (`127.0.0.1:8000`). The new
  `Address` field falls back to the old "Listen port" row when empty.
- The usage text lists both new variables.

### README
- The settings table lists both variables.
- New paragraph on reading on a phone, with the trust caveat and which names
  work.
- The cross-site section no longer says the server listens on every
  interface.
- New section: "Requests for other host names are refused".

## Verification

- `go test ./...`: all packages pass.
- New tests: `TestParseBind`, `TestAddress` (including `LoopbackOnly`),
  `TestLoadBind` (default, `0.0.0.0` with messy `PBSTUDY_HOSTS`, and an
  invalid bind), `TestHostAllowlist` (a table that includes
  `localhost.evil.example` and a trailing dot), `TestNewHostAllowlist`, and
  `TestUnknownHostIsRefused` against a real server. A mutation check showed
  the real-server test fails when `guardHost` is removed from the chain
  (POST got 303).
- Real binary, run from the scratchpad on port 8765:
  - Default: `lsof` shows it listening on `127.0.0.1:8765` only, and the LAN
    IP is refused. `localhost` returns 200; `Host: evil.example` returns 421
    with the plain-text message. The settings page shows `127.0.0.1:8765`.
  - `PBSTUDY_BIND=0.0.0.0`: the LAN IP returns 200, `Host: <hostname>`
    returns 200, a foreign Host via the LAN IP returns 421, and the startup
    warning is logged.

**Behaviour change:** reading on a phone now needs
`PBSTUDY_BIND=0.0.0.0`.

**Process note.** Following the N-020 note, nothing was committed until the
user ran `/sw`.

---

## Next

Closed: N-027. Declined: None. Raised: None.
Deferred: None. Promoted: None. Moved: None.
Updated: None. Full list: `ai_docs/todo/next-list.md`.
