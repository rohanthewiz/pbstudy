# pbstudy — N-020 declined: no server-side refusal fallback

Session id: `6ee12440-381b-4e86-951d-405efe104154`

One Next-list item, pasted in by the user. This continues the session that
declined N-007 (`2026-1128-2059-n007-decline-auto-compaction`, `70cc597`).

---

## N-020: server-side refusal fallback for drafts, declined

**The item.** Sonnet 5.5's safety classifiers can decline a request
(`stop_reason: "refusal"`). The API can re-serve a declined request on
another model within the same call. That takes the beta
`server-side-fallback-2026-07-01` with `fallbacks: "default"`. N-019 left
it out because it adds a beta header to the hand-rolled client and changes
how a refusal is billed.

**Where the code stands.** `ai/draft.go` sends a plain streaming request
pinned to `anthropic-version: 2023-06-01`, with no beta headers.
`readStream` already turns `stop_reason == "refusal"` into a user-facing
error ("The model declined to draft from this outline.") instead of an
empty draft. It ignores content blocks that are not text, so a `fallback`
block would pass through harmlessly.

**What the Claude API reference says** (the `claude-api` skill, Sonnet 5.5
section on safeguards and fallback):

- Sonnet 5.5 declines in five categories: `cyber`, `bio`, `frontier_llm`,
  `reasoning_extraction` and `general_harms`.
- `fallbacks: "default"` retries only `cyber` and `frontier_llm` declines,
  on Sonnet 5. It does not retry `bio`, `reasoning_extraction` or
  `general_harms`.
- Fallback attempts bill at the fallback model's rates (Sonnet 5 costs the
  same per token). Whether a refusal before any output is billed depends on
  its category. It counts against rate limits either way.
- The guide's default for new Sonnet 5.5 code is to turn fallbacks on and
  drop them only if the user declines.

**The finding that settled it.** The only category a sermon draft could
plausibly trip is `general_harms`, for example on a passage about violence.
`"default"` does not retry that category. So the fallback covers refusals
this app will almost never see, and misses the one it might. It also adds a
way for every draft to fail: the client pins its API version so behaviour
cannot change without a code change, and a retired beta header would 400
every request.

**Decision.** I put the guide's default and the finding to the user, with
three options: decline (recommended), add it anyway, or defer to Roadmap.
The user chose **decline**. N-020 moved from Open to Non-goals, with a
reopen condition: drafts declined as `cyber` or `frontier_llm`, or
`"default"` routing for Sonnet 5.5 coming to cover `general_harms`. No code
changed.

**Process note.** My first commit-and-push of the list edit was blocked by
the auto-mode classifier, because the user had not asked for a commit on
this item. The edit waited for this `/sw`.

---

## Next

Closed: None. Declined: N-020. Raised: None.
Deferred: None. Promoted: None. Moved: None.
Updated: None. Full list: `ai_docs/todo/next-list.md`.
