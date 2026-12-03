//! How the start page's keys could fail:
//! - `M-p` or `M-w` opens nothing in Insert, or nothing in Normal;
//! - a moved key opens its picker in one mode only, or the key it replaced still opens it (a
//!   literal handler behind the keymap's back);
//! - the start line prints the design's key after a move, or mutes a hint whose key runs in
//!   Insert;
//! - a picker opens while a create is pending;
//! - a click on the start line's project or workflow, or on the composer's hint, does nothing, or
//!   does something while its key is off (pending, a float up, the sidebar holding the keys);
//! - a picker chosen by clicks loses the draft or moves its caret;
//! - the Workflow picker cannot refresh and select a new bare-agent model without reopening;
//! - a control reads as loose words and keys instead of one name;
//! - with no projects, `⌘⏎` is printed twice with two meanings;
//! - a pasted screenshot disappears on relaunch, replaces an existing screenshot, or cannot be removed;
//! - a screenshot on a workflow or an older host is sent as a text-only start;
//! - a failed image input loses its draft or a successful input leaves it ready to send again.

use super::*;
use crate::app::testing::{self, Spoken, click, spoken, window};
use crate::app::{commands, input, link};
use crate::keys::parse_seq;
use std::sync::atomic::Ordering;
use tau_client::outbox::{WriteCall, WriteState};
use tau_client::wire::parse_reply;

fn key(a: &mut App, seq: &str) {
    for k in parse_seq(seq).unwrap() {
        input::press(a, k, false, &mut Tx::default());
    }
}
fn run(a: &mut App, id: &str) {
    commands::run_id(a, id, &mut Tx::default());
}
fn frame(a: &mut App) {
    for _ in 0..8 {
        link::pump(a, &mut Tx::default());
    }
}
fn ready() -> App {
    let mut a = App::default();
    scenes::base(&mut a);
    a.live = true;
    a
}

#[test]
fn new_keeps_text_and_uses_the_named_project_and_insert() {
    let mut a = ready();
    a.screens.start.editor.edit.replace_text("keep me");
    a.show(Stage::Item(Item::Conversation {
        project: "notes-cli".into(),
        id: 4,
    }));
    run(&mut a, "conv.new");
    assert_eq!(a.stage, Stage::Start);
    assert_eq!(a.screens.start.editor.text(), "keep me");
    assert_eq!(a.screens.start.project.as_deref(), Some("notes-cli"));
    assert!(matches!(a.screens.start.with, Some(StartWith::Model(_))));
    assert_eq!(a.scope().mode, Mode::Insert);
}

#[test]
fn enter_is_a_newline_and_empty_start_does_nothing() {
    let mut a = ready();
    run(&mut a, "start.send");
    assert_eq!(a.screens.start.pending, None);
    key(&mut a, "<CR>");
    assert_eq!(a.screens.start.editor.text(), "\n");
    assert!(
        a.link
            .outbox()
            .entries()
            .iter()
            .all(|e| e.call != WriteCall::Create)
    );
}

#[test]
fn one_press_pins_the_submission_and_disables_edits_and_pickers() {
    let mut a = ready();
    a.screens
        .start
        .editor
        .edit
        .replace_text("the requested task");
    run(&mut a, "start.send");
    let id = a.screens.start.pending.expect("create in flight");
    let before = a.link.outbox().entries().len();
    run(&mut a, "start.send");
    key(&mut a, "<M-p><M-w><CR><Esc>");
    assert_eq!(a.link.outbox().entries().len(), before);
    assert_eq!(a.screens.start.editor.text(), "the requested task");
    assert!(a.floats.is_empty());
    let entry = a.link.outbox().get(id).unwrap();
    assert_eq!(entry.body["project"], "render-core");
    assert_eq!(entry.body["workflow"], "w1");
}

#[test]
fn repeated_command_return_never_creates() {
    let mut a = ready();
    a.screens.start.editor.edit.replace_text("task");
    input::press(
        &mut a,
        parse_seq("<D-CR>").unwrap()[0],
        true,
        &mut Tx::default(),
    );
    assert_eq!(a.screens.start.pending, None);
}

#[test]
fn successful_create_clears_draft_remembers_choice_without_stealing_stage() {
    let mut a = ready();
    a.live = true;
    a.screens.start.editor.edit.replace_text("task");
    run(&mut a, "start.send");
    a.show(Stage::Place(crate::frame::Place::Projects));
    frame(&mut a);
    assert_eq!(a.stage, Stage::Place(crate::frame::Place::Projects));
    assert!(a.screens.start.editor.text().is_empty());
    assert_eq!(
        a.screens.start.saved.last_project.as_deref(),
        Some("render-core")
    );
    assert_eq!(
        a.screens.start.saved.last_with.get("render-core"),
        Some(&StartWith::Workflow("w1".into()))
    );
    assert!(a.open.groups().iter().any(|(_, items)| items.iter().any(
        |i| matches!(i, Item::Conversation {project, id} if project == "render-core" && *id > 8)
    )));
}

#[test]
fn timeout_keeps_editable_text_and_never_sends_input() {
    let setup = testing::paired(false);
    let wire = setup.wire.clone();
    let clock = setup.clock.clone();
    let mut a = App::launch(setup.link);
    frame(&mut a);
    set_project(&mut a, "render-core".into());
    frame(&mut a);
    wire.silent.store(true, Ordering::SeqCst);
    a.screens
        .start
        .editor
        .edit
        .replace_text("keep after timeout");
    run(&mut a, "start.send");
    clock.advance(std::time::Duration::from_secs(21));
    frame(&mut a);
    assert_eq!(a.screens.start.pending, None);
    assert_eq!(a.screens.start.editor.text(), "keep after timeout");
    assert!(
        a.screens
            .start
            .failure
            .as_deref()
            .unwrap()
            .contains("a conversation may have been created")
    );
    assert!(
        a.link
            .outbox()
            .entries()
            .iter()
            .all(|e| e.call != WriteCall::Input)
    );
}

#[test]
fn options_invalid_keeps_text_and_opens_options() {
    let setup = testing::paired(false);
    let wire = setup.wire.clone();
    let mut a = App::launch(setup.link);
    frame(&mut a);
    set_project(&mut a, "render-core".into());
    frame(&mut a);
    *wire.refuse.lock().unwrap() = Some(parse_reply(
        409,
        Some("1"),
        br#"{"refused":{"code":"options_invalid","message":"invalid"}}"#,
    ));
    a.screens
        .start
        .editor
        .edit
        .replace_text("keep after refusal");
    run(&mut a, "start.send");
    frame(&mut a);
    assert_eq!(a.stage, Stage::Item(Item::Project("render-core".into())));
    assert_eq!(a.screens.start.editor.text(), "keep after refusal");
    assert!(
        a.screens
            .start
            .failure
            .as_deref()
            .unwrap()
            .contains("w1 can't start")
    );
}

fn picker(a: &mut App) -> Option<String> {
    crate::screens::top_float::<Picker>(a).map(|p| p.title.clone())
}

fn workflow_on_m_m(a: &mut App) {
    let (from, to) = (parse_seq("<M-w>").unwrap(), parse_seq("<M-m>").unwrap());
    a.settings.keymap = a
        .settings
        .keymap
        .rebind("start.workflow", &from, &to)
        .expect("M-m is free on the start page");
}

#[test]
fn the_design_keys_open_each_picker_in_insert_and_in_normal() {
    let mut a = ready();
    for mode in [Mode::Insert, Mode::Normal] {
        if mode == Mode::Normal {
            key(&mut a, "<Esc>");
        }
        assert_eq!(a.scope().mode, mode);
        key(&mut a, "<M-p>");
        assert_eq!(picker(&mut a).as_deref(), Some("Project"), "{mode:?}");
        key(&mut a, "<Esc><M-w>");
        assert_eq!(picker(&mut a).as_deref(), Some("Workflow"), "{mode:?}");
        key(&mut a, "<Esc>");
        assert!(a.floats.is_empty());
    }
}

#[test]
fn workflow_model_refresh_keeps_the_filter_and_draft_and_selects_the_new_model() {
    let setup = testing::paired(false);
    let mut a = App::launch(setup.link);
    scenes::base(&mut a);
    a.live = true;
    a.screens.start.editor.edit.replace_text("keep this draft");
    key(&mut a, "<M-w>");
    a.float_edit().replace_text("GPT-6.2");
    *setup.wire.model_refresh.lock().unwrap() = Some(testing::refreshed_models());

    key(&mut a, "<C-r>");
    frame(&mut a);
    assert_eq!(a.float_edit().text, "GPT-6.2");
    key(&mut a, "<CR>");
    assert_eq!(picker(&mut a).as_deref(), Some("Thinking"));
    key(&mut a, "<Esc>");
    assert!(a.floats.is_empty());
    assert_eq!(
        a.screens.start.with,
        Some(StartWith::Model("openai/gpt-6.2".into()))
    );
    assert_eq!(a.screens.start.editor.text(), "keep this draft");
}

#[test]
fn a_moved_workflow_key_opens_the_list_in_both_modes_and_the_old_key_opens_nothing() {
    let mut a = ready();
    workflow_on_m_m(&mut a);
    for mode in [Mode::Insert, Mode::Normal] {
        if mode == Mode::Normal {
            key(&mut a, "<Esc>");
        }
        assert_eq!(a.scope().mode, mode);
        key(&mut a, "<M-w>");
        assert!(a.floats.is_empty(), "{mode:?}: the key it replaced");
        key(&mut a, "<M-m>");
        assert_eq!(picker(&mut a).as_deref(), Some("Workflow"), "{mode:?}");
        key(&mut a, "<Esc>");
    }
}

#[test]
fn the_start_line_prints_the_key_this_device_types_lit_in_insert() {
    let mut a = ready();
    workflow_on_m_m(&mut a);
    assert_eq!(a.scope().mode, Mode::Insert);
    let lit = a.theme().c.fg.alt;
    let fonts =
        rune::text::TextSystem::new(crate::assets::fonts().unwrap(), crate::theme::FAMILIES);
    let mut rt = rune::Runtime::with_text(
        a,
        crate::app::view,
        (1512.0, 982.0),
        rune::Env::new(true, 1.0),
        fonts,
    );
    rt.frame(1.0);
    let elements = rt.elements();
    let printed = |key: &str| {
        elements
            .iter()
            .find(|e| e.text.as_deref() == Some(key))
            .map(|e| e.text_color)
    };
    assert_eq!(printed("⌥M"), Some(Some(lit)), "the moved key, lit");
    assert_eq!(printed("⌥P"), Some(Some(lit)), "the project's key, lit");
    assert_eq!(printed("⌥W"), None, "the key it replaced");
}

#[test]
fn no_picker_opens_while_a_create_is_pending_in_either_mode() {
    let mut a = ready();
    workflow_on_m_m(&mut a);
    a.screens.start.editor.edit.replace_text("task");
    run(&mut a, "start.send");
    assert!(a.screens.start.pending.is_some());
    for mode in [Mode::Insert, Mode::Normal] {
        if mode == Mode::Normal {
            key(&mut a, "<Esc>");
        }
        assert_eq!(a.scope().mode, mode);
        key(&mut a, "<M-p><M-m><M-w>");
        assert!(a.floats.is_empty(), "{mode:?}");
    }
}

#[test]
fn workflow_picker_searches_models_in_the_same_list() {
    let mut a = ready();
    key(&mut a, "<M-w>");
    a.float_edit().replace_text("son");
    key(&mut a, "<CR>");
    assert_eq!(
        a.screens.start.with,
        Some(StartWith::Model("anthropic/claude-sonnet-4-5".into()))
    );
    assert_eq!(picker(&mut a).as_deref(), Some("Thinking"));
}

fn selected(a: &mut App) -> Option<String> {
    crate::screens::top_float::<Picker>(a).and_then(|p| p.selected.clone())
}

fn bare(a: &mut App, choice: &str) {
    set_project(a, "notes-cli".into());
    a.screens.start.with = Some(StartWith::Model(choice.into()));
}

#[test]
fn a_new_bare_model_keeps_the_level_and_esc_keeps_the_model() {
    let mut a = ready();
    bare(&mut a, "anthropic/claude-sonnet-4-5:high");
    key(&mut a, "<M-w>");
    assert_eq!(
        selected(&mut a).as_deref(),
        Some("m:anthropic/claude-sonnet-4-5")
    );
    a.float_edit().replace_text("opus");
    key(&mut a, "<CR>");
    assert_eq!(
        a.screens.start.with,
        Some(StartWith::Model("anthropic/claude-opus-4-5:high".into()))
    );
    assert_eq!(picker(&mut a).as_deref(), Some("Thinking"));
    assert_eq!(selected(&mut a).as_deref(), Some("high"));
    a.float_edit().replace_text("low");
    key(&mut a, "<CR>");
    assert!(a.floats.is_empty());
    assert_eq!(
        a.screens.start.with,
        Some(StartWith::Model("anthropic/claude-opus-4-5:low".into()))
    );
    set_project(&mut a, "render-core".into());
    a.screens.start.with = Some(StartWith::Model("anthropic/claude-opus-4-5:low".into()));
    key(&mut a, "<M-w>");
    a.float_edit().replace_text("w1");
    key(&mut a, "<CR>");
    assert!(a.floats.is_empty(), "a workflow has no level");
    assert_eq!(a.screens.start.with, Some(StartWith::Workflow("w1".into())));
    key(&mut a, "<M-w>");
    a.float_edit().replace_text("haiku");
    key(&mut a, "<CR>");
    assert_eq!(selected(&mut a).as_deref(), Some("off"));
}

#[test]
fn the_start_line_names_the_level_only_when_it_thinks() {
    for (choice, name, words) in [
        (
            "anthropic/claude-sonnet-4-5:high",
            "Workflow: bare agent, claude-sonnet-4-5, thinking high, Option-W",
            Some("thinking high"),
        ),
        (
            "anthropic/claude-sonnet-4-5",
            "Workflow: bare agent, claude-sonnet-4-5, Option-W",
            None,
        ),
    ] {
        let mut a = ready();
        bare(&mut a, choice);
        let rt = window(a);
        assert_eq!(named(&spoken(&rt), "start-workflow").name, name);
        let texts: Vec<String> = rt.elements().into_iter().filter_map(|e| e.text).collect();
        assert_eq!(
            texts.iter().any(|t| t.contains("thinking")),
            words.is_some(),
            "{texts:?}"
        );
        if let Some(words) = words {
            assert!(texts.iter().any(|t| t.contains(words)), "{texts:?}");
        }
    }
}

#[test]
fn a_start_with_a_level_sets_it_and_remembers_it() {
    let mut a = ready();
    bare(&mut a, "anthropic/claude-sonnet-4-5:high");
    a.screens.start.editor.edit.replace_text("task");
    run(&mut a, "start.send");
    let create = a.screens.start.pending.expect("create in flight");
    assert_eq!(
        a.link.outbox().get(create).unwrap().body,
        serde_json::json!({"project": "notes-cli", "model": "anthropic/claude-sonnet-4-5"})
    );
    frame(&mut a);
    assert_eq!(
        a.screens.start.saved.last_with.get("notes-cli"),
        Some(&StartWith::Model("anthropic/claude-sonnet-4-5:high".into()))
    );
    let calls: Vec<_> = a.link.outbox().entries().iter().map(|e| e.call).collect();
    assert_eq!(
        calls,
        [WriteCall::Create, WriteCall::SetModel, WriteCall::Input]
    );
    let set = &a.link.outbox().entries()[1];
    assert_eq!(set.body["thinkingLevel"], "high");
    assert!(
        a.link
            .outbox()
            .entries()
            .iter()
            .all(|e| matches!(e.state, WriteState::Done { .. })),
        "{:?}",
        a.link.outbox().entries()
    );
}

#[test]
fn a_draft_stored_before_levels_still_loads() {
    let setup = testing::paired(false);
    let mut a = App::launch(setup.link);
    frame(&mut a);
    a.link
        .store()
        .save(
            "start.json",
            &serde_json::json!({
                "text": "old draft",
                "project": "notes-cli",
                "with": {"model": "anthropic/claude-opus-4-5"},
                "last_project": "notes-cli",
                "last_with": {"notes-cli": {"model": "anthropic/claude-opus-4-5"}},
            }),
        )
        .unwrap();
    a.screens.start = State::default();
    a.show(Stage::Start);
    assert_eq!(a.screens.start.editor.text(), "old draft");
    assert_eq!(
        a.screens.start.with,
        Some(StartWith::Model(ModelChoice {
            model: "anthropic/claude-opus-4-5".into(),
            thinking: ThinkingLevel::Off,
        }))
    );
    a.screens.start.with = Some(StartWith::Model("anthropic/claude-opus-4-5:max".into()));
    persist(&mut a);
    a.screens.start = State::default();
    a.show(Stage::Start);
    assert_eq!(
        a.screens.start.with,
        Some(StartWith::Model("anthropic/claude-opus-4-5:max".into()))
    );
}

#[test]
fn draft_is_serializable_and_loaded_from_the_device_store() {
    let setup = testing::paired(false);
    let mut a = App::launch(setup.link);
    frame(&mut a);
    set_project(&mut a, "notes-cli".into());
    a.screens.start.editor.edit.replace_text("persisted task");
    persist(&mut a);
    a.screens.start = State::default();
    a.show(Stage::Start);
    assert_eq!(a.screens.start.editor.text(), "persisted task");
    assert_eq!(a.screens.start.project.as_deref(), Some("notes-cli"));
}

#[test]
fn start_blockers_distinguish_missing_and_invalid_options() {
    let mut a = ready();
    scenes::scratch(&mut a);
    assert!(matches!(blocker(&a), Blocker::Options(_)));
    a.screens.start.editor.edit.replace_text("keep me");
    run(&mut a, "start.send");
    assert_eq!(a.stage, Stage::Item(Item::Project("scratch".into())));
    assert_eq!(a.screens.start.editor.text(), "keep me");
    assert!(
        a.link
            .outbox()
            .entries()
            .iter()
            .all(|e| !matches!(e.state, WriteState::Sending) || e.call != WriteCall::Create)
    );
}

fn named<'a>(nodes: &'a [Spoken], key: &str) -> &'a Spoken {
    nodes
        .iter()
        .find(|n| n.key == key)
        .unwrap_or_else(|| panic!("{key} is not in the accessibility tree"))
}

fn draft(a: &App) -> (String, usize, usize) {
    let e = &a.screens.start.editor.edit;
    (e.text.clone(), e.anchor, e.focus)
}

#[test]
fn clicks_alone_choose_a_project_and_a_workflow_and_start_keeping_the_draft() {
    let mut a = ready();
    scenes::choose_project(&mut a);
    a.screens
        .start
        .editor
        .edit
        .replace_text("Port the config loader");
    a.screens.start.editor.edit.anchor = 4;
    a.screens.start.editor.edit.focus = 4;
    let kept = draft(&a);
    let mut rt = window(a);
    click(&mut rt, "start-project");
    assert_eq!(picker(&mut rt.state).as_deref(), Some("Project"));
    click(&mut rt, "pick-notes-cli");
    assert!(rt.state.floats.is_empty(), "a click on a row chooses it");
    assert_eq!(rt.state.screens.start.project.as_deref(), Some("notes-cli"));
    assert_eq!(draft(&rt.state), kept);
    click(&mut rt, "start-workflow");
    assert_eq!(picker(&mut rt.state).as_deref(), Some("Workflow"));
    click(&mut rt, "pick-m:anthropic/claude-opus-4-5");
    assert_eq!(picker(&mut rt.state).as_deref(), Some("Thinking"));
    click(&mut rt, "pick-medium");
    assert!(rt.state.floats.is_empty());
    assert_eq!(
        rt.state.screens.start.with,
        Some(StartWith::Model("anthropic/claude-opus-4-5:medium".into()))
    );
    assert_eq!(draft(&rt.state), kept);
    click(&mut rt, "start-send");
    let id = rt.state.screens.start.pending.expect("a click starts it");
    let entry = rt.state.link.outbox().get(id).unwrap();
    assert_eq!(
        entry.body,
        serde_json::json!({"project": "notes-cli", "model": "anthropic/claude-opus-4-5"})
    );
    assert_eq!(draft(&rt.state).0, kept.0);
}

#[test]
fn a_click_on_the_hint_does_what_its_key_does_in_each_state() {
    let mut rt = window({
        let mut a = ready();
        scenes::scratch(&mut a);
        a
    });
    click(&mut rt, "start-send");
    assert_eq!(
        rt.state.stage,
        Stage::Item(Item::Project("scratch".into())),
        "set its options"
    );
    let mut rt = window({
        let mut a = ready();
        scenes::no_projects(&mut a);
        a
    });
    click(&mut rt, "start-send");
    assert!(
        matches!(
            rt.state.floats.last(),
            Some((crate::floats::Float::Screen(_), _))
        ),
        "bind a project"
    );
}

#[test]
fn the_start_controls_take_no_click_while_their_keys_are_off() {
    let pending = |a: &mut App| {
        a.screens.start.editor.edit.replace_text("task");
        run(a, "start.send");
    };
    let sidebar = |a: &mut App| {
        a.focus = crate::app::Focus::Sidebar;
        a.sidebar_cursor = a.current_row();
    };
    let float = |a: &mut App| a.open_float(crate::floats::Float::palette());
    for (why, off) in [
        ("pending", pending as fn(&mut App)),
        ("sidebar", sidebar),
        ("float", float),
    ] {
        let mut a = ready();
        off(&mut a);
        let (with, floats, outbox) = (
            a.screens.start.with.clone(),
            a.floats.len(),
            a.link.outbox().entries().len(),
        );
        let mut rt = window(a);
        click(&mut rt, "start-project");
        click(&mut rt, "start-workflow");
        if why == "sidebar" {
            click(&mut rt, "start-send");
        }
        assert_eq!(rt.state.floats.len(), floats, "{why}: no picker");
        assert_eq!(rt.state.screens.start.with, with, "{why}");
        assert_eq!(
            rt.state.link.outbox().entries().len(),
            outbox,
            "{why}: nothing sent"
        );
    }
}

#[test]
fn each_start_control_has_one_name_with_its_key_in_words() {
    let nodes = spoken(&window(ready()));
    let name = |key: &str| named(&nodes, key).name.clone();
    assert_eq!(named(&nodes, "start-project").role, "button");
    assert_eq!(name("start-project"), "Project: render-core, Option-P");
    assert_eq!(name("start-workflow"), "Workflow: w1 workflow, Option-W");
    assert_eq!(name("start-send"), "start, Command-Return");
    assert!(
        nodes
            .iter()
            .all(|n| !["w1", "workflow", "⌥P", "⌥W", "⌘"].contains(&n.name.as_str())),
        "no loose words: {nodes:?}"
    );
    let mut a = ready();
    scenes::choose_project(&mut a);
    let nodes = spoken(&window(a));
    assert_eq!(
        named(&nodes, "start-project").name,
        "Choose a project, Option-P"
    );
}

#[test]
fn a_moved_key_is_named_as_this_device_types_it() {
    let mut a = ready();
    workflow_on_m_m(&mut a);
    let nodes = spoken(&window(a));
    assert_eq!(
        named(&nodes, "start-workflow").name,
        "Workflow: w1 workflow, Option-M"
    );
}

#[test]
fn with_no_projects_the_key_is_printed_once_and_named_for_binding() {
    let mut a = ready();
    scenes::no_projects(&mut a);
    let rt = window(a);
    let texts: Vec<String> = rt.elements().into_iter().filter_map(|e| e.text).collect();
    assert_eq!(
        texts.iter().filter(|s| s.contains('⌘')).count(),
        1,
        "{texts:?}"
    );
    assert!(texts.iter().any(|s| s == "bind a project"), "{texts:?}");
    assert!(texts.iter().any(|s| s == "No projects yet"), "{texts:?}");
    assert!(!texts.iter().any(|s| s.contains("binds one")), "{texts:?}");
}

const RED_PNG: &str = "89504e470d0a1a0a0000000d49484452000000040000000308020000003b9639910000001049444154789c63f8cfc000470c383900f5310bf5357bfb820000000049454e44ae426082";
const BLUE_PNG: &str = "89504e470d0a1a0a0000000d4948445200000002000000020802000000fdd49a730000000f49444154789c636060f80f46600a0017f603fd7eeb37f30000000049454e44ae426082";
const RED_BASE64: &str = "iVBORw0KGgoAAAANSUhEUgAAAAQAAAADCAIAAAA7ljmRAAAAEElEQVR4nGP4z8AARww4OQD1MQv1NXv7ggAAAABJRU5ErkJggg==";

fn paste_png(rt: &mut rune::Runtime<App>, hex: &str) {
    let bytes = (0..hex.len())
        .step_by(2)
        .map(|i| u8::from_str_radix(&hex[i..i + 2], 16).unwrap())
        .collect::<Vec<_>>();
    rt.paste_content(
        rune::ClipboardContent::new("").with_image(rune::ClipboardImage::from_png(bytes).unwrap()),
    );
    rt.frame(0.02);
    rt.frame(0.02);
}

fn shows(rt: &rune::Runtime<App>, key: &str) -> bool {
    rt.elements()
        .iter()
        .any(|e| e.key.as_deref() == Some(key) && !e.exiting)
}

#[test]
fn screenshot_preview_is_kept_on_relaunch_and_can_be_removed_without_changing_text() {
    let setup = testing::paired(false);
    let mut rt = window(App::launch(setup.link));
    rt.paste("ordinary text");
    rt.frame(0.02);
    paste_png(&mut rt, RED_PNG);
    assert!(shows(&rt, "start-image-preview"));
    paste_png(&mut rt, BLUE_PNG);
    assert!(rt.state.echo.as_deref().unwrap().contains("Remove"));
    assert_eq!(rt.state.screens.start.editor.text(), "ordinary text");

    let url = testing::fixture().url();
    let mut rt = window(testing::launch(setup.dir.path(), &url));
    assert!(shows(&rt, "start-image-preview"));
    assert_eq!(rt.state.screens.start.editor.text(), "ordinary text");
    click(&mut rt, "start-image-remove");
    assert!(!shows(&rt, "start-image-preview"));
    let rt = window(testing::launch(setup.dir.path(), &url));
    assert!(!shows(&rt, "start-image-preview"));
    assert_eq!(rt.state.screens.start.editor.text(), "ordinary text");
}

#[test]
fn a_missing_outbox_record_does_not_acknowledge_a_saved_image_draft() {
    let setup = testing::paired(false);
    setup
        .link
        .store()
        .save(
            "start.json",
            &Saved {
                text: "Keep this review".into(),
                image: Some(PngSnapshot::try_from(RED_BASE64.to_owned()).unwrap()),
                submitted: Some(SubmittedInput {
                    input: WriteId(42),
                    conv: ConvRef::new("notes-cli", 7),
                }),
                ..Saved::default()
            },
        )
        .unwrap();
    let rt = window(App::launch(setup.link));
    assert!(shows(&rt, "start-image-preview"));
    assert_eq!(rt.state.screens.start.editor.text(), "Keep this review");
    assert!(
        rt.state
            .screens
            .start
            .failure
            .as_deref()
            .unwrap()
            .contains("#7")
    );
    assert!(rt.state.link.outbox().entries().is_empty());
}

#[test]
fn workflow_and_unadvertised_image_capability_block_start_without_dropping_the_draft() {
    let mut rt = window(ready());
    rt.paste("not a text-only start");
    rt.frame(0.02);
    paste_png(&mut rt, RED_PNG);
    click(&mut rt, "start-send");
    assert!(rt.state.echo.as_deref().unwrap().contains("bare"));
    set_project(&mut rt.state, "notes-cli".into());
    rt.invalidate();
    rt.frame(0.02);
    click(&mut rt, "start-send");
    assert!(
        rt.state
            .echo
            .as_deref()
            .unwrap()
            .contains("does not advertise")
    );
    assert!(shows(&rt, "start-image-preview"));
    assert!(rt.state.link.outbox().entries().is_empty());
}

#[test]
fn refusal_keeps_the_original_screenshot_and_acknowledgement_clears_it() {
    fn await_input(a: &mut App, expected: impl Fn(&WriteState) -> bool) {
        let deadline = std::time::Instant::now() + std::time::Duration::from_secs(3);
        loop {
            frame(a);
            if a.link
                .outbox()
                .entries()
                .iter()
                .any(|e| e.call == WriteCall::Input && expected(&e.state))
            {
                return;
            }
            assert!(std::time::Instant::now() < deadline, "input did not settle");
            std::thread::sleep(std::time::Duration::from_millis(1));
        }
    }
    let setup = testing::paired(false);
    let mut a = App::launch(setup.link);
    frame(&mut a);
    set_project(&mut a, "notes-cli".into());
    *setup.wire.model_refresh.lock().unwrap() = Some(tau_client::wire::Outcome::Done(
        serde_json::json!({"items":[{"model":"test/vision","name":"Vision","imageInput":true}]}),
    ));
    a.link.refresh_models();
    frame(&mut a);
    a.screens.start.with = Some(StartWith::Model("test/vision".into()));
    *setup.wire.input_reply.lock().unwrap() = Some(parse_reply(
        409,
        Some("1"),
        br#"{"refused":{"code":"invalid_input","message":"Test input refusal"}}"#,
    ));
    let mut rt = window(a);
    paste_png(&mut rt, RED_PNG);
    paste_png(&mut rt, BLUE_PNG);
    click(&mut rt, "start-send");
    await_input(&mut rt.state, |state| {
        matches!(state, WriteState::Refused(_))
    });
    rt.invalidate();
    rt.frame(0.02);
    assert_eq!(rt.state.stage, Stage::Start);
    assert!(shows(&rt, "start-image-preview"));
    assert!(
        rt.state
            .link
            .outbox()
            .entries()
            .iter()
            .any(|entry| entry.call == WriteCall::Input
                && matches!(entry.state, WriteState::Refused(_))
                && entry.body.to_string().contains(RED_BASE64))
    );
    *setup.wire.input_reply.lock().unwrap() = None;
    click(&mut rt, "start-send");
    await_input(&mut rt.state, |state| {
        matches!(state, WriteState::Done { .. })
    });
    assert!(matches!(
        rt.state.stage,
        Stage::Item(Item::Conversation { .. })
    ));
    assert!(
        rt.state
            .link
            .outbox()
            .entries()
            .iter()
            .any(|entry| entry.call == WriteCall::Input
                && matches!(entry.state, WriteState::Done { .. })
                && entry.body.to_string().contains(RED_BASE64))
    );
    let mut reopened = testing::launch(setup.dir.path(), &testing::fixture().url());
    frame(&mut reopened);
    let mut reopened = window(reopened);
    assert!(!shows(&reopened, "start-image-preview"));
    click(&mut reopened, "start-send");
    assert!(
        reopened
            .state
            .link
            .outbox()
            .entries()
            .iter()
            .all(|entry| !matches!(entry.state, WriteState::Sending))
    );
}

#[test]
fn files_survive_relaunch_and_an_old_host_never_starts_with_only_the_caption() {
    let setup = testing::paired(false);
    let mut a = App::launch(setup.link);
    frame(&mut a);
    set_project(&mut a, "notes-cli".into());
    a.screens.start.editor.edit.replace_text("See both");
    apply_files(
        &mut a,
        ["readme", "src/code"]
            .map(|name| AttachmentSnapshot::from_bytes(name.into(), &[0xff]).unwrap())
            .to_vec(),
    );
    run(&mut a, "start.send");
    assert!(a.link.outbox().entries().is_empty());

    let mut rt = window(testing::launch(setup.dir.path(), &testing::fixture().url()));
    click(&mut rt, "start-attachment-remove-0");
    assert_eq!(rt.state.screens.start.editor.text(), "See both");
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.text.as_deref() == Some("src/code"))
    );
    assert!(
        !rt.elements()
            .iter()
            .any(|e| e.text.as_deref() == Some("readme") && !e.exiting)
    );
}

#[test]
fn exceeding_the_count_limit_keeps_the_previous_selection_intact() {
    let mut a = ready();
    let file = AttachmentSnapshot::from_bytes("note".into(), b"note").unwrap();
    apply_files(&mut a, vec![file.clone(); 127]);
    apply_files(&mut a, vec![file; 2]);
    assert_eq!(a.screens.start.files.snapshots().len(), 127);
    assert!(a.echo.as_deref().unwrap().contains("128"));
}

#[test]
fn unavailable_and_oversize_never_create() {
    let mut a = ready();
    a.screens
        .start
        .editor
        .edit
        .replace_text("x".repeat(1024 * 1024 + 1));
    run(&mut a, "start.send");
    assert_eq!(a.echo.as_deref(), Some("Over 1 MiB · nothing was sent"));
    assert!(a.screens.start.pending.is_none());
}
