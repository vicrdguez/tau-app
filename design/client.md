# Connection truth

How the client talks to a tau server, and what it tells the user when the link or the server does not cooperate. [The app spec](spec.md) describes what appears on screen.

Except for [decision publications](#published-review-evidence), sections 3–5 follow the [protocol at Tau `6041b45f`](https://github.com/vicrdguez/tau/blob/6041b45f85fbce2c4864a5a004d2be8c5c7f93a7/docs/protocol.md#streams). The [host performance notes at the same revision](https://github.com/vicrdguez/tau/blob/6041b45f85fbce2c4864a5a004d2be8c5c7f93a7/docs/performance.md) describe the host features. The host protocol takes precedence over this document. Older `file:line` citations refer to `render-core` `b6bc814`; see [the path map](README.md).

---

## 1. One call

A call is one `POST /v1/<name>` with a JSON body of at most 1 MiB (`packages/host/src/http.ts:11`). Every call but `pair` carries `Authorization: Bearer tau.<device>.<secret>` (`devices.ts:23`). Every reply carries `Tau-Protocol: 1` (`http.ts:28`).

**The body decides the outcome, never the status** (`docs/core/protocol.md:46`):

| Reply body | Outcome | The client |
|---|---|---|
| `{"result": …}` | done | applies it |
| `{"refused": {code, message, …}}` (status 400–413) | not done; the server decided | shows it (§6) |
| `{"unknown": {code, message}}` (status 500, `http.ts:137-146`) | unknown | §2 |
| anything else, no reply, a cut, or no reply within **20 s** | unknown | §2 |

A proxy can answer 408 or 409 with a page of its own after the server committed; that is unknown, not refused.

**Order of checks on the server** (`http.ts:78-135`, build note `docs/core/build-notes/unit-2-host.md`): `Host` and `Origin`, then `pair`, then the token, then the call name, then the body. So `POST /v1/` with a good token answers `unknown_call` with the list of calls: the client uses that as its handshake (§7).

---

## 2. The outbox and resends

Every write call (tier `write` or `decide` in `keymap.toml`) is written to the **outbox** with its exact body **before** it is sent. The outbox lives on this device and survives a restart of the client.

| State | Meaning | Shown |
|---|---|---|
| `waiting` | saved locally, not yet sent | `waiting for the server` |
| `sending` | sent, no reply yet | `sending…` where the act happened |
| `done` | a `result` came | the entry leaves the outbox after 1 minute |
| `refused` | a `refused` came | the refusal's copy (§6), where the act happened; the entry stays until opened |
| `unknown` | §1 | the mauve `?` mark and `no reply`; counted by the `?` count tag |

**Request IDs.** `input` and `continue` carry a `requestId` the client makes once per send (a ULID, `r-01JCV8Q6W3M2`). The server stores it as `client:<device>:<requestId>` (`calls.ts:431`, `calls.ts:457`; `protocol.md:87-91`), so a resend from this device returns the first submission, and another device's ID can never collide with it.

### 2.1 On an unknown outcome

| Call | What the client does | Why it is safe |
|---|---|---|
| `input`, `continue` | resends the same body on the schedule of §2.2 | same request ID: the server returns the first submission (`docs/core/host.md:55`) |
| `setModel`, `setOptions` | resends the same body on the schedule of §2.2, but never after a restart of the client: a restored entry reads `may not have been applied · set it again` and `␣rt` is off for it | the same value comes back (`host.md` table, "A resend"); after a restart another device or the workflow may have set a newer value |
| `bind`, `addExtensions`, `removeExtensions` | resends the same body on the schedule of §2.2 | `bind` returns `repeated: true` (`projects.ts:211-214`). Adding an already-bound name or removing an absent name changes nothing. |
| `answer` | **never by the outbox.** The entry reads `? answer · render-core · Review the design #2 · no reply · open the decision to send it again` (the stored decision ID, `w1:3:design#2`, when the title is not held), and `␣rt` is off for it; `⏎` on it opens that decision. §2.3 | an equal resend after a fault starts the `then` task again (`docs/core/primitives.md:138`), so only the human sends it, through the readback (`spec.md` §5.7) |
| `create` | **never automatically**, and its `input` is not sent (§2.4). `␣rt` is off for it: the start page keeps the text, and `⌘⏎` there tries again. Entry: `No reply · a conversation may have been created · try again from the start page` | a retried `create` makes a second conversation, an accepted limit (`docs/core/README.md`, "Accepted limits") |
| `stop` | **never**. Entry: `No reply · the run may have stopped` | a second `stop` ends whatever runs then (`host.md:56`) |
| `pair` | never; §7 | a code works once, and a landed `pair` has used the name |

`x` on an outbox entry forgets it on this device; nothing is sent. `⏎` opens what the entry names and closes the outbox: an answer's decision, an input's conversation, the start page for a `create`; it never sends. Forgetting an `answer` entry also turns `␣ad` back on for that decision (§2.3): if the lost answer did land, a different one is refused with `conflict`.

### 2.2 The resend schedule

Automatic resends (the calls marked so in §2.1) follow one schedule per entry:

- The first try is at the next stream connection, or 1 s after the unknown outcome if the streams are connected (a 20 s timeout or a `storage_failed` leaves them up).
- Then on the stream backoff: 2, 4, 8, 16, 30 s, at most 6 tries in all. After that the entry waits for `␣rt`.
- **An entry older than 10 minutes, or one restored from an earlier launch, is never sent automatically.** It waits for `␣rt`, and its row says `not sent automatically · ␣rt retries`. An input not delivered on Friday does not start a run on Monday.
- `␣rt` on an entry sends it once, now, with the same body.

### 2.3 An answer with an unknown outcome

- **Drafts stay** until a `result` comes; a lost reply never loses the notes.
- **`␣ad` is off** for that decision while the entry is unknown (`answer sent 16:42 · no reply`).
- **The client settles the entry itself** when the server proves the outcome:
  - **Landed:** the inbox no longer lists that decision ID, and `decision` shows it `answered` with `by` this device and the same choice and notes. The entry turns `done`; the drafts clear; echo `Answered revise · the reply was lost, but it was recorded`.
  - **Not landed:** a fresh first frame of `inbox` (after a reconnect) still lists that decision ID open. The entry turns `not recorded`, `␣ad` is live again, and its readback opens with the same pick and the same notes when the user presses it. No server event opens it.
  - **Answered by another device, superseded or withdrawn:** the entry takes the copy of `conflict` or `not_open` (§6).
- **Otherwise** the entry stays unknown, and `␣ar` in that decision's view sends the stored body again, through the readback (`spec.md` §5.7).

**Offline writes.** With no stream connected, one write still works: ⌘⏎ in a composer puts the `input` in the outbox as `waiting for the server`, and it goes with its request ID when a stream connects (the first try of §2.2). Tau Assistant input must also pass the [server chat gate](#41-server-chat). Every other write is off (`· off`), and `␣ad`/`␣ar` echo `offline · answer when connected`. The start page's `⌘⏎` echoes `offline · start when connected`: it needs `create`, which is never queued.

### 2.4 Starting a conversation: `create`, then `input`

The start page's `⌘⏎` (`spec.md` §5.2) makes two calls, or three for a bare agent with a thinking level, in order, each its own outbox entry:

1. `create {project, workflow}`, or `create {project, model}` for the bare agent (`calls.ts:249-305`). Its result is `{conversation}`. For a bare agent the server sets the model and the project's working directory (`calls.ts:261-266`); for a workflow, the working directory and whatever the workflow's entry sets, after it has checked the workflow's options (`calls.ts:287-303`).
2. Only on `create`'s `result`, for a bare agent thinking above `off`: `setModel {project, conversation, model, thinkingLevel}`. `create` takes no level, and an unset level is `off`. The `input` is held until `setModel` has a reply, done, refused or unknown, then goes (or waits for the connection, as inputs do): calls run on separate threads, so sent together the first turn could start before the level applies.
3. Only on `create`'s `result`: `input {project, conversation, text, requestId}`, with a new request ID, exactly as a composer sends it (`calls.ts:416-449`).

Before `create` the client checks the text: empty or white space sends nothing, and over 1 MiB sends nothing and echoes `Over 1 MiB · nothing was sent` (the body limit, `http.ts:11`), so a too-large `input` can't be refused after `create` has made the conversation. From the press until `create` replies or times out, the start page reads `starting…`, its text is read-only, and `⌘⏎`, `M-p` and `M-w` are off; auto-repeat never fires `⌘⏎`. So one press makes at most one `create`. If the stage has left the start page when the `result` comes, the conversation joins the sidebar and the `input` is sent; the stage stays where it is.

| What happens | The client |
|---|---|
| both done | the page is the conversation; the input's entry arrives on its `open` stream |
| `create` refused | nothing was created and no `input` is sent. The start page stays with its text, and the refusal's copy (§6) shows under the start line; `options_invalid` also opens the Project view at the first missing key |
| `create` unknown (no reply, a cut, 20 s, `storage_failed`) | **never resent**, and no `input` is sent. The start page keeps its text and says that a conversation may have been created. Look for a new or empty conversation in that project before trying again. The outbox entry counts in `?`. `⌘⏎` again sends a new `create`, then the `input` |
| `create` done, `input` unknown | the page is already the conversation. The input resends on §2.2's schedule with the same request ID, so it lands once |
| `create` done, `input` refused | the empty conversation stays; the text returns to its composer as a draft, with the refusal's copy above it |

The start page's draft clears, and this device records the project and workflow as last used (§8), only when `create` succeeds; an earlier `create` entry of the start page still unknown in the outbox is then forgotten, so `?` doesn't count a retry that worked. No call says which device created a conversation, so a list cannot identify which `create` produced a row.

On the phone, **Check project** after an unknown `create` requests a new complete conversation list, even with an unchanged activity stamp. The receipt timestamp must be strictly later than both the list receipt at entry and the unknown write's timestamp. If it has not advanced, the check stays unconfirmed. Reopening requests another read. The user checks for a conversation and explicitly allows another start while writes are ready. Checking does not resend `create`, send `input`, or prove the original outcome.

---

## 3. Streams

`open`, `inbox`, `timeline`, and `projectActivity` answer with `text/event-stream`. A refusal can arrive before the first frame as an ordinary JSON reply. A frame is one line `data: <json>` and a blank line; a line `:` is a heartbeat.

### 3.1 What the client holds

| Stream | Held | Body |
|---|---|---|
| `inbox` | One for open decisions across all projects | `{}` |
| `projectActivity` | One on hosts that offer it (§5) | `{}` |
| `open` | One for the conversation or server chat shown on Stage, and one for desktop Peek when it shows a conversation. Leaving keeps the entries, not the watch. Hidden project items get their marks from project status (§5). | `{project, conversation}` plus `entryView` when supported, and `initialEntryLimit` or `after` when needed (§§3.2–3.4) |
| `timeline` | One per project on older hosts without activity support and in Demo. With activity support, event consumers use first-frame snapshots instead (§5.4). | `{project, after?}` |

Metadata probes (§5.3) and event snapshots are one-shot reads, not held watches.

### 3.2 Frames and ops

- The first frame is `{"ops":[["r", value]]}` and replaces the wire value. Later frames apply ops in order: `r` replace, `s` set, `d` delete, `a` append text, `t` drop leading text, `p` splice, `m` reorder. Reject `__proto__`, `constructor`, and `prototype` as path segments.
- `inbox` maps projects to open decisions by subject. New bindings can appear during the watch. A failed project watch ends the whole inbox stream.
- `open` and `timeline` return current documents and a window of entries with optional `before`. Only `open` can include a top-level `name`. An ordinary first window holds up to the newest 50 entries. Later frames append entries, trimming to the newest 50 when the window would exceed 100.

**Compact cold open.** Desktop and phone open a known conversation as soon as the authenticated session is ready, without waiting for project discovery or labels. The client asks for `initialEntryLimit: 6` and `entryView: "compact"` without `after`. The first matching frame gives live state, live text, and up to six recent positions together.

Compact `open` and `history` return full records or deferred slots. A deferred slot gives the entry ID, origin conversation, and stored byte size, not a record kind. Save the first window's `before` as the inclusive `maxEntryId` for descending history. Continue in pages of up to six positions while shown, until a prompt is held, the start is reached, or 50 positions have been acquired automatically, including the inline positions. If the inline window has a prompt or no `before`, no automatic page is needed. Ordinary windows, timelines, and Demo do not start this walk.

**Load one body.** A deferred row shows its size and load status, with a keyboard or touch action to load or retry. `Client.LoadEntry(viewedRef, id)` uses ordinary `history` with both bounds equal to the ID. Use the viewed conversation, not the origin, so inherited entries in a fork can be loaded too. Only an exact match replaces the slot. An empty, mismatched, or failed reply leaves the slot available for retry.

Stage can try the newest plausible missing reply once when the current turn has no readable answer. It can also retrieve a just-streamed reply if its committed body was deferred. Explicit loads take priority over speculative reads. Peek, label reads, explicit Older, and gap repair do not start automatic body loads. Repeated requests share work, and canceled replies do not update the reader.

### 3.3 Entries are kept by ID; the gap rule

Apply ops to the wire window. Separately merge stream entries, history pages, and body loads by viewed conversation and entry ID. Keep the transcript in ascending order and preserve fork origins. A full record and its blocks win over a deferred slot. Trims and folded replacements never erase held entries.

**Gap rule.** Track the newest contiguous held position separately from older history still paging in. IDs need not be consecutive. A deferred slot counts; `before` alone does not. Do not advance past a pending gap just because a newer position arrives.

The current window's `before` is the ID of the visible entry immediately before the window. If it moves above the checkpoint, repair with ascending `history` from `minEntryId: checkpoint + 1` through `maxEntryId: before`, inclusive, in pages of up to 100. Keep the bounds and order while following `next`, then check the latest `before` again. The moving `before` never replaces the saved descending bound. Use compact history for conversation repair when supported. Event snapshot repair uses ordinary history on the log's conversation ID.

An ordinary first window without a held checkpoint starts no gap read. A live-only open can wait for a recent page to establish an anchor before repairing a newer gap. A repair without a held lower anchor omits `minEntryId`. While repair runs, show `fetching entries missed while away…`.

**Explicit Older.** After automatic paging stops, moving to the top of the transcript on desktop or tapping **Older messages** on the phone requests the next descending page. Start below the oldest held entry for an ordinary window. For compact or live-only cold open, continue at the saved bound and cursor if there is one. Repeat the same bounds, order, and representation with each opaque cursor. If a cursor is rejected as `bad_cursor`, retry once below the oldest position from earlier pages.

Only one descending page can be pending per conversation, shared by Stage and Peek. Loading or failure leaves the held transcript and live text visible. Merge the page without moving a reader who is not following the tail. Offer Older again on failure, even if no entries are held. A failed page or the automatic limit is not the start of history.

### 3.4 Reopening: state, not replay

Resume with `after` set to the newest contiguous held position and keep compact mode when supported. `after` is exclusive and cannot be combined with `initialEntryLimit`. If at most 100 entries follow the checkpoint, the first frame includes them all. Otherwise it includes the newest 50 and the gap rule fills in. Nothing is replayed. A generation cut off by a restart can begin again with shorter partial text.

Without a checkpoint, omit `after` even during repair. Keep held entries, the original paging bound, and the remaining budget across hides and reconnects. Cancel automatic paging when the last view leaves or the session reconnects. Resume unfinished paging after a matching live frame.

**Independent fallbacks.** Protocol 1 alone does not imply support for these options.

- Try compact mode on live hosts with `open` and `history`. Only HTTP 400 `bad_request` with an `errors` item naming `/entryView` and `additionalProperties` disables compact mode for the session. Retry without the field. On cold open this uses `initialEntryLimit: 0` and six-entry pages if available. Restart history in the new representation with the same bounds and order, without the old cursor. `bad_cursor`, cuts, and unrelated refusals do not downgrade compact mode.
- A pre-frame unknown-field refusal for the six-entry limit, or the legacy pre-frame `bad_request` for a live-only open, disables the initial limit for watches and metadata probes in the session. Retry with the ordinary window size, keeping compact representation if supported. Without `history`, or if the initial recent-history request returns `unknown_call`, use an ordinary window rather than a small one.
- Project activity is negotiated separately (§5). `timeline` sends neither option. Demo replays ordinary windows.

### 3.5 Silence, sleep, backoff

- The server writes a heartbeat after 15 s without a frame (`streams.ts:6`, `streams.ts:29-37`).
- **45-second rule** (`protocol.md:139`): a stream that delivers nothing, frame or heartbeat, for 45 s, by a clock that counts sleep (`mach_continuous_time` on macOS), is closed and reopened.
- On wake from sleep every stream reopens at once.
- **Backoff** per stream after a cut or an `end`: 1, 2, 4, 8, 16, 30 s, then every 30 s. It resets when a first frame arrives. `␣rc` reconnects every stream now.
- A stream the client stops reading for 60 s is cut by the server with no `end` (`streams.ts:7`, `streams.ts:43`); that is a cut like any other.

### 3.6 `end` reasons

A clean end is a last frame `{"end":{"reason": …}}` (`streams.ts:26`; reasons in `devices.ts:42`). "Server line" below is the sidebar's (`spec.md` §4.1); while the sidebar is hidden, the same words show at the bottom bar's right end.

| Reason | When | Shown | Then |
|---|---|---|---|
| `stopping` | the server is shutting down cleanly (`docs/core/build-notes/unit-2-host.md`, "tau and a signal") | server line `◷ server stopped · retrying`; echo `The server is stopping. tau reconnects when it is back.` | backoff |
| `revoked` | `tau device revoke <this device>` ran on the server (`devices.ts:136-141`) | rose notice band `This device was revoked on the server. Nothing more is sent. To use it again, run tau device pair <new name> on the server (a revoked name can't be reused), then ␣rp.`; server line `× revoked`; views frozen, writes off, drafts kept | no reconnect. **This is the only way the client concludes "revoked".** |
| `failed` on `open` or `timeline` | that store's watch failed (`streams.ts:59-65`) | echo `A stream failed on the server and is reopening.` | backoff; after 3 failures in a row of the same stream, a notice band `The server keeps failing to stream <project>. Its last state is shown.` |
| `failed` on `projectActivity` | activity could not be streamed | Project status and event freshness are unresolved; the notice says activity is reopening, not that decisions are out of date | backoff |
| `failed` on `inbox` | one store's watch failed, and the server does not say which (`inbox.ts:59-66`) | echo `The list of open decisions failed on the server and is reopening.` | backoff; after 3 failures in a row, a notice band `Open decisions may be out of date for every project: the server keeps failing to send them.` The `◆` tag and Needs you stay as last received, marked `as of 16:41` |
| none: a cut | a crash or the network | server line `○ reconnecting in 4 s`; the Server float lists each stream | backoff |

### 3.7 Offline

No stream connected for 60 s is **offline**: notice band `Offline since 16:41 · showing the state as of then · 3 notes and 1 unsent input are safe · writes resume when connected` (when nothing was received since launch, without `showing the state as of then`: `spec.md` §4.8) with `␣rc` reconnect; server line `○ offline 6 m`. Views stay readable. State facts (open, running, failed) carry `as of 16:41` in the peek; ages (`2 h 52 m`) keep counting on the local clock, because the time since a decision was requested does not depend on the link.

---

## 4. The calls

Protocol 1 calls used here. Stream rows answer as in §3.

| Call | Body (besides `project`) | Result | Used by |
|---|---|---|---|
| `pair` | `code` (no token, no project) | `{device, token}` | Connect |
| `extensions` | (no project) | `items: {name, workflow, schema?}` | bind float, the start page's workflow picker, Project view, "is this selection a workflow" |
| `models` | `refresh?` (no project) | `items: {model, name}` | model pickers, including Tau Assistant; `model` option fields; the start page's bare agent |
| `serverChat` | `{}` (no project) | permanent chat address and summary (§4.1) | Tau Assistant (desktop) |
| `projects` | (no project) | `items: {project, workdir, extensions, missing}` | Home, Projects, project pickers, the start page |
| `bind` | `workdir`, `extensions` (may be empty, `docs/core/host.md:73`) | `{project, repeated}` | bind float |
| `addExtensions` | `extensions` | `{project}` | Add extensions |
| `removeExtensions` | `extensions` (array of names; absent names are ignored) | `{project}` | Remove extensions |
| `options` | | `items: {extension, schema, value, errors}`; a secret's value is `true` (`options.ts:71-77`) | Project view, the start page (missing options) |
| `setOptions` | `extension`, `patch` (`null` resets a key, `options.ts:93`) | `{value}` | Project view `:w` |
| `create` | `workflow` or `model` | `{conversation}` (`calls.ts:249-305`) | the start page (§2.4) |
| `conversations` | `limit: 500`, `cursor?` | page of conversation summaries, oldest first ([host fields](https://github.com/vicrdguez/tau/blob/6041b45f85fbce2c4864a5a004d2be8c5c7f93a7/docs/host.md#conversation-summaries)) | Home, Conversations, sidebar marks, Project counts (§5) |
| `open` | `conversation`, `entryView?`, optional `after` or `initialEntryLimit` (never both) | stream of `ConversationView` | Stage, Peek (§3), one-shot Home and FM8 probes (§5.3) |
| `history` | `conversation`, `cursor?`, `limit?`, `minEntryId?`, `maxEntryId?`, `order?`, `entryView?` | page of records or compact slots | labels, recent history, Older, gap repair, older events, one exact body |
| `input` | `conversation`, `text`, `requestId`, `whenBusy?` | `{submission}` | composer, the start page (§2.4) |
| `continue` | `conversation`, `requestId` | `{submission}` | `␣cc` |
| `stop` | `conversation` | `{}` | `␣cx` |
| `setModel` | `conversation`, `model`, `thinkingLevel?` (`off minimal low medium high xhigh max`, `calls.ts:151-159`) | `{}` | `␣cm`, `␣ct`, the start page's bare agent with a level (§2.4) |
| `inbox` | (no project) | stream of open decisions | Home, the `◆` tag, the sidebar's decision marks, decision liveness |
| `decision` | `decision` | `{decision, text, then?, publication?}`. `text` is the exact basis, `then` is the continuation state when available, and `publication` is optional [published-review evidence](#published-review-evidence). | Decision view, peek, Earlier notes, exact published predecessors |
| `answer` | `decision`, `basis`, `choice`, `annotations` | `{decision, repeated}`; no `then` (`calls.ts:563-570`) | readback `y` (`␣ad`, `␣ar`) |
| `timeline` | `after?` | stream of the event log's `ConversationView` | event consumers (§5.4) |
| `projectActivity` | `{}` (no project) | stream of `{epoch, stamps}` | invalidates project status and demanded events (§5) |
| `faults` | `cursor?`, `limit?` | page of `{task, kind, conversation, error, endedAt?, decision?}` | Home Failed, Faults (§5) |
| `telemetry` | `{}` (no project) | `items: {source, schema}`: every metric definition on the server, per source, each with `kind`, `unit?`, `description` and `attributes` | the Metric picker, a chart's details panel, the kind and unit of every chart |
| `metrics` | `name`, `startMin?`, `startMax?`, `attributes?` | `items: StoredMetric[]`: one row per 10-second interval per attribute set, `{intervalMs, name, kind, unit?, attributes, count, sum, min, max}` | the Metrics board, its peek and its charts (§5.2) |

**Telemetry** (tau `trunk` `a371345`, PR #131). These facts shape Metrics (`spec.md` §5.10):
- `telemetry` is server-wide: `pi-durable`, `pi-ai`, `tau`, then each loaded extension's schema in catalogue order. An extension's `source` is its name, and each of its metric names starts with `<extension>.`. A project's metrics are those of the three core sources and of the extensions in its `extensions`. `telemetry` refuses nothing; a server older than telemetry answers `unknown_call` (§6).
- `metrics` reads one metric of one project, ordered by `intervalMs`, then by attribute set. It has no rollup, no limit and no paging. `intervalMs` is the interval's start in epoch milliseconds, floored to 10 s. `startMin` and `startMax` bound the interval start, both inclusive. `attributes` keeps the rows whose scalar attributes equal every value given. It refuses `unknown_project` (404) and `telemetry_unavailable` (409, the project opened without telemetry).
- A row appears after its 10-second interval ends, plus up to 1 s for the flush. Rows older than 90 days are deleted.
- A histogram's row keeps `count`, `sum`, `min` and `max`. The server keeps no bucket counts (a schema's `boundaries` are hints only), so no client can show a percentile or a median.
- An upDownCounter's rows hold deltas. The server keeps no opening value, and old rows are deleted, so the client can't prove a level such as "3 tasks active now".
- A nonfinite measurement makes its row's `sum`, `min` and `max` null; `count` stays.

Neither call writes, so neither goes through the outbox.

The client never sends `whenIdle` (`calls.ts:423-437`): a steer whose run ended in flight starts a run, and the transcript shows that. It never opens the event log as a conversation, so `event_log` is never provoked.

### 4.1 Server chat

Tau Assistant uses the [server chat protocol](https://github.com/vicrdguez/tau/blob/6041b45f85fbce2c4864a5a004d2be8c5c7f93a7/docs/protocol.md#server-chat) and [host permissions](https://github.com/vicrdguez/tau/blob/6041b45f85fbce2c4864a5a004d2be8c5c7f93a7/docs/host.md#server-chat). Discover `serverChat` from the authenticated call list, not the protocol number. Resolve it on entry without waiting for an inbox frame. A missing call or `unknown_call` from lookup means the server needs an update, as on `8071964f`. Other lookup failures are errors, not an empty chat. A successful lookup does not by itself mean the watch is live.

Use the returned `{project: "@tau", conversation}` with `open`, `history`, `input`, `continue`, `stop`, and `setModel` only. Do not guess the ID or treat `@tau` as a project. `input` carries text only, with no `attachments` or `image` fields. Use the compact window, paging, gap repair, exact body load and resume rules in §3; older hosts with server chat but no `entryView` (including `1ef1f65`) use the same ordinary fallback as project conversations. A deferred slot has a load/retry action in the transcript. A withheld tool result is unknown, not success or confirmed absence. Leaving releases the Stage watch, not the run. Exclude the chat from project polls, labels, probes and counts.

The summary owns model availability: `unset` means no assignment, `ready` means the assigned model is in the registry, and `unavailable` means the saved assignment is missing from it. `ready` does not prove that the provider is reachable. The matching live `open` supplies the assignment, run, queue, and transcript. Refresh the summary after `setModel`, on watch recovery or a changed assignment, and after an Assistant `unknown_model` refusal. Resolve the address again if `open` refuses it with `unknown_conversation`. A model choice uses `models` and `setModel`, not a project default. The change takes effect on the next model request.

Sending new text or continuing requires a ready summary that agrees with the live assignment. If the connection is down, text for a previously ready chat can enter the outbox as waiting. A known unset or unavailable model, an authorization refusal, or a cut chat watch while other streams are live does not permit new input. Stop and `setModel` need an authorized live watch for this chat, not a ready model. Stop still requires the pinned run.

Waiting and uncertain text follows §2 with the exact request ID and body. A reconnect does not rewrite it to fit a new model. If the model is unavailable at admission, the server can refuse with `unknown_model`. Retrying an already admitted input returns its original submission. To restore refused text, save the device draft before removing the outbox row. Leave both intact if saving fails, and report a removal failure without treating the saved draft as lost. Restoration neither sends nor retries. Outbox routes a completed handoff to Tau Assistant even if the address has not been looked up in this session.

### Published-review evidence

The [desktop comparison](spec.md#published-review-comparison) follows [Decision publications at Tau `4943ca60`](https://github.com/vicrdguez/tau/blob/4943ca607879ca9c58b7a607acd342df7675d8f2/docs/protocol.md#decision-publications) and the [Publication primitive](https://github.com/vicrdguez/tau/blob/4943ca607879ca9c58b7a607acd342df7675d8f2/docs/primitives.md#publication). Only a successful `decision` detail can supply `publication`, beside `decision`, `text`, and optional `then`, not inside the decision record. A missing or malformed `publication` does not invalidate an otherwise valid detail.

**Qualification.** The client decoder checks all four fields against the exact detail:

- `document` is a nonblank, opaque project-local identity. `number` is a positive safe integer for display, not a lookup key.
- `body: {start, end}` is a nonempty, half-open span in the original `text`. Its endpoints are safe integers in bounds and cannot split a surrogate pair. The decoder requires well-formed text and converts the span from UTF-16 code units to UTF-8 byte offsets without trimming, Unicode normalization, or line-ending conversion.
- `previous` is required. Only explicit `null` certifies a first publication. Otherwise `{decision, basis}` names the immediate predecessor in the same project by its `subject#n` ID and exact basis. The link cannot name the current decision. Basis IDs must be positive safe integers.

The client keeps evidence on the snapshot row for that exact project, decision ID, basis, and text. The [paired desktop adapter](../internal/app/workspace_mount.go) passes it to [passage history](../internal/passagehistory/ADMISSION.md). The publisher marks the complete document, not a fragment or private draft. The reader rejects clipped text and spans that cut top-level Markdown blocks. Only the document span participates in comparison. Decision context stays visible in the current basis, and figures use the [snapshot for the displayed version](attachments.md#three-places-for-an-image).

**History and fallback.** Start with the current detail and follow the explicit predecessor links. Read a missing predecessor on demand with a cached `decision` read in the same project, without replacing the current watch. Require the returned ID and basis to match the link, with qualified evidence for the same `document` and a strictly lower `number`. Never infer a link from review numbers, titles, subjects, decision IDs, text, or inbox order. Without a qualified pair, show the ordinary review as received. This includes a first review, a legacy reply, invalid evidence, and an unavailable or mismatched predecessor. If a link farther back fails, stop at the last verified version without skipping the gap. The passage controls skip identical wording, not unverified links. A late reply that extends a verified chain does not move the cursor, advance the preview, or close opened folds. **Earlier** still finds prior requests and shows their recorded notes independently of publication history.

**Refresh and answer authority.** A fresh detail that the client applies replaces its row's evidence, even if the reply has no text and the client retains an identical held basis. An explicit detail refusal clears the evidence. Inbox rows, answer receipts, and conflict payloads cannot supply new evidence. A textless receipt or conflict can preserve the evidence only with the held text for the same decision reference and basis. The existing [unknown-answer recovery](#23-an-answer-with-an-unknown-outcome) can acquire evidence through its matching `decision` detail, but does not use it to settle the answer. The watched refresh after an answer still uses `decision`. The client drops replies from invalidated reads and does not reopen a confirmed answer on a late `open` detail.

A predecessor read does not lift a write authorization fence. Publication evidence does not grant or revoke answer authority. Readback uses the exact current basis drawn by the reader, and the client still applies its existing liveness, basis, and answer checks. Preview disables Answer, send-again, and draft changes. Supersession ends the preview and keeps drafts with their original decision. The `inbox` and `answer` wire formats are unchanged.

**Coordinates.** The pinned [Colour review 2](https://github.com/vicrdguez/tau/blob/4943ca607879ca9c58b7a607acd342df7675d8f2/docs/examples/colour-review-2.json) has basis `88` and links to [review 1](https://github.com/vicrdguez/tau/blob/4943ca607879ca9c58b7a607acd342df7675d8f2/docs/examples/colour-review-1.json) at basis `72`. Review 2's body is `[154,206)` in UTF-16 code units and `[155,209)` in UTF-8 bytes. The `·` takes one code unit and two bytes, `🌳` takes two code units and four bytes, and CRLF counts as two in both. The protocol example range for `Blue.` is `{"start":186,"end":191}` against basis `88`, not the byte range `[189,194)` or a body-relative range. Desktop passage notes still select whole blocks. Annotation offsets and readback progress refer to the whole original current basis. A fold does not count as text shown. The [captured legacy Colour reply](https://github.com/vicrdguez/tau/blob/4943ca607879ca9c58b7a607acd342df7675d8f2/docs/examples/colour-review-legacy.json) has `Before` and `After` sections but no `publication`. It remains an ordinary review.

---

## 5. Project status and background reads

On a host that advertises `projectActivity` in the authenticated calls list, one stream tells the client which projects to refresh. Compare epochs and per-project stamps for equality after applying the whole frame, including map replacements for reserved names. Stamps are invalidation hints, not counts or events. Membership changes renew `projects`; only that call fills the directory. `inbox` remains independent.

Follow `next` to the end of each `conversations` and `faults` list, even on a short page. Publish only after all pages of that list succeed. Background status work runs while focused, with up to eight list reads across projects and one at a time per project. Foreground reads go first. Rotate across projects, retry failures with backoff, and schedule a follow-up if a stamp changes during paging rather than starting competing reads. Local write invalidations still apply.

Freshness and receipts are separate. A complete read records when it arrived. It is current only against the matching live epoch and stamp. A cut or unresolved refresh leaves cached data readable but stale, never a current zero. Reconnect reuses complete matching results without rereading unchanged lists. A new epoch needs a fresh pass. A receipt-dependent action such as the phone's **Check project** (§2.4) still needs a new list when the stamp is unchanged.

Without activity support, including an `unknown_call` refusal, keep older v1 polling and timeline watches. While focused, read `conversations {project, limit: 500}` every 10 s and `faults {project}` every 5 min, following every page. Keep the legacy focus, reconnect, and local refresh triggers. A cut or transient failure of a supported activity stream calls for reconnect, not a downgrade. Demo keeps its fixture data and ordinary watches.

Running and Failed, the `×` tag, sidebar marks, and Project counts share these lists. Display conversations newest first. A matching live Stage or Peek watch takes precedence over lists and probes. For a running model, the live `pi.agent` assignment wins even if absent. Otherwise use the complete list's `model`, split at the first `/`. A failed row with `runFailureReason: aborted` shows as stopped, outside Failed and the count. Probe only missing metadata (§5.3).

Activity does not replace catalogue, option, metric, or decision reads. Keep their existing triggers: connect and view or picker entry for catalogues, Project or Start demand and option writes for `options`, and the watched refresh rules for charts (§5.2) and decision detail (`spec.md` §5.6).

### 5.1 Labels

Prefer a nonblank live name, then the name from the latest complete conversation list. Without either, use the first line of the input this device is sending from Start, then the first line of the proven first `pi.user`. The sidebar wraps the label instead of cutting it to 80 runes (`spec.md` §§3.2, 4.1).

Desktop uses **Untitled conversation** in the reader, lists, and sidebar when no usable title is known. The phone can show the conversation number. Neither placeholder means the transcript is empty.

Use held entries when they prove the first input from the start. Otherwise walk ascending `history` in compact mode when supported, with a limit of five pages of ten positions. A proven contiguous held suffix can shorten the walk: read only the missing prefix and use the held positions for the rest. Do not cross a gap, skip a deferred predecessor, or load its body for a label. Cache only a proven first input. Deduplicate requests, retry unresolved labels at most once a minute on demand, and run one label walk at a time behind foreground reads.

### 5.2 Charts

**One call per metric and range, cut on this device.** The client asks `metrics {project, name, startMin}` with no `attributes`, `startMin` at the start of the range's first bucket. It rolls the reply into the range's buckets once, keeping one track per attribute set. The values a chart keeps, its split and its plot are cuts of that roll-up, so changing any of them redraws at once, with no call. Pins of one metric and range share one call. The cost is a larger reply where a filter would have narrowed it; whether that matters is unmeasured (`open-questions.md` §3).

- **A query** is the project, the metric, the range and this device's UTC offset. Bucket edges sit on local time, so a 2-hour bucket starts at an even local hour.
- **Buckets merge exactly:** counts and sums add, and min and max take the extreme, so a mean is the merged sum over the merged count, never an average of averages. A null in a row makes that statistic of its bucket unknown and leaves the count as it is. A bucket with no measurements is empty, which is not unknown.
- **The newest bucket** holds the reply's time and is still filling; it is marked in progress.

**The watch set.** On every frame, the Metrics screen declares the set of queries the stage draws: the board's pins, the peek's and the chart's. Declaring the same set again changes nothing. The client sends a watched query once the link is ready and the window is focused. A query left out of the set stops refreshing.

A successful reply schedules the next refresh on the range's cadence. The client also asks again on focus, on reconnect, and when the place shows again. After a refusal, those events are the only triggers for a new call.

| Range | Refresh while shown and focused |
|---|---|
| `1 h` | every 10 s |
| `24 h` | every 1 min |
| `7 d` | every 5 min |

**One call in flight per query.** Each query has its own slot, keyed by the whole query, and at most one call in flight. A reply fills only its own query's slot: a slow reply to a 7-day query fills the 7-day slot, never the slot of the 24-hour query that replaced it on screen. A slot holds one of three things:
- the rolled-up rows, the time they arrived, and, after a failed refresh, the time since which no reply came;
- a refusal, its code and its message (§6);
- no reply yet, and since when.

**A failed refresh** (no reply, a cut, 20 s) keeps the rows held and records the time. The chart stays drawn and says `as of 16:40`; with nothing held it reads `No reply from the server. Asking again.` (`spec.md` §5.10). While there is no reply, the client asks again every 30 s.

**The reply's size.** The server imposes no limit on `metrics` replies. The client caps the call at 20 s (`internal/client/http.go`) and the reply at 64 MiB (`internal/client/wire.go`). A busy metric over 90 days could pass either, and its size is unmeasured, so ranges stop at 7 days. `open-questions.md` §3.1 says how to measure it, the rule that lets a longer range ship, and what a reply too large looks like.

**A metric no schema lists now** keeps its pins and charts: the client draws the rows `metrics` returns and says `not in the server's schemas now`.

### 5.3 One-shot probes

Without a matching live watch, a missing model can trigger a probe for a visible individual Running row on focused desktop Home. A missing reason can trigger an FM8 probe for a failed row. Known metadata needs no probe. Group heads, hidden model rows, phone Home, and Demo do not request model probes.

Home and FM8 share a small concurrency limit that does not hold up foreground watches, writes, or unrelated reads. A probe uses authenticated `open` with `initialEntryLimit: 0`, or ordinary `open` after the session downgrade (§3.4). Read only the first matching frame, from `pi.agent` for a running model or `pi.live` for a failure reason, then close without fetching history.

Deduplicate Home demand by project and conversation. Cancel it when the row leaves view or stops running, the user leaves Home, or the window loses focus. On an unchanged eligible row, Home can keep a model hint while it refreshes. FM8 can keep a conclusive fallback classification without probing again. A changed or removed row, new list metadata, or a live watch invalidates stale fallback. Discard late or mismatched replies. Without a current model, leave the slot blank. An inconclusive FM8 probe leaves the row failed and can retry after a new complete list.

### 5.4 Event consumers

Desktop Home Activity, Timeline, since-visit summaries, Find, extension attribution, and conversation details need events. Views acquire all projects or a specific project through `WatchEvents` while they need the data. Overlapping views share the held log; each release ends only its own demand. All-project demand includes newly discovered projects. The phone does not keep unused timelines on an activity-capable host.

A separate budget of three covers first-frame `timeline` snapshots and their gap repairs. Request a snapshot for demanded, unresolved data, resuming from the last contiguous held position when available. If a live reader already covers that log, reuse its data. Close the stream after the first matching frame. Merge by log entry ID and repair gaps before marking the snapshot current. Refresh on stamp changes. Releasing demand stops unneeded work, not the held events or since-visit position. A snapshot can share a log with an open reader once the log's address is known. It does not replace the reader's watch or live documents.

Activity status and snapshots, probes, and body loads confer no write authority (§6.1). Pairing, revocation, write receipts, and confirmation rules do not change.

---

## 6. Refusals in plain words

The client branches on `code`, shows `message` as the server wrote it where the table says so, and treats an unknown code as "not done" with its message (`protocol.md` "Versions"). Status codes are in `packages/host/src/refusals.ts:4-26`. Where a server sentence is quoted inside the client's copy, the client adds no full stop after it.

| Code | Status | From | Shown |
|---|---|---|---|
| `bad_request` | 400 | any | `The server did not accept the request: <message>` and each `errors` item (`path`, `message`), in the outbox entry. A client bug. |
| `bad_cursor` | 400 | paging | retry without the cursor. Older restarts below the oldest held position from earlier pages (§3.3). This does not downgrade compact mode. |
| `unauthorized` | 401 | `pair` | Connect: the server's sentence, then `A code works once, for 10 minutes, and five wrong tries cancel every pending code. Run tau device pair <name> again.` (`devices.ts:20-21`, `devices.ts:114-124`) |
| `unauthorized` | 401 | any other call | §6.1 |
| `unknown_call` | 404 | any | `This server has no call <name>; it may be older than this client.` |
| `unknown_call` | 404 | `telemetry` | the server predates telemetry. Metrics reads `This server has no telemetry. It may be older than this client.` on the board and in a chart |
| `unknown_project`, `unknown_conversation`, `unknown_decision` | 404 | any | the message (`render-core has no conversation 99.`); an open item on that object keeps its label in `fg.muted`, and its view reads `gone from the server`. On `metrics`, a pin reads `render-core is gone from the server`, and so does its chart |
| `telemetry_unavailable` | 409 | `metrics` | the server opened that project without telemetry, so it keeps no metrics for it; never shown as "no measurements" or "loading". A pin reads `render-core opened without telemetry`; a chart reads `The server opened render-core without telemetry, so it keeps no metrics for it. Its log names the cause in a line that starts with tau: telemetry render-core.` |
| `too_large` | 413 | `input`, `answer` | `Over 1 MiB · the server refused it · nothing was done`; the draft stays |
| `conflict` | 409 | `answer` | the view takes the reply's `decision` at once (answered, no Answer), and the readback turns into the reply: `Not recorded. <by> answered <choice> at <time>.` with that record's choice and notes; your notes stay as drafts (`primitives.md:139`, `packages/store/src/types.ts` `AnswerRefusal`) |
| `conflict` | 409 | `bind` | `<project> is already bound with other fields:` and the stored project (`projects.ts:214-216`) |
| `not_open` | 409 | `answer` | `Not recorded. This request is no longer open.`, and `#n` of the subject's open decision when `open` is given (`primitives.md:140`) |
| `stale_basis`, `unknown_choice`, `bad_annotation` | 409 | `answer` | `Not recorded. The server refused it: <message>` (no added full stop). A client bug: the client quotes the basis it drew, offers only the record's choices, and checks ranges itself. |
| `extension_not_loaded` | 409 | `answer` | `Not recorded. The server has no code for <extension> now; the decision stays open.` On `␣ar` after a fault the decision is already answered and the refusal comes from that case (`packages/store/src/decisions.ts:194-199`, `:250-251`): `Not sent again. The server has no code for <extension> now; the answer stays recorded and its work is not started.` |
| `extension_not_loaded` | 409 | `create`, `setOptions` | `The server has no code for <extension> now.` (`calls.ts:279-283`). The start page says it before sending only when the remembered workflow is in the project's `missing`: `extensions` lists only what the server has, so nothing else tells a missing workflow from a missing tool |
| `bad_options` | 409 | `setOptions` | each error under its field by `path`; drafts stay (`options.ts:96-98`) |
| `options_invalid` | 409 | `create` | `<workflow> can't start: its options are not all set or don't fit`, then the Project view opens at the first field with an error, and the start page keeps the text. The server refuses while the workflow's `options` item has any `errors`, missing keys or values that don't fit (`calls.ts:287-298`, `options.ts:66-69`); `spec.md` §3.2 names both |
| `not_a_workflow` | 409 | `create` | the server's sentence: `websearch is not a workflow.`, or `render-core has no workflow w3.` (`calls.ts:274-286`). The workflow picker never offers one, so this is a race |
| `unknown_model` | 409 | `create`, `setModel`; also server chat `input` and `continue` | For a project conversation, `This server has no model <model>.` (`calls.ts:255-260`); the picker refetches `models`. For Tau Assistant, keep the refusal visible and refresh the summary (§4.1). |
| `busy` | 409 | `continue` | `A run is working; there is nothing to continue.` |
| `idle` | 409 | `input` with `whenIdle` | never: this client never sends `whenIdle` |
| `event_log` | 409 | writes to the log | never: this client never opens the log as a conversation |
| `storage_failed` | 500, in `unknown` | any write | the call's unknown row of §2 |

### 6.1 `unauthorized` in the middle of a session

The server uses `unauthorized` for four cases: a refused `Host` or `Origin`, a wrong pairing code, a bad or revoked token, and a device revoked while its stream was opening (`http.ts:82`, `:100`, `:108`, `:133`). The client tells them apart as far as the protocol allows, and no further:

- **One branch reads `message`, and it is fragile:** when the message is exactly `This Host or Origin is not allowed.`, the client adds `If you reach the server through a proxy, start it with tau --allow-host <name>`. If the server rewords it, the client falls back to the next rule, which is safe. A distinct code is an open request to the core (`open-questions.md` §4).
- **Any `unauthorized` on a call:** show the server's sentence in a notice band (`The server refused this device: <message>`), stop sending writes (they wait in the outbox), keep the streams' backoff running, and keep every draft. Server line `× refused by the server`.
- **"Revoked" is claimed only after a stream ended with `end: revoked`** (§3.6). An `unauthorized` alone never puts the client in the revoked state and never tells the user to pair a new name.
- An authenticated reconnect or an existing authoritative read can clear the refusal. Activity frames, passive list refreshes, snapshots and their repairs, probes, and one-entry body loads cannot. The usual live target and confirmation checks still apply.

---

## 7. Pairing, the token, the network

- **First run.** The owner runs `tau device pair <name>` on the server; it prints a code `XXXX-XXXX` that works once for 10 minutes (`devices.ts:97-110`). The client sends `pair {code}` with no token; case, dashes and spaces in the code are ignored (`devices.ts:45`). The reply is `{device, token}`.
- **A lost `pair` reply.** The server records the device before it replies (`devices.ts:127-132`), so if the call landed the name is used and the token is gone. Connect shows: `No reply from the server. If the code was accepted, the name <name> is now used and this device never got its token. Run tau device pair <new name> on the server, pair with the new code, then revoke the old name: tau device revoke <name>.`
- **No server at the URL.** Connect shows: `No tau server answered at <url>: <error>. Check the address, and that tau is running there.`
- **Plain HTTP to another machine.** The transport is all that protects the token (`docs/core/protocol.md` "The network"). Before pairing over `http://` to a host that is not `127.0.0.1`, `localhost` or `[::1]`, Connect shows a warning under the field: `This address is not encrypted. Anyone on the network path can read this device's token. Use https:// (Tailscale Serve or a TLS proxy) or an SSH tunnel.` `⏎` then opens the Confirm float, `Pair over plain HTTP? Anyone on the network path can read this device's token.`, with hints `y pairs · n cancels`. The form never prints `y`: in a field it is a letter, and a wrong code counts toward the five tries that cancel every pending code (`devices.ts:118-122`).
- **Handshake.** Then `POST /v1/` with the token: the client expects `unknown_call` with `calls`, and the header `Tau-Protocol: 1`. Another protocol number: `This server speaks protocol <n>; this client speaks 1.` and nothing else is sent.
- **Storage.** The token goes in the macOS Keychain under service `tau <server url>`. The server URL and the device name go in `~/.config/tau/client.toml`. Only an explicit `TAU_TOKEN_DIR` selects private token files instead of the system secret store. Never include a token in a log or URL.
- **Names.** A device name matches `^[a-z][a-z0-9-]{0,31}$` and is never used twice, even after a revoke (`devices.ts:19`, `devices.ts:99-100`).
- **The network.** The server listens on `127.0.0.1:6283`. A device on another machine comes through Tailscale Serve, a TLS proxy or an SSH tunnel; the proxy's host name must be allowed with `tau --allow-host` (`protocol.md` "The network"). The client sends no `Origin`.
- **What the client cannot do.** List or revoke devices: that is `tau device list` and `tau device revoke` on the server. The Server float says so.

---

## 8. Device-local state

Kept on this device per server URL, beside the outbox. It survives a restart, is never sent, and `:forget-server` deletes it with the token. `fixture.json` → `local` shows one instance.

| State | Shape | Rules |
|---|---|---|
| Sidebar visible | a boolean, `true` at first | `␣tb` sets it at 1000 px and wider. Under 1000 px, the sidebar overlays while it or a float opened from it has the keys, without changing the choice (`spec.md` §4.7) |
| Sidebar width | `sidebarWidth` in the workspace, a number in logical px | 248 if absent, limited to 216–480. Resizing saves the choice. Fitting the sidebar to the window does not overwrite it (`spec.md` §4.7) |
| Details panel visible | a boolean, `false` at first | `␣td` sets it, for every view |
| Open items | workspace groups in order, each `{project, items, folded?, expandedRoots?}`. An item is `{kind, id, cursor?}`: a conversation and its number, a decision and its ID, or the project itself; `cursor` is where this device left the view's cursor | groups in the order of each project's first item, items in the order opened. The visible tree is derived from these items and Home's owner resolution. It adds no saved items and leaves the open order intact (`spec.md` §4.1) |
| Sidebar folds | in each workspace group, `folded` is an optional boolean for the project; `expandedRoots` is an optional list of original conversation IDs for that project | a missing or false `folded` means the project starts expanded. Only roots listed in `expandedRoots` start expanded, so all branches start folded in older workspaces without the field. Both choices live as long as the group, including through owner metadata gaps. Closing the last actual item removes the group and its fold choices |
| Places | in `places.json`: per place, its `filter` (Conversations `{project, state}`; Timeline, Faults and Metrics `{project}`; Home and Projects none) and its `cursor` (an object ID; on the Metrics board, a pin) | kept when you leave the place and across launches. A cursor whose object is gone moves to the nearest row |
| Metrics pins | in `metrics.json`, beside `places.json`: `{"pins": [Chart…], "unpinned": Chart \| null}`. A Chart is `{"project", "metric", "filters"?: {attr: value}, "by"?: attr, "range": "1h" \| "24h" \| "7d", "plot"?: {"stat": "total" \| "count" \| "mean" \| "min" \| "max", "mark": "bars" \| "line" \| "band"}}`; an absent `plot` means the kind's default | pins in the order pinned, and never two equal charts; `unpinned` is the one chart left unpinned (`spec.md` §5.10). Optional fields take their defaults. The file is read with a read that can fail: one that exists but can't be read is left untouched, never overwritten, and Metrics says `Pinned charts on this device couldn't be read.` In `--demo`, pins last for the session |
| Last project | a project name | set when `create` from the start page succeeds |
| Last workflow per project | per project, `{workflow}` or `{model}` for the bare agent, `provider/model:level` when it thinks above `off` | set with the last project |
| Start page draft | `{text, project, workflow}` or `{text, project, model}`, or none | kept until `create` succeeds (§2.4) |

The client also keeps composer drafts (including Tau Assistant) and note drafts, the outbox (§2), the label cache (§5.1), hidden faults and failed runs, the since-you-left base, and the jumplist (`spec.md` §3.3). The app opens on the start page (D11), so the last view shown is not kept.

## 9. Conformance against the fixture

`fixture.json` holds replies and frames in the protocol's shapes. An implementation passes when, fed these:

| Input | Must show |
|---|---|
| `streams.inbox.first` | `◆ 3`; three Needs you rows, oldest first |
| `streams.inbox.later[0]` | `◆ 2`; the row leaves; the cursor, if it was there, moves on with the echo `answered elsewhere` |
| `streams.inbox.later[2]` while `decision render-core/w1:3:design#2` is open | the superseded banner; `␣ad` off; drafts kept |
| `streams.open notes-cli #4` first, then `later[0..5]` in order | a value equal to a fresh first frame after the same changes; the steer leaves the queue and appears as input; the tool block turns `ok` |
| `streams.ends.revoked` on any stream | the revoked state; no reconnect attempt |
| `refusals."unauthorized (revoked)"` on a call, with no `end` | the refused band of §6.1, writes held, streams still retrying; **not** the revoked state |
| `streams.ends.stopping` | backoff from 1 s; the server line `◷ server stopped · retrying` |
| `examples."gap rule"`: a reopen whose first frame has `before` above the held checkpoint | exactly one `history` sequence for the gap, then no duplicate entries |
| `examples."gap rule, first open"`: an ordinary nonempty first window with `before` set and no held entries | show the window with no automatic transcript `history` call. Explicit Older can page back. |
| `calls."conversations render-core (two pages)"` | both pages read; rows newest first; `#8`'s facts line ends `owned by #3` |
| `refusals.*` | the copy of §6 for each code, with no doubled full stop |
| an `answer` that times out, then `streams.inbox` without that decision and `calls."answer forecasts/w2:2:pi-durable-2#1 (resent after no reply)"`'s record from `decision` | `? 1`, then settled as landed with no `␣rt`: `? ` gone, drafts cleared |
| `local.outbox` with an unknown `input` | the unsent row above the composer; resent at the next connection; one submission |
| the same entry restored after a restart | `not sent automatically · ␣rt retries`; nothing sent until `␣rt` |
| `local.openItems` | the sidebar's `Open`: `notes-cli` with `#4` (steel triangle); `render-core` with `Review the design #2` (coral diamond) and `#5` (rose `×`), and the project itself on the heading; `forecasts` with `Resolve forecast #1` (coral diamond) |
| `local.lastProject`, `local.lastWorkflow`, no `local.startDraft` | `␣cn`: the line `render-core M-p · w1 workflow M-w` |
| the start page on `scratch` with `calls."options scratch"` | `needs options: designer, implementer, reviewer` before any text; `⌘⏎` opens the Project view at designer and sends nothing |
| `⌘⏎` with text on render-core and w1, then `calls."create w1 render-core"` and `calls."input start render-core #9"` | one `create`, then one `input` to conversation 9; the page reads `render-core › #9`; `#9` joins the sidebar under render-core; `lastWorkflow` for render-core stays `w1` |
| the same `create` timing out | no `input`, no resend; the text stays on the start page; `? 1` |
| `local.sidebarVisible` false, then `streams.ends.stopping` on every stream | the count tags `◆ 3 × 4` and `◷ server stopped · retrying` at the bottom bar's right end |
| launch, before any frame (no stream has delivered) | the server line `○ connecting`; no count tags; Home titled `Home` with `Nothing received from the server yet`; open items with no marks. Then `streams.inbox.first`: `◆ 3` and Needs you, with the line still in place of Failed and Running until `calls."conversations *"` and `calls."faults *"` have answered |
| the same launch, offline after 60 s | the band without `showing the state as of then` |
| `⌘⏎` twice on the start page before `calls."create w1 render-core"` replies | one `create`; the second press does nothing; `starting…` until the reply |
| the start page on render-core with `calls."options render-core (reviewer model gone)"` | the line `w1 workflow · options don't fit: reviewer`; the Project view's Extensions row `1 doesn't fit`; `⌘⏎` opens the Project view at `reviewer` and sends nothing |
| `refusals."options_invalid (create w1 in render-core, a model the server no longer has)"` | `w1 can't start: its options are not all set or don't fit`; the Project view at `reviewer`; the text kept |
| `hostile` | every case in its `cases` list shows as its `expect` says (`failure-catalogue.md` FS1–FS6) |
| `calls.telemetry` | the Metric picker in `render-core` lists its metrics under a head per source, the workflow extensions first, then `tau`, `pi-ai` and `pi-durable`; each row ends `kind · unit` |
| `local.metrics` | the board groups pins by project in the order pinned. The Metric picker has no `Not pinned` group. [FT18](failure-catalogue.md#metrics-ft) covers a chart left unpinned in a unit test. |
| `calls."metrics <project> <name>"` for a pin | the pin's figure and strip; on its chart, a summary that names every attribute summed over; a bucket whose row holds a null draws the outline `?` and the readout's unknown line |
| any chart of `scratch` | `scratch opened without telemetry` on the board, and the chart's sentence of §6; never `No measurements` |
| a chart of a metric with no entry for its project | `No measurements of <metric> in <project> in the last 7 days.` |
| `calls.telemetry` answered `unknown_call` | `This server has no telemetry. It may be older than this client.` |
| a refresh with no reply after rows arrived | the chart kept, the summary ending `as of <time>` |

Demo replays ordinary windows. For checks beyond the fixture:

- **Windows and fallback:** [shared recent paging](../internal/client/recent_test.go), [phone Older](../mobile/recent_test.go), and [compact requests, cursors, and resume](../internal/client/compact_test.go). Check that a mode switch restarts the query without reusing its cursor and that a resume never treats `before` as held.
- **Status, metadata, and probes:** [complete lists and live precedence](../internal/client/list_metadata_test.go), [Home probes](../internal/client/home_models_test.go), and [FM8 classification](../internal/client/fm8_test.go). [Activity refresh](../internal/client/activity_test.go) and [event demand](../internal/client/activity_events_test.go) cover reuse, authorization, and overlapping demand.
- **Real host:** the [compact and legacy window journey](../e2e/compact_journey_test.go), [summary journey](../e2e/summary_journey_test.go), and [resume-gap journey](../e2e/conversation_journey_test.go). See the [real-host verification instructions](../e2e/README.md) and [mounted reader recipe](../tools/reader-perf/README.md).

**The fixture's telemetry.** `calls.telemetry.result.items` is the `telemetry` reply. `calls."metrics <project> <name>".result.items` holds the `StoredMetric` rows of that metric in that project. `calls."metrics scratch"` is `{"refused": {"code": "telemetry_unavailable", …}}`, the reply envelope the other entries mirror with `result`, and makes every metric of `scratch` refuse. A project with no entry for a metric answers `items: []`. `local.metrics` holds what `metrics.json` would (§8). The rows carry fixed dates, so a client fed the fixture reads them on a clock set to the fixture's `now`; `--demo` shifts each row's `intervalMs` by the gap between its own clock and the fixture's `now`, so its charts are not empty.
