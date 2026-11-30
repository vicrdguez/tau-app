# Open questions

## 1. Owner defaults

Each is in force as written in `spec.md` and `client.md`. Each lists its alternative.

### 1.1 Accepted (2026-11-15)

| # | Question | Default | Alternative |
|---|---|---|---|
| D1 | The core has no stream of conversation states. | The client polls `conversations` every 10 s per project while the window is focused (every page), and `faults` every 5 min. | Add a `conversations` watch to the host (a core change, through the admission rule). |
| D2 | Conversations have no name or creation time. | Label each by its first input line; cache a found label for good; order by ID. A workflow's role conversations carry the workflow's instruction text as label. | Add an optional label (and a time) to the core. |
| D4 | Faults can't be cleared. | Hide per device (`x`), and hide automatically after this device sends the answer again. | A stored "seen" list on the server (the next step `docs/core/host.md` names). |
| D5 | Resending after an unknown outcome. | Inputs, `continue`, option and model changes, `bind` and `addExtensions` resend by themselves on one schedule (at the next connection, then on the stream backoff, at most 6 tries; never after 10 minutes or a restart). Answers never resend by themselves. | Resend answers automatically too, accepting that a resend after a fault restarts the work. |
| D6 | May a burst such as `␣ad2y` at typing speed send an answer? (challenge TD-08) | No: `y` counts only after the readback has been on screen for 400 ms; an earlier `y` is discarded and echoes `read it first`. | Count `y` as soon as the readback is drawn, accepting a fifth of a second on screen. |
| D7 | Where can an answer whose reply was lost be sent again? (TD-07) | Only with `␣ar`, in that decision's view, through the readback. `␣rt` never sends an answer; the outbox entry says `open the decision to send it again`. The client first tries to settle it from the inbox and `decision`. | Also from the outbox with `␣rt`, on any screen, without a new readback. |
| D8 | A failed run stays failed until a new run. (TD-13) | Hide it per device with `x`; it shows again when it fails again. Home's Failed holds failed runs and faulted tasks; the `×` tag counts exactly what it shows. | Leave it in Failed and the `×` tag until a new run is spent on it. |
| D9 | May a project scope ever filter Home? (TD-14) | No. Home always shows every project; rows name their project. Conversations, Timeline and Faults each keep one filter of their own. `␣cn`, `␣pa` and `␣po` share one rule: the project the current view names (a Project view, a conversation, a decision, or the sidebar item under the cursor), else the last project used on this device (calm rulings §2, refined by the calm challenge TC-17). | A global scope that filters Home, the `◆` tag and every place. |
| D10 | The v1 cut list. (TD-17) | Cut: Mermaid diagrams (a `mermaid` fence is a code block), the measure and prose-face toggles (`␣tw`, `␣tp`), `␣'`, `␣:`, `␣/` (keep `/`), `␣rr` (keep `␣rc`), and the second Home key `␣q` (keep `␣oh`; `1gt` went with the tabs in the calm pass). | Keep any of them, each with a defined behaviour, a fixture and a state. |

### 1.2 Open for the owner

| # | Question | Default | Alternative |
|---|---|---|---|
| D3 | Inputs don't say who sent them. | Every `pi.user` entry is `input`, never "you". The owner is checking how the core could record the sender. | A pi-durable or host change that records the sender. |
| D11 | What does the app open on? (calm rulings §2) | The start page. The sidebar's Home row carries the `◆`, `×` and `?` tags whenever they are above 0, and the bottom bar does while the sidebar is not drawn, so nothing that needs you is hidden; before the first frame the server line says `○ connecting` (`spec.md` §4.8). **Cost:** Home is not "no keys" at launch: it is `Esc ␣oh` away, and the since-line is first seen when you go there. | Open on Home, as before; `␣cn` still opens the start page. Home then needs the same "nothing received yet" state at launch. |
| D12 | The core records no tool call's start or end; how does a tool row show time? (calm challenge TC-16) | A finished row shows its outcome word and no duration. A running row counts up from the `timestamp` of the `pi.assistant` message that made the call; the error is the model's writing time, small against a call long enough to watch. A fold never shows a figure (`spec.md` §5.5). | The previous default: a finished row shows its `pi.tool-result` `timestamp` minus its message's; a fold shows the last result minus the first message's timestamp, never a sum. It includes the model's writing time, and calls of one message overlap. |

### 1.3 Accepted with Metrics

The owner settled these when he accepted the Metrics place (`spec.md` §5.10).

| # | Question | Default | Alternative |
|---|---|---|---|
| D13 | Does the board show live charts, or a list of saved charts that each open on `⏎`? | A live board: every pin drawn at a glance, read like every other place, with the peek showing what a strip leaves out. It costs one `metrics` call per pinned metric and range. | A list that fetches nothing until a chart opens. |
| D14 | Where do pins live? | On this device, per server, in `metrics.json` (`client.md` §8). | The server keeps them, so every device sees one board: a core change. |
| D15 | Charts across projects in v1? | No: a chart reads one project (§5). | Charts across projects, such as cost for every project this week. |
| D16 | Does the Project view's Work group gain a `Metrics` row? | Yes: it opens the board filtered to that project, as the other Work rows open their places (`spec.md` §5.9). | No row; `␣om`, then `␣pf`. |
| D17 | How does a split chart tell its groups apart? | Neutral strips on one scale. | A categorical palette in the Ember tokens, which would break `reference/visual-language.md` §4.2. |
| D18 | Does the board print a key? | No, as no place does: `␣mn` is found through which-key (`␣m`, "this view"), the palette and the empty board's line. | A `␣mn new chart` segment in the board's header. |
| D19 | How does a chart's cut get edited? | One picker per part, each with its own key under the view's local leader: `␣mr`, `␣mg`, `␣mf`. `␣pf` keeps meaning "project". | One Filter float with a group head each for project, range, split and keep only, at the cost of `␣pf` meaning more on a chart than in the places. |

## 2. Copy still owed

| Where | What |
|---|---|
| Decision, withdrawn | the notice sentence (now `Withdrawn`) |
| An open item whose object is gone | the exact line (now `gone from the server`) |
| The sidebar with no open items | whether `OPEN` shows with a sentence or is left out (now left out) |
| The start page | the line when `create` was refused for a reason other than options (now the refusal's copy of `client.md` §6) |
| Bind float | errors for a bad name and a relative path (checked on the device before `bind`; zero extensions is valid) |
| Server float | everything beyond the devices sentence |
| `␣hk` | the cheat sheet's layout (generated from `keymap.toml`) |
| Dock badge | whether it shows only `◆` or also `×` |

## 3. Unmeasured; first implementation tests

- **Does `stop` leave a `runFailure`?** If it does, `conversations` reports a stopped conversation `failed`; the client must read the reason and show it as stopped (`spec.md` §5.5). Test: stop a run against a real `tau`, read `conversations` and `pi.live`. Settle the word the reason uses (`aborted` or another).
- The shape of a `then` task blocked by `missing_task` (`spec.md` §5.6 shows it as `blocked`); reopen a store with an extension removed and read `decision`.
- Whether an inbox entry that changes ID arrives as one `s` op on the subject or as field ops; the client applies ops generically either way.
- **Tool durations** (D12): whether pi's `pi.assistant` `timestamp` marks the start of the message or its end, which decides how much model time a running count holds, and how honest D12's alternative would be. The `pi.tool-result` shape itself is inferred (`fixture.json` `_about`).
- The rune client itself: no screen of this design has been built in rune. In particular: the float shell's radius with its upward shadow (`box_shadow` at a negative y); whether rune's in-text pill takes `radius.pill` or keeps its fixed metrics; the note leader as a drawn line; the drawn `␣` and `⏎` glyphs at 9 px; the sidebar's scrolling `OPEN` section; the sidebar drawn over the stage under 1000 px; a read-only composer while `create` is in flight, and suppressing auto-repeat on `⌘⏎`.
- A real `tau`: every server behaviour is from `docs/core` and `packages/host/src`.
- Key timing for the readback's 400 ms arm and the discard of early keys; IME with `jk` and `M-⏎`; `M-p` and `M-w` on keyboard layouts where Option-p or Option-w types a letter the user needs.
- Long transcripts: the virtual list, the 2,000-line cap. One `open` stream follows the shown conversation and one the peek: the cost of a reopen with `after` on each `]b` and `⏎` (one round trip).
- The cost of polling `conversations` (every page, every 10 s, each conversation's `pi.live`) and `faults` on a large store.
- Mapping Visual selections in rendered Markdown to exact source ranges.
- Pointer behaviour beyond "a click never confirms".
- **The size of a `metrics` reply per range,** which keeps charts to the last 7 days (§3.1).
- Human trials: answering a design with notes unaided; whether `input` instead of "you" confuses; whether the since-line's focus rule matches how the owner leaves; whether `C-h` and `]b` are found without the cheat sheet; whether opening on the start page (D11) hides what needs you.

### 3.1 Charts look back at most 7 days

**What you see.** A chart covers the last hour, the last 24 hours or the last 7 days, always ending now (`spec.md` §5.10). No key moves a chart to an earlier window. The server keeps 90 days, so days 8 to 90 are stored but no chart reaches them.

**Why.** `metrics` returns one row per 10 seconds for each set of attribute values, with no rollup, limit or paging (`client.md` §5.2). The client's calls stop at 20 s and 64 MiB (`crates/tau-client/src/http.rs`). The client also rolls each reply into buckets on the app's frame, so a reply's rows cost drawing time as well as transfer time. How large a reply gets on a server with real use is unmeasured.

**What a reply too large looks like.** A call that passes 20 s, or a reply that passes 64 MiB, ends with no outcome. The chart reads `No reply from the server. Asking again.` and asks again every 30 s, the same as when the connection drops. A busy enough server could do this at 7 days too.

**An estimate, not a measurement.** One model request records 4 `pi.ai.tokens` rows, 763 bytes in all (measured on a local tau `trunk` server at `f4a3b97`, with the fake model). Rows are per 10-second interval, so more requests in one interval add no rows, but each model adds its own. One agent on one model, with a request in every interval of 8 hours a day, writes about 2.2 MB of that metric a day: about 15 MB in 7 days, 66 MB in 30 days and 200 MB in 90 days. Several workflows or models at once multiply these.

**How to measure.** On a Mac with `curl`, `jq` and Node.js, run `tools/metrics-size.sh https://<server>`. The script reads the paired app's token from the Keychain or `TAU_TOKEN`. It prints rows, bytes and seconds for each project and metric over the five ranges from 1 hour to 90 days. To measure a metric no schema lists, pass its name in `TAU_METRICS`. Each call may take 120 s, so the script can measure replies too large for the app.

Trust the output only if the script exits 0. It checks every reply for a JSON tau envelope and accepts these shapes:

- `telemetry`: a `result` whose `items` are an array of objects with a string `source` and an object `schema`. The schemas must declare at least one metric unless `TAU_METRICS` supplies names.
- `projects`: a `result` whose `items` are an array of objects with a string `project`.
- `metrics`: a `result` whose `items` are an array of objects, or a `telemetry_unavailable` refusal. The refusal prints as a row because the project keeps no metrics.

Any other refusal or invalid reply stops the script with exit 1. Its error names the call, the HTTP status and the refusal code if present. Discard any earlier rows from that run. Measure on the server with the most use and record the largest reply per range in `evidence.md`.

**The rule.** A range ships when the largest reply for that range, over every project and every declared metric, stays under 8 MiB and 2 s. That leaves 8 times the room under the reply cap and 10 times under the timeout, because replies grow with use and with each workflow that records metrics. The next two ranges are ready to add:

| Range | Words | Bucket | Buckets | Refresh while shown and focused |
|---|---|---|---|---|
| `30 d` | `last 30 days` | 6 h | 120 | every 15 min |
| `90 d` | `last 90 days` | 1 day | 90 | every 15 min |

**If a range fails the rule,** it waits for the step on `metrics` (§4), which makes a long range cheap whatever the use. If 7 days fails too, the client can send a chart's kept values as `attributes` to shrink its reply until the step lands. Each change of the cut then fetches again.

**Measure again** when a new workflow starts recording metrics, or when use grows a lot.

## 4. Requests to the core

- **A distinct refusal code for a refused `Host` or `Origin`.** Today it is `unauthorized`, like a bad token (`packages/host/src/http.ts:82`), so the client reads the message, which is fragile (`client.md` §6.1).
- **Who sent an input** (D3), which the owner is checking.
- **A tool call's start and end,** if the owner takes D12's alternative: from pi-durable, through the host's protocol rule for its shapes.
- D1 and D2 above, if the owner chooses their alternatives.
- **A `step` for `metrics`** that returns one merged row per step per attribute set. It removes the reply-size risk (§3), and the client's roll-up shrinks to a copy.
- **An opening value for an upDownCounter series,** so the client can draw a level.
- **Histogram bucket counts per interval,** using the schema's `boundaries`, so percentiles become possible.
- **A `workflow` attribute on `pi.ai.cost` and `pi.ai.tokens`.** Cost per project exists today. Cost per workflow inside a project with several workflows does not.
- **A call that lists the metric names with data in a project.**

## 5. Later, not for v1

- **Extension-specific UI:** renderers by entry kind, a per-project panel on Home, commands under `␣m`, maybe a sidebar section (`spec.md` §9). The owner has his own plans for malleable UI.
- **Mermaid diagrams** (D10): a renderer, its fit rule, a full view with pan and zoom, with a fixture and a state.
- Showing a conversation's tokens and cost once pi-durable pins `pi.usage`. Per project, Metrics shows them from pi-ai's metrics.
- **Metrics** (`spec.md` §5.10):
  - Charts across projects (D15). Each project is a separate `metrics` call, and a chart would need a merge rule and a note for every refusing project.
  - More than one metric on a chart, and ratios such as failures per run.
  - Reordering pins. Open items can't be reordered by hand either (below). Grouping by project gives the board its order meanwhile.
  - A categorical palette for groups (D17). Strips stand in for it.
  - Metrics without a schema. The server can't list them.
  - Traces. `traces` and `trace` deserve their own view: the error traces of a project, newest first, opening one as a span tree.
  - A `:chart` command line that parses into a chart, with no new state.
  - Ranges of 30 and 90 days, until the reply's size is measured (§3.1).
- Splits: the keys stay reserved (`reference/grammar.md` §12); `C-h` and `C-l` already move between the sidebar and the stage.
- Reordering open items by hand.
