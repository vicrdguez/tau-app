# tau-app

The tau desktop app's UI: a rune window onto one tau server, built to `design/`. This crate draws and handles keys. The link to the server lives in `crates/tau-client`; `App` owns one `Link` and pumps it every frame.

## Commands

All run through Nix from the repository root.

| Command | What it does |
|---|---|
| `nix run .#dev` | the window, debug build; `nix run .#dev -- --demo` runs it on the design's fixture instead of a server |
| `nix run .#run` | the window, release build |
| `nix run .#test` | `cargo test --workspace` |
| `nix run .#lint` | `cargo fmt --check`, clippy with `-D warnings`, `nixfmt --check` |
| `nix run .#snap [scene [WxH]]` | headless PNGs into `target/snaps/`, every scene or one, in UTC (the fixture's clock); a scene named `…-800` renders 800 px wide |
| `nix run .#script <name> <at> [scene]` | plays `tools/scripts/<name>.json` (keys and clicks, as a window gets them) from a scene and renders the frame at `<at>` seconds |
| `nix run .#compare <scene> [mockup]` | the render beside its mockup and their difference, into `target/snaps/compare/` |

Motion replays use the same keys as the window.

| Replay | Shows |
|---|---|
| `nix run .#script sidebar-slide 0.3 home` | sidebar hiding at 100 ms; 0.7 is settled and 1.0 shows the return |
| `nix run .#script details-slide 0.3 conversation-streaming` | details opening beside the conversation; 1.0 shows closing |
| `nix run .#script send-enter 0.3 conversation-steer-insert` | a three-line draft sent above the shrinking composer |
| `nix run .#script fold-glide 0.45 conversation-streaming` | a tool fold opening at 100 ms; 1.15 shows closing |

Fonts load at run time from `$TAU_ASSETS/fonts`, which every command sets. The path baked in at build time is the default.

## Modules

| Module | Holds |
|---|---|
| `theme` | `design/tokens.json` parsed once: three colour variants (`t.c`), the type scale (`t.ty`), layout and timings (`t.l`), derived reading widths (`t.read`: the measure; the conversation's column, the measure plus its 24 px gutter and 16 px each side; the decision's block), and motion policy (`t.motion`). `Motion::moves` creates user-triggered animation islands for floats, panels, folds and sends. Motion off uses `Spring::NONE` and no islands. `Theme::of(variant)` swaps colours only, so `␣ht` never reflows. |
| `assets` | the fonts, the Carbon icons, the client's small marks and key glyphs, the brand SVGs |
| `keys` | the keymap engine over `crates/tau-app/keymap.toml`: contexts, modes, prefix-free resolution with `shadows`, counts, pending sequences, which-key entries, `:` names, lit and muted chips. It returns an `Outcome` and never runs anything. |
| `editor` | one modal editor (Insert, Normal, Visual) layered over rune's `TextEdit`, for the composer, notes, fields, Connect and the start page |
| `copy` | the copy's words for what the link reports: refusals, outbox rows, link echoes, Connect's failures. Pure functions; key hints come apart from the words |
| `time` | clock times in local time (`16:41`, `Nov 14 16:41` on another day) and spans (`4.2 s`, `17 m`, `1 h 5 m`, `4 d 15 h`, `12 d`) |
| `content` | agent and extension text: one plain line for rows and titles, and tau Markdown (§ Content) |
| `open` | the open items in the sidebar's order: open, close, cycle |
| `ui` | primitives that take the theme and plain data: rows, chips and hints, count tags, the mode badge, group heads, facts lines, the container, the text field, the notice band, the float shell, the wordmark |
| `frame` | the sidebar, the stage header, the bottom bar, the notice band and the layout of every region at any window size |
| `floats` | which-key, the palette, the `:` line, `:messages`, Confirm (and `gx`'s, `open_url`), the sheet (`:jumps`, the `␣hk` cheat sheet generated from `keymap.toml`), and the settings float (`settings.rs`); `Float::Screen` holds a screen's own float |
| `settings` | this device's `Settings` (theme, reading width, motion, keymap), read from `settings.toml` at launch and changed only through `settings::change` (§ Settings); `file.rs` is the pure TOML read and write |
| `nav` | the jumplist (`C-o C-i :jumps`, kept on this device) and hint mode (`gs`), over each screen's anchor and targets |
| `yank` | `y{obj}` and `␣y{obj}` from the readers: the operator waiting for its object, plain-text sentences, the register |
| `app` | the state (`App`), the rune wiring (`spec`, `view`, `poll`), key dispatch (`input`), the command tables (`commands`), the link in the app (`link`), what the frame shows of the server (`server`) and the headless scenes (`scenes`) |
| `screens` | one family per file or folder: `connect`, `start`, `home`, `places`, `project`, `peek`, `conversation`, `decision` (§ Screens) |

## Settings

`App::settings` is one `Copy` value: the theme variant, the reading `Measure`, the motion flag and the `Keymap` with this device's moved keys. `App::theme()` derives the `Theme` from it each frame, so a change shows on the next frame everywhere: colours, the reading columns (the conversation's grows with the measure and keeps its gutter and 16 px each side), every printed key.

**The file.** `settings.toml` at the link's store root, beside `client.toml` (`TAU_CLIENT_DIR` or `~/.config/tau`). The fixture link has no root, so scenes, tests on `App::default()` and `--demo` read and write nothing.

```toml
theme = "ember-soft"      # ember | ember-soft | ember-light
reading_width = 880       # px where prose wraps, 600 to 1200
motion = false

[keys."start.workflow"]   # the command id from keymap.toml
"<M-w>" = "<M-m>"         # its key as keymap.toml writes it = the key you press instead
```

`settings::load` runs once at launch. It never fails: each problem (unreadable, not TOML, an unknown key, a wrong type, a width out of range, a `[keys]` line the keymap refuses) is one line in `:messages`, the echo says `settings.toml: 2 problems · :messages`, and every other value still applies. All `[keys]` lines go to `Keymap::rebind_all` together, so a swap written in the file loads.

`settings::change(app, new, edit)` is the only write path. It applies `new` at once, then re-reads the file and rewrites only the key `edit` names with `toml_edit`, so comments, unknown keys and hand edits made since launch stay. A key put back to its design key loses its line, and an empty command table goes with it. A file that can't be read or isn't TOML is never written over; the change lasts until quit and the echo says why.

**The float** (`floats/settings.rs`, `␣hs`, `:settings`, `⌘,`) lists the values in `Field::ALL` under a `Preferences` head, then `Keymap::key_rows()` under `Keys`. Each head counts the rows the filter keeps in its group, goes when it keeps none, and is never the cursor's: the cursor indexes `rows()`, which holds rows only. Typing filters; `C-j C-k` (Down Up) move; `C-h C-l` (Left Right) and `⏎` change a value; `⏎` on a key row takes a new key and `C-x` puts back the design's. While a row takes a key, `input::press` hands every key to `floats::settings::capture` before the keymap: `⏎` keeps it if `Keymap::rebind` allows it, `Esc` and `C-c` cancel, Backspace takes one back, auto-repeats and a fifth key are ignored, and a refusal stays on the row and in the echo. Scenes: `settings`, `settings-capture`, `settings-refused`; `tools/scripts/settings-rebind.json` plays the whole rebind on the `start` scene.

**A fifth setting** is a field on `Settings`, a variant in `Field` and its `ALL`, and the match arms the compiler then asks for: `Field::key`, `label`, `shown`, `choices`, `step`, and the read and write arms in `settings/file.rs`. Its row, its keys and its save follow. Add a test per value it can be given to `settings/tests.rs` first.

## The link in the app

`App::launch(link)` opens the window on the start page (D11), or on Connect while the link isn't paired. `main` gives it `Link::open(LinkConfig::standard())`, or the fixture link (`app::link::demo()`) with `--demo` and in headless renders. `AppSpec::setup` hands rune's waker to the link; window focus and blur call `Link::set_focused` (the link polls only while focused); `poll` calls `app::link::pump`, which:

1. pumps the link, so server messages change the model only at the frame boundary;
2. echoes each `LinkEvent` once in the copy's words (`copy::event_echo`), then hands it to every screen's `on_event`;
3. refreshes `App::server` (`ServerView`): the server line and its mark, the count tags (each `None` until received: `◆` the inbox's size, `×` Home's Failed head minus `App::hidden`, `?` the outbox's unknown entries), the open items' labels, marks and `gone`, and the link's notice band (offline, refused, revoked, another protocol, a stream that keeps failing; superseded is the decision screen's). An open item keeps the label it had when the server stops naming it;
4. asks for what the open items lack: a conversation's label, a decision's title once a launch;
5. shows Connect while the link isn't paired.

`App::show(stage)` also points the link at the stage: the `open` stream of the conversation it shows (`Slot::Stage`), and the decision it watches. The peek's `Slot::Peek` is the peek's to set.

**Who may read client types.** `frame`, `ui`, `floats` and `content` take plain data and never name `tau_client` (a test checks it). Screens may read the client's domain model read-only: `app.link.server()` (`Server`, `Known`, `shapes`), `app.link.outbox()`, `app.link.status()`; duplicating it would only add a copy to keep in step. They write through the link's calls (`app.link.write(..)`, `show`, `fetch_*`) and say outcomes with `copy`. `ServerView` is the frame's: a screen doesn't add fields to it.

## Screens

A screen family is one file, or one folder with a `mod.rs`, under `src/screens/`. The app reaches every family through the `Screen` trait and two tables in `screens/mod.rs` that already list all eight: `of(stage)` names the family that draws a stage, and `get(id)` the family itself. `Stage` (in `app/mod.rs`) has every case: `Connect`, `Start`, `Place(Home | Conversations | Timeline | Faults | Projects)` and `Item(Conversation | Decision | Project)`.

| Family | Draws | Built by |
|---|---|---|
| `connect` | Connect | done |
| `start` | the start page | the start and project screens |
| `project` | the Projects place and the Project view | the start and project screens |
| `home` | Home | Home and the places |
| `places` | Conversations, Timeline, Faults | Home and the places |
| `peek` | the peek column of Home and the places, and the peek float | Home and the places |
| `conversation` | a conversation | the conversation view |
| `decision` | a decision and its readback floats | the decision view |

**A screen agent edits only its family's file or folder.** Everything a family declares is a `Screen` method with a default, so a stub fills in only `ctx` and `view`:

1. **Its state.** The family's `State` struct, in its own file. `App::screens.<family>` holds it (`Screens` in `screens/mod.rs` already has a field per family). Per-object state (drafts per decision, a cursor per place) lives in maps inside it.
2. **Keys and frame parts.** `ctx` and `mode` (a page with an editor reports the editor's mode and its editor context; `badge` follows `mode`), `crumbs`, `segments`, `has_peek`, `has_details`, `details`, and `framed` (false draws no sidebar, toggle or breadcrumb: Connect).
3. **Its view.** `view(t, app)`, built from `ui`, `content` and the theme. It fills the stage below the header and the notice band; the frame clips it at the top edge of any bottom float. `room` says how it makes room for that float (`spec.md` §4): `Room::Lift(key)`, the default with no key, keeps its layout while the element keyed `key` rides the float's edge once the edge reaches it; `Room::Shrink` lays it out above the float (the conversation, whose queue and composer stand at its foot). The peek's `view` is the peek column.
4. **Its commands.** `commands()` returns `(id, handler)` pairs, keyed by the command `id` in `keymap.toml`, that run while the family has the keys: its page, or a float it opened. Several families may handle one id (`list.open`). `globals()` returns handlers for commands whose keymap context is `global` and that the family owns (`conv.new` is the start page's); they run wherever the keys are, and one id has one global handler. A command resolves to the handler of the family that has the keys, else the global one, else it echoes `<desc> isn't built yet`. A handler gets `&mut App`, the `Invocation` (count, the keys that ran it, and `applies`, false where the command has nothing to act on) and the `Tx`.
5. **Its other keys.** `keys(app, keys, count)` gets the keys no command took while the family has the keys: list motions, an editor's keys. Return false to let the focused field type the key.
6. **An editor.** Give the editor's `edit` to `text_input` with `on_edit` (reaching the field in your `State`) and `on_input_key(app::input::on_field_key)`. In `keys`, hand the keys to `Editor::insert` or `Editor::normal`; `Reply::Pass` returns false. Call `Editor::tick` from `poll` for Insert's timed `jk`. Connect is the worked example.
7. **Its floats.** Implement `ScreenFloat` (owner, scope, badge, view, `edit_mut`) and open it with `app.open_float(Float::Screen(Box::new(..)))`. Draw every row in `ui::shell`'s body and the selected one with `ui::float_row(t, true, ..)`: the body scrolls, and the app reveals the row keyed `ui::FLOAT_CURSOR` after every key and whenever the float's frame is laid out anew, so no float windows its rows. Its keys go to the owner's `commands` and `keys`; `screens::top_float::<T>(app)` gets it back to change it. Confirm is the frame's (`Float::Confirm` with an `on_yes` step).
8. **Jumps, hints, yanks.** `anchor` says where the page's cursor stands, as JSON only the family reads back, and `land` puts it there: the jumplist keeps anchors, and a jump records one when a command the keymap marks `jump` (or `gg`, `G`) moves the stage. `targets` lists what hint mode labels: each target's rune key, where its label sits, the scrolling element that clips it, and its anchor. `yank` returns the source text of a text object at the cursor. A family without a cursor leaves all four at their defaults.
The defaulted `Screen::moving` fingerprints the page state a key may animate. The conversation includes its folds and unsent input ids, but not its cursor or server entries. `app::input::Moving` compares that fingerprint with whether a float shows, sidebar placement and details visibility. Any key while a float shows, before or after it, moves the float's edge on the `panel` spring with its colours landed; a page change stays instant, a float closing with it included. A closed float (`app::bottom::Leaving`) is drawn inert on the page it closed on until its edge is down.

9. **Link hooks.** `shown` runs when `App::show` puts one of the family's stages on the stage, `on_event` for every `LinkEvent`, `on_focus` for window focus, `poll` every frame.
10. **Its scenes.** `scenes()` returns named states built with `app::scenes::on_fixture(app, stage)` (the fixture's open items, `stage` shown, the fixture link settled) or `before_any_frame`. Name a scene after its mockup, render it with `nix run .#snap <name>` and compare with `nix run .#compare <name>`.
11. **Its tests.** In the family's own file or folder (`connect/tests.rs`). `app::testing` makes links on the fixture that a test can silence, refuse every call to, or end a stream of, on a clock that moves when told.

Document a screen in its module doc comment, not in this README, so screen work never edits a shared file. A new Carbon icon goes in both lists, `nix/assets.nix` and `carbon!` in `assets.rs`, in alphabetical order; the prototype's icons are all there already.

## Working on a screen

- **Sources, in order of authority.** `design/spec.md`, then `design/reference/visual-language.md`, `design/reference/grammar.md`, `crates/tau-app/keymap.toml` (the command ids Rust handlers implement; frozen from `design/keymap.toml` before the Go pruning), `design/client.md` for what each call means, and `design/failure-catalogue.md` for the defences a screen carries. The text wins over any image.
- **Exact sizes.** `tools/proto/states.md` describes every mockup state, and `tools/proto/app.js` with `calm.css` is the prototype that rendered `design/mockups/`. Read them when the prose leaves a size, gap or colour open.
- **Rune.** The pinned rev's `crates/rune/README.md`, `crates/rune-kit/README.md` and `examples/` at https://github.com/anomalyco/rune (the rev is in the workspace `Cargo.toml`).
- **The render loop.** Build each state as a named scene on the fixture link, render it with `nix run .#snap <scene>`, compare it with `nix run .#compare <scene> <mockup>`, and look at both images. Iterate until layout, type, colour and marks match; note what still differs and why. The pixel share covers the whole window, so it understates a local mistake.
- **Tests.** Behaviour at the screen's seam: what a key does to state, which `Write` a command sends, what a view shows for a fixture state. Write the failure modes first, then the tests, then the code. Keep them fast.
- **Boundaries.** `frame`, `ui`, `floats` and `content` never import `tau_client`; a test enforces it. Screens read the client's model read-only and act only through `Link` methods.
- **Commands.** Run cargo only through the Nix commands, so the toolchain, SDK and assets are right.

## Content

`content` draws agent and extension text without app state or client types.

```rust
use tau_app::content::{line, markdown, Tint};

let label = line(t, label_source, t.ty.ui, t.c.fg.default);
let title = line(t, title_source, t.ty.title_page, t.c.state.attn);
let body = markdown(t, source).build();
let preview = markdown(t, source).peek().streaming(true).build();
let noted = markdown(t, source)
    .tint([Tint { range: 12..28, active: true }])
    .build();
```

`line(Theme, &str, TextStyle, Color) -> El` returns one rich-text element with rune's end truncation. Give it a bounded width, or a shrinking slot such as `ui::slot_row`. `runs(&str) -> Vec<Run>` is the pure parser. `Run` is `Text(String)` or `Escape(String)`. Equal-length paired backtick delimiters disappear. Other Markdown, unmatched delimiters, and ordinary Unicode stay literal. Invisible characters use uppercase Unicode escapes such as `U+000A`, `U+202E`, and `U+200B`, in `mono.small` on `surface.bar`.

`markdown(Theme, &str) -> Markdown<'_>` borrows the source until `build(self) -> El`. The consuming options are `peek()`, `streaming(bool)`, `hang(f32)`, and `tint(impl IntoIterator<Item = Tint>)`. Only the conversation's bare prose passes `hang(16.0)`: a code block outside lists and quotes then reaches 16 px past the text on each side, its code and label on the text's edges. Full Markdown uses `prose`; the peek uses `prose.small` and the peek heading tokens. The caller owns the reading column's width, outer spacing, scrolling, and the gap below its page title.

`Tint { range: Range<usize>, active: bool }` uses UTF-8 bytes of the original source, not UTF-16 or preprocessed bytes. Invalid and empty ranges paint nothing. Endpoints inside a character expand to its boundaries, ranges crossing the cap clip, and ranges wholly beyond it disappear. Tints use `tint.note_range` or `tint.note_active` without a ring. Their local rune keys are `note-0`, `note-1`, and so on, under the caller's keyed content element. Note conversion from server UTF-16 ranges belongs to the decision screen.

`source.rs` caps each supplied content string at 2,000 source lines. A terminal newline does not add a line. The omission label is a separate element, so an unclosed fence cannot swallow it. It exposes controls, bidi controls, zero-width characters, and invisible characters decoded by rune-kit's parser. Markdown's structural LF and CRLF remain line boundaries. Tabs become `U+0009`, including in code. Rune-kit's `Rendered::source_ranges` identifies prose soft breaks, which become hard breaks without changing code or list boundaries. The same source map supplies heading, bold, and inline-code colours. Sparse edits map the caller's original note ranges into the prepared source.

`outline.rs` turns the prepared source into the blocks this module draws itself: headings, lists, quotes, code and images, around the prose rune-kit draws. A list item's or a quote's body is its source with the markers and indentation cut out, parsed again as a document of its own, so nesting needs no second Markdown renderer. A `Cut` is the pieces of the prepared source a block shows; it maps note ranges, paints and colours into the block's own text. GFM alerts are read from a quote's first line, since `source.rs` has already turned its newline into a hard break.

`render.rs` draws the outline. Gaps follow the prototype's margins, collapsed as a page collapses them: 12 px after a paragraph, list, table, code block, quote or image; `h1` 12 below its rule (6 px padding and 1 px `border.strong`); `h2` 26 above and 8 below; `h3` to `h6` 24 and 6; list items 4 apart, and a list nested in an item 4 under the item's text. The peek steps down to 8, `h1` 6 (4 px padding), `h2` 12 and 4, `h3` to `h6` 10 and 3 (`spec.md` §5.4). List markers hang in a 24 px column (18 in the peek) plus 2 px: `• ◦ ▪` by level in `fg.muted`, numerals right-aligned in `mono` `fg.alt`, or a task's 14 px box. A quote has its 3 px `border.strong` bar and its prose in italic `fg.alt`; an alert's kind word heads it in 600. Every fenced block, `diff`, `patch` and `mermaid` included, is the same square `surface.code` block with a 2 px gold rule, `mono` 13/20 (12/18 in the peek), padding 20 above, 7 below and 14 at the sides, and its language in gold `ui.small` pinned 3 px from its top and 10 from its right; in the peek the code has 5 px above it, so the label sits over the first line's end. Code scrolls sideways under a 32 px fade and is coloured by rune-kit's scanners, except the line still streaming in. An image loads nothing and is a 32 px placeholder, `image · <alt> · <host>`.

`style.rs` owns the rune-kit style for prose, the fonts of both sizes, and the syntax colours. It reads Markdown metrics and the peek's width from `t.l`, the reading measure from `t.read`, and syntax colours from `t.c`. Colours otherwise come from the supplied theme. A heading's level picks rune-kit's fourth heading slot, so `h5` (uppercase, +0.04 em) and `h6` (italic) keep their own fonts; `h5` is uppercased only where a capital takes the same bytes, so marks keep their place. Tables fit the reading measure (the peek's column in the peek) less any list or quote inset: their columns shrink to their longest word, then the table scrolls. Inline-code pills are padded 5 px (4 in the peek). Links have no opener, tasks have no handler, and images have no loader. Content never receives coral from this module. The block holding the source's end streams (`streaming(true)`), and the final unterminated source line is muted through a source highlight.

### Pinned rune-kit limits

These are unmet design rules, not substitutes for future rune-kit hooks.

| Rule | Current rendering and missing hook |
|---|---|
| 1 px table rules | Rule colours and header weight are supported, but rune-kit fixes rule thickness at 0.5 pt. |
| Literal raw HTML | Shown as typed. `content::source` escapes each `<` that opens HTML before rune-kit parses, since rune-kit drops HTML and an HTML block would swallow the prose after it. Note ranges stay mapped to the original bytes. |
| Markdown escape font | Escape backgrounds and colour are supported through highlights. Highlights cannot set a font, so Markdown escapes retain their surrounding font rather than `mono.small`. Plain-line escapes have the required font. |
| Inline-code metrics | The pill has rune's fixed radius rather than 4 px; rune-kit's prose text exposes no `span_radius`. Its font scales with the surrounding heading. |
| Wide-block edge indicators | Code has the 32 px fade. Tables scroll without one, and neither has the 2 px edge rule or the caret: whether a block is clipped is known only after layout. |
| Images inside a link or emphasis | Their alt text stays in the line, as rune-kit draws them. Only an image standing in a paragraph becomes the placeholder. |
| Reference links across blocks | Each prose block is parsed on its own, so a reference link whose definition sits in another block shows as typed. |
| Tail-only incremental work | The block holding the end streams, but the outline and preprocessing read the capped source on every build. This adapter does not promise tail-only total parsing cost. |

### Render specimen

`src/content/walkthrough.md` holds headings, nested lists, a task, a table, long Rust code, a quote, a link, an image, raw HTML and hostile characters. Render it through a page's `view` to look at it; the pure cores are tested in `line_tests.rs`, `source_tests.rs` and `outline_tests.rs` (`nix run .#test -- content::`).
