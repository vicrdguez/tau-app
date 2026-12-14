# Visual language

All five palettes use the same desktop layout, typography, and interactions. `theme` changes colours, not geometry or view state. The layout follows Ink. See [Ink and Paper](ink-paper.md) for their palette and the reference behind the layout.

Values live in [tokens.json](../tokens.json), including gaps and Markdown metrics under `tau.layout`. See the [screen specification](../spec.md) for the frame, appearance switch, and Settings.

Ember keeps its warm graphite, ivory text, and coral accents. Colour names in this guide describe Ember; the other palettes use the corresponding tokens. Spacing and type distinguish regions in every palette.

**Refused:** cards, boxes around rows or groups, everything-in-a-rounded-box, radii above 6 px, round buttons and big buttons, sheets, vibrancy, translucency, blur, gradient blobs, emoji in chrome, spinners, colour on body text, a different hue per project. The [Tau Assistant exceptions](#13-tau-assistant) apply only to that chat.

## 1. Layout

**Spacing** on a 4 px base: `space.1` 2 · `space.2` 4 · `space.3` 8 · `space.4` 12 · `space.5` 16 · `space.6` 24 · `space.7` 32.

**The frame** is in `../spec.md` §4: the resizable sidebar at its 248 px default, the stage with its 44 px header, the peek 440, the details panel 240, the bottom floats, the bottom bar 26. The header switch stays in its slot when the sidebar is hidden ([spec §4.2](../spec.md#42-the-stage-header)).

**Sidebar tree.** From the sidebar's left edge, the project band starts at x 14 px. Conversation and decision bands start 16 px farther in at x 30 px, with text at x 56 px. Descendant bands start another 25 px in at x 55 px, with text at x 69 px. Only expanded conversation branches draw a guide, at x 43 px under the conversation chevron. It meets each child at the center of its first line and ends at the last child. A chevron points right when folded and down when expanded.

**Rows:** dense rows are 28 px, with no rules between them. Sidebar conversation rows grow to fit the full label. Their bands and hit areas span the full height, and chevrons and state marks align with the first line. Needs you entries are a 26 px head and a 22 px byline, 6 px apart. Group heads use `group` (13/18 600 steel), 26 px above. Float rows are 30 px. Ordinary rows, bands and the sidebar are square. The sidebar bands have 4 px corners.

**Hairlines:** one under the stage header, one at the left of the peek and of the details panel, one at the right of the sidebar, docked or overlaid, the dividers inside a float (above its foot, between the readback's columns, between which-key's groups and commands), and the containers' edges. All are 1 px `border.hairline`. The sidebar's right edge shows a 1 px `border.strong` line on hover or drag, with a horizontal resize cursor. The tree guides are also 1 px `border.hairline`. Other lines belong to content (heading rules, table rules, code block borders, quote bars), the 2 px content bar, or the note leader.

**Selection:** a band (`surface.cursor.read` in the stage, `surface.current` in the sidebar, `surface.cursor.side` in floats) with a 2 px coral bar on its left edge, inside the column, full band height, while that region has the keys. Without the keys it keeps the band and loses the bar (§10). On a Needs you row the stage's cursor head is solid `state.attn` instead, text knocked out in `surface.read`.

### 1.1 The one container style

`surface.raised`, a 1 px `border.hairline` edge, 4 px corners, padding 12 to 16 px. It holds only:

- **your message** (a `pi.user` entry), on `tint.human` instead of `surface.raised`;
- **the composer**, and a note being typed;
- **opened tool input and output**, on `surface.sunken` (recessed);
- **floats**, which add a 1 px `state.attn` top rule and the upward shadow (§5).

**Where boxes sit.** In project conversations, message and tool containers, the composer, and reader bands span the text column and its 16 px margins. Native Markdown fences stay inside the text column and have their own padding (§3).

A **text field** (Connect's fields, the bind float's name and working directory) is the same style made small: `surface.sunken`, a 1 px `border.hairline` edge, `radius.pill`, 26 px tall, 10 px in (`tau.layout.text_field`). Its edge turns coral while it has the caret in Insert.

Everything else (agent text, records, tool rows, groups, the peek, the details panel, notes that are not being typed) has no box. In Insert, the focused container's edge turns coral, and its muted keys sit inside at the bottom right in `hint`.

## 2. Type

Both families are bundled under SIL OFL 1.1, version 34.9.1. **Iosevka Aile** is proportional for chrome and prose. **Iosevka** is monospaced for code, IDs, keys, and fixed numeric columns. No third family. Ligatures and contextual alternates are off in mono runs. Size and line height are in logical pixels. Fractional line heights are rounded in the table.

| Token | Family | Size / line | Weight | Use |
|---|---|---|---|---|
| `title.page` | Aile | 24/30 | 300 | page titles: Home, the places, and the conversation, decision and project titles; `state.attn`; no rule |
| `prose.h1` | Aile | 20/28 | 700 | content `h1`; rose (`content.h1`); always with a 1 px `border.strong` rule under it |
| `prose.h2` | Aile | 17/24 | 600 | orange |
| `prose.h3` / `h4` | Aile | 15/22 · 14/20 | 600 | `fg` |
| `prose.h5` / `h6` | Aile | 13/19 | 600 | `fg.alt`; uppercase +0.04 em / italic |
| `move` | Aile | 14/20 | 600 | Needs you heads |
| `group` | Aile | 13/18 | 600 | group heads, steel; their count `fg.alt` |
| `prose` | Aile | 14/21 | 400 | body |
| `prose.small` | Aile | 13/19 | 400 | content on the 2 px content bar: peek bodies, queue items, unsent rows |
| `peek.h1` / `h2` / `h3` | Aile | 14/20 · 13/19 · 13/19 | 700 · 600 · 600 | headings inside the peek: rose with rule · orange · `fg` |
| `peek.body` · `prose.table` | Aile | 13/19 | 400 | peek body · Markdown table cells (header 600) |
| `ui` · `row.label` | Aile | 13/18 | 400 | rows, sidebar labels, the breadcrumb, float rows |
| `ui.strong` · `row.new` | Aile | 13/18 | 600 | an event row new since you left; author names; original conversations with open descendants |
| `ui.small` | Aile | 12/16 | 400 | bylines, facts lines, the bottom bar and its echo, captions, field labels (steel) |
| `float.title` | Aile | 14/20 | 600 | a float's head title |
| `sidebar.brand` · `sidebar.server` | Aile | 14/18 · 11.5/16 | 600 · 400 | `tau` beside the mark · the server line |
| `sidebar.caption` | Aile | 15/20.77 | 400 | sidebar actions and places, in a 28 px row |
| `sidebar.section` | Aile | 13/16.55 | 400 | `Open`, `fg.muted` |
| `sidebar.group` | Aile | 14/18.67 | 400 | project name in sage, in a 22 px heading |
| `mono` | Iosevka | 13/20 | 400 | code blocks, tool rows |
| `float.input` | Iosevka | 14/20 | 400 | a float's input, the `:` line included |
| `mono.small` | Iosevka | 12/16 | 400 | times, IDs in rows, every fixed numeric column |
| `mono.output` | Iosevka | 12/18 | 400 | opened tool output, `fg.alt` |
| `prose.code` | Iosevka | 13/21 | 400 | inline code: gold on a `surface.code` pill |
| `key` | Iosevka | 11.5/16 | 500 | key chips: orange on `surface.bar` (`surface.cursor.side` inside a float), `radius.pill` |
| `hint` | Iosevka | 11.5/16 | 400 | keys inside a container and on the start line, no fill: `fg.alt` while lit, `fg.muted` while inert (`spec.md` §4.6) |
| `badge` | Iosevka | 11/14 | 600 | the mode badge and the readback verb tag; uppercase, +0.08 em |

Chrome is told from content by lane, surface, size and case, not by face: content can't produce the badge style, a chip, a fill, a container or a page title.

**A page title is not a heading.** `title.page` uses Aile Light at 24/30 in `state.attn`. It opens the title block without a rule, with the facts line below. A content `h1` is rose, 20/28, has a rule, and sits at least 24 px below the title block. Content renders only in `prose.*`, so a heading in agent or extension text can never take the page title's style.

## 3. Reading layout

- **Measure:** prose in reading columns wraps at **840 px**. The conversation's column is the measure plus 56 px, 896 px by default: its boxes reach 16 px past the text on each side, and a 24 px gutter left of them holds the speaker marks (§6). Every line of its text starts on one x. Forms keep their 600/640 px columns. Wider panes centre the column.
- **Wrapping:** follow Unicode line-break rules (UAX #14). Never insert hyphens or other characters. Copied text equals the source bytes. IDs, paths, key names and inline code up to 40 characters never break: inline code is a drawn pill; IDs and paths in prose are transparent pills, only when they contain a break opportunity (`-`, `/`, `.`). A longer token wraps anywhere.
- **Line breaks:** in every rendered Markdown (basis, inputs, agent text, records, peek), a single newline is a line break, as in a chat or a GitHub comment. Paragraphs are separated by a blank line.
- **Blocks that don't wrap** (tables) start at the text column's left edge and grow right to the pane's content edge, or to the column's edge where a margin or a panel sits beside it (the decision's notes margin, the details panel); beyond it they scroll, and each clipped edge shows a 32 px fade, a 2 px `fg.muted` edge rule and a `caret--right`.
- **Truncation:** labels end in `…` when cut, except that sidebar conversation labels wrap (§1). Paths keep their leaf (`…/notes-cli`); IDs never truncate, and a span that holds one (a faulted task's `after w1:6:design#1`) shows whole or not at all; the one exception is a faulted task's kind in a Failed row, which is cut with `…` before its `after` span drops (`spec.md` §4.7); a facts or since-line drops whole parts from its end; numbers and times drop whole, never cut. Rows drop whole fields from the right.
- **Rows are plain text.** Extension and agent text in a row has no Markdown or bold. Control characters are escaped and paired inline-code backticks are dropped. Rows use one `ui` line, cut at the end, except for sidebar conversation labels (§1).
- **Markdown blocks** (CommonMark plus GFM tables, task lists, strikethrough, autolinks, footnotes, and alerts. See §9 for Mermaid.):

| Block | Rendering |
|---|---|
| Paragraph | `prose`, 12 px between paragraphs |
| Headings | `h1` rose with its rule; `h2` orange; `h3`–`h6` `fg`; size, weight and rule carry rank |
| Lists | markers `• ◦ ▪` in `fg.muted`, 24 px per level, hanging indent; numerals right-aligned, tabular |
| Task list | a 14 px box in the marker column; display only |
| Table | header 600 `fg.alt` with a 1 px `border.strong` rule; 1 px `border.hairline` row rules; no vertical rules; cells 6 × 12 px; grows right, then scrolls |
| Blockquote | a 3 px `border.strong` bar, Aile italic `fg.alt` |
| Alert | the quote shape plus the kind word; no icon, no hue |
| Code block | Native Markdown box inside the text column. `surface.code` fill, 1 px `border.hairline` on all sides, and 6 px corners (4 px theme radius plus 2 px). The header has the muted language label on the left when present and **Copy** on the right. The inset body uses `mono` 13/20 and wraps at spaces and inside tokens wider than the box. **Copy** copies the whole fence body and is disabled while the fence is streaming open. |
| Inline code | gold on a `surface.code` pill, `radius.pill` |
| Link | prose face, salmon, 1 pt solid underline; `kind.link_active` under the cursor; `gx` opens after a confirm showing the URL |
| Emphasis | italic neutral; **bold** 700 in steel |
| Image | not loaded: a 32 px placeholder `image · <alt> · <host>` |
| Raw HTML, math, wiki links | literal text (tags such as `<design>` show as typed) |

- **Streaming:** the renderer re-parses only the last top-level block; an unclosed fence renders as a code block so far. The streaming tail is `fg.muted`, never coral.

**Passage controls.** The [decision comparison](../spec.md#published-review-comparison) keeps the ordinary text measure and notes layout. Put the paired arrows and review number beside the passage heading, or on their own line if the heading needs the width. Never reserve a rail that narrows the prose. Keep the pair together and show accessible direction labels and disabled endpoints. Named fold rows carry a chevron and an unchanged count. Use `Added`, `Removed`, and `Earlier wording` labels so colour alone never carries the state. Quiet word marks leave note tint, selection, and links legible.

## 4. Colour

### 4.1 Surfaces

Ember uses quieter surfaces in chrome than in the stage. Ink and Paper share a background between the sidebar and the stage. The table lists the Ember values.

| Token | Ember | Ember Soft | Ember Light | Used for |
|---|---|---|---|---|
| `surface.read` | `#151412` | `#1c1b19` | `#f0e8d8` | the stage, its header, the peek, the details panel |
| `surface.side` | `#1c1b19` | `#242320` | `#ede3d0` | the sidebar, the notice band |
| `surface.raised` | `#1e1d1b` | `#262522` | `#f8f3ea` | the container style: the composer, a note being typed, floats |
| `surface.bar` | `#252422` | `#2c2b28` | `#d8ccb0` | the bottom bar, key chips |
| `surface.cursor.read` | `#242320` | `#2a2927` | `#e2d6be` | the cursor band in the stage |
| `surface.cursor.side` | `#2e2d2a` | `#353430` | `#ddd0b8` | the mode badge; the selection in floats; key chips inside a float |
| `surface.current` | `#2e2d2a` | `#353430` | `#d8ccb0` | the sidebar's current row and its cursor band |
| `surface.code` | `#242320` | `#2a2927` | `#e6dac4` | code blocks, inline-code pills |
| `surface.sunken` | `#11100f` | `#181715` | `#e9e1d0` | opened tool output |
| `border.hairline` / `strong` | `#2c2b28` / `#3e3c38` | `#33322e` / `#444240` | `#d0c4aa` / `#b8ac96` | hairlines and container edges / content rules, the content bar |
| `fg` / `fg.alt` / `fg.muted` | `#d8d0c0` / `#b0a898` / `#999489` | same, muted `#a19c92` | `#282418` / `#585040` / `#5e5646` | text |

**Derivation.** Ember's new values come from the sketch (`e12-tau-calm`). Soft keeps Ember's step from the surface below: `raised` is `side` plus 2 per channel; `sunken` is `read` minus 4; `hairline` is `subtle`'s old value minus 2. Light lifts: `raised` is lighter than `read`, so a float or the composer reads as a sheet of paper on the page, and `sunken` is darker. Light's hairline is the old `subtle` plus 2. Light's `side`, `cursor.read` and `current` were moved in the calm challenge so that its fill cues reach Ember's step (§4.4); `current` is a token of its own because Light's `cursor.side` can't get darker without losing the badge against the bar.

See [the frame specification](../spec.md#42-the-stage-header) for the appearance targets, palette order, and save behaviour.

### 4.2 Hues: one hue, one family

In Ember, each hue has a token for marks (icons, bars, fills) and a token for text; they differ, and text always uses the text token, because the mark tokens fall under 4.5:1 on some surfaces (`state.blocked` 3.81:1 and `state.ok` 4.44:1 on `surface.cursor.side` in Ember). Both are in `../tokens.json`; `tau.hues` maps each hue name to them.

| Hue | Means | Mark token | Text token | Goes on |
|---|---|---|---|---|
| **Coral** | what needs you; where your keys act; the brand | `state.attn` | `state.attn`, only in `title.page` | §4.3 |
| **Steel** | a label; running | `state.stale` (the `time` mark, the running triangle, the person by your message) | `kind.you` | group heads, field labels, `input`, the composer's caption, the readback's labels, **bold** in content (`content.strong`) |
| **Orange** | literal machine text | none | `kind.literal` | `#4`, `#2`, decision IDs and subjects, task and entry kinds, key chips; content `h2` (`content.h2`) |
| **Gold** | code as a thing | none | `kind.code` | inline code. Fenced code has its own syntax palette (§4.7). |
| **Salmon** | you can go there | none | `kind.link`, `kind.link_active` under the cursor | links in content |
| **Sage** | where it lives; your draft | `state.local` (the `edit` mark) | `kind.worker` | project names (rows, the sidebar's groups, the start line), the server's host name; the draft mark; the note tints |
| **Olive** | it passed | `state.ok` | `text.ok` | `ok`-type outcome words and marks |
| **Rose** | it failed | `state.blocked` | `text.failed`; content headings use `content.h1` | the failed `×` and the `×` tag; words such as `failed`, `required`, `3 to set`, `needs options`; content `h1` |
| **Mauve** | unknown | `state.unknown` | none: unknown words stay `fg` | the unknown mark and the `?` tag |

Stays neutral: body prose, row labels, extension and agent text, field values, times (`fg.muted`), counts (`fg.alt`), the agent's voice. The colour budget:
1. Solid coral only as §4.3 lists.
2. Thin coral follows the keyboard and never touches agent content.
3. A hue goes on a short field whose type the client knows from a server field, never found by parsing a sentence.
4. Neutral leads: values and prose stay neutral. Page titles are coral and content headings rose; nothing else in a title block is coloured but the small mark, IDs and project names.
5. Olive and rose label nothing in chrome except outcomes.
6. A tint always comes with a word or a note: the failed-row tint with **`failed`**, a note range with its note. Note ranges are the one inline tint.
7. Syntax colour lives only inside code blocks.

### 4.3 Coral

In Ember, coral (`state.attn`) means "this needs you" or "your keys act here". It also colours page titles and the τ in the Start and Connect wordmarks. Other palettes use their own attention colour. Agent and extension text cannot use it in content lanes (§8).

**Solid coral, only here:**
- the `◆` count tag, while above 0 (in the sidebar's Home row, on Home's title, or in the bottom bar when the sidebar is hidden);
- the stage's cursor head on a Needs you row, while the stage has the keys;
- `◆ ␣ad Answer` in an open decision's header, only when `␣ad` would open the readback (`../spec.md` §4.6); otherwise its muted outline;
- the answer readback's and send-again's verb tag and their solid `READBACK` badge (one pair); Confirm and the not-recorded reply show `READBACK` in the plain badge, with a coral edge;
- the τ of the Ember wordmark on Start and Connect. The sidebar mark is monochrome in every palette.

Outside a readback, at most one solid coral mass shows besides the tags and the wordmark: the Needs you head or the Answer. A calm screen has none: no tag, no head, no Answer. Not coral: Connect's action, continue, send again, stop, any agent or extension text.

**Coral text** is `title.page` only.

**Thin coral (≤ 2 px) is the keyboard:** the caret, the cursor bar, the edge of the focused container in Insert, a float's top rule, the `NORMAL` badge's left edge, the current search match.

**One coral cursor at a time.** Only the region that has the keys draws its cursor in coral: the bar, the Needs you head, or the caret with its container's edge. Every other region's cursor keeps its band and draws it neutral. A float that takes the keys turns the stage's and the sidebar's cursors neutral; if it has no selection (send-again, a reply, Confirm, Server), no coral cursor shows and its top rule marks it. which-key takes no keys and leaves every cursor as it is. The rule is `../spec.md` §4.6.

### 4.4 Tints

| Tint | Ember | Soft | Light | With |
|---|---|---|---|---|
| `tint.human` (your message) | `#1d1e1d` | `#232424` | `#e1ddd1` | `input` in steel |
| `tint.row_fail` | `#241918` | `#2b201f` | `#ecd9cc` | **`failed`**, bold: a failed tool row, the head of the run-failure block, the head of "The work after this answer failed"; no edge |
| `tint.note_range` | `#1f2420` | `#262b27` | `#dcd9c2` | a passage that has a note, inline behind its text |
| `tint.note_active` | `#272e28` | `#2e352f` | `#d1d4bc` | the passage of the note under the cursor, or of the note being typed |

**Derivation.** `tint.row_fail` is the midpoint of `surface.read` and the old `tint.tool_fail` in each variant. Note tints are sage at a low weight: Soft adds Ember's offsets from `surface.read`; Light mixes Light's sage into `surface.read` until the range tint reaches Ember's step (below), and the active tint is as dark as every text token allows at 4.5:1 (`kind.link` 4.57). `tint.note_active` is darker than the sketch's `#2c352e`: at that value steel, olive and rose text in a noted passage fell to 4.1:1. The active passage is also marked by the cursor, so its step from the range tint (1.13 / 1.14 / 1.06) is not a fill cue.

**Fill cues.** A fill that is the only sign of a state is at least **1.15:1** against the surface under it (`tau.fill_cue_min`). The Ember values for three cues are: the sidebar's current row (`surface.current` on `surface.side`: 1.25 / 1.26 / 1.25), a neutral cursor band (`surface.cursor.read` on `surface.read`: 1.17 / 1.18 / 1.18), and a passage that has a note (`tint.note_range` on `surface.read`: 1.17 / 1.19 / 1.17). Light reaches Ember's step on each. Fills that come with a word, a mark or an edge (the failed row, your message, containers) are exempt.

**Leader:** `rule.note_leader` (Ember `#6b675f`, Soft `#736f67`, Light `#8c8270`), 1 px, the line from a displaced note to its passage (`../spec.md` §5.6). 3.27 / 3.44 / 3.11 : 1 on `surface.read`.

### 4.5 Contrast

Ember contrast study. Worst case for neutral text over the surfaces and tints it can sit on (the nine surfaces of §4.1, `tint.human`, `tint.row_fail` and both note tints): `fg` 8.99 / 8.13 / 9.72; `fg.alt` 5.84 / 5.28 / 5.00; `fg.muted` 4.56 / 4.56 / 4.55 (Ember / Soft / Light). The worst surface is still `surface.cursor.side` in the dark variants and `surface.bar` in Light; the new surfaces and tints are all easier. Each hue's text token reaches 4.5:1 on all of them, except `kind.link` in Light on `surface.bar` (4.35), where a link never sits. Marks are ≥ 3:1 (worst: `state.blocked` 3.44 on `surface.cursor.side` in Soft). Coral as `title.page` on `surface.read`: 6.51 / 6.09 / 4.55. Count tags knock their text out in `surface.read`: 6.51 / 6.09 / 4.55 on coral, 5.09 / 4.76 / 5.00 on rose, 5.11 / 4.77 / 4.79 on mauve. Hairlines are 1.2 to 1.6:1 by design: a container is told by its surface step as well as its edge. Under `surface.selection` coloured text falls to `fg`.

### 4.6 Shape before colour

Every state mark has its own silhouette, so colour-vision deficiency loses nothing: failed is a **heavy `×`**, unknown an **outline `?`** (`help`), running a **triangle**, needs-you a **filled diamond**, ok a **checkmark**. Every tint carries its word. References and code differ by shape: inline code is a pill, a link is the prose face underlined.

### 4.7 Syntax

The mygo syntax highlighter uses the selected palette's `syntax.*` colours. Switching palettes repaints code without changing weight, slant, line breaks, or selection. In Ember, keywords are orange, strings olive, numbers and constants mauve, comments `fg.muted`, types and functions gold, and properties and punctuation `fg.alt`. Diff `+` is olive and diff `−` is rose. Syntax uses no `state.attn` and adds no background of its own. Unsupported languages render as plain text with the language label.

## 5. Surfaces, elevation, radius

| Level | What | Edge | Shadow |
|---|---|---|---|
| 0 | the sidebar, the stage and its header, the peek, the details panel, the bottom bar, rows, agent text, records, tool rows | none, or a hairline where §1 lists one | none |
| 1 | the containers (§1.1); chips, count tags, code blocks, the notice band | 1 px `border.hairline` on containers and native code blocks | none |
| 2 | floats | 1 px `border.hairline` and a 1 px `state.attn` top rule | upward, −2 px y offset, 14 px blur, black at 12% opacity |

**Radius:** 4 px on sidebar bands, the Needs you cursor head, text fields, composers, note editors, opened tool input and output, and floats. Key chips, count tags, hint labels, inline code, and Answer keep their 4 px `radius.pill`. Tool cards and the run-failure head keep their 6 px corners. Native fences use the theme radius plus 2 px, also 6 px. Ordinary rows, bands, and frame regions stay square. No translucent surfaces or backdrop blur.

## 6. Icons and marks

IBM Carbon icons (`@carbon/icons` 11.90.0, Apache-2.0), drawn as SVG paths and tinted: 16 px in sidebar rows and for the sidebar toggle, 14 px in open items and for the appearance icon, 12 px in small multiples. Icons supplement text labels or have accessible names, as the header toggles do.

**Small marks** are the client's own drawings: an 8 to 10 px glyph centred in a 14 px slot (`tau.icon.mark_small`, paths in `../tokens.json`).

| Meaning | Mark | Colour |
|---|---|---|
| open decision, needs you | filled diamond, 9 px | coral (`state.attn`); knocked out in `surface.read` on the coral Needs you head and in the `◆` tag |
| failed (a run, a task, a tool call) | heavy `×`, 8 px, drawn for this size (`viewBox 0 0 10 10`, arms 1.6 px wide) | rose (`state.blocked`) |
| running | solid triangle, 8 px | steel (`state.stale`) |
| idle | none | |
| ok | Carbon `checkmark`, 12 px | olive |
| unknown | Carbon `help`, 12 px | mauve |
| hidden | Carbon `subtract` | `fg.muted` |
| stale, since you left; a sleeping task | Carbon `time` | steel |
| a waiting or queued task | Carbon `hourglass` | `fg.muted` |
| local draft | Carbon `edit` | sage |
| offline, reconnecting | ring | `fg.muted` |
| sidebar row icons | 16 px: `add` New, `search` Find, `home` Home, `chat` Conversations, `time` Timeline, `folder` Projects, `chart--column` Metrics, `settings` Server. 14 px: outline diamond for decisions | `fg.muted`; `fg.alt` on the current row |
| the sidebar toggle | `side-panel--close` (shown), `side-panel--open` (hidden) | `fg.muted` |
| who speaks: your message, the agent's | Carbon `user` by `input`, Carbon `bot` by `agent`; 14 px | steel (`state.stale`); `fg.muted` |

The speaker marks stand in the conversation's gutter, left of the box edge: one per message, centred in a 16 px slot 8 px clear of the box and on its header's line, all on one vertical line. They come from the entry's kind, never its text; the header word stays, so the mark has no name of its own (`../spec.md` §5.5).

The failed `×` replaces the octagon everywhere: the sidebar, Home, the lists, tool rows, facts lines and the `×` tag. Workflows in pickers have no icon (`w1 · workflow`): the outline diamond means a decision and nothing else.

**Key glyphs.** Letters, digits, punctuation, `⌘` and `⌥` in chips and hints come from Iosevka, which draws both modifier glyphs; an Option chord prints `⌥P`, never the keymap's `M-p`. `␣` and `⏎` are the client's own drawings (`tau.icon.key_space`, `tau.icon.key_return`), 9 px, in the chip's text colour: the sketch's `⏎` came from a fallback font and drew greyer than its neighbours, and a path needs no font.

## 7. Motion

Motion shows what your own key or press just did. Each motion uses a critically damped spring, with no overshoot. The `motion_ms` tokens specify perceptual durations, not a deadline for the last settling frame.

- A bottom float, which-key included, is one opaque surface at the stage's foot, and its top edge is the only thing that moves: it glides on the 200 ms `panel` spring whenever the float's height changes. Opening rises from behind the bottom bar, the coral top rule and the head leading. Closing is the same motion back down; the float is inert from the key that closes it, and the next key acts on the page at once. A new height (which-key's next table, a query that keeps fewer rows, a float that replaces another) glides from wherever the edge is, while the content changes at once. The page is hidden up to the edge on every frame. What the float would cover rides the edge: it stays still until the edge reaches it, then keeps the same distance above it on every frame, and comes back down with it (`spec.md` §4). Nothing the edge doesn't reach moves.
- The sidebar slides from the window's left edge and back on the 200 ms `panel` spring, beside the stage or over it. Beside, the stage moves with it. The sidebar stays opaque on exit, so its text never mixes with the page beneath it.
- The details panel slides from the stage's right edge on the same `panel` spring. The page beside it moves to its new position. Panel contents take their new layout without separate entrance fades.
- A sent message enters above the composer, rising 8 px as it fades in on the 180 ms `page` spring. The composer shrinks to its empty height and the transcript moves with it. When the server takes the input, the unsent row becomes a transcript message at once.
- A fold, including a tool row, tool group, thinking block or chrome line, opens and closes on the `page` spring. Its moving edge clips the content while the rows below follow.
- A passage history step slides in the new wording from the chosen direction. Keep the passage top and its controls still. Do not overlap the old and new text.

Everything else lands within one frame. This includes cursor moves and their scrolls, page changes, mode changes, the theme, reading width, the echo, hint labels, typing, everything inside a float, and anything the server changes. Streaming text, new entries, state words and unsent rows becoming messages never start motion. A motion already running may finish.

Inside a project conversation, only folds, the unsent stack, a float's edge and the layout they displace animate. A press that focuses the composer lands at once. A page change lands the whole change, even if panel state changes with it, and a float that closes with it is gone on that frame.

Motion off, or the system's Reduce Motion, sets every duration to 0. There are no animation islands or animated key commits with motion off.

## 8. Chrome and content

1. **Lanes.** The sidebar, the stage header, the bottom bar, floats, hint labels, message and record headers, tool rows, title blocks, row marks and slots are chrome. Content renders only in content containers: message bodies, record bodies, the decision's basis, notes, and the 2 px content bar.
2. **Type.** Content renders only in `prose.*`, `prose.code` and `mono` (code). It can't choose a face, size, tracking or colour.
3. **Icons, chips, fills, tints and containers are chrome.** A native code block keeps its palette-defined fill and hairline whatever it prints (`✓ exit 0`). Its language and **Copy** header comes from the renderer, not from the code body. Tool rows come only from `pi.assistant` tool calls, `pi.tool-result` entries and `pi.live.tools`, and sit between message bodies, never inside one.
4. **Provenance comes from structure.** Your message's container only from a `pi.user` entry; the agent header only from `pi.assistant`; a record only from an entry of another kind. Hue is not provenance.
5. **Inert rendering.** No HTML, no remote images, no command links. Bidi, zero-width and control characters render as visible escapes in `mono.small` on `surface.bar`.
6. **Size cap:** a content block clips at 2,000 lines, with `… N more lines`.
7. **Rows** hold extension and agent text as plain text after the client's own mark. It fits on one line (`../spec.md` §5.3), except for sidebar conversation labels (§1).

## 9. Mermaid diagrams

A valid, supported `mermaid` fence draws an inline diagram when it closes. The muted `mermaid` label and **Copy** stay above it. **Copy** copies the fence body, not the drawing. The image sits at the left of the available reading, basis, or peek column. A diagram too wide for that column scales down proportionally without changing the author's direction.

The drawing has a transparent background. Labels use `fg.default` and `fg.muted`, with Aile and fixed Iosevka. Lines and borders use `rule.focus`, and node surfaces use `surface.code` and `surface.sunken`. Changing palettes repaints these tokens without moving or resizing the diagram. Diagram links and images are disabled, and labels do not render markup.

An open streaming fence shows the ordinary code block, with no diagram failure line. If a closed fence cannot draw, it keeps the native code block, language label, and **Copy**, with one muted `diagram not drawn` line explaining why. This covers invalid or unsupported diagrams, render limits, source clipped inside the fence, and hidden or control characters. The fallback displays escaped source as code, never as an interactive drawing.

## 10. Focus, cursor, hint labels

- One keyboard focus per window: the stage, the sidebar, or the top float. The focused region's cursor is coral (§4.3); the others keep a neutral band.
- **The sidebar's current item** (what the stage shows) has a neutral `surface.current` fill. If a fold hides that item, its nearest visible ancestor gets the fill instead. When the sidebar has the keys, only its cursor row adds the 2 px coral bar, and the stage's cursor drops its bar (a Needs you head turns from solid coral to the neutral band).
- In documents: a full-width current-line band, the 2 px coral bar at its left, a coral block caret (drawn as an element).
- In Insert: a bar caret in coral, and the edge of its container in coral.
- Hint labels: chips in `mono.small`, `surface.read` text on an `fg` fill, `radius.pill`, at the start of the target's text after its mark.
- Key chips: `key` orange on `surface.bar` (on `surface.cursor.side` inside a float), `radius.pill`. A chip, hint or segment is lit only while its key resolves for the region and the mode that have the keys; otherwise it draws `fg.muted` and is inert (`../spec.md` §4.6). So in Insert the leader chips are muted, with the sidebar holding the keys the header's segments are, and under a float everything outside it is.

## 11. Brand

See [app brand assets](../brand/README.md). The name is written `tau` everywhere but the logo.

- **Sidebar mark:** `tau-mark-small.svg` at 24 px in every palette, tinted with `fg.default`, beside `tau` and the server line.
- **Start and Connect wordmark:** 44 px tall in every palette. Ink and Paper tint `tau-wordmark.svg` with `fg.default`. The Ember variants keep their coral wordmarks.
- **Dock icon:** `tau-icon-coral`, unchanged by palette, with the `◆` count badge while it is above 0.

## 12. Charts

A Metrics chart (`../spec.md` §5.10) plots time buckets along x and scales values along y. Stroke widths stay in points. Axis labels and the readout are ordinary text beside the plot. Charts use the existing colour tokens. Palette changes repaint the same marks, axes, label columns, and cursor bands without moving them or changing the cut.

- **Marks.** Bars fill `fg.muted`, 6.09 / 6.30 / 5.95 : 1 on `surface.read` (Ember / Soft / Light), with a 1 px gap between bars. The bar under the time cursor fills `fg`, so the cursor shows in the data as well as under it. A measured zero draws a 1 px mark in the bar's ink and width at the baseline or signed zero line, while a gap draws nothing. A line is 1.5 px `fg`. A histogram's band from min to max fills `border.strong`, with the mean line over it, and the band under the time cursor fills `fg.muted`.
- **Why those tokens.** In the Ember palette study, bars in `fg.alt` stand 7.8:1 against the stage and 1.5:1 from body text, so a board of strips would be the loudest thing in the app. A band in `border.hairline` is 1.30:1 on the stage and 1.11:1 under the cursor column, below `tau.fill_cue_min` (1.15, §4.4). `border.strong` is 1.67 / 1.72 / 1.84 on the stage and 1.43 / 1.45 / 1.56 under the cursor.
- **Signed bars** stand about a zero line (`border.strong`) at half height. Both signs fill `fg.muted`. Olive and rose label outcomes only (§4.2, rule 5).
- **The newest bucket** draws as a 1 px `fg.muted` outline. A histogram's last line segment is dashed.
- **Axes.** A 1 px `border.strong` baseline and two `border.hairline` rules at the middle and top ticks. The y ticks stand in a 56 px column at the plot's right (`mono.small` `fg.muted`), so every number on the page sits at the right: the ticks, the strips' figures and the pins' figures. The top tick has half a line of headroom so its text stays inside the chart. The x labels (`mono.small` `fg.muted`) read in the copy rules' forms (`../spec.md` §8): `Nov 8` at each midnight for 7 days; `20:00` every 4 hours for 24 hours, with `Nov 14` at midnight; and every 10 minutes for 1 hour. Leave out a label if it overlaps the previous visible label or extends past the plot's right edge.
- **Sharing the width.** Text stays inside the chart and clear of other text and the plot. Reserve at least a quarter of the chart for the plot: even a 392 px peek then has 98 px for up to 96 time buckets. Measure the widest figure first (minimum 64 px in a split, 44 px in a peek; 56 px for full-chart ticks). In a split, use a 180 px label unless that leaves less than 400 px of plot, then use 120 px. A peek starts at 140 px. To keep the plot floor, narrow the label first, cutting it with `…`. Stop at 72 px so a name still shows a few characters. Only then break a figure that doesn't fit at its ` · `, with mean above max, both right-aligned inside the row. Never cut a number.
- **The time cursor.** Its column gets a `surface.cursor.read` band behind the marks, through every strip. In a split chart the selected strip gets the same band as a row, and its label and figure turn `fg`. While the stage has the keys, a 2 px coral bar sits under the column, 2 px below the selected strip's baseline, so it shows only where the column crosses the selected strip. That bar is the page's one coral cursor (§4.3). Without the keys, the column and the row keep their bands and the bar goes (§1). On the board, the pin under the cursor gets the list's usual band and coral bar. The peek has no cursor.
- **Unknown.** A bucket with a null value draws no mark. The outline `?` (Carbon `help`, 11 px, `state.unknown`) sits under the baseline at that bucket, the silhouette §4.6 gives unknown, so it can't read as an empty bucket. The readout's unknown line says why.
- **Content.** Descriptions, attribute values and strip labels are extension text. They render as plain lines, never as chips or coloured text (§8).
- **Motion.** None. A refresh, a new cut, a range and every cursor move land within one frame (§7). No bar grows in.

**Strips replace series colours.** A split chart draws one strip per value on one shared scale, not one plot with a colour per series. §4.2 gives every hue one meaning: olive means ok, rose means failed, sage means a project. A palette of six series colours would either break those meanings or need six new neutral tones that look alike. Strips need no new colour, and they read like the app's lists. They also need no "top 4 and others" rule that could hide a group.

## 13. Tau Assistant

The [desktop Tau Assistant](../spec.md#511-tau-assistant) uses the approved dot layout (A) in every palette. The exceptions below do not apply to project conversations, the start page, or other views.

- **Layout and type.** Use a centred column with a readable text measure of about 696 px at full width. Leave a gutter for the speaker mark. Narrow the column with the window and keep the composer reachable as the transcript scrolls. The welcome question is light, neutral type, about 40 px. Chat prose is about 18–19 px. Header controls, activity and History dates stay at chrome scale.
- **Containers.** Right-align `pi.user` messages in soft, neutral bubbles. Leave replies unboxed and left-aligned. Bubbles and the composer have softer corners than the project containers, and the send button is round with an arrow and an accessible name. Keep a visible focus edge and caret. Activity remains a line with inline details, not a card.
- **Dot.** Use a stippled sphere on welcome and smaller marks at the left of replies and beside the sidebar entry. The reply mark moves gently only while work is active. It is still with motion off or Reduce Motion. The dot is not the only sign of work. Keep the state legible in words, and keep the speaker identifiable without the artwork.
- **Evidence.** Keep the ordinary chrome and content rules (§8). The renderer draws speaker marks, activity words, and success, failure and unknown marks from entries and tool state. Message text and tool output cannot draw their own status marks.
