# tau desktop: specification

The native desktop client of a tau server: what it shows, how it flows, and what each screen asks of the server. Visual rules are in `reference/visual-language.md`, keyboard rules in `reference/grammar.md` and `keymap.toml`, and connection behaviour in `client.md`. Test data shaped like the protocol is `fixture.json`.

**Words.** *The server* is a running `tau`: the host layer and the store layer of `docs/core`. *A call* is one `POST /v1/<name>`. *A stream* is a call answered by server-sent events (`open`, `inbox`, `timeline`, `projectActivity`). *Extension text* is text an extension's code wrote: a decision title, an event's `text`, a fault's `error`. *Agent text* is what a model wrote. *A place* is one of Home, Conversations, Timeline, Projects, Faults and Metrics. *An open item* is a conversation, decision or project you opened; the sidebar lists them. The name is written `tau`; `τau` is the logo only. Keys: `␣` is Space (the leader), `⏎` Enter, `C-x` Ctrl, `M-x` Option, `⌘` Cmd. On screen the app prints an Option chord as it prints a Cmd one, `⌥P` beside `⌘K`; `M-x` is only the keymap's notation.

---

## 1. Principles

1. **One window onto one server.** The workspace shows what needs you (open decisions), what broke (failed runs, faulted tasks), what runs (conversations), and what happened (events), across every project. [Tau Assistant](#511-tau-assistant) is a separate chat with the same server.
2. **It knows no workflow.** It is complete for the bare agent, and it shows any workflow through the core's own shapes: decisions, events, conversations, faults, options.
3. **Quiet means nothing asks.** A calm screen keeps its title and brand, but has no solid attention fill or `◆` tag.
4. **Answering is a separate dialect.** Only `␣ad` (answer) and `␣ar` (send the answer again) send an answer. Both run in that decision's view only, both read back what they send, and only `y` sends. An answer whose reply was lost is sent again only with `␣ar`, never from the outbox (owner defaults D5, D7).
5. **Say what is true, including "unknown".** Every call ends as done, refused or unknown, and the screen says which (`client.md`). Before the server has said anything, the screen says that, not "nothing" (§4.8). Compare only [proven published reviews](client.md#published-review-evidence). The comparison changes what the reader shows, never what an answer approves.
6. **Chrome and content never mix.** Agent and extension text render only in content lanes, or as one plain line in a row or a page title. Content can't produce an icon, a fill, a chip, a container, a chrome face or a coral mark.
7. **One state, one number; one fact, one place.** A count reads the same everywhere it appears. On a view, each fact appears once; the breadcrumb, the title block and the details panel never repeat each other, except that the details panel gives the model in full.
8. **Few printed keys.** A printed key works where it is printed. which-key, the palette and `␣hk` find the rest.

---

## 2. The core as a client sees it

The calls and streams, with their bodies and results, are listed in `client.md` §4. What the core does not give, and what this client does instead:

| Missing | The client | Cost |
|---|---|---|
| A stream of conversation states | `projectActivity` tells the client which lists to refresh. `conversations` and `faults` still supply the data, with polling on older v1 hosts ([client status reads](client.md#5-project-status-and-background-reads)). | Counts and marks can be stale until the required lists are complete. Stage and Peek still get live state from `open`. |
| A conversation's creation time | orders by ID, newest first (D2) | |
| Who sent an input | every `pi.user` entry shows as **input**, never "you" | a workflow's input and yours look alike (D3) |
| A way to clear a fault or a failed run | hides either on this device (`x`); a failed run shows again when it fails again; a fault is hidden by itself after this device sends its answer again | another device still shows it (D4, D8) |
| A device list or a revoke call | none; the Server float names `tau device list` and `tau device revoke` | |
| A `stop` that names a run | `␣cx` only in the conversation's own view, while the drawn frame shows a run, and off after sending until the view shows that run gone or a new one | a second stop can still end a run that started in the gap |
| A `create` that is safe to repeat | `create` is never resent automatically, and `⌘⏎` is off while one is in flight (`client.md` §2.4) | a lost reply can leave an empty conversation; check the project before starting again |
| A time on a failed run | failed runs are counted, never timed | the since-line leaves them out |
| A tool call's start and end | a finished tool row shows its outcome word and no duration; a running row counts up from the `timestamp` of the `pi.assistant` message that made the call (D12) | the running count includes the time the model took to write that message |
| A pinned shape for `pi.usage` | doesn't read it; cost and tokens come from pi-ai's metrics (`pi.ai.cost`, `pi.ai.tokens`) in Metrics (§5.10) | no token or cost figure in a conversation; cost per workflow inside a project isn't recorded (`open-questions.md` §4) |
| Percentiles: a histogram's row keeps only `count`, `sum`, `min` and `max` | shows the mean with the count, the max and the min; never a percentile or a median | a skewed distribution shows only through its max |
| The level of an upDownCounter: its rows are deltas, with no opening value, and rows older than 90 days are deleted | draws the net change per bucket, never a level | no "3 tasks active now" |
| A list of the metrics that have data in a project | lists every metric the project's sources declare (`telemetry`), with data or not | a chart can read `No measurements of …` |
| A rollup, a limit or paging on `metrics`: one row per 10 s per attribute set | asks per metric and range and rolls the reply into buckets itself (`client.md` §5.2); ranges stop at 7 days | 30 and 90 days wait until the reply's size is measured (`open-questions.md` §3.1) |
| A distinct code for a refused `Host` | reads that one `message`, with a safe fallback (`client.md` §6.1) | fragile if the server rewords it |

---

## 3. Information model

### 3.1 Objects

| Object | Identity | Source | Where it lives |
|---|---|---|---|
| Server | its URL | config | the sidebar's server line; the Server float |
| Device | the name in the token (`laptop`) | `pair`; `by` on answers | the server line; `by` on answered decisions and notes |
| Project | `project` | `projects`, `bind` | Projects, **Project view**, the start line; a sage name on every row and over each group of open items |
| Extension | `name` | `extensions`; a project's `extensions` | the Project view; a slot on rows (`w1`) |
| Options | (project, extension) | `options`, `setOptions` | a form in the Project view |
| Conversation | (project, `#id`) | `conversations`, `open`, `history` | **Conversation view**; rows in Home and Conversations; an open item |
| Server chat | (`@tau`, ID returned by the server) | `serverChat`, `open`, `history` | **Tau Assistant**. Not a project or an open item. |
| Decision | (project, `subject#n`) | `inbox`, `decision`, `answer` | **Decision view**; Needs you rows; an open item |
| Event | (project, entry ID in the log) | `timeline`, `history` on the log | rows in Activity, Timeline, a conversation's details |
| Fault | (project, task ID) | `faults` | rows in Failed and Faults |
| Metric | (project, name) | its definition from `telemetry`; its rows from `metrics` | the Metrics board and its charts (§5.10) |

The screens you act in are Tau Assistant, the start page, Home, Conversation, Decision and Project. The other places (Conversations, Timeline, Faults, Projects) exist because Home shows only what changed or needs you. Metrics shows how the work performs over time.

### 3.2 Names the client derives, from core contracts only

- **Extension of a decision:** a subject is `${extension}:${key}` (`docs/core/primitives.md`, `Decision.subject`), so the text before its first `:`. `w1:3:design` → `w1`.
- **Request number:** a decision ID is `${subject}#${n}`; `#n` follows the title in rows and the sidebar (`Review the design #2`). `n > 1` means the subject was asked before; `#1 … #(n−1)` are readable with `decision`.
- **Extension of an event:** an event's `kind` starts with its extension's name and a dot (`w1.event`, `w2.asked`).
- **Extension of a conversation:** known when an event names the conversation (its kind's prefix), or once the client has seen its `pi.agent.extensions` name a workflow (`extensions` says which names are workflows). Unknown otherwise: no slot.
- **Label of a conversation:** prefer the live name, then the name in the last complete list. Otherwise use the first line of the input this device is sending from Start (§5.2), then the proven first `pi.user` ([label lookup](client.md#51-labels)). A recent prompt alone is not a label. When no title is known, desktop shows **Untitled conversation** in the reader, lists, and sidebar. The phone may show the conversation number. Only a confirmed empty transcript shows the empty state. Outside the sidebar, cap the label at 80 runes, including `…` when cut (§4.1).
- **Owner of a conversation:** `conversations` gives `owner: {conversationId, taskId}` for an owned one; the client shows `owned by #<owner.conversationId>`.
- **State of a conversation:** from `conversations`; in a watched view from `pi.live`: `run` present is running, else `runFailure` present is failed, else idle (`packages/host/src/calls.ts:334-339`). A `runFailure` whose reason names an abort is shown as **stopped**, if a stopped run leaves one (§5.5).
- **Options that stop a workflow:** the server refuses `create` while the workflow's `options` item has any `errors` (`packages/host/src/calls.ts:287-298`). Those errors are every validation error of the stored value with the defaults filled, not only missing keys (`options.ts:66-69`, `:80-85`); the `options` call returns the same list (`calls.ts:200-217`). So the trigger is `errors.length > 0`, and the client names the errors in two kinds:
  - **missing keys:** the schema's `required` keys, minus the keys set in `value`, minus the keys with a `default`. The client computes this list itself; it does not read it from the `path` of the server's `required` errors, whose form is inferred (`fixture.json` `_about`). Words: `needs options: designer, implementer, reviewer`; in the Project view `3 to set`.
  - **values that don't fit:** every other error, named by its `path`, as `bad_options` errors are (§5.9). Words: `options don't fit: reviewer`; in the Project view `1 doesn't fit`.

### 3.3 What the client holds

| Held | From | Fresh by |
|---|---|---|
| Open decisions, all projects | `inbox` | live |
| Each project's events | first-frame `timeline` snapshots on demand, or legacy timeline watches; older pages by `history` | stamp and completed gap repair with activity support ([event consumers](client.md#54-event-consumers)) |
| Conversation states and faults | every page of `conversations` and `faults` | matching activity stamp after a complete read, or legacy polling while focused |
| An open conversation | `open` for Stage and Peek, with `history` for older or deferred entries. Hidden items keep their transcript and take their sidebar mark from the list. | live while shown, resuming from a held checkpoint when available (`client.md` §3.4) |
| A decision record | `decision` | §5.6, "Refreshing" |
| Projects | `projects` | catalogue refreshes plus activity membership reconciliation |
| Extensions, models, options | the calls | existing catalogue and option triggers (`client.md` §5) |
| Metric definitions, every source's | `telemetry` | with `projects`, `extensions` and `models` |
| The rows of each metric and range shown | `metrics {project, name, startMin}` | on the range's cadence while shown and focused (`client.md` §5.2) |

**Device-local state**, never sent (`client.md` §8): the server URL and device name (`~/.config/tau/client.toml`); the token (macOS Keychain, service `tau <server url>`); theme, reading width, and motion (`settings.toml` beside `client.toml`, changed in Settings, with `␣ht` also cycling the theme); the sidebar's visibility and the details panel's; the open items, their order and each one's cursor; each place's filter and cursor; the Metrics pins and the chart left unpinned; the last project used and the last workflow per project; the start page's draft; each conversation's composer draft; each decision's note drafts; the outbox; the label cache; hidden faults and hidden failed runs; the since-you-left base; the jumplist. `fixture.json` → `local` shows one instance.

---

## 4. The frame

All five palettes use the same [desktop layout and type scale](reference/visual-language.md). `theme` changes colours only. Controls, hit areas, line breaks, scroll positions, focus, selections, folds, and drafts stay put. There is no separate layout setting. Colour names below describe the Ember palette's roles.

Window 1512 × 982 logical px (a 14″ MacBook Pro, maximised), with the sidebar shown at its default 248 px.

| Region | Box (x, y, w, h) | Surface | Holds |
|---|---|---|---|
| Sidebar | 0, 0, 248, 956 | `surface.side` | the window controls; brand and server; **Tau Assistant**, `+ New`, `Find`; the places; `Open`, the open items by project; `Server` (§4.1) |
| Stage header | 248, 0, 1264, 44; a 1 px `border.hairline` at its foot | `surface.read` | left: the sidebar toggle, appearance switch and breadcrumb; right: the view's action segments (§4.2) |
| Stage | 248, 44, 1264, 912 | `surface.read` | one page |
| Notice band (when a state needs one) | top of the stage, its width, 38 px for one line, 56 px when its sentence takes two; pushes the page down | `surface.side` | offline, refused, revoked, superseded, a stream that keeps failing |
| Peek (Home and the places, stage ≥ 1000 px) | 1072, 44, 440, 912; a hairline at its left and no line inside | `surface.read` | the cursor row, live (§5.4) |
| Details panel (`␣td`) | 1272, 44, 240, 912; a hairline at its left | `surface.read` | a view's secondary facts (§4.5) |
| Bottom float | 260 to 1500, foot at y 946, up to 40 % of the window tall | `surface.raised`, the float shell (§6) | which-key, palette, `:` line, settings, find, pickers, filter, bind, confirm, readback, outbox, Server, the peek float |
| Bottom bar | 0, 956, 1512, 26 | `surface.bar` | mode badge · pending keys · echo · save state of option drafts; at its right end, while the sidebar is hidden, the count tags and any abnormal server state (§4.3) |

With the sidebar hidden, the stage and its header start at x 0; the window controls sit at the header's left and its content starts at x 88. A float covers the stage only, never the sidebar or the bottom bar; the page is clipped at the float's top edge on every frame of its motion, and the insets beside and under the float show `surface.read`.

**Every bottom float keeps what you act on in view.** A page keeps its layout under a float. What you act on that the float would cover (the list row or reader block under the cursor, a form's focused field, the start page's composer and start line) rides the float's top edge: it stays still until the edge comes within 12 px of it, or within the room it had under it if that is less, then moves up with the edge at that distance, and comes back down with it when the float closes. In a conversation the page stands above the float, so the queue, the unsent rows and the composer ride its edge and the transcript shortens with them; following, its newest lines ride their top, and a cursor on an earlier block rides it once it gets there. Nothing the float doesn't reach moves (`reference/visual-language.md` §7).

### 4.1 The sidebar

248 px wide by default, full height above the bottom bar, square, with a 1 px `border.hairline` at its right edge. Sidebar groups are inset 14 px. Top to bottom:

1. **The window controls** at x 16, y 16.
2. **Brand and server,** from y 44: the 24 px monochrome mark ([`tau-mark-small.svg`](brand/tau-mark-small.svg), tinted with `fg.default`) and beside it two lines, `tau` (`sidebar.brand`) and the **server line** (`sidebar.server`, 11.5/16). A click on the server line opens the Server float.
3. **Tau Assistant** (`␣oa`) above **`+ New`** (`␣cn`) and **Find** (`␣.`), with their chips at the right. `+ New` is the current row while the start page shows.
4. **The places:** **Home**, with the count tags at its right (§4.4); **Conversations**; **Timeline**; **Projects**; **Metrics** (Carbon `chart--column`). Faults has no row: it is reached with `␣of` and from the overflow line of Home's Failed group, and while it shows, Home is the current row. While a chart shows, Metrics is the current row (§5.10).
5. **`Open`** (`sidebar.section`, 24 px above) shows open items grouped by project. Only this section scrolls.
6. **`Server`** at the bottom (`settings` icon): opens the Server float.

**Open tree.** A project heading opens the project and represents its open item if there is one. There is no separate project row. Decisions sit directly below the heading, with an outline diamond before the title and `#n`. Each branch uses Home's project-scoped owner resolution. The original appears at the position of its first open member. All open descendants sit one level below it in open order. Unresolved conversations stay reachable. If the original isn't open, its row is a link. Showing the link adds no open item, visit, or stream.

**Appearance.** See the [sidebar layout](reference/visual-language.md#1-layout). Conversation rows show the full label as escaped plain text, with no chat icon. The label wraps instead of truncating, even for unbroken text, followed by a muted inline `#id`. Actions, places, and decisions keep their single-line rows. The current row has a `surface.current` band with 4 px corners and `fg` label text. It has no bar unless it also has the cursor. If the current item is hidden, its nearest visible ancestor carries the band.

| Item | Mark at the right |
|---|---|
| Conversation | running: steel triangle; failed: rose `×`; stopped and idle: none |
| Decision | open: coral diamond; answered, superseded, withdrawn: none; its `then` task faulted: rose `×`, following Failed, so a fault hidden on this device draws none |

A folded row shows its own marks and those of its hidden items, once per kind.

- **Opening adds an item.** Showing a conversation, decision or project in the stage adds it if not already open. The peek adds nothing.
- **Open order.** The workspace keeps projects in the order their first item opened and each project's actual items in the order opened. Reopening moves nothing. The tree does not change this order.
- **Folding.** Projects start expanded and conversation branches start folded. Clicking a project name or conversation label opens it, even when folded. The project name underlines on hover. A separate, accessible chevron only toggles the fold. Rows without children, including a project-only group, have no chevron. Folding closes nothing and leaves the page and draft alone.
- **Closing.** `x` closes the visible open item under the cursor. `:q` closes the item the stage shows. Neither closes descendants. Drafts stay on this device. Closing the shown item shows the next actual item in open order, else the previous one, else Home.
- **Items stay** until you close them, whatever happens to their object: an answered, superseded or withdrawn decision keeps its item and loses its mark; an object the server no longer has keeps its label in `fg.muted`, and the stage reads `gone from the server`.
- **Open items and folds survive** a restart (`client.md` §8).
- **Cycling.** `]b` and `[b` follow open order, not visible tree order. They wrap, include hidden open items, and don't unfold them. While the stage shows a place, the keys count from the item shown last.
- **None open:** `Open` and its section are left out.

**Focus.** The stage has the keys by default.
- `C-h` gives them to the sidebar (window left). Its cursor starts on the current row or its nearest visible ancestor and takes the 2 px coral bar. The stage's cursor loses its bar (a Needs you head turns from solid coral to the neutral band).
- `j k gg G` move over visible stops, **Tau Assistant** to **Server**. `]g [g` move between sections (the top rows, the places, each project's group, `Server`). A project jump always lands on the heading, folded or expanded. `j` from an expanded heading enters its group. Sidebar search and hints skip hidden rows.
- `za` toggles the project or the conversation branch at the cursor. On a descendant it toggles the original's branch. On a standalone conversation or a decision it toggles the project. A project-only heading has nothing to toggle. The cursor stays on the same stop if visible, including on expansion. If hidden, it moves to the nearest visible ancestor.
- `⏎` or `l` opens the selected destination and gives the stage the keys. The top three actions do the same as their leader commands. Only visible actual items can be closed with `x` or peeked with `K`, including an open original or an open project on its heading. `C-l`, `Esc` or `q` give the stage the keys back without opening anything.
- Any command that changes what the stage shows (`␣oh`, `]b`, `␣cn`, a float's choice) gives the stage the keys. The badge stays `NORMAL` in the sidebar.
- A sidebar that is not drawn (hidden by its stored choice, under a 1000 px window, or in Tau Assistant) is drawn while it, or a float opened from it, has the keys: over the stage's left edge, with a hairline at its right, and nothing reflows. It goes when the keys go back to the stage.

**Resizing.** Drag the sidebar's right edge. It shows a horizontal resize cursor and a subtle line on hover or drag, and follows the pointer without a spring. With the sidebar focused, `-` narrows it and `+` widens it by 16 logical px (§4.7). Resizing keeps the active page and its draft.

**Hiding.** The sidebar slides on a 200 ms spring when a key or press shows or hides it. Beside the stage, both move together. Over the stage, the sidebar stays opaque during exit. Motion off and Reduce Motion make this instant (`reference/visual-language.md` §7). `␣tb` (or the toggle in the stage header) shows and hides the sidebar. Under a 1000 px window `␣tb` does what `C-h` does without changing the stored choice (§4.7). While it is not drawn, the count tags and any abnormal server state sit at the right end of the bottom bar (§4.3), so nothing that needs you and nothing wrong with the link is out of sight. A sidebar that is not drawn is not in the accessibility tree either.

**Server line.** Calm, `fg.muted`: `laptop → tau.tail4e2f.ts.net ⌄`; the host is cut at its end with `…` when it doesn't fit. Before pairing: `not connected`. Not calm, `fg` with its mark: `○ connecting` (from launch until the first `inbox` frame, §4.8), `○ reconnecting in 4 s`, `○ offline 6 m`, `◷ server stopped · retrying`, `× refused by the server`, `× revoked`, `× server speaks protocol 2`. The Server float has the detail (each stream and its state).

### 4.2 The stage header

44 px, the stage's width, a hairline at its foot. Tau Assistant has its own header (§5.11).

**Left:** the sidebar toggle (16 px `side-panel--close` while the sidebar shows, `side-panel--open` while hidden, `fg.muted`), the appearance switch, then the **breadcrumb** (`ui`, separators `›` in `fg.muted`). The breadcrumb lives only here. Connect draws none of these.
- Start page: `New conversation`.
- Home: the group and the cursor's place in it (`Home › Needs you › 1 of 3`). Home has no filter, and the breadcrumb never claims one.
- A place: its filter (`Timeline › all projects`, `Conversations › render-core · failed`, `Metrics › render-core`, `Projects`). While the filter is not the default, a quiet pressable `show all` (`ui.small`, `fg.muted`) stands 12 px after it and resets that place's filter, and no other place's; `␣pf`, whose first row is `all projects`, does the same from the keys.
- A view: its object (`notes-cli › #4`, `render-core › w1:3:design#2`, `Projects › render-core`, `Metrics › render-core › pi.ai.tokens`). The project is sage, `#4`, the decision ID and a metric name orange mono.

**Appearance switch.** The 24 px button appears outside Connect when the shell has both a sidebar and Settings. It keeps its slot when the sidebar is hidden and is inert while a modal float holds the keys. The icon shows the target (sun for light, moon for dark), as does the accessible label `Switch to <palette>`. Clicking the button keeps the current focus. Ink switches to Paper and back. Ember and Ember Soft switch to Ember Light, which switches back to Ember.

**Palette preference.** Settings and `␣ht` (`:theme`) use the order `tau-ink` (default), `tau-paper`, `ember`, `ember-soft`, `ember-light`, then wrap. The preview names `ink` and `paper` are still accepted in `settings.toml`. The header switch and the cycle apply immediately and save the canonical `theme` value without rewriting unrelated settings. If saving fails, the live change lasts until quit and the app reports the failure. Hand edits take effect at the next launch.

**Right:** the view's action segments, 16 px apart: quiet `ui` in `fg.alt` with a key chip.
- Conversation: running `␣cx stop`; failed or stopped `␣cc continue`; idle none.
- Decision: open `◆ ␣ad Answer`: solid coral (`radius.pill`, 26 px tall, text knocked out in `surface.read`) only when `␣ad` would open the readback (§4.6); otherwise a muted outline (`border.hairline`, `fg.muted` text and chip). `␣ar send again` (quiet) when it is live (§5.7). During a passage preview, replace these actions with `Read-only preview` and **Back to review N** ([§5.6](#published-review-comparison)).
- Chart: `␣mp pin` for a chart no pin holds; `␣mp update pin` for a chart opened from a pin and changed since (§5.10).
- Every other page: none.

A click on a segment does what its key does, only while the segment is lit, and on the coral Answer only while it is solid; that click opens the readback and never sends (§5.7). A disabled segment reads `<verb> · off` with a dashed `border.hairline` edge and no chip; a write segment is also off while the view's stream is down (§4.9). A segment that is on but whose key doesn't resolve where the keys are is muted (§4.6).

### 4.3 The bottom bar

One 26 px bar on `surface.bar` across the window. From the left:
1. **The mode badge** (`reference/grammar.md` §2), 26 px, square.
2. **Pending keys** (orange `mono.small`), while a sequence waits.
3. **The echo** (`ui.small` `fg`): one transient message. It never repeats the bar, prints no chips, and is cut with `…` before the right-hand segments. `:messages` keeps the history. Anything the user must act on is a notice band, never only an echo.
4. **At the right:** the save state of option drafts (`✎ 2 not saved :w`); then, while the sidebar is hidden, the count tags (§4.4) and, when not calm, the server state in the server line's words.

### 4.4 Count tags

`radius.pill`, 16 px tall (18 px on Home's title), at least 30 px wide; mark and number in Iosevka 11.5/16 500, knocked out in `surface.read`. Each shows only while above 0, and a count above 0 always has exactly one visible tag: at the right of the sidebar's Home row, or at the bottom bar's right end while the sidebar is not drawn. A count not yet received draws no tag; the server line's `○ connecting` says why (§4.8).

- **`◆ 3` coral:** open decisions, all projects (the inbox's size). It equals Home's title count. Click: the oldest.
- **`× 4` rose:** exactly the count in Home's Failed head: failed runs and faulted tasks, minus those hidden on this device. Click: Home at Failed, whose head it equals; Faults is one step on.
- **`? 1` mauve:** outbox entries with an unknown outcome. Click: the outbox.

A tag reads to assistive technology as what it counts, plural by count: `3 open decisions`, `4 failures`, `1 write without a reply`.

### 4.5 The peek and the details panel

**The peek** is the right column of Home and the places while the stage is at least 1000 px wide: 440 px, a hairline at its left and none inside, 28 px padding. It has no cursor and never takes the keys. Narrower, `K` opens it as a float (§5.4); wider, `K` on a list row does nothing.

**The details panel** is a view's secondary facts, at the stage's right edge: 240 px, a hairline at its left, 24 px padding, groups under `group` heads; each label (`ui.small` steel) sits over its value (`ui.small`), so a model ID never breaks. `␣td` or `details ›` in the title block shows and hides it; it is hidden at first, and the choice is kept on this device for every view. With it open, the view's column keeps the place it has with the panel closed while its right edge clears the panel's hairline by at least 24 px, so on a wide window nothing moves; otherwise it moves left only by the shortfall, down to its 16 px margin, and only then narrows, by its own width rule applied to the stage left of the panel (§4.7). With the sidebar at its default width, the conversation's 896 px column stays put from a 1672 px window up; at 1512 it moves 80 px left, from x 432 to 352. In a decision, where the notes margin folds and unfolds with it, the block under the cursor keeps its vertical position on screen through the open and the close. The slide is the `panel` spring (`reference/visual-language.md` §7).
- **Conversation:** **Settings**: the model in full (`anthropic/claude-sonnet-4-5 · Claude Sonnet 4.5`), the thinking level (`model default` when `pi.agent` sets none), tools worded from `pi.agent.extensions` (absent `project default`; `{add:["w1"]}` `project default + w1`; a list `only coding-tools, w1`), `cwd` as `…/leaf`, and, when the selection names a workflow, `w1 may set the model again when it next sends work here`. **Decisions**: open decisions whose `conversation` is this one (from the inbox), `◆ title #n`. **Events**: the newest 5 that name it, time and text, cut with `…`.
- **Decision:** **About**: `extension w1`, `conversation #3`, `basis entry 34 · 2,203 characters`, `then w1.design_answer`.
- **Chart:** **About** (metric, from, kind, unit, bucket, refresh), **Description** (the schema's text as plain lines), **Attributes**, and **It can't show** (§5.10).

Links in the panel and in facts lines (`#3`, `owned by #3`, a decision, an event) are hint targets (`gs`) and clickable; `gd` in a decision opens its conversation, and in an owned conversation its owner.

### 4.6 Keys, coral and muting

One region has the keys: the stage, the sidebar, or the top float. Two rules follow from it, and every other place in this package cites them.

**One coral cursor.** Only the region that has the keys draws its cursor in coral: the 2 px bar, the Needs you head, or a caret with its container's coral edge. Every other cursor keeps its band and draws it neutral.
- A float that takes the keys turns the stage's and the sidebar's cursors neutral. If it has a selection (a picker, the Bind, Add, or Remove checklist, the answer readback, the outbox), that selection is the one coral cursor. If it has none (the send-again readback, the not-recorded reply, Confirm, Server), no coral cursor shows; its coral top rule marks it.
- The peek float's `j k` move the list's or the sidebar's cursor, so that cursor is its selection and stays coral.
- which-key takes no keys and leaves every cursor as it is.
- Outside a float, no coral cursor shows in two cases only: while the start page is `starting…`, when its text is read-only and its edge is back to the hairline (§5.2), and while nothing has been received yet, when there is nothing to point at (§4.8).

**Lit or muted.** A chip, hint or segment is lit only when its key resolves for the region and the mode that have the keys; otherwise it is `fg.muted` and inert. A lit chip keeps its chip colours; a lit hint is `fg.alt`. So:
- in Insert every leader chip is muted (the sidebar's `␣oa`, `␣cn` and `␣.`, and the header's segments), and a container's own hints are lit;
- with the sidebar holding the keys, the header's segments are muted (`␣cx`, `␣cc`, `␣ad`, `␣ar` don't apply there);
- under a float that takes the keys, everything outside it is muted.

**The coral Answer** is solid only when `␣ad` would open the readback: the decision's stage has the keys in Normal mode, no float is open, and the decision is open with `␣ad` on. Otherwise it is its muted outline.

### 4.7 Widths

- **The native window minimum** is 640 × 480 logical px.
- **The sidebar** docks when its stored visibility says so and the window is at least 1000 px wide. Otherwise it overlays the stage only while it, or a float opened from it, has the keys (§4.1). Resizing does not change the stored visibility.
- **Sidebar width:** the chosen width is kept on this device (248 px by default, 216 to 480 px). When docked, the sidebar leaves at least 752 px for the stage. As an overlay, it takes at most half the window and does not reflow the stage. A window limit does not change the chosen width. The sidebar returns to that width when the window has room.
- **The peek** is a column while the stage is at least 1000 px wide (a 1248 px window with the sidebar docked at its default width, 1000 px without a docked sidebar); narrower, it is the `K` float.
- **Home and the places:** the list column runs from 40 px inside the stage's left edge to 40 px before the peek's hairline (at 1512 with the default sidebar width: window x 288 to 1032). The cursor band runs 12 px beyond the column on each side.
- **Row slots** (§5.3) are laid out once for Home's Failed and Running together, so they stay aligned at every width. When a row's label would get less than 200 px, the slots drop whole, in this order: time, model, extension, reason. The model and the reason share one column, so while Failed shows, that column stands until the reason drops. At 1300 px with the sidebar at its default width, both groups keep project, `#id` and the reason / model column; Running alone keeps project, `#id` and extension. In a faulted task's label, `after <decision ID>` shows whole or not at all, and the kind is cut first.
- **Conversation:** a column of the reading width plus 56 px, `min(reading width + 56, stage − 32)` (896 px by default), centred in the stage: a 24 px gutter for the speaker marks, then the boxes, 16 px wider than the text on each side (§5.5). With the details panel open it stands where §4.5 puts it, at most `min(reading width + 56, stage − 32)` of the stage left of the panel. Prose in it wraps at the reading width; when the column is narrower, the text narrows, and the gutter and the 16 px keep their size.
- **Decision:** the 840 px text column, a 48 px gap and the 320 px notes margin centre together (1208 px) when the available stage is at least 1256 px. Available width excludes the docked sidebar and the open details panel (§4.5). Below 1256 px, the margin head, the note on the whole, and the Earlier lines sit under the facts line in that order. Each passage's note sits below its paragraph. The text column is the lesser of 840 px and the available stage width minus 32 px. Comparison and preview use the same widths as the ordinary reader.
- **Project view:** a 600 px column, `min(600, stage − 32)`.
- **Chart view:** the places' list column, 40 px in on each side. With the details panel open it stands where §4.5 puts it, its right edge 24 px clear of the panel's hairline.
- **Start page:** the composer is 640 px, `min(640, stage − 32)`.

### 4.8 Nothing received yet

The client does not keep server lists or transcripts across launches. Until the first `inbox` frame, decisions are unknown. Failed and Running need complete status lists. The client says so instead of drawing calm:
- the server line reads `○ connecting`; that isn't calm, so it also shows at the bottom bar's right end while the sidebar is not drawn;
- no count tag is drawn for a count not yet received;
- Home's title is `Home`, and its groups are replaced by one line, `Nothing received from the server yet` (`ui`, `fg.alt`). Once the inbox has arrived, Needs you shows as usual. Failed and Running wait for status, and Activity fills as event data arrives;
- the places read the same line until their data arrives, and open items draw no mark;
- if the link fails before anything arrived, the offline band drops `showing the state as of then` (`client.md` §3.7).

During refresh or reconnect, keep received lists and counts readable as last received until current. An unresolved or failed read is not a current zero or an empty result. This applies to the phone's status lists as well as desktop Home, sidebar marks, and Project counts.

### 4.9 A view whose stream is down

While the stream a view depends on is down (a conversation's `open`; a decision's `inbox`), the view shows its last state, marked: its write segments read `· off` (`stop · off`, `continue · off`, `Answer · off`), its state facts end `as of 16:41`, and a running tool call's count stops. Composer input can wait in the outbox (`client.md` §2). Tau Assistant has an additional readiness check ([client.md §4.1](client.md#41-server-chat)).

---

## 5. Screens

Each screen: the question it answers, what it shows, the calls and streams behind it, its keys, its states. A view opens with its cursor at its first stop unless the view specifies a different start or this device has saved the open item's cursor.

### 5.1 Connect (first run, and after `:forget-server` or a revoke)

**Answers:** which server, and is this device allowed on it.

- The sidebar is not drawn: there is nothing yet to list. No sidebar toggle, no breadcrumb, no count tags; the bottom bar reads `INSERT`.
- A centred 600 px column: the wordmark (44 px tall, [palette variants](brand/README.md)), then the page title `Connect to a tau server` (`title.page`).
- Field **Server**, prefilled `http://127.0.0.1:6283`. Field **Pairing code**, `XXXX-XXXX`. Both are modal text fields (`reference/visual-language.md` §1.1, `reference/grammar.md` §10).
- One paragraph (`prose`, `fg.alt`): "On the server's machine, run `tau device pair <name>`, with a new name for this device such as `laptop`; a name is never used twice. It prints a code that works once, for 10 minutes. The token it gives this device is kept in the macOS Keychain."
- The form's footer segment `⏎ connect` (neutral; a form footer prints its own keys, as a composer's does).
- **Plain HTTP to another machine:** an `http://` URL whose host is not `127.0.0.1`, `localhost` or `[::1]` shows the warning of `client.md` §7 under the field. `⏎` then opens the Confirm float, `Pair over plain HTTP? Anyone on the network path can read this device's token.`, hints `y pairs · n cancels`; `y` there pairs. The form never prints `y`, so a `y` typed in a field is a letter. `n` or `Esc` there gives the caret back to the field that had it, in Insert, with both values kept.
- **Calls:** `pair {code}`; then `POST /v1/` (expects `unknown_call` and `Tau-Protocol: 1`); then `projects`; then Home, with the sidebar.
- **States** (copy in `client.md` §6–§7): wrong or expired code; Host not allowed; no server at the URL; a lost `pair` reply; another protocol. An error about the address (no server, Host not allowed, another protocol) shows under Server, after the plain-HTTP warning, while Server holds the address that was tried; one about the code shows under Pairing code while it holds the code that was tried; any other error shows under both fields and stays until the next attempt. Each is a line under its field: a rose `×` and the words.
- **A short window:** the column scrolls when it does not fit (800 × 600 with the warning and an error), so the field with the caret and the footer are always reachable.
- **Keys:** Insert on open; `Tab` / `S-Tab` between fields; `⏎` connects.

### 5.2 The start page (`␣cn`)

**Answers:** what do you want to work on, and where.

A page in the stage, not a float. The app opens on it (D11). Breadcrumb `New conversation`; no actions; the sidebar's `+ New` is the current row.

**Layout.** Only three things, centred in the stage:
- the [wordmark](brand/README.md), 44 px tall, 36 px above the composer;
- **the composer**, the container style, 640 px wide and at least 112 px tall. On desktop, the prompt grows to 18 visible lines, counting wraps, or the last whole line that fits in half the window height, whichever is fewer (14 at 800 × 600). The text area stays at least 60 DIP tall and shrinks again as text is removed. At the limit the prompt scrolls separately from Attach, Start and the project choices. Scrolling doesn't move the caret or snap back to it; editing the text or moving the caret brings it into view.
  The composer's preferred top edge is at 0.325 of the stage's height below the header (296 px at 982); it moves up as needed to keep the start line in view. A float takes none of that height: the composer moves for a float only when it would cover the composer or the start line (at 800 × 600 the palette does), and then rides the float's edge (§4). Placeholder `What do you want to work on?` in `fg.muted`. In Insert its edge is coral and `⌘⏎ start` sits inside at the bottom right (`hint`); a press on that hint does what `⌘⏎` does, in each of its wordings;
- **the start line**, 12 px under the composer (`ui.small`): a `folder` icon, the project (sage) and its hint `M-p`, `·`, then the workflow, `w1` (`mono`, `fg`) and `workflow` (`fg.alt`), and its hint `M-w`: `render-core M-p · w1 workflow M-w`. For the bare agent the line names the model, and its thinking level unless it is `off`: `notes-cli M-p · bare agent · claude-sonnet-4-5 · thinking high M-w`. The two hints are lit in Insert and in Normal: both keys work in both modes (**Keys**, below). The project part (icon, name, hint) and the workflow part (its words and hint) are each one control: a press runs `start.project` or `start.workflow` as its key does, only while that key is lit, and the text and its caret stay as they were through the picker.

**What it starts.** A start page with no draft takes:
- **the project:** the one the current view names (a Project view, a conversation, a decision, or the sidebar item under the cursor when the sidebar has the keys), else the last project used on this device, else the only project. `␣pa`, `␣pr`, and `␣po` take their project by the same rule. With none of these, the line reads `choose a project M-p`, and `⌘⏎` opens the project picker and keeps the text.
- **the workflow:** the last one used in that project on this device; else the project's only workflow; else the bare agent, with the model and thinking level last used for a bare agent in that project, else the first that `models` lists, thinking `off`. With no models at all, the line reads `bare agent · no models on the server`, and `⌘⏎` echoes it.

The page keeps its project, workflow and text as one draft on this device until a conversation starts from it; `␣cn` returns to that draft. Opening it from any view that names a project sets that project and keeps the text.

**Before you type, the line says what can't start:**
- a workflow whose options have errors (§3.2): `scratch M-p · w1 workflow · needs options: designer, implementer, reviewer M-w`, or `· options don't fit: reviewer` (the last part in rose). The composer's hint reads `⌘⏎ set its options`; `⌘⏎` opens the Project view at the first field with an error and keeps the text.
- a workflow the server lacks: `extensions` lists only what the server has, and `projects` gives a project's `missing` as bare names, so the workflow picker never lists a missing extension. The line reads `· missing on the server` (rose) only when the remembered workflow (`lastWorkflow`) is in the project's `missing`; `⌘⏎` then echoes `the server has no code for w1`.
- no projects at all: the line reads `No projects yet`, the composer's hint reads `⌘⏎ bind a project`, and `⌘⏎` opens the bind float.

**Sending.** `⌘⏎` sends what the drawn line names (keys act on the drawn frame):
1. Empty or white-space text: nothing happens. Text over 1 MiB: echo `Over 1 MiB · nothing was sent`; nothing is sent.
2. `create {project, workflow}`, or `create {project, model}` for the bare agent, with no thinking level. From the press until `create` replies or times out, the composer's hint reads `starting…`, the text is read-only, and `⌘⏎`, `M-p` and `M-w` are off, with the start line's two controls; auto-repeat never fires `⌘⏎`.
3. On its `result`, the page becomes that conversation in place: the breadcrumb reads `render-core › #9`, your text moves to the top as the unsent row `sending…`, the composer drops to the column's foot, empty, and `#9` joins the sidebar under its project, current. The mode is Normal, the cursor is on the unsent row, and follow is on. Until the label is known, the title is the first line of the text being sent.
4. For a bare agent thinking above `off`: `setModel {project, conversation, model, thinkingLevel}`. The `input` waits for its reply, done, refused or lost: calls run apart, and the first turn must not start at `off`.
5. `input {project, conversation, text, requestId}`, with the outbox's rules (`client.md` §2).

If the stage no longer shows the start page when the `result` comes, `#9` joins the sidebar, the `input` is sent, and the stage stays where it is.

The draft clears when `create` succeeds. This device then remembers the project as the last used and the workflow (or the bare agent, its model and thinking level) as that project's last, and forgets any earlier `create` entry of the start page left in the outbox without a reply.

**Failures** (`client.md` §2.4):
- `create` with no reply: never resent. The page stays, the text stays in the composer, editable again, and a line under the start line warns that a conversation may have been created. Look for a new or empty conversation in that project before trying again. The outbox holds the entry (`? 1`), with no `␣rt`. `⌘⏎` again tries once more, `create` then `input`; if the first `create` had landed, there are now two conversations. On the phone, **Check project** requests a new list even if the stamp is unchanged. The action to allow another start stays off until a strictly later complete receipt arrives and writes are ready (`client.md` §2.4).
- `create` refused: the page stays with the text, and the refusal's copy (`client.md` §6) shows under the start line. `options_invalid` reads `w1 can't start: its options are not all set or don't fit` and opens the Project view at the first field with an error.
- `input` with no reply, after `create` succeeded: the page is already the conversation; the unsent row reads `no reply · resends when connected` and resends with the same request ID.
- `input` refused: the text returns to the conversation's composer as a draft, with the refusal's copy above it; the conversation stays, with its empty transcript separate from its title.
- Offline: `⌘⏎` echoes `offline · start when connected`; nothing is queued, because `create` isn't.

**Calls:** `projects`, `extensions` and `models` when the page opens; `options {project}` when its project is set or changes; then `create`, `setModel` when the bare agent thinks, `input`.

**Keys:** Insert on open. `⏎` is a new line; `⌘⏎` starts; `M-p` opens the project picker; `M-w` opens the workflow list (Option-p and Option-w can't type `π` and `∑` here). In both modes they are the commands `start.project` (`:project`) and `start.workflow` (`:workflow`). `Esc` or `jk` leaves Insert; in Normal the composer's hint reads `⌘⏎ start · i writes`, and `i a o` return to Insert.

### 5.3 Home

**Answers:** what needs me, what broke, what runs, and what happened while I was away. Once you are there it needs no key. The app opens on the start page (D11), so at launch Home is `Esc ␣oh` away, and the since-line is first seen there. Home always shows every project; each row names its project.

**Title and Needs you.** The page title (`title.page`, `state.attn`) is the Needs you group's head and carries its count once, as the coral count tag at 18 px after it: `Needs you ◆ 3`. Calm: `Nothing needs you`, no tag, and no Needs you rows. Before the first `inbox` frame: `Home`, and the line `Nothing received from the server yet` in place of the groups (§4.8).

**Since-line** under the title (`ui.small`, `fg.alt`, steel `time` mark): `Since 12:30 on this device · away 4 h 10 m · 3 new for you · 1 new fault · 5 events`. When it doesn't fit, it drops whole parts from its end, never a cut word.
- **Base:** the moment this window last lost focus or the app quit, stored with the newest event ID per project. The line shows when the window gains focus after at least 5 minutes away, and stays until it loses focus again. Never left: no line.
- **Counts** only what carries a time: decisions with `requestedAt`, faults with `endedAt`, events with `at` after the base. Failed runs carry no time and are not counted.
- **New event rows** take `ui.strong` until the cursor passes them. Bold means "new since you left" and nothing else in lists.

**Groups,** in `j` order, each head 26 px below the group before:

| Group | Rows | Order | Row form |
|---|---|---|---|
| **Needs you** (under the title) | every open decision (`inbox`) | oldest `requestedAt` first | a 26 px head and a 22 px byline, 6 px between entries. Head (`move`): the coral diamond, the title, `#n` (orange `mono.small`), the age at the right (`mono.small` `fg.alt`, right-aligned in 84 px), ending 10 px before the `⏎` chip's slot, which every head keeps whether the chip shows or not. Byline (`ui.small`, 22 px in): project (sage) · subject (`mono.small` `fg.alt`, `w1:3:design`) |
| **Failed N** | failed runs and faulted tasks, minus those hidden on this device | faults that name a decision; then failed runs (project order, newest ID first); then other faults, newest first. At most 8 rows; then one line per kind that overflows: `2 more failed runs · in Conversations` (opens Conversations filtered to failed) and `1 more faulted task · in Faults` (opens Faults) | one 28 px line: the rose `×`, the label, then fixed slots at the right: project (sage, 96), `#id` (orange, 26), extension (`mono.small` `fg.muted`, 30), reason (`run failed` / `task faulted`, `fg.alt`, 132), time (`mono.small` `fg.muted`, 84, right-aligned; faulted tasks only). A faulted task's label is its kind (`mono` orange) and, when it names one, `after w1:6:design#1` (`mono.small` `fg.alt`); that part shows whole or not at all, and the kind is cut first |
| **Running N** | running conversations | project order, newest ID first | one 28 px line: the steel triangle, the label, then project, `#id`, extension, and the model (`fg.alt`, in the 132 px column Failed's reason uses) when known. The core gives no time; while Failed shows, Running keeps Failed's time slot empty so both groups stand on one grid |
| **Activity** | events of every project | newest `at` first; at most 12, then `N older in the timeline` | one 28 px line: time as the Timeline writes it (`15:02` today, `Nov 14 19:02` on another day; `mono.small` `fg.muted`) in a column as wide as the widest time in the group, so every text starts on one line; text (`ui`), project (sage), `#id` (orange) when the event names a conversation. The text alone takes the cut, with `…`; the time, the project and `#id` show whole, here and in the Timeline |

Slots are fixed columns 12 px apart; the label takes the rest and is cut with `…`. Failed and Running share one grid: project, `#id`, extension and the reason / model column stand on the same lines in both groups. A row with a short reason leaves a gap before the time, on purpose. Slots drop by the rule of §4.7. The mark, the label, the project and `#id` never drop. An overflow line starts where the text of the rows above it starts: `2 more failed runs · in Conversations` on Failed's label column, `N older in the timeline` on Activity's text column. Rows have no rules between them.

- **Rows are plain text.** Extension and agent text in a row (titles, labels, event text, fault errors) is one `ui` line: no Markdown, no bold, control characters escaped, cut at the end with `…`. Paired backticks of an inline code span are dropped, so `` `notes.json` `` reads `notes.json`. The client's mark and `#id` sit in fixed slots, so text can't pose as a head or a tag.
- **The cursor:** on a Needs you entry, while the stage has the keys, its head is a solid coral band, text and diamond knocked out in `surface.read`, with the `⏎` chip at the right, and its byline sits on `surface.cursor.read`. On other rows: `surface.cursor.read` with the 2 px coral bar. Without the keys: the band alone (§4.6).
- **Hiding a failure** (`x`): a faulted task stays hidden on this device; a failed run stays hidden while its state stays failed, and shows again once a complete list has seen it running or idle and it fails again. `␣th` shows hidden ones in the places.
- **Empty groups** are left out once their data is current, except Activity, which reads `No events yet. Bare conversations write none.` Confirmed empty directory: `No projects yet · ␣pb binds one`.

**Calls and streams:** `inbox`, the shared status lists, and event demand for all projects ([status and events](client.md#5-project-status-and-background-reads)). Missing labels can use `history`. Peek adds one `open` or `decision`.

**Keys:** `j k`; `⏎`/`l` open; `]g [g` groups; `]q [q` decision rows; `K` the peek float under a 1000 px stage (wider, the peek is already there and `K` does nothing); `x` hide the failure under the cursor (this device); `␣n` the oldest decision; `gd` on an event or fault row opens its conversation.

### 5.4 Peek (Home and every place)

**Answers:** what is this row, without opening it. It follows the cursor after the cursor rests 300 ms. While the stage is at least 1000 px wide it is the right column; narrower, `K` opens it in the float with its own keys (`j k` move the list cursor and the float follows, `⏎` opens, `K q Esc` close). `K` on a visible actual open item in the sidebar opens the same float at any width. There, `j k` move between visible actual items, skipping links that aren't open.

| Row | Peek shows | Calls |
|---|---|---|
| Decision | title + `#n`; facts `render-core · w1:3:design · requested 13:55 · in #3 · basis entry 34`; the choices separated by `·`, wrapping onto more lines when they don't fit; `basis` and its size (`2,203 characters`); then the basis as Markdown in `prose.small` on the 2 px content bar, cut at the peek's foot with `the rest is in the decision` | `decision`, cached per ID, refetched when the inbox changes the subject |
| Conversation | label; facts (project, `#id`, model, thinking, tools selection); state; then the live tail: the last agent text block, the running tool with its last 4 output lines, `1 queued · steer`; failed: `runFailure` reason and message | one `open`, closed when the cursor leaves |
| Event | the event text, kind (`w1.event`), time, project, `by task 18` when the entry has `byTaskId`; then the named conversation's peek | `open` for that conversation |
| Fault | kind, task ID, the whole error in `mono`, conversation, `endedAt`; if it names a decision: that decision's title, choice, `by`, `at`, and `Open the decision to send the same answer again. It starts the work after it again.` | `decision` when named |
| Project | workdir, extensions with kind, options state per extension (`all set` / `3 to set`), missing extensions | `options` |
| Pin (Metrics) | the metric name; facts `render-core · by model · kind output · last 24 hours`; the summary sentence; its groups as strips on one scale, with the scale named (`one scale, 0 to 2 k per 15 min`); the newest bucket (`16:30 to now · so far 1.04 k tokens`) | none: the board's own `metrics` reads (§5.10) |

**Markdown in the peek steps down** so it stays a preview: `h1` 14/20 700 rose with its rule, `h2` 13/19 600 orange, `h3`–`h6` 13/19 600 `fg`, body `prose.small` 13/19.

A conversation peek shows available live text and inline entries without automatically loading a withheld body. Offline, the peek's state facts end with `as of 16:41`; ages keep counting (`client.md` §3.7).

### 5.5 Conversation

**Answers:** what this agent is doing, and how I steer it.

**Header:** breadcrumb `notes-cli › #4`; running `␣cx stop`, failed or stopped `␣cc continue`. No coral: nothing in a conversation is a decision. `␣cx` and `␣cc` work only here, in the conversation's own view, where `pi.live` is live; while its stream is down they read `· off` (§4.9).

**Title block,** 28 px below the header: the title is the conversation's label (`title.page`, `state.attn`, one line, cut with `…`), so the first input stays at the top even when it has scrolled far away. Under it, 4 px down, one facts line (`ui.small` `fg.alt`) with `details ›` at its right end (`details ‹` while the panel shows):
- running: `▶ running · claude-sonnet-4-5 · turn 6` (steel triangle; the turn from `pi.live.run.turns`);
- idle: `idle · claude-sonnet-4-5`;
- failed: `× run failed · model_error · claude-sonnet-4-5` (rose `×`, words in `fg.alt`);
- stopped: `stopped · claude-sonnet-4-5` (below);
- owned: the line ends `· owned by #3`.

The project and `#4` are in the breadcrumb, and the rest of the settings in the details panel (§4.5). The transcript starts 24 px below.

**Recent and older history.** On a compact host, the first frame brings live text and up to six recent positions together. The reader fills back toward the prompt within the automatic limit, then leaves Older explicit. A withheld body has a neutral row with its stored size and load status. Use the row's load or retry action by keyboard on desktop or touch on the phone. Opening a preview does not fetch the body. A load fills the same position without moving the reader or interrupting live follow. Loaded results can rejoin their tool call, and original source stays available. Search and copy use the content held so far, not missing bodies ([client window and load rules](client.md#32-frames-and-ops)).

**The cursor.** The reader stops on whole text blocks, including wrapped blocks, and on whole tool rows, folds, and headers. The band spans the box edge with a 2 px coral bar on its left edge (`reference/visual-language.md` §1). `v` and `V` both start a selection of whole blocks. `]m [m` move by message, and `]t [t` by tool call.

**One axis, one box edge, a gutter.** Prose starts on one x, X0, and prose wraps at X1, X0 plus the reading width. On X0: the title and its facts line (its mark's slot on X0, its words after), the `input` and `agent` headers, your message's text, agent prose, record headers and bodies, chrome lines, each tool row's mark (its name follows 24 px on), opened output, the run-failure lines, the queued and unsent rows' words and text, and the composer's caption and text. Prose and the last thing in a row end on X1 (`details ›`, a tool row's chevron). Every box spans X0 − 16 to X1 + 16: your message's container, a tool row's band (its tint, the cursor's band), opened output, the run-failure head, a record's header band and the composer. The 2 px content bar of a queued or unsent row hangs at X0 − 12, its text on X0. Tables, quote bars and list markers are content inside the text column (`reference/visual-language.md` §3).

Native Markdown fences also stay inside the text column. The [fence box](reference/visual-language.md#3-reading-layout) has a `surface.code` fill, a 1 px `border.hairline`, 6 px corners, and inset code beneath the language and **Copy** header. A supported closed [Mermaid fence](reference/visual-language.md#9-mermaid-diagrams) draws inline and fits that column. A streaming fence that is still open, or a fence that cannot draw, uses the native code block. Switching palettes repaints both without moving or rewrapping them.

Left of the box edge, a 24 px gutter holds one **speaker mark** per message, 14 px, centred in a 16 px slot 8 px clear of the box and on its header's line, all on one vertical line: Carbon `user` in steel by a `pi.user` entry's `input`, Carbon `bot` in `fg.muted` by each `agent` header, the live message's included. Records, tool rows, chrome lines and queued or unsent rows have none. The mark comes from the entry's kind, never from its text, and has no name of its own: the header word names the speaker (`reference/visual-language.md` §6, §8.4).

**Transcript:**

| Entry | Renders as |
|---|---|
| `pi.user` | **your message**, the container style on `tint.human`: a header line, `input` (steel 600) and its time (`mono.small` `fg.muted`); the body as Markdown with single line breaks kept; tags such as `<design>` show as literal text. Left-aligned like everything else |
| `pi.assistant` | a header line, `agent` (`fg.alt`) and its time, and the model only when it differs from the facts line's; no box. Consecutive agent entries with no input or record between them share one header (one turn). Text blocks as Markdown. A folded thinking block shows `thinking · 214 words` and the last five steps. Whole bold lines or ATX headings supply the labels. Fenced code is ignored. Without headings, each paragraph supplies its first sentence. Steps use `├─ ·` and `└─ ·`, truncate to one line, and start with `… N earlier` if needed. Opening the fold shows the full text as muted Markdown; each `toolCall` becomes a tool row in its place |
| `pi.tool-result` | not drawn alone; it sets the outcome of the tool row with the same `toolCallId` |
| `pi.system` | one chrome line, `fg.muted`: `tools: read, bash, web_search, publish_design` |
| any other kind (`w1.design`, `w2.forecast`) | a **record**: a header line with the kind (`mono.small` orange) and `by a task` when it has `byTaskId` (`K` gives the task ID); the body is `data.text` as Markdown when it is a string, else `no text`; no box. `K` shows the entry's `data` as JSON |

**Tool rows.** Each card spans the box edge with 6 px corners and no border. Cards are 4 px apart. The 30 px header shows a small mark, the tool name (`mono` `fg`), and an argument preview (`mono` `fg.alt`, cut with `…`). On the right it shows the outcome word (`ui.small`), a 44 px slot for the running duration (`mono.small` `fg.muted`, right-aligned), and a chevron (`fg.muted`). The cursor keeps the state tint and shows its coral bar on the header. The outcome comes from the core's records, not from the tool's output:

- A `pi.tool-result` with `isError: false` gives an olive checkmark and `ok` on `tint.row_ok`. A fold of adjacent `ok` rows uses the same tint.
- `isError: true` gives a rose `×` and bold rose `failed` on `tint.row_fail`.
- A running call gives a steel triangle and `running` (`fg.alt`) on `tint.row_run`. The row opens by default and shows the last six logical lines of streaming output.
- A call with no result and no live run gives a mauve help mark and bold `no result` (`fg`) on `tint.row_run`. A deferred body is not evidence that a call has no result.

**Duration (D12):** a finished row shows its outcome word and no duration. A running row counts up from the `timestamp` of the `pi.assistant` message that made the call: `4.2 s` (one decimal under 10 s), `12 s`, `17 m`; while the view's stream is down the count stops (§4.9). Two or more adjacent `ok` rows fold into one, `✓ 2 tool calls · read, bash   ok`, with no figure; failed, running and no-result rows never fold. A press, Enter or `za` opens and closes a tool row, tool group or thinking fold and keeps the cursor on it. Enter acts only in the reader. `]t [t` move.

**Opened input and output.** The blocks sit inside the tinted card on inset `surface.sunken` containers. They use `mono.output` and wrap long lines, including unbroken lines, without clipping. A call with only a string `code` argument to codemode or a string `command` argument to bash previews the first non-blank line and always shows the full source when open. Codemode source uses JavaScript syntax colours. Bash source uses shell syntax colours. Other calls show input when the preview omits fields or lines, exceeds 48 characters, or falls back to JSON for a non-empty object. A sole multiline string shows as itself. Other omitted arguments show as pretty JSON. Output is plain text. When both blocks show, small muted `input` and `output` labels tell them apart.

**Live run.** The message in progress has its own `agent` header and names the model when it differs from the facts line. Text and thinking blocks stay in source order. The text tail is muted. A thinking block uses the folded tree, with `└─ •` on its last step while that block streams. When committed, the message joins the turn and the last step reads `└─ ·`.

**Working line.** Above the queue, a live run shows a steel spinner, a verb, its phase, and elapsed time from the timestamp of its first entry when known. A running tool takes precedence (`running bash · +1 more`). Otherwise the last block gives `thinking`, `writing`, or `calling bash`. With no block the line reads `waiting for the model` or `retrying · attempt 2`. The spinner changes every 100 ms and the verb every four seconds. With motion off, the spinner and verb stay still. While the stream is down, the line freezes (§4.9). Without a run, only the paused reader's badge appears.

**Turn summary.** After a finished turn's last part, an olive `✦` at X0 precedes muted `ui.small` text such as `Simmered for 42 s`. The turn's first entry ID picks a past-tense verb from the working line's verb list. The time starts at the preceding input, skipping chrome, or at the first assistant timestamp if there is no input. It ends at the last assistant timestamp plus its `durationMs` when present. Only turns ending in `stop` or `length` show a summary. The live turn and turns without usable timestamps show none. The summary is not a cursor stop.

**Run failure** (`pi.live.runFailure`), after the last entry: a head line on `tint.row_fail` with the rose `×` and `Run failed · model_error` (`fg` 600); under it, unboxed, the message in `mono.small` and `␣cc continue runs it again on the same context`. It goes when a new run starts.

**A stopped run.** A live watch takes precedence. In a complete list, `runFailureReason: aborted` also shows as **stopped**. Only a failed row with no reported reason can use the bounded fallback probe (`client.md` §5.3). A stopped run has no rose mark and does not count in Failed or `×`. The facts line reads `stopped`. The header offers `␣cc continue`, and the line after the last entry reads `Stopped · continue runs it again on the same context`, untinted. If a stopped run leaves no `runFailure`, it is idle.

**Queue** (`pi.inbox.items`), directly above the composer: the mode word and its state (`steer · queued`, `follow-up · queued`, steel and `fg.muted`) and the text on the content bar (`prose.small`, inline Markdown, two lines at most). Under the last: `queued inputs can't be taken back`. A row leaves when the core places it.

**Send motion.** A locally accepted send enters above the composer with an 8 px rise and fade on a 180 ms spring. The composer shrinks and the transcript moves with it. A refused send keeps the draft and starts no motion. The server's replacement of the unsent row with a transcript message is instant (`reference/visual-language.md` §7).

**Unsent rows,** between the queue and the composer: `sending…`; on an unknown outcome the mauve `?`, the mode word, the text on the content bar, and `no reply · resends when connected` (or `not sent automatically · ␣rt retries`, `client.md` §2.2).

**Composer,** pinned 16 px above the stage's foot, as wide as every box: the container style, with a caption inside at the top (`ui.small` steel, the mode word 600) that says what `⌘⏎` does, from the drawn state:
- idle: `send · starts a run on claude-sonnet-4-5`;
- running: `steer · joins this run after the current tool round`;
- failed: `send · starts a new run · the last run failed`.

**⌘⏎ sends** in both the composer's Insert and Normal modes; **M-⏎** queues a follow-up. On empty or white-space text neither does anything. **Bare `⏎` never sends from the composer:** in Insert it is a new line; in the composer's Normal mode it does nothing. In Insert the edge is coral and the hints inside at the bottom right read `Esc jk leave Insert · ⌘⏎ steer · M-⏎ follow-up` (running) or `Esc jk leave Insert · ⌘⏎ send`; in the composer's Normal mode `⌘⏎ send · Esc back to the conversation`; without the keys, none. Sends: idle or failed `input {text, requestId}`; running ⌘⏎ adds `whenBusy: "steer"`; M-⏎ `whenBusy: "followUp"`.

**Follow.** The transcript follows streamed text at its end. Follow pauses when you scroll away from the end, whether you use the wheel or move or press the cursor onto a stop above the view. Selecting an earlier stop that is already visible does not pause follow. Pressing `␣tf` at the end pauses follow without scrolling, and that pause lasts until `G`, `␣tf` or the badge, even at the end and across a switch to another conversation. The foot shows `↓ latest`, or `N new ↓` for new entries since the pause. Reaching the end after scrolling away, pressing `G`, pressing `␣tf` while paused, pressing the badge, or moving to the last stop resumes follow and returns the cursor to the last stop. `G` lands at the end on the frame of the key. A saved cursor reopens on its stop. Without a saved cursor, the conversation opens at its end.

**Calls and streams:** `open`, `history`, `input`, `continue`, `stop`, `setModel`, `models`.

**Keys:** The reader uses `reader_motions` (`reference/grammar.md` §2). `yy` copies the current block or, at a message header, the message. `yip` and `yap` copy a block; `yim` and `yam` copy a message. Visual `y` copies the selected blocks. `gx` opens the block's first eligible link after confirmation. `]m [m ]M [M` move by message, `]t [t` by tool call, and `za` toggles the fold.

`i a o` enter the modal composer (`reference/grammar.md` §10); `⌘⏎` sends or steers and `M-⏎` queues a follow-up. `␣cx`, `␣cc`, `␣cm`, `␣ct`, and `␣cf` act on the conversation; `␣td` toggles details; `gd` goes to the linked object.

### 5.6 Decision

**Answers:** what am I asked, on exactly which text, and what happens when I answer.

**One fact, one place.** The breadcrumb holds the project and the decision ID; the title block holds the title and the state; the margin holds your notes; the details panel holds the extension, conversation, basis entry and `then` task. Nothing appears twice.

**Header:** breadcrumb `render-core › w1:3:design#2`. See §4.2 for Answer, send-again, and preview actions.

**Title block:** the title (`title.page`, `state.attn`; extension text as one plain line), with no `#n`: it is in the ID. Facts line with `details ›` at its right: `open · requested 13:55 · 2 h 45 m ago`; or `answered revise · by phone 13:30`; or `superseded by #3`; or `withdrawn`; or `? answer sent 16:42 · no reply`. After an answer the line adds the `then` task's state (table below).

**Text column** (840 px), 24 px below the title block:
- Answered with a faulted `then` task: a head line on `tint.row_fail` with the rose `×` and `The work after this answer failed`; under it, unboxed, the task kind and error in `mono.small`.
- **The basis:** the exact decision `text` as Markdown, single line breaks kept. Its first heading is a content `h1` (rose 20/28 with its rule), never the page title's style. A [published-review comparison](#published-review-comparison) can fold this text or preview earlier wording without changing the basis. The reader cursor stops on whole top-level blocks, not characters. Both `v` and `V` start a whole-block selection. There is no raw Markdown view.
- **Choices** (group head, steel): one 28 px row per choice in the core's order: number (`mono.small` `fg.alt`, while there are at most nine) and the string (`ui` `fg`), wrapping within the column when long. No recommendation, no colour per choice, no special `abort`. Answered: the chosen row carries `●` and `chosen by phone · 14:10`.

**The `then` task's state,** from the `then` field of `decision` (pi-durable's task state):

| `status` | `outcome.status` | Shown | Mark |
|---|---|---|---|
| `pending` | | `then w1.design_answer · queued` | `hourglass`, `fg.muted` |
| `running` | | `· running` | steel triangle |
| `waiting` | | `· waiting` | `hourglass`, `fg.muted` |
| `sleeping` | | `· sleeping` (a timer) | `time`, steel |
| `completing` | | `· finishing` | steel triangle |
| `terminal` | `completed` | `· completed` | `checkmark`, olive |
| `terminal` | `failed` | `· failed` (the workflow's own outcome; the core never runs it again, and `␣ar` stays off) | rose `×` |
| `terminal` | `aborted` | `· aborted` | `subtract`, `fg.muted` |
| `terminal` | `faulted` | `· faulted` and the failed block; `␣ar send again` | rose `×` |
| a state that says `missing_task` (blocked) | | `· blocked · its extension is not on the server` | `hourglass`, `fg` |
| anything else | | the raw `status` word | none |

**Refreshing.** The client refetches `decision` 1 s after this device's own `answer` (the reply carries no `then`), when the view is shown again, when a complete `faults` list names this decision, and every 30 s while the view is shown and the state is not `terminal`.

**The notes margin** (320 px, 48 px right of the text column), from the top of the title block down. When the stage is too narrow for it, items 1 to 3 sit under the facts line, in that order, and each passage's note under its paragraph (§4.7):
1. **Head:** the sage `edit` mark and `Your notes · 3 · not sent` (`Your notes` in `fg.alt` 600, the rest `fg.muted`); with none, `Your notes · none`. After an answer the margin shows the answer's notes, with no mark: `Notes · 3 · sent by phone 13:30`, or `Notes · none · answered by phone 14:10`.
2. **The note on the whole:** `on the whole` (`ui.small` `fg.muted`) and its text (`ui` `fg`); left out when there is none.
3. **Earlier requests,** folded, one line each, newest first: `› Earlier: #1 revise · 2 notes`. Opening one (`za`, or a click) lists that request's notes with the passages they quoted; they can't be pinned to this text. `gd` on its `#1` opens that decision.
4. **Notes on passages,** each beside its passage: its head (`edit`, `not sent` or `sent by phone · 13:30`) aligned to the passage's first line, its text under it (`ui` 13/19 `fg`). Notes stack 12 px apart without overlapping; a note pushed below its passage gets a **leader**, a 1 px `rule.note_leader` line from the column's right edge at the passage's first line, across the gap and down to the note's head.

**Passages with notes** carry `tint.note_range` behind their text, inline; the passage of the note under the cursor, or of the note being typed, carries `tint.note_active`.

**The note being typed** is the container style with a coral edge, in the margin at its place: head `note on the whole paragraph · not sent` for a new passage note, or `note on the whole · not sent` for a note on the whole basis. The text has a coral caret and the hint `Esc jk leave Insert` inside at the bottom right. Until 3 notes are written on this device, a ghost `+ note c` shows at the block under the cursor.

**Notes and ranges.** A range counts UTF-16 code units of `text`, as `text.slice(start, end)` (the server checks it, `primitives.md` "annotations replace notes"). The rendered Markdown keeps each block's source range.
- `␣mn` takes the source range of the block under the cursor or all selected blocks. `c` and `gc` with a block motion, or on a Visual selection, also make a passage note. New passage notes cover whole top-level blocks, even if a mouse selection starts or ends within a block.
- `␣mw` writes the note on the whole (no range).
- Drafts stay on this device until a `result` of `answer` carries them (a review does not move between devices).
- `]n` and `[n` move the cursor to the next and the previous note's passage, in text order; they are not printed. The note on the whole is reached with `␣mw`.

**Liveness,** from the inbox entry of the subject:
- its open ID changes → notice band (steel `time` mark): `Superseded by #3 · this request can no longer be answered`; `␣ad` off; the drafts stay with `#2`.
- it leaves the inbox → refetch `decision`; notice `Answered approve by phone at 16:42` or `Withdrawn`.

**An answer whose reply was lost** (`client.md` §2.3): `␣ad` is off and the drafts stay; the client settles it from the inbox and `decision` when they prove it landed or not; until then `␣ar` sends the stored body again through the readback.

**Calls:** `decision` for this request and its Earlier notes, `answer`, and the held `inbox` stream. Passage history can request a read of an exact missing predecessor without replacing the watched decision ([evidence contract](client.md#published-review-evidence)).

**Keys:** The reader uses `reader_motions` (`reference/grammar.md` §2). `y` copies the original Markdown source of the current block or selected blocks. `gx` opens the block's first eligible link after confirmation. `gs` labels visible targets, including earlier-request links and note cards. From the note editor's Normal mode, hints can move the reader cursor without closing or retargeting the note.

`c{motion}`, `gc{motion}`, `␣mn`, and `␣mw` write notes. `]n [n` move between notes, `i` edits the note under the cursor, `dd` discards a draft, and `u` undoes. `⏎` on a choice moves the cursor there. `␣ad` answers, `␣ar` sends again, `␣td` toggles details, and `gd` goes to the linked object.

#### Published-review comparison

On desktop, a [verified later review](client.md#published-review-evidence) opens in the same decision reader with a summary such as `4 changes since review 3`. On a fresh comparison the cursor starts at the first change, if any. A first review or one without a proven comparison shows the ordinary basis as received. **Earlier** still shows prior requests and their recorded notes. Passage history does not replace it or change the phone reader.

- **Changes.** Show changes in document order. Keep decision context visible outside the comparison. Show the whole changed paragraph with quiet word marks where the match is clear. Mark new passages `Added`. A `Removed` row stays where the old passage was. Its left arrow reveals the removed wording. Use a larger changed section for an ambiguous move or split rather than guessing a match.
- **History.** Pair the left and right buttons around the shown review number at the changed passage, with current at the right end. Skip consecutive identical wording and stop at the last verified version in either direction, without wrapping. A late publication can extend history without moving the cursor, stepping the preview, or closing opened folds. See [Normal reader controls](reference/grammar.md#6-normal-keys-by-context) and [passage control layout](reference/visual-language.md#3-reading-layout).
- **Folds.** A run of proven unchanged text can become one named stop with a count of unchanged sections or passages. Click it or press Enter to open it in place without leaving a preview. Search, note jumps, and restored cursors reveal the current text they land on. A selection spanning a fold reveals the current text it would quote. If a landing or selection needs the previewed passage's current words, restore them first. Keep passages with current notes, a cursor, a selection, or an open editor out of folds. **Show full text** exits any preview, restores the ordinary current text without comparison controls, and remembers opened folds when returning to changes.
- **Preview.** Only one passage can show `Earlier wording` at a time. Return to current with **Back to review N**, Esc, or a right step to the current version. Returning restores the passage, not a new workspace visit. The preview disables Answer, send-again, and draft changes, including note attachments, at dispatch as well as in the UI. Older wording and removal rows cannot supply current selections, yanks, or note ranges. A note on the previewed passage is marked as belonging to the current wording, never pinned to the historical text. Figures use the [snapshot for the displayed version](attachments.md#three-places-for-an-image).

The [passage history component](../internal/passagehistory/ADMISSION.md) owns matching and the reader's temporary fold and preview state. The desktop owns focus, scrolling, and layout. The client still authorizes writes against the exact current decision and basis. Only its original text supplies UTF-16 note ranges. A replacement review discards the preview, not the drafts.

### 5.7 Readback: answering, and sending again

Both [answer commands](reference/grammar.md#11-the-answer-dialect) require the original drawn basis and no active passage preview. Both use the float shell (§6) and require `y` to send.

**`␣ad` Answer** opens the readback: mode badge `READBACK` solid coral, verb tag `◆ ANSWER` solid coral (the one pair). It spans the stage like every float: its right column's values can be long, and one width for every float keeps the coral rule and the hints in one place.

```
◆ ANSWER   Review the design #2 · render-core                                open · requested 13:55
  1  approve         │  notes   3 sent with the answer · 2 on passages · 1 on the whole   K reads them
▌ 2  revise          │  basis   entry 34 · 2,203 characters · shown to the end
  3  abort           │  then    w1.design_answer runs in #3
  j k or 1–3         │  from    this device, laptop
─────────────────────────────────────────────────────────────────────────────────────────────────────
                                                                     y send this answer   n Esc q cancel
```

- **Left column** (300 px): the choices as 30 px picker rows, `1 approve` (number `mono.small` `fg.alt`, choice `ui`), the pick with the selection (fill, 2 px coral bar, 600), and the hint `j k or 1–3` under them. Up to nine carry their number and `1`–`9` pick; past nine they carry none, and only `j k` move the pick; when they don't fit the float's height the column scrolls.
- **A 1 px hairline** between the columns.
- **Right column:** a 72 px steel label column and the values, on 30 px rows: `notes`, `basis`, `then`, `from`, with `K reads them` after the notes' value. Its first row sits on the left column's first baseline. No value is cut with `…`: one that doesn't fit wraps, its row grows, and the rows below move down, the float growing within its cap as its top edge glides up. When the notes' value doesn't fit its row, it breaks after `3 sent with the answer`, `K reads them` stays at the right of that line, and the scopes (`2 on passages · 1 on the whole`) continue on the line under it, aligned to the values.
- Its echoes (`read it first`, `pick a choice first`) show in the bottom bar.
- **Choice:** preselected when the page cursor was on a choice row; otherwise none, and `y` echoes `pick a choice first`. Each pick redraws the float.
- **Basis line:** reports progress through the original current basis: `shown to the end`, or `not shown to the end · 62 % shown`. In the comparison, report when current text remains folded. A fold's summary is disclosure, not coverage of its hidden text. Neither compressed height nor historical wording counts as current text shown. Progress informs; it never blocks.
- **`y` counts only after the readback has been on screen for 400 ms** (`tokens.json` `tau.client_ms.readback_arm`), and confirms what the float last drew. An earlier `y` is discarded and echoes `read it first`. A burst such as `␣ad2y` at typing speed therefore never sends. Auto-repeat, `⏎` and a click never confirm. The foot hint `y send this answer` (`y send it again` in send-again) is an instruction, read as `Press Y to send this answer` and never as a button; a click on it echoes `press y to send this answer`.
- **A host event can only turn `y` off:** if the inbox says the request is no longer open, the float becomes the not-open reply.
- **On `y`:** `sending…`, then `answer {project, decision, basis, choice, annotations}` with the drafts in order:

| Reply | Shown |
|---|---|
| `result`, `repeated: false` | float closes; echo `Answered revise · w1.design_answer runs in #3`; the view turns answered; drafts clear |
| `result`, `repeated: true` | the same; echo `Already recorded`, plus `· by phone` when `by` is another device |
| `conflict` | the view takes the reply's `decision` at once: facts line `answered approve · by phone 16:42`, no Answer, no diamond in the sidebar. The float becomes the reply, tag `◇ NOT RECORDED` (neutral, outline) and one key-value grid: `reply Not recorded. phone answered approve at 16:42.` · `their choice 1 approve` · `their notes 0 notes` · `yours your choice revise and your 3 notes were not sent; they stay on this device`; hints `Esc closes · your notes stay on this device`; badge `READBACK` in its plain form; only `Esc` and `q` act |
| `not_open` | `Not recorded. This request is no longer open.`, and `#3` when the reply names the open one |
| `extension_not_loaded` | `Not recorded. The server has no code for w1 now; the decision stays open.` |
| `stale_basis`, `unknown_choice`, `bad_annotation`, `bad_request` | `Not recorded. The server refused it: <message>` (a client bug) |
| unknown | float closes; drafts stay; outbox `? answer · no reply · open the decision to send it again`; facts line `? answer sent 16:42 · no reply` with `␣ar send again`; `␣ad` off (`client.md` §2.3) |

**`␣ar` Send again** is the one way to send an answer a second time. It is live in two cases. There is nothing to pick, so its body is the key-value grid alone (96 px labels), and no coral cursor shows while it holds the keys (§4.6):

```
◆ SEND AGAIN   Review the design #1 · render-core                     answered approve · phone 14:10
its work   w1.design_answer faulted · git rev-parse main failed: fatal: Unable to create …
sends      the same answer: approve, 0 notes, basis entry 17
then       a new w1.design_answer starts in #6
from       this device, laptop
                                                                        y send it again   n Esc q cancel
```

- **The `then` task ended `faulted`:** `y` sends `answer` with the record's own `basis`, `choice` and `annotations`. Expected: `repeated: true` and a new `continuation`; echo `Sent again · w1.design_answer runs again in #6`; the old fault is hidden on this device.
- **This device's answer has an unknown outcome:** the first row reads `last send   had no reply · it may have been recorded`, and `y` sends the stored body. Its reply settles the outbox entry by the table above (`repeated: true` means it had landed).
- **`extension_not_loaded` on a send-again after a fault:** the decision is answered, and the refusal comes from the answered case (`packages/store/src/decisions.ts:194-199`, `:250-251`). The float becomes the reply: `Not sent again. The server has no code for w1 now; the answer stays recorded and its work is not started.`

The same 400 ms rule applies.

### 5.8 The places

Each place is one page with one filter and one cursor. It keeps both on this device when you leave it, and across launches. Filters: Conversations, a project and a state; Timeline, Faults and Metrics, a project; Home and Projects, none. `␣pf` opens the filter float; the breadcrumb shows the filter and, while it isn't the default, `show all` to reset it (§4.2). Each place has its page title (`Conversations`, `Timeline`, `Faults`, `Projects`, `Metrics`), rows of 28 px under `group` heads (Metrics has pins instead, §5.10), and the peek (§5.4).

**Conversations** (`␣oc`, its sidebar row). **Answers:** every conversation, to continue or join one.
- Grouped by project; the group head is the project (sage) and `1 running · 1 failed · 7 in all`; with a state filter, the rows shown come first, `1 running shown · 7 in all`. Rows newest ID first.
- Row: the small mark (running triangle, failed `×`, stopped and idle none), label, then the slots: extension when known, model when known (`fg.alt`), `#id` (orange).
- Opening Conversations from the Project view sets its project; Home's `more failed runs` line sets `failed`.
- `/` searches labels. `x` hides a failed run on this device; `␣th` shows hidden ones.
- **Calls:** the shared complete `conversations` lists (`client.md` §5); `history` for labels of drawn rows only.

**Timeline** (`␣ot`, its sidebar row). **Answers:** what happened, in order, across projects.
- Rows like Activity's, plus the event's kind (`mono.small` `fg.muted`, `w1.event`) before the project; newest first; the since-line and bold new rows. Scrolling to the end pages back with `history` on each project's log (`order: "descending"`), merged by `at`.
- `⏎` opens the named conversation.
- **Calls and streams:** demand events for the filter's projects, or all projects without a filter. Older pages use `history` on the logs. Held events and the since-visit position survive refresh and release (`client.md` §5.4).

**Faults** (`␣of`; Home's `more faulted task` line; no sidebar row). **Answers:** which tasks died, and which one I can restart.
- Under the title, once: `A faulted task never runs again by itself. If it names a decision, open it and send the answer again. Hiding a fault is local to this device.`
- Rows: rose `×` and kind (`mono` orange) lead; the error (`ui` `fg.alt`) takes the rest and is cut with `…`; then fixed slots at the right, 12 px apart: project (sage, 96), `#id` (orange, 26), `after w1:6:design#1` when named (`mono.small` `fg.alt`, as wide as the widest drawn), `endedAt` (`mono.small` `fg.muted`, 84, right-aligned). When the error would get less than 200 px, the time drops, then the `after` slot; each drops whole for every row.
- Hidden faults are left out; `␣th` shows them with a `subtract` mark and `hidden on this device`.
- `⏎`: its decision when named, else its conversation. `x` hides; `x` on a shown hidden one unhides it.
- **Calls:** `faults` per project, following `next`.

**Projects** (`␣op`, its sidebar row): project (sage) · workdir (`mono` `fg.alt`, `…/leaf`) · extensions (`mono.small`) · `◆ 1` when it has open decisions · `1 missing` (rose) when the server lacks an extension. `⏎` opens the Project view; `␣pb` binds one.

**Metrics** (`␣om`, `:metrics`, its sidebar row): the board of pinned charts, and each chart as a view of it (§5.10).

**Empty:** one line where the first row would be (`ui`, `fg.alt`), saying which of three cases it is.
- **The server has none:** `No faulted tasks.` · `No conversations yet.` · `No events yet. Bare conversations write none.` · `No projects yet · ␣pb binds one`.
- **The filter keeps none:** it names the filter, `No faulted tasks in notes-cli.` · `No failed conversations in render-core.` · `No events in notes-cli yet.`, then a quiet pressable `show all projects` (`ui.small`, `fg.muted`; `show all` in Conversations with a state) that resets this place's filter and no other place's.
- **The filter keeps some, all hidden on this device:** the count for the filter, `2 faulted tasks hidden on this device` or `1 failed run hidden on this device`, then the `␣th` chip and `show hidden`; a click on either runs `␣th`.

A search that matches nothing reads `No matching rows.`

### 5.9 Project view

**Answers:** where this project's agents work, what they can use, and how much is going on. Breadcrumb `Projects › render-core`; no actions. A 600 px column.

- **Title block:** the project's name (`title.page`); facts line `working directory /home/vrod/src/render · a path on the server`.
- **Work** (group head): four rows that open a place filtered to this project, setting that place's filter: `Conversations` with `7 · 1 running · 1 failed` at the right, `Open decisions 1` (opens Home at Needs you; Home itself is never filtered), `Faults 1`, and `Metrics` (the board filtered to this project, §5.10). The counts use the same lists as Home and share their readiness (`client.md` §5).
- **Extensions** (group head): `name` (`mono`), kind (`workflow` / `tool`), options state (`all set`, or in rose `3 to set` and `1 doesn't fit`, from the `options` item's errors as §3.2 names them); a missing one reads `missing on the server · its tasks wait and its tools are not offered`. A project with none reads `No extensions.` `␣pa` adds extensions. `␣pr` removes them.
- **Options · w1**, **Options · websearch** (group heads): one row per schema property, in schema order:

| Schema | Row shows | `⏎` or `i` |
|---|---|---|
| `format: "model"` | the value (`mono`), `anthropic/claude-opus-4-5` or with a level `anthropic/claude-opus-4-5:high`, then its name and level (`Claude Opus 4.5 · thinking high`, `fg.alt`; `thinking off` with no level) | model picker (`models`), cursor on the value's model; choosing drafts the model at the value's level and opens the thinking picker there. A level drafts `model:level` (`off` drafts the model alone); `Esc` keeps the model |
| `format: "secret"` | `set · hidden` (value `true`) or `not set` | a masked editor, never prefilled; saving sends the new value once |
| `enum` | the value | choice picker |
| `type: "string"` | the value, or `default main` in `fg.muted` | inline editor |
| `type: "number"` / `"integer"` | the value | inline editor |
| `type: "boolean"` | `on` / `off` | toggles |
| anything else | the value as JSON | `K` shows the schema; not editable in v1 |

  A missing option (§3.2) reads `not set` with `required` in rose under it. Other errors from `options` show in rose under the field their `path` names (`expected format model`). Opened from the start page or after `options_invalid`, the view's cursor starts on the first field with an error.
- **Saving:** edits are drafts: each drafted field carries the sage `edit` mark at its row, on the cursor row and off it. An Options group with drafts carries `✎ 1 not saved :w save` right-aligned on its head (`ui.small` `fg.alt`, counting that group's drafts, no fill or box), which saves as `:w` does when pressed; the bottom bar keeps `✎ 2 not saved :w` for the whole project, the one sign when the options are out of view. `dd` or `␣mr` resets a field to its default as a draft. `:w` or `␣ms` sends one `setOptions {project, extension, patch}` per extension with changed keys (a reset is `null`). `bad_options`: each error under its field by `path` (`expected format model`), drafts kept, echo `The options of w1 do not fit.` Success: drafts clear; the values are the reply's `value`.
- **Keys:** `j k gg G C-d C-u` move by row. `/` searches row labels forward and `?` backward; `n` repeats in the same direction and `N` in the opposite direction. Search moves the cursor without opening a row or filtering the view. `⏎` opens a Work row. `⏎` or `i` edits an option, and `K` shows its schema. There is no character navigation, Visual, or keyboard yank on a row. An option's text editor uses the modal field keys (`reference/grammar.md` §10).
- `␣cn`, `␣pa`, `␣pr`, and `␣po` here take this project.
- **Calls:** `projects`, `options`, `setOptions`, `models`, `extensions`, `addExtensions`, `removeExtensions`; the complete `conversations` and `faults` lists and the `inbox` for the Work counts.

### 5.10 Metrics

**Answers:** how much this work costs and how long it takes, per project, over the last hour, day or week.

tau records telemetry per project. Model cost, tokens and request time come from pi-ai. Task phase durations and reports come from pi-durable. tau records the wait for an answered decision, and each workflow can declare its own metrics. In Metrics you pick any declared metric, cut it by its attributes, see it drawn the way its kind calls for or as a plot you choose, and pin the chart to a board. The client still knows no workflow (§1, principle 2): everything it draws comes from the server's metric definitions and rows, and no metric name appears in its code. A project's metrics are those of `pi-durable`, `pi-ai`, `tau` and the extensions bound to it (`client.md` §4).

Metrics is a place. It opens with `␣om`, `:metrics` or its sidebar row (§4.1), and from the Project view's Work row `Metrics`, which sets the board's filter to that project (§5.9). It shows the board, or one chart as a view of the board. The HTML prototype renders in `mockups/metrics-*.png` are historical. Palette changes leave the board and plot geometry, numeric columns, time bucket and strip cursors, and kept chart state unchanged.

**The board.**
- **Frame.** Breadcrumb `Metrics › all projects`, or `Metrics › render-core` with the quiet `show all` while filtered (§4.2). `␣pf` filters the board by project, as in every place. The header has no action segments, as no place has. Title `Metrics`. The list column, the cursor band and the peek follow §4.7 and §5.8.
- **Groups.** Pins are grouped by project under sage group heads with their count (`render-core 3 charts`), as Conversations groups its rows. Groups come in the order of their first pin, and pins in the order you pinned them. A pin's head never repeats its project, because the group head says it.
- **A pin** is a 28 px head over a 48 px strip, with 12 px between pins. The head holds the metric name (`mono.small`, orange), the cut (`by model · kind output`, `ui.small` `fg.alt`), the range (`last 24 hours`, `fg.muted`) and, at the right, the whole-range figure (`mono.small` `fg.alt`, `fg` on the cursor pin). The figure is a counter's total (`38.4 k tokens`, `$14.20`), a histogram's mean with its max (`mean 3 m · max 8 m`), or an upDownCounter's net change (`net +2`). The strip draws the chart with every group merged: counters summed, histograms merged bucket by bucket (`client.md` §5.2). It has no axes.
- **The cursor** pin gets the list's band and, while the stage has the keys, its 2 px coral bar.
- **The peek** shows the cursor pin, live (§5.4): its name, a facts line (`render-core · by model · kind output · last 24 hours`), its summary sentence, its groups as strips on one scale with the scale named (`one scale, 0 to 2 k per 15 min`), and its newest bucket (`16:30 to now · so far 1.04 k tokens`). It has no cursor and prints no keys. Under a 1000 px stage it is the `K` float, as in every place.
- **Keys.** `⏎` or `l` opens the pin's chart. `x` unpins, and the echo reads `Unpinned pi.ai.tokens by model, kind output`. `u` puts the last unpinned pin back in its place; a second `u` does nothing. `␣mn` starts a new chart in the cursor pin's project, else the board's filter, else the project last used on this device. The board prints no key, as no place does: `␣mn` is found through which-key (`␣m`, "this view"), the palette and the empty board's line.
- **Empty.** One line where the first pin would be: `No pinned charts yet · ␣mn makes one`, the Projects pattern (§5.8). No cursor shows, and the peek column is empty.

**The chart view.** A chart is a view of the Metrics place, as Faults is of Home. While it shows, Metrics is the sidebar's current row. It never becomes an open item, because it is no server object. `C-o` goes back to the board.
- **Frame.** Breadcrumb `Metrics › render-core › pi.ai.tokens` (the project sage, the metric orange mono). The column is the places' list column (§4.7).
- **Action segment,** at the header's right: `␣mp pin` for a chart no pin holds, `␣mp update pin` for a chart opened from a pin and changed since, and none for a chart that equals its pin.
- **Title block.** The title is the metric name (`title.page`). The facts line is the chart's cut, four parts with steel labels and `fg` values: `range last 7 days · split model · keep kind output · plot default: total per 2 h as bars`. With no split and nothing kept, it reads `split none · keep every value`. Each part is a hint target (`gs`) and pressable, and opens its picker. A part that differs from the chart's pin carries the sage `edit` mark, as a drafted option does (§5.9). `details ›` stands at its right. The facts line names no kind and no unit; the details panel holds them.
- **Summary,** 24 px under the title block (`ui`, `fg.alt`, its figures `fg`). It names the total, the range, every kept value and every attribute summed over: `1.24 M tokens in the last 7 days, summed over every provider, model and kind`. A histogram's pairs the count with the mean, the max and the min: `297 measurements in the last 24 hours where phase is implement, merged over every task and outcome · mean 3 m · max 8 m · min 1 m`. A split chart adds one muted line that names the scale: `one strip per model, on one scale from 0 to 5 k tokens per 2 h`. Its figures merge only the buckets whose value is known: the count counts every measurement, and the mean is the known total over the measurements of those same buckets. While a bucket in range is unknown, the readout's unknown line stays, wherever the time cursor is, so a figure that leaves a bucket out never stands as exact. A pin's figure follows the same rule.
- **The plot,** 18 px under the summary: 280 px tall, or one 48 px strip per value. How it draws is `reference/visual-language.md` §12.
- **The readout,** under the x labels: `Nov 13 12:00 to 14:00 · 76.5 k tokens`. In a split chart it names the selected strip's value and every value's: `Nov 13 14:00 to 16:00 · claude-sonnet-4-5 2.73 k tokens · every model 7.61 k tokens`. On the newest bucket: `16:30 to now · so far 2 measurements · mean 3 m · max 4 m`. On an empty bucket: `… · no measurements`. An unknown bucket in range adds a line with the small unknown mark: `09:15 to 09:30 · unknown: a measurement was not a finite number`.
- **Details panel** (`␣td`, `details ›`): **About** (metric, from, kind, unit, bucket, refresh), **Description** (the schema's text as plain lines), **Attributes**, and **It can't show** (what `K` says; the kind table below).
- **Keys.** `h` and `l` move the time cursor, which starts on the newest bucket. `j` and `k` move between strips and scroll the selected strip into view. The wheel scrolls the rest. The chart has no keyboard page scrolling, text navigation, text search, or Visual mode. `K` says what the chart can't show and why, in the server's terms. The pickers open with `␣pf`, `␣mm`, `␣mr`, `␣mg`, `␣mf` and `␣mt` (below), and `␣mp` pins.

**Strips, not colours.** A split chart draws one strip per attribute value, on one shared scale that the summary names. Each strip is 48 px: 6 px, a 34 px plot, 8 px. Its value's label sits in a 180 px column at the left (`ui`, `fg.alt`, plain text) and its whole-range figure in a 64 px column at the right (`mono.small` `fg.alt`). Rows that lack the attribute form their own `not set` strip. `j` and `k` move between strips. `h` and `l` move the time cursor, which is one column across every strip.
- Strips are sorted by their figure when the chart opens or its cut changes. A refresh never reorders them, so the strip under the cursor stays put. A value new since the sort joins the end.
- When the plot would be under 400 px wide, the label column narrows to 120 px and labels are cut with `…`. Figures never cut.
- Strips need no new colour and no "top 4 and others" rule that could hide a group (`reference/visual-language.md` §12). They take more height than stacked bars, and a tiny group's strip lies flat on the shared scale; its figure at the right still gives the number.

**A chart is one value, and a pin is that value.** A chart is a project, a metric, the values it keeps (exact equality per attribute, all at once), at most one attribute to split by, a range and a plot. The plot is `default`, which follows the kind's default plot so a pin improves when the rule does, or a chosen statistic (total, count, mean, min, max) with a chosen mark (bars, line, band). The board never holds two equal charts, so a chart is its own pin's identity and the board needs no IDs.
- A new chart reads the last 7 days, with no split, nothing kept and the `default` plot.
- A chart holds a question, never an answer. It stores no rows, no absolute times and no colours. A pin opened next week asks the same question about the last 7 days.
- `␣mp` on a chart no pin holds adds it to the board: the echo reads `Pinned to the board`, and the segment goes. A chart opened from a pin remembers that pin. `␣mp` then replaces the pin in place, the echo says `Pin updated`, and the segment goes. Pinning a chart equal to a pin changes nothing.
- A chart you leave unpinned is kept, as every place keeps its filter and cursor (§5.8). The Metric picker leads with it under a `Not pinned 1` group head (`pi.ai.tokens · by model · kind output · last 7 days`). Pinning it, or leaving another unpinned chart, replaces it.

**Each kind has a default plot, and the Plot picker offers only plots that are true.**

| Kind | Default plot | Also offered (`␣mt`) | It can't show |
|---|---|---|---|
| `counter` | total per bucket, bars | total as a line; number of measurements as bars | the value of one measurement, a rate finer than a bucket |
| `histogram` | mean per bucket as a line over a band from min to max | mean, min or max as a line; measurements as bars; total of the values as bars (total wait, for example) | percentiles, a median, the distribution's shape |
| `upDownCounter` | net change per bucket, signed bars about zero | net change as a line | the level (for example, tasks active now) |

- `default` is the app's word for a value the client chooses (`model default`, `project default`, `default main`). The Plot picker reads `default: total per 2 h as bars` first, then the plots its kind allows, and marks the one in use `current`, as the Model picker does.
- Bars appear only for a statistic that adds up (total, count). A bar of means or maxes would invite the reader to add them, so no kind offers one. A histogram's summary always pairs the mean with the max and the count, so a skewed mean can't hide the slow outlier.
- `K` on a chart, and the details panel's **It can't show**, say what the chart can't show and why, in the server's terms.
- The kind words (`counter`, `histogram`, `upDownCounter`) appear in the Metric picker and the details panel, never in the facts line, which uses plain plot words (§8).

**Units and scales.** The unit sets how numbers read and never sets the plot.
- A positive duration under 1 ms reads with three significant digits (`0.23 ms`), never `0 ms`. From 1 ms it reads `340 ms` under a second, then as ages read (§8): `4.2 s`, `12 s`, `4 m`.
- `USD` reads `$14.20`; from a million dollars it reads `$1.23 M`. `token` reads `1.24 M tokens`; `By` reads `1.2 MB`. With no unit, group the number below a million (`1,204`); from a million, use the same suffixes as tokens (`1.23 M`). Other units follow the same rule and keep their unit word in amounts.
- Fractions below one use up to three significant digits. A magnitude below 10⁻¹² uses scientific notation rather than a long run of zeros. Above the largest SI prefix (`Q`), use scientific notation in the base unit. Durations from a million days, and duration ticks from a million minutes, use scientific notation in days and minutes respectively.
- A scale's numbers drop trailing zeros (`5 k`, `50 k`, `10 m`). A scale tops out at the first of 1, 2, 2.5, 5 and 10 times a power of ten at or above the largest value, counted in minutes for `ms` over a minute.

**Ranges stop at 7 days.**

| Range | Words | Bucket | Buckets | Refresh while shown and focused |
|---|---|---|---|---|
| `1 h` | `last hour` | 1 min | 60 | every 10 s |
| `24 h` | `last 24 hours` | 15 min | 96 | every 1 min |
| `7 d` | `last 7 days` | 2 h | 84 | every 5 min |

The page writes a range in its words everywhere: the pin's head, the facts line, the summary and the Range picker. Bucket edges sit on local time, so a 2-hour bucket starts at an even local hour. The newest bucket is still filling: it draws as an outline, and the readout says `so far`. 30 and 90 days wait until the reply's size is measured (`open-questions.md` §3.1).

**Editing: one picker per part of the cut.** Every edit goes through the picker float, with group heads (§6). One choice per visit, then the picker closes.

| Picker | Key | Rows |
|---|---|---|
| Metric | `␣mn` (new chart), `␣mm` (change metric) | the chart left unpinned, if any, under `Not pinned`; then the project's metrics under a head per source: name (orange mono), description cut with `…`, `kind · unit` at the right |
| Project | `␣pf` | on the board, `all projects` and each project, the board's filter; on a chart, each project, the chart's project |
| Range | `␣mr` | `last hour`, `last 24 hours`, `last 7 days`; `current` on the one in use |
| Split | `␣mg` | `no split`, then each attribute with its number of values |
| Keep only | `␣mf` | a head per attribute the chart doesn't split by, then `any <attribute>` and each value, with its whole-range figure; `current` on the values in use; the meta says which attribute is the split, which isn't listed |
| Plot | `␣mt` | `default: <what it is>`, then the plots its kind allows; `current` on the one in use |

`␣pf` keeps the meaning it has in every place, so the chart's other parts get keys of their own under the view's local leader (`␣m`, "this view"). As `␣mr` resets an option field in the Project view and `␣mn` writes a note in a decision, the local leader means what the view under it means, and which-key shows the chart's (`reference/grammar.md` §5).

**States.**

| State | Board row | Chart view |
|---|---|---|
| no pins | `No pinned charts yet · ␣mn makes one`, no cursor | |
| nothing received yet | `Nothing received from the server yet` | same |
| no reply, nothing held | `No reply from the server. Asking again.` | same |
| refresh failed, data held | the chart, with `as of 16:40` before the figure | the chart, with the summary ending `as of 16:40` |
| no rows in the range | `No measurements in the last 7 days` | `No measurements of pi.ai.tokens in render-core in the last 7 days.` |
| empty bucket | | readout `no measurements` |
| unknown bucket | | the outline `?` under it, and the readout's unknown line |
| `telemetry_unavailable` | `render-core opened without telemetry` | `The server opened render-core without telemetry, so it keeps no metrics for it. Its log names the cause in a line that starts with tau: telemetry render-core.` |
| `unknown_project` | `render-core is gone from the server` | same |
| server without telemetry | `This server has no telemetry. It may be older than this client.` | same |
| metric in no schema now | the chart, with `not in the server's schemas now` before the figure | the chart, with the summary ending `not in the server's schemas now`, and `K` says why |

**Kept on this device** (`client.md` §8): the pins and the chart left unpinned, per server, in `metrics.json`; the board's filter and cursor with the other places'. Metric names and projects belong to one server, so a pin means nothing on another, and `:forget-server` deletes the pins with the rest. If the pins' file exists but can't be read, Metrics leaves it untouched and says `Pinned charts on this device couldn't be read.`

**Accessibility.** A pin reads as its head and its figure: `pi.ai.tokens by model, kind output, last 24 hours, 38.4 k tokens`. A plot's description is its summary sentence, a strip reads as its label and figure, and a time cursor move announces the readout.

**Calls:** `telemetry`, with the catalogue; `metrics {project, name, startMin}` once per metric and range shown, on the range's cadence (`client.md` §4, §5.2).

**Keys:** board: `j k`, `⏎`/`l`, `x`, `u`, `K`, `␣mn`, `␣pf`. Chart: `h l`, `j k`, `K`, `␣mp`, `␣mm`, `␣mr`, `␣mg`, `␣mf`, `␣mt`, `␣pf`, `␣td`, `gs`, `C-o`.

### 5.11 Tau Assistant

One permanent, text-only chat per server, shared by all paired devices. It works with no projects. No project binding, workflow, setup form, microphone, or attachments. **New** still starts a project conversation.

**Open and return.** Select **Tau Assistant** above **New** or press `␣oa` in Normal mode (`open.assistant`). The chat fills the window above the bottom bar, without the sidebar, peek, or details panel. Keyboard access to the sidebar doesn't change its saved visibility. The bottom bar still shows the mode, counts, and abnormal server status. Click **Back** or press `C-o` (Ctrl-O) in Normal mode to return to the prior workspace without stopping work. The chat is not an open item or a project search result. Opening it changes neither the project selection nor the last-used project. On return, keep the draft and show the latest reply if following, or the paused reading position.

**Header.** **Back** and **Tau Assistant** on the left. On the right, **History**, **Shared chat** with the actual server name, an accessible **Info** control, and the appearance switch. The welcome notice and Info explain that all paired devices share the chat. Info also explains that the model setting is shared, that Tau can edit files and run commands with the server account's permissions, and that what it reads can reach the model provider and persist in the transcript. Opening the chat grants no new permissions.

**Welcome and composer.** On an empty chat, a stippled sphere sits above **What's on your mind?** and the focused text field. Loading, history gaps, and an active run are not an empty chat. The two examples, **What needs me across projects?** and **Why do walks help me think?**, fill the field without sending. The welcome starts in Insert and uses the existing modal editor, including input-method composition. `⌘⏎` or the send button submits nonblank text when sending is available. Bare `⏎` never sends. Leaving the editor or the chat keeps unsent text as a device-local draft. Incoming replies and model changes don't steal focus or replace the draft.

**Shared model.** Show the server's assignment in the composer, including one that is no longer available. If the model is unset or unavailable, offer **Choose a shared model** and keep the transcript and draft available. The regular server catalogue supports refresh. Change the assignment only on an explicit choice. Reflect changes from other devices and don't show a new assignment before live readback.

**Work and recovery.** Distinguish loading, a server that needs an update, and a failed lookup. Show live run and queue states separately from outbox states such as **waiting for the server**, unknown, and refused. While working, distinguish adding to the current run from sending after the reply. Stop acts on the drawn run. Continue is separate and requires a ready model. Restore refused text from the composer or Outbox without sending or overwriting a newer draft. The [connection rules](client.md#41-server-chat) govern which actions are available.

**Replies and activity.** User messages sit to the right. Replies use the small stippled speaker mark and larger prose. Tool activity appears as a compact, expandable line. Match calls to live slots and results by ID. Show **Edited** only when the matching tool reports success. Keep a failure or a finished call with **no result** visible even if the reply says the work succeeded. Expanded details show the actual input and any output, including before and after text for an edit when supplied. A reply without tool activity has no activity line. See the [visual rules](reference/visual-language.md#13-tau-assistant).

**Earlier messages and History.** Moving to the top of the transcript loads older entries as in a project conversation. If loading fails, **Retry history** is available. Keep the host's context change records visible. Earlier turns remain readable after compaction or context handoff, but reading them doesn't restore the model's previous working context.

**History** (`Q` in the Assistant's Normal reader) temporarily replaces the transcript with user messages grouped by day. It indexes only loaded messages and, while any entry is deferred, points to **Load (Enter)** in the transcript. Choose a message to jump to its exchange, or press `Esc` (Escape) to restore the prior passage. Back in the reader, `G` returns to the latest and resumes follow. The next message always goes to the same live chat.

---

## 6. Floats

**One shell for every bottom float.**
- **Frame:** spans the stage, inset 12 px at the sides and 10 px at the foot; `surface.raised`, a 1 px `border.hairline`, a 1 px `state.attn` top rule, 4 px corners, and the [shared upward shadow](reference/visual-language.md#5-surfaces-elevation-radius); up to 40 % of the window tall; 12 px padding above, 10 below. It rises from the stage's foot when it opens, goes back down when it closes, and its top edge glides to every new height (`reference/visual-language.md` §7). The page is clipped at the float's top edge, so the insets beside and under it show `surface.read`, never a line of the page.
- **Head,** one line, 24 px in: an optional **tag** (the solid coral verb tag, or the neutral outline `◇ NOT RECORDED`), the **title** (`float.title`; it may carry an `#id` in orange mono, a project in sage, or a key glyph), a **subtitle** (`ui.small` `fg.muted`), and **meta** right-aligned (`ui.small` `fg.muted`).
- **Body,** one of: **rows** (30 px, 24 px in, the selection a `surface.cursor.side` fill with the 2 px coral bar), optionally under group heads; a **key-value grid** (96 px steel labels, `fg` values, muted hints at the right); a **key grid** (which-key: 200 px columns of 26 px entries); or the readback's two columns (§5.7). Results freeze once you move. The head and the foot stay put and the body scrolls between them: when the float opens, when the selection moves either way, when typing changes the rows and when the window resizes, it moves just far enough to show the whole selected row (or the bind float's field with the caret).
- **Group heads** split the Metrics pickers' rows: a `group` head (steel) with the count of its rows the query keeps, 12 px below the rows above it, with no rule. It isn't selectable, and the cursor skips it. Typing filters every group, and a group with no match goes with its head.
- **Foot,** above a hairline, 24 px in: an optional **input** at the left (`float.input`, Iosevka 14/20, a coral block caret; while it is empty, `type to filter` after the caret in `fg.muted`, `type to search` in Find; then a muted count of every row, `3 projects`, which reads `1 of 3 projects` once a query is typed), and **hints** at the right (key chips on `surface.cursor.side`, each followed by a muted word, 16 px apart). The input's accessible name says what it filters: `Filter projects`, `Filter commands`; Find's is `Search projects, conversations, decisions and events`.
- **No match:** when the query keeps no row, the body is one line where the rows were, `ui` in `fg.alt` on a 30 px row, 24 px in, with the query as typed: `No project matches "zzzz"`, `No command matches "zzzz"`; Find's reads `Nothing matches "zzzz"`. `⏎ choose` stays in its place, muted and inert (§4.6). Clearing the query brings the rows and the cursor back.
- **While a float holds the keys:** only its own keys act, with `Esc` (and `q` where it has no input) to close it; nothing of `global` does, so no leader, `:`, `⌘K` or `K` reaches the page under it (`reference/grammar.md` §3). Chips, hints and segments outside it draw `fg.muted` and are inert, the coral Answer turns to its outline, the stage's and the sidebar's cursors turn neutral, and the mode badge names the float's own mode, never `NORMAL` (§4.6).

`q` or `Esc` closes any float that is in Normal mode.

| Float | Opens with | Head | Body | Calls |
|---|---|---|---|---|
| which-key | 300 ms after a prefix's last key; once up, it stays until the sequence ends | `␣ leader` alone; for `␣a`: `answer` · `every command reads back what it sends before y` | key grid: group entries first in `fg` 600, a hairline, single commands in `fg.alt` 400 (`reference/grammar.md` §5); hints `Esc closes`; display only | none |
| Palette | `␣;`, `⌘K` | `Commands` | rows: desc, `:ex`, keys; unavailable ones listed with the reason; input | none |
| `:` line | `:` | `Command line` | completions as rows; input with `:`; history on Up/Down | the command's |
| Find | `␣.`, the sidebar's `Find` | `Find` · `projects, conversations, decisions, events` | rows: the kind's icon (`folder`, `chat`, outline diamond, `time`; 14 px, `fg.muted`), the label (`ui`, cut with `…`), then the project in sage in a 160 px slot at the right, so the projects line up; a project's row is its `folder` and its name in sage. Prefixes `p: c: d: e:` in the input; input `36 results` | held data |
| Project | `M-p` or `:project` on the start page; `␣pa`, `␣pr`, `␣po` when the project rule leaves no project selected | `Project` · `for the new conversation` (or `to add extensions`, `to remove extensions`, `to set options`) | rows: `folder`, name (sage), its extensions (`w1 · websearch`, or `bare agent only`), workdir (`mono.small` `fg.muted`), `last used` at the right; cursor on the current one; input `3 projects`; hints `⏎ choose · Esc back` | `projects` |
| Workflow | `M-w` or `:workflow` on the start page | `Workflow` · `for the new conversation in render-core` | one flat list: the project's workflows, each `w1 · workflow`, with no icon, and in rose `needs options: designer, implementer, reviewer` or `options don't fit: reviewer` when its options have errors; then one row per model, `bare agent · Claude Sonnet 4.5`. Typing filters both, so `son ⏎` picks a bare agent on Sonnet, at the level the bare agent had (else `off`), and opens the thinking picker; `Esc` there keeps it. An extension the server lacks is never listed | `extensions`, `options`, `models` |
| Model, thinking | `␣cm`, `␣ct`, a model field; the thinking picker also follows a model chosen in a model field or a bare-agent row of Workflow | `Model` · `for #5` (`for w1 · designer` in a field); `Thinking` · `for #5`, `for w1 · designer` or `for the new conversation in notes-cli`; meta `w1 may set the model again when it next sends work here` when the selection names a workflow | rows: `models` with the current one marked `current`; the seven thinking levels, cursor on the current one | `models`; `setModel` from `␣cm`, `␣ct` |
| Filter | `␣pf` in a place | `Filter` · the place | rows: `all projects` and each one; in Conversations, a second group of states (`failed`, `running`, `idle`) | none |
| Metric | `␣mn` (a new chart), `␣mm` (change the chart's metric) | `Metric` · `for a new chart in render-core`, or the chart | the chart left unpinned, if any, under `Not pinned 1`; then the project's metrics under a head per source, the workflow extensions first, then `tau`, `pi-ai` and `pi-durable`: the name (orange mono), the description cut with `…`, and `kind · unit` at the right (`counter · tokens`) | held `telemetry` |
| Project, on a chart | `␣pf` in a chart | `Project` · the chart | each project; `current` on the chart's | none |
| Range | `␣mr` | `Range` · the chart | `last hour`, `last 24 hours`, `last 7 days`; `current` on the one in use | none |
| Split | `␣mg` | `Split` · the chart | `no split`, then each attribute with its number of values | none |
| Keep only | `␣mf` | `Keep only` · `pi.ai.tokens in render-core · last 7 days`; meta `model is the split, so it is not listed` | a head per attribute the chart doesn't split by, with its count; under it `any <attribute>` and each value, each with its whole-range figure at the right (`176 k tokens`); `current` on the values in use; input `9 values` | none |
| Plot | `␣mt` | `Plot` · the chart | `default: <what it is>` (`default: total per 2 h as bars`), then the plots the metric's kind allows (§5.10); `current` on the one in use | none |
| Bind | `␣pb`, `:bind`, `⌘⏎` on a start page with no projects | `Bind a project` | key-value grid: `name` (`^[a-z0-9][a-z0-9-]{0,62}$`) and `working directory` (an absolute path on the server, with the note `a path on the server`), both text fields; `extensions` (a checklist from `extensions`, with kind words; none is valid). `Tab` goes to the next of name, working directory and extensions, `S-Tab` to the previous, wrapping; `Tab` never ticks. In the checklist `j k`, `C-j C-k` and Down Up move, `␣` ticks or unticks the row under the cursor. The hints follow the focused part: in a field, `INSERT`, `Tab next · Esc Esc cancel` (the fields have no Normal mode: the first `Esc` goes to the checklist); in the checklist, `COMMAND`, `␣ toggle · ⏎ bind · Esc cancel`. `⏎` with a name or a working directory that does not fit puts the caret in that field and the reason under it, a rose `×` and the words, as on Connect (§5.1) | `extensions`, then `bind` |
| Add extensions | `␣pa` | `Add extensions` · `to render-core` | a checklist of the server's extensions not in the project, in `COMMAND`, with Bind's checklist keys (`Tab` does nothing here); hints `␣ toggle · ⏎ add · Esc cancel` | `addExtensions` |
| Remove extensions | `␣pr`, `:remove-extensions` | `Remove extensions` · `from render-core` | a checklist of the project's extensions, including missing ones, with none ticked. Uses the same keys and mode as Add. Enter with no selection does nothing. Hints `␣ toggle · ⏎ remove · Esc cancel`. A project with no extensions echoes `render-core has no extensions to remove.` instead of opening a checklist. | `removeExtensions` |
| Settings | `␣hs`, `:settings`, `⌘,` | `Settings`; meta `settings.toml` | three preferences: theme, reading width, and motion. Typing filters the rows. `C-j C-k` move; `C-h C-l` or `⏎` change the selected value; `Esc C-c` close. | none |
| Confirm | before `bind`, `addExtensions`, `removeExtensions`, and pairing over plain HTTP to another machine | `Confirm` | pairing: `Pair over plain HTTP? Anyone on the network path can read this device's token.`, hints `y pairs · n cancels`. Binding with extensions: `Bind scratch with w1? A project can't be unbound.` With none: `Bind scratch with no extensions? Its conversations get the coding tools only. A project can't be unbound.` Hints `y binds · n cancels`. Adding: `Add w2 to render-core?`, hints `y adds · n cancels`. Removing: `Remove websearch, w1 from render-core? Its conversations stop using their tools, and their unfinished tasks wait until you add them back.` Hints `y removes · n cancels`. | none |
| Readback | `␣ad`, `␣ar` | §5.7 | §5.7 | `answer` |
| Outbox | `␣ru`, the `?` tag (badge `OUTBOX`) | `Outbox` · `every write, kept until done`; meta `1 without a reply` | rows: mark, then `call · project #id · subject`, state, time. The project is sage and `#id` orange. The subject is the text, or for an answer its decision's title and `#n` (`answer · render-core · Review the design #2`), or the stored decision ID (`w1:3:design#2`, orange mono, never cut) when the title is not held. A part that is absent is left out with its separator. An answer entry reads `open the decision to send it again` and a create entry `try again from the start page`, and neither has `␣rt`. `⏎` opens what the row names and closes the float: an answer its decision, an input its conversation, a create the start page; it never sends, and sending an answer again happens only in the decision's readback. Empty: `No writes in the outbox.`, 24 px in like a row. Hints `⏎ open` (lit while the row names an object) · `␣rt retry · x forget · Esc closes` | the entry's call |
| Server | `␣os`, the sidebar's server line or `Server` row (badge `SERVER`) | `Server` · the URL | key-value grid: this device's name; `protocol 1`; connected since; each stream and its state; then `Devices are listed and revoked on the server: tau device list, tau device revoke <name>.` and `:forget-server`, typed after closing the float | none |
| Peek | `K` on a list row under a 1000 px stage, or on a visible actual open item in the sidebar | the row's title | §5.4 | as §5.4 |

**Tau Assistant in Outbox.** Label its rows with **Tau Assistant**, not a project name or ID. Outbox opens the dedicated chat route (§5.11), including when restoring refused text before a lookup.

Bindings come from the bundled keymap. Settings cannot override them. Saving preferences preserves unrelated entries in `~/.config/tau/settings.toml`.

**Badges.** Every float that takes the keys names its own mode, never `NORMAL`: the pickers (Palette, Find, Project, Workflow, Model, thinking, Filter, and the Metrics pickers), Settings, and the Bind, Add, and Remove checklists are `COMMAND` (the pickers have an input that filters as you type); the bind float's text fields are `INSERT`, with no Normal mode (`Esc` moves to the checklist); the answer readback and send-again are `READBACK`, solid coral; Confirm and the not-recorded reply are `READBACK` in the plain badge with a coral edge; the outbox is `OUTBOX`, the Server float `SERVER`, the peek float `PEEK`. which-key takes no keys: it keeps `NORMAL` with the pending key in the bottom bar.

---

## 7. Flows, as keystrokes

| Flow | Keys |
|---|---|
| First run | launch · `Tab` (URL prefilled) · type the code · `⏎` (over plain HTTP to another machine: then `y` in the Confirm float) |
| Bind a W1 project and set its options | `␣pb` · name `Tab` path `Tab` · `C-j` to w1 · `␣` (ticks it) · `⏎` · `y` → Project view: `j` to designer, `⏎`, `opus`, `⏎`, `⏎` (or a level `⏎`); the same for implementer and reviewer; `:w⏎` |
| Bind a bare-agent project | `␣pb` · name `Tab` path `Tab` · `⏎` (no extension ticked) · `y` |
| Start work where you last started | launch, or `␣cn` · type · `⌘⏎` |
| Start in another project | `␣cn` · `M-p` · `notes` · `⏎` · type · `⌘⏎` |
| Start a bare agent on another model | `␣cn` · `M-w` · `son` · `⏎` · `⏎` (the level it had) or `high` `⏎` · type · `⌘⏎` |
| Start in a W1 project whose options aren't set | `␣cn` (the line names the missing options) · type · `⌘⏎` → Project view at designer · set the three · `:w⏎` · `␣cn` (the text is kept) · `⌘⏎` |
| Come back and answer a W1 design with notes | Home (cursor on the oldest decision) `⏎` · read with `C-d` · `␣mn` type `Esc Esc` · `V j` selects two blocks · `␣mn` type `Esc Esc` · `␣mw` type `Esc Esc` · `␣ad` `2`, read the float, `y` |
| Read a verified later review on desktop | At a changed passage, `←` / `→` step through wording in Normal; `⏎` on an unchanged fold opens it; `Esc` returns the preview to current before taking notes or answering ([§5.6](#published-review-comparison)) |
| Resolve a forecast | `]q` to it · `⏎` · `␣ad` `2`, read, `y` |
| Join a running W1 agent and steer it | Home `]g` to Running · `j` · `⏎` · `i` · type · `⌘⏎` |
| Find a workflow's agent from what happened | Home `]g` to Activity · `j` to `The implementer is building the approved design. #5` · `⏎` |
| Continue a failed run on another model | Home `]g` to Failed · `⏎` · `␣cm` `opus` `⏎` · `␣cc` |
| Put a failed run aside | Home `]g` to Failed · `x` |
| Restart work after a faulted `then` task | Home Failed, the fault row · `⏎` · `␣ar` · read · `y` |
| An answer whose reply was lost | wait: the client settles it from the server; if it stays unknown, in the decision `␣ar` · read · `y` |
| Retry another call with no reply | `␣ru` · `j` to it · `␣rt` |
| Stop a run | in the conversation `␣cx` |
| Switch between open items | `]b` / `[b`; or `C-h` · `j k` to it · `⏎` |
| Close an open item | `C-h` · `j` to its visible row · `x`; or `:q⏎` in it |
| Peek at a conversation without opening it | `C-h` · `]g` to its project heading · `za` if folded · `j` into the group · unfold the conversation's branch if needed · move to the open conversation · `K` · `Esc` back to the sidebar |
| Read a conversation's settings | `␣td` |
| Read without the sidebar | `␣tb` |
| Chart a metric and pin it | `␣om` · `␣mn` · `tokens` `⏎` · `␣mg` `model` `⏎` · `␣mf` `output` `⏎` · `␣mp` · `C-o` (the board, the cursor on the new pin) |
| Read a pinned chart | `␣om` · `j` to it · `⏎` · `h` `l` along the time, `j` `k` between strips · `K` for what it can't show |
| See one project's metrics | in its Project view, `j` to `Metrics` · `⏎` |
| Unpin a chart, and take it back | `␣om` · `j` to it · `x` · `u` |
| Go home | `␣oh` |

---

## 8. Copy rules

- **Plain words.** Say what happened and what the user can do: `Not recorded. phone answered approve at 16:42.` Internal names (`storage_failed`, `runFailure`) appear only in `K` details and outbox entries.
- **No bare dash in a field.** An empty value is words: `none`, `not set`, `default main`, `no text`, `no result`.
- **Plurals by count:** `1 note`, `3 notes`, `1 more faulted task`, `2 more failed runs`.
- **One state, one number; one fact, one place.** A facts line never repeats what the breadcrumb says.
- **Two failure words:** a conversation's run `run failed`; a task `task faulted`. The group and the tag that hold both are **Failed** and `×`.
- **Page titles** are a place's name, `Home`, `Needs you` or `Nothing needs you`, or the object's own label or title as one plain line (while a new conversation's first input is sending, its first line). A title is never a sentence the client wrote about the object.
- **Server and extension text is shown as sent,** never rewritten, except that rows and titles drop the backticks of inline code (§5.3). When the client's copy quotes a server sentence, it adds no full stop after it. Agent text is content.
- **Ages and times:** ages (`2 h 45 m`) count on the local clock; clock times (`13:55`) are local time; a time that hasn't happened isn't printed. Ages and running counts are written one way: one decimal under 10 s (`4.2 s`), whole seconds under a minute (`12 s`), `17 m` under an hour, `1 h 5 m` under a day, days and hours under a week (`4 d 15 h`; a day exactly is `1 d 0 h`), days alone after (`12 d`). A clock time from another day carries its date (`Nov 14 13:55`), the form the Timeline uses, also where an age stands beside it (`requested Nov 14 13:55 · 4 d 15 h ago`).
- **Disabled actions** read `<verb> · off` with a dashed edge, and say why on `K`.
- **An action names the act,** never the choice: `◆ ␣ad Answer`, `␣ar send again`, `␣rt retry`, `␣cc continue`. The readback names the choice.
- **Keys in copy** are chips, or muted hints inside a container, and only where `reference/grammar.md` §9 allows; the echo prints none. Server text never names a client key.
- **Every quoted sentence in this file is the copy.** Copy not yet written is listed in `open-questions.md`.

---

## 9. Extension-specific UI: none in v1

**What it costs.**
- **W1:** its stage shows only as event text. That a designer, an implementer and a reviewer serve one piece of work shows only through the events that name them. The designer's replies to your notes (`data.replies` on `w1.design`) are not drawn next to your notes; `K` on the record shows them as JSON.
- **W2:** a forecast's probability and dates are raw basis text (`Resolve by 1794664800000 (epoch milliseconds)`); calibration exists only as a tool's output; there is no list of open forecasts.
- **Any workflow:** options are a generic form, errors are JSON paths, choices are bare strings. Its metrics show only in the generic Metrics place, where their descriptions, attribute values and strip labels are extension text, drawn as plain lines (§5.10).

**Where a hook would go** (not designed): a renderer per entry kind, used by the transcript's record, the decision's basis and the peek; one panel per project on Home, between Running and Activity, and in the Project view; commands an extension adds under `␣m` and to the palette. The sidebar may become one more slot (an extension's own section under `Open`); that is a note, not a design. Whether a hook is client-side code or a declarative hint from the extension module is a core question, through the admission rule. The owner has his own plans for malleable UI; this section only keeps the slots named.
