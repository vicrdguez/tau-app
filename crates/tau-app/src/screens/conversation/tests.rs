//! How the conversation view could fail at its seam, the keys and the link (`spec.md` §5.5, §4.9,
//! `grammar.md` §7, §10, failure-catalogue FC4):
//! - a running conversation lacks `␣cx stop`, a failed one `␣cc continue`, an idle one prints a
//!   segment, or a segment stays on while the view's stream is down;
//! - `␣cx` sends while no run is drawn, or stays on after sending until the drawn run is gone or
//!   a new one shows; `␣cc` sends while nothing failed; a click on a segment does otherwise;
//! - `⌘⏎` sends anything but the drawn mode (steer while running, plain while idle), `M-⏎` anything
//!   but a follow-up, or either sends empty or white-space text;
//! - bare `⏎` sends, from Insert or from the composer's Normal mode;
//! - the composer keeps the text it sent, or loses a draft when `Esc Esc` leaves it;
//! - the cursor opens anywhere but the last stop, moving to a visible stop pauses follow, scrolling
//!   away leaves it on, `G` leaves it off, `]t [t ]m [m` miss tool rows or message heads;
//! - `za` or Enter leaves a fold unchanged, moves the cursor away, or `zR` or `zM` miss a row;
//! - Enter changes a non-foldable stop, or Enter or `:open` toggles while composing;
//! - `gd` in an owned conversation opens anything but its owner;
//! - `␣cm` lists other than the server's models with the current one marked, `⏎` sets another
//!   model than the one under the cursor; `␣ct` lists other than the seven levels or drops the
//!   model;
//! - the model refresh control is missing, a failure loses the rows or selection, or a retry
//!   does not make the new model selectable without reopening;
//! - `K` on a record shows anything but its `data`;
//! - the composer's caption says other than what `⌘⏎` does in the drawn state.

use rune::{KeyEvent, Tx};
use serde_json::Value;
use tau_client::shapes::ConversationState;
use tau_client::{ConvRef, EntryId, TaskId};

use super::*;
use crate::app::scenes::on_fixture;
use crate::app::testing::{click, window};
use crate::app::{Stage, input};
use crate::frame::SegmentKind;
use crate::keys::parse_seq;
use crate::open::Item as OpenItem;
use crate::ui::Badge;

fn conv(project: &str, id: u64) -> OpenItem {
    OpenItem::Conversation {
        project: project.into(),
        id,
    }
}

/// The app showing a fixture conversation, its stream live.
fn at(project: &str, id: u64) -> App {
    let mut a = App::default();
    on_fixture(&mut a, Stage::Item(conv(project, id)));
    a
}

/// Presses keys as the window does; a key the handler passes on is typed into the focused field.
fn keys(a: &mut App, seq: &str) {
    for key in parse_seq(seq).expect("keys") {
        let mut tx = Tx::default();
        if !input::press(a, key, false, &mut tx)
            && let Some(c) = key.typed()
        {
            let edit = if a.floats.is_empty() {
                composer_edit(a)
            } else {
                a.float_edit()
            };
            edit.key(
                &KeyEvent {
                    key: rune::Key::Text(c.to_string()),
                    mods: rune::Mods::default(),
                },
                None,
            );
        }
    }
}

fn typed(a: &mut App, text: &str) {
    composer_edit(a).replace_text(text);
}

fn segments_of(a: &App) -> Vec<(&'static str, String, SegmentKind)> {
    Conversation
        .segments(a)
        .into_iter()
        .map(|s| (s.seq, s.word, s.kind))
        .collect()
}

/// The writes this device made, as their bodies.
fn writes(a: &App) -> Vec<(tau_client::WriteCall, Value)> {
    a.link
        .outbox()
        .entries()
        .iter()
        .map(|e| (e.call, e.body.clone()))
        .collect()
}

fn inputs(a: &App) -> Vec<Value> {
    writes(a)
        .into_iter()
        .filter(|(c, _)| *c == tau_client::WriteCall::Input)
        .map(|(_, b)| b)
        .collect()
}

#[test]
fn a_file_draft_reopens_only_in_its_conversation_and_cannot_downgrade_to_text() {
    let setup = crate::app::testing::paired(false);
    let mut a = App::launch(setup.link);
    let here = Stage::Item(conv("notes-cli", 4));
    a.show(here.clone());
    crate::app::link::settle(&mut a);
    typed(&mut a, "read the snapshot");
    apply_files(
        &mut a,
        vec![
            tau_client::AttachmentSnapshot::from_bytes("src/main.rs".into(), &[0xff, 0x00])
                .unwrap(),
        ],
    );
    send(&mut a, InputMode::FollowUp);
    assert!(inputs(&a).is_empty());
    drop(a);

    let mut a =
        crate::app::testing::launch(setup.dir.path(), &crate::app::testing::fixture().url());
    a.show(Stage::Item(conv("render-core", 4)));
    let rt = window(a);
    assert!(
        !rt.elements()
            .iter()
            .any(|e| e.text.as_deref() == Some("src/main.rs"))
    );
    let mut a =
        crate::app::testing::launch(setup.dir.path(), &crate::app::testing::fixture().url());
    a.show(here);
    let mut rt = window(a);
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.text.as_deref() == Some("src/main.rs"))
    );
    compose(&mut rt.state);
    rt.invalidate();
    rt.frame(0.02);
    click(&mut rt, "composer-attachment-remove-0");
    assert_eq!(composer_edit(&mut rt.state).text, "read the snapshot");
}

#[test]
fn sending_two_files_as_follow_up_keeps_their_order_mode_and_conversation() {
    let mut a = App::default();
    crate::screens::start::scenes::fixture_with(&mut a, |f| {
        let calls = f["server"]["discovery"]["reply"]["refused"]["calls"]
            .as_array_mut()
            .unwrap();
        calls.extend(["putAttachment".into(), "getAttachment".into()]);
    });
    on_fixture(&mut a, Stage::Item(conv("notes-cli", 4)));
    apply_files(
        &mut a,
        ["src/main", "assets/logo"]
            .map(|name| {
                tau_client::AttachmentSnapshot::from_bytes(name.into(), name.as_bytes()).unwrap()
            })
            .to_vec(),
    );
    send(&mut a, InputMode::FollowUp);
    let writes = inputs(&a);
    assert_eq!(writes.len(), 1);
    let input = &writes[0];
    assert_eq!(input["conversation"], 4);
    assert_eq!(input["whenBusy"], "followUp");
    assert_eq!(input["attachments"][0]["name"], "src/main");
    assert_eq!(input["attachments"][1]["name"], "assets/logo");
    send(&mut a, InputMode::FollowUp);
    assert_eq!(inputs(&a), writes);
}

#[test]
fn a_running_conversation_offers_stop_a_failed_one_continue_and_an_idle_one_nothing() {
    assert_eq!(
        segments_of(&at("notes-cli", 4)),
        [("<leader>cx", "stop".to_string(), SegmentKind::Quiet)]
    );
    assert_eq!(
        segments_of(&at("render-core", 5)),
        [("<leader>cc", "continue".to_string(), SegmentKind::Quiet)]
    );
    assert!(segments_of(&at("render-core", 8)).is_empty());
}

#[test]
fn stop_is_on_only_while_the_drawn_run_is_one_not_yet_stopped() {
    let running = ConversationState::Running;
    let on = |sent| header(&running, Some(TaskId(8)), true, sent)[0].kind;
    assert_eq!(on(None), SegmentKind::Quiet);
    assert_eq!(on(Some(TaskId(8))), SegmentKind::Off, "sent for this run");
    assert_eq!(on(Some(TaskId(7))), SegmentKind::Quiet, "a new run shows");
    assert_eq!(
        header(&running, Some(TaskId(8)), false, None)[0].kind,
        SegmentKind::Off,
        "the stream is down"
    );
    let failed = ConversationState::Failed {
        reason: "model_error".into(),
    };
    assert_eq!(
        header(&failed, None, false, None)[0],
        crate::frame::Segment {
            seq: "<leader>cc",
            word: "continue".into(),
            kind: SegmentKind::Off
        }
    );
}

#[test]
fn space_cx_stops_the_drawn_run_once_and_then_reads_off() {
    let mut a = at("notes-cli", 4);
    keys(&mut a, "<leader>cx");
    let stops: Vec<_> = writes(&a)
        .into_iter()
        .filter(|(c, _)| *c == tau_client::WriteCall::Stop)
        .collect();
    assert_eq!(stops.len(), 1);
    assert_eq!(stops[0].1["conversation"], 4);
    assert_eq!(segments_of(&a)[0].2, SegmentKind::Off);
    keys(&mut a, "<leader>cx");
    assert_eq!(
        writes(&a)
            .iter()
            .filter(|(c, _)| *c == tau_client::WriteCall::Stop)
            .count(),
        1,
        "a second press sends nothing"
    );
}

#[test]
fn a_click_on_stop_does_what_space_cx_does_and_only_while_it_is_lit() {
    let stops = |a: &App| {
        writes(a)
            .iter()
            .filter(|(c, _)| *c == tau_client::WriteCall::Stop)
            .count()
    };
    let mut a = at("notes-cli", 4);
    a.focus = crate::app::Focus::Sidebar;
    a.sidebar_cursor = a.current_row();
    let mut rt = window(a);
    click(&mut rt, "segment-stop");
    assert_eq!(stops(&rt.state), 0, "muted while the sidebar has the keys");
    let mut rt = window(at("notes-cli", 4));
    click(&mut rt, "segment-stop");
    assert_eq!(stops(&rt.state), 1);
    click(&mut rt, "segment-stop");
    assert_eq!(stops(&rt.state), 1, "stop · off takes no click");
}

#[test]
fn stop_and_continue_send_nothing_where_the_drawn_state_has_no_run_or_failure() {
    let mut idle = at("render-core", 8);
    keys(&mut idle, "<leader>cx");
    keys(&mut idle, "<leader>cc");
    assert!(writes(&idle).is_empty());
    let mut running = at("notes-cli", 4);
    keys(&mut running, "<leader>cc");
    assert!(writes(&running).is_empty());
    let mut failed = at("render-core", 5);
    keys(&mut failed, "<leader>cc");
    assert_eq!(writes(&failed)[0].0, tau_client::WriteCall::Continue);
}

#[test]
fn i_writes_in_the_composer_in_insert() {
    let mut a = at("render-core", 8);
    assert_eq!(a.badge(), Badge::Normal);
    keys(&mut a, "i");
    assert_eq!(a.badge(), Badge::Insert);
    assert_eq!(a.scope().ctx, crate::keys::Ctx::Composer);
}

#[test]
fn cmd_enter_sends_the_drawn_mode_steer_while_running_and_plain_while_idle() {
    let mut running = at("notes-cli", 4);
    keys(&mut running, "i");
    typed(&mut running, "Use snapshots.");
    keys(&mut running, "<D-CR>");
    let sent = inputs(&running);
    assert_eq!(sent.len(), 1);
    assert_eq!(sent[0]["text"], "Use snapshots.");
    assert_eq!(sent[0]["whenBusy"], "steer");
    assert_eq!(
        composer_text(&running),
        "",
        "the composer empties once sent"
    );

    let mut idle = at("render-core", 8);
    keys(&mut idle, "i");
    typed(&mut idle, "Again.");
    keys(&mut idle, "<D-CR>");
    let sent = inputs(&idle);
    assert_eq!(sent.len(), 1);
    assert!(sent[0].get("whenBusy").is_none(), "{:?}", sent[0]);
}

#[test]
fn option_enter_queues_a_follow_up() {
    let mut a = at("notes-cli", 4);
    keys(&mut a, "i");
    typed(&mut a, "After this.");
    keys(&mut a, "<M-CR>");
    assert_eq!(inputs(&a)[0]["whenBusy"], "followUp");
}

#[test]
fn cmd_enter_from_the_composers_normal_mode_sends_too() {
    let mut a = at("render-core", 8);
    keys(&mut a, "i");
    typed(&mut a, "From Normal.");
    keys(&mut a, "<Esc>");
    assert_eq!(a.badge(), Badge::Normal);
    keys(&mut a, "<D-CR>");
    assert_eq!(inputs(&a).len(), 1);
}

#[test]
fn bare_enter_never_sends() {
    let mut a = at("render-core", 8);
    keys(&mut a, "i");
    typed(&mut a, "line one");
    keys(&mut a, "<CR>");
    assert!(inputs(&a).is_empty());
    assert!(composer_text(&a).contains('\n'), "a new line in Insert");
    keys(&mut a, "<Esc><CR>");
    assert!(inputs(&a).is_empty(), "nothing in Normal either");
}

#[test]
fn empty_or_white_space_text_sends_nothing() {
    let mut a = at("render-core", 8);
    keys(&mut a, "i");
    typed(&mut a, "  \n ");
    keys(&mut a, "<D-CR><M-CR>");
    assert!(inputs(&a).is_empty());
}

#[test]
fn esc_esc_returns_to_the_conversation_keeping_the_draft() {
    let mut a = at("render-core", 8);
    keys(&mut a, "i");
    typed(&mut a, "half a thought");
    keys(&mut a, "<Esc><Esc>");
    assert_eq!(a.scope().ctx, crate::keys::Ctx::Conversation);
    assert_eq!(composer_text(&a), "half a thought");
    keys(&mut a, "a");
    assert_eq!(a.badge(), Badge::Insert);
    assert_eq!(composer_text(&a), "half a thought");
}

fn cursor(a: &App) -> Option<Stop> {
    let s = shown(a).expect("a conversation");
    current_stop(a, &s)
}

fn last_stop(a: &App) -> Stop {
    let s = shown(a).expect("a conversation");
    stops(&items(a, &s)).last().cloned().expect("a stop")
}

#[test]
fn the_cursor_opens_on_the_last_stop_and_k_moves_it() {
    let mut a = at("notes-cli", 4);
    assert_eq!(cursor(&a), Some(last_stop(&a)));
    keys(&mut a, "k");
    assert_ne!(cursor(&a), Some(last_stop(&a)));
    keys(&mut a, "G");
    assert_eq!(cursor(&a), Some(last_stop(&a)));
}

fn reader_window() -> rune::Runtime<App> {
    let mut a = at("notes-cli", 4);
    a.window = [800.0, 500.0];
    let mut rt = crate::app::testing::window_at(a, [800.0, 500.0]);
    rt.on_key = Some(input::on_key);
    rt.poll = Some(crate::app::poll);
    rt.frame(0.02);
    rt
}

fn reader_key(rt: &mut rune::Runtime<App>, ch: &str) {
    rt.key(KeyEvent {
        key: rune::Key::Text(ch.into()),
        mods: Default::default(),
    });
    rt.frame(0.02);
}

fn wheel(rt: &mut rune::Runtime<App>, dy: f32) {
    let viewport = rt
        .elements()
        .into_iter()
        .find(|e| e.key.as_deref() == Some(view::TRANSCRIPT))
        .unwrap()
        .rect;
    rt.wheel(
        viewport[0] + viewport[2] / 2.,
        viewport[1] + viewport[3] / 2.,
        dy,
    );
    rt.frame(0.02);
}

#[test]
fn space_tf_pause_survives_a_switch_while_text_streams() {
    use crate::app::testing::{paired, settle, window_at};
    use serde_json::json;
    use tau_client::engine::StreamEvent;
    use tau_client::sse::Frame;

    let setup = paired(false);
    let mut a = App::launch(setup.link);
    on_fixture(&mut a, Stage::Item(conv("render-core", 7)));
    a.window = [1512., 982.];
    let mut rt = window_at(a, [1512., 982.]);
    rt.on_key = Some(input::on_key);
    rt.poll = Some(crate::app::poll);
    rt.frame(0.02);
    let grow = |rt: &mut rune::Runtime<App>, chunk: usize| {
        let text = format!("\n\nA new paragraph in chunk {chunk}.").repeat(20);
        setup
            .wire
            .deliver_to_all(StreamEvent::Frame(Frame::Ops(vec![json!([
                "a",
                [
                    "docs",
                    "pi.live",
                    "generation",
                    "message",
                    "content",
                    0,
                    "text"
                ],
                text
            ])])));
        settle(&mut rt.state.link);
        rt.invalidate();
        rt.frame(0.02);
    };

    reader_key(&mut rt, " ");
    reader_key(&mut rt, "t");
    reader_key(&mut rt, "f");
    assert!(!following(&rt.state), "␣tf pauses");
    grow(&mut rt, 1);
    rt.update(|a, _| a.show(Stage::Item(conv("notes-cli", 4))));
    rt.frame(0.02);
    rt.update(|a, _| a.show(Stage::Item(conv("render-core", 7))));
    for _ in 0..4 {
        rt.frame(0.02);
    }
    for chunk in 2..=4 {
        grow(&mut rt, chunk);
    }
    assert!(!following(&rt.state), "the pause outlives the switch");
    assert_eq!(rt.scroll_at_bottom(view::TRANSCRIPT), Some(false));
}

#[test]
fn streaming_stays_at_the_end_after_k_on_a_transcript_that_fits() {
    use crate::app::testing::{paired, settle, window_at};
    use serde_json::json;
    use tau_client::engine::StreamEvent;
    use tau_client::sse::Frame;

    let setup = paired(false);
    let mut a = App::launch(setup.link);
    on_fixture(&mut a, Stage::Item(conv("render-core", 7)));
    a.window = [1512., 982.];
    let mut rt = window_at(a, [1512., 982.]);
    rt.on_key = Some(input::on_key);
    rt.poll = Some(crate::app::poll);
    rt.frame(0.02);

    let last = last_stop(&rt.state);
    reader_key(&mut rt, "k");
    assert_ne!(cursor(&rt.state), Some(last));
    assert_eq!(rt.scroll_at_bottom(view::TRANSCRIPT), Some(true));
    wheel(&mut rt, -6000.);
    for chunk in 1..=3 {
        let text = format!("\n\nA new paragraph in chunk {chunk}.").repeat(20);
        setup
            .wire
            .deliver_to_all(StreamEvent::Frame(Frame::Ops(vec![json!([
                "a",
                [
                    "docs",
                    "pi.live",
                    "generation",
                    "message",
                    "content",
                    0,
                    "text"
                ],
                text
            ])])));
        settle(&mut rt.state.link);
        rt.invalidate();
        rt.frame(0.02);
    }
    assert_eq!(
        rt.scroll_at_bottom(view::TRANSCRIPT),
        Some(true),
        "new streamed paragraphs should stay in view"
    );
}

#[test]
fn g_lands_on_the_frame_of_the_key() {
    let mut rt = reader_window();
    wheel(&mut rt, 600.);
    assert_eq!(rt.scroll_at_bottom(view::TRANSCRIPT), Some(false));
    reader_key(&mut rt, "G");
    assert_eq!(rt.scroll_at_bottom(view::TRANSCRIPT), Some(true));
    rt.frame(0.02);
    assert!(following(&rt.state));
}

#[test]
fn k_above_the_view_pauses_follow_and_the_wheel_and_badge_resume_it() {
    let mut rt = reader_window();
    reader_key(&mut rt, "9");
    reader_key(&mut rt, "k");
    rt.frame(0.02);
    assert_eq!(rt.scroll_at_bottom(view::TRANSCRIPT), Some(false));
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_deref() == Some("conv-latest"))
    );
    wheel(&mut rt, -6000.);
    for _ in 0..3 {
        rt.frame(0.02);
    }
    assert_eq!(rt.scroll_at_bottom(view::TRANSCRIPT), Some(true));
    assert!(following(&rt.state));
    assert_eq!(cursor(&rt.state), Some(last_stop(&rt.state)));
    wheel(&mut rt, 600.);
    rt.frame(0.02);
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.text.as_deref() == Some("↓ latest"))
    );
    click(&mut rt, "conv-latest");
    for _ in 0..60 {
        rt.frame(0.02);
    }
    assert_eq!(rt.scroll_at_bottom(view::TRANSCRIPT), Some(true));
    assert!(following(&rt.state));
}

#[test]
fn switching_conversations_ignores_the_old_wheel_report_and_restores_a_held_stop() {
    let mut rt = reader_window();
    reader_key(&mut rt, "g");
    reader_key(&mut rt, "g");
    let saved = cursor(&rt.state).unwrap();
    rt.update(|a, _| {
        a.show(Stage::Item(conv("render-core", 3)));
        at_end(a, &ConvRef::new("notes-cli", 4), false);
    });
    rt.frame(0.02);
    assert!(following(&rt.state));
    rt.update(|a, _| a.show(Stage::Item(conv("notes-cli", 4))));
    for _ in 0..4 {
        rt.frame(0.02);
    }
    assert_eq!(cursor(&rt.state), Some(saved.clone()));
    let rect = |key: &str| {
        rt.elements()
            .into_iter()
            .find(|e| e.key.as_deref() == Some(key))
            .unwrap()
            .rect
    };
    let stop = rect(&saved.key());
    let view = rect(view::TRANSCRIPT);
    assert!(stop[1] >= view[1] - 1. && stop[1] + stop[3] <= view[1] + view[3] + 1.);
}

#[test]
fn space_tf_stays_paused_across_a_conversation_switch_and_end_reports() {
    let mut rt = reader_window();
    rt.update(|a, _| keys(a, "<leader>tf"));
    rt.frame(0.02);
    assert!(!following(&rt.state));
    rt.update(|a, _| a.show(Stage::Item(conv("render-core", 3))));
    rt.frame(0.02);
    rt.update(|a, _| a.show(Stage::Item(conv("notes-cli", 4))));
    for _ in 0..4 {
        rt.frame(0.02);
    }
    rt.update(|a, _| at_end(a, &ConvRef::new("notes-cli", 4), true));
    rt.frame(0.02);
    assert!(
        !following(&rt.state),
        "␣tf pauses until G, ␣tf or the badge"
    );
    rt.update(|a, _| keys(a, "<leader>tf"));
    rt.frame(0.02);
    assert!(following(&rt.state));
}

#[test]
fn tool_and_message_motions_stop_on_their_objects() {
    let mut a = at("notes-cli", 4);
    keys(&mut a, "[t");
    assert!(cursor(&a).is_some_and(|s| s.is_tool()), "{:?}", cursor(&a));
    let before = cursor(&a);
    keys(&mut a, "[t");
    assert!(cursor(&a).is_some_and(|s| s.is_tool()));
    assert_ne!(cursor(&a), before);
    keys(&mut a, "[m");
    assert!(cursor(&a).is_some_and(|s| s.is_head()), "{:?}", cursor(&a));
    keys(&mut a, "]t");
    assert!(cursor(&a).is_some_and(|s| s.is_tool()));
}

#[test]
fn za_toggles_the_row_under_the_cursor_and_zr_zm_every_row() {
    let mut a = at("notes-cli", 4);
    keys(&mut a, "[t");
    let fold = cursor(&a).expect("a stop");
    let open = |a: &App, stop: &Stop| {
        let s = shown(a).unwrap();
        foldables(&items(a, &s))
            .into_iter()
            .find(|(f, _)| f == stop)
            .map(|(_, o)| o)
    };
    let was = open(&a, &fold).expect("foldable");
    keys(&mut a, "za");
    assert_eq!(open(&a, &fold), Some(!was));
    keys(&mut a, "zR");
    let s = shown(&a).unwrap();
    assert!(foldables(&items(&a, &s)).iter().all(|(_, o)| *o));
    keys(&mut a, "zM");
    let s = shown(&a).unwrap();
    assert!(foldables(&items(&a, &s)).iter().all(|(_, o)| !*o));
}

#[test]
fn enter_toggles_each_foldable_and_keeps_the_cursor_on_it() {
    for (project, id) in [("notes-cli", 4), ("render-core", 3)] {
        let mut a = at(project, id);
        keys(&mut a, "zR");
        let rows = foldables(&items(&a, &shown(&a).unwrap()));
        assert!(!rows.is_empty());
        for (stop, _) in rows {
            let conv = shown_conv(&a).unwrap();
            a.screens.conversation.conv_mut(&conv).cursor = Some(stop.clone());
            for expected in [false, true] {
                keys(&mut a, "<CR>");
                assert_eq!(cursor(&a), Some(stop.clone()));
                assert_eq!(
                    foldables(&items(&a, &shown(&a).unwrap()))
                        .into_iter()
                        .find(|(s, _)| *s == stop),
                    Some((stop.clone(), expected))
                );
            }
        }
    }
}

#[test]
fn enter_on_text_and_enter_or_open_while_composing_leave_folds_alone() {
    let mut a = at("render-core", 3);
    keys(&mut a, "[t[t");
    let before = items(&a, &shown(&a).unwrap());
    keys(&mut a, "i<CR><Esc><CR>:open<CR>");
    assert_eq!(items(&a, &shown(&a).unwrap()), before);
    assert!(inputs(&a).is_empty());
    keys(&mut a, "<Esc>gg");
    let stop = cursor(&a);
    let before = items(&a, &shown(&a).unwrap());
    keys(&mut a, "<CR>");
    assert_eq!(cursor(&a), stop);
    assert_eq!(items(&a, &shown(&a).unwrap()), before);
}

#[test]
fn gd_in_an_owned_conversation_opens_its_owner() {
    let mut a = at("render-core", 8);
    keys(&mut a, "gd");
    assert_eq!(a.stage, Stage::Item(conv("render-core", 3)));
}

#[test]
fn space_cm_lists_the_servers_models_with_the_current_one_and_sets_the_chosen_one() {
    let mut a = at("render-core", 8);
    keys(&mut a, "<leader>cm");
    assert_eq!(a.badge(), Badge::Command);
    let picker = picker_rows(&a);
    assert!(picker.len() >= 2, "{picker:?}");
    assert_eq!(
        picker.iter().filter(|r| r.current).count(),
        1,
        "the current model is marked"
    );
    let current = picker.iter().position(|r| r.current).unwrap();
    let other = if current == 0 { 1 } else { 0 };
    let chosen = picker[other].value.clone();
    while picker_cursor(&a) != other {
        let step = if other > picker_cursor(&a) {
            "<C-j>"
        } else {
            "<C-k>"
        };
        keys(&mut a, step);
    }
    keys(&mut a, "<CR>");
    assert!(a.floats.is_empty());
    let set: Vec<_> = writes(&a)
        .into_iter()
        .filter(|(c, _)| *c == tau_client::WriteCall::SetModel)
        .collect();
    assert_eq!(set.len(), 1);
    assert_eq!(set[0].1["model"], Value::String(chosen));
}

#[test]
fn model_refresh_click_reports_failure_and_keyboard_retry_updates_the_open_picker() {
    use crate::app::{link, testing};
    use tau_client::wire::parse_reply;

    let setup = testing::paired(false);
    let mut a = App::launch(setup.link);
    on_fixture(&mut a, Stage::Item(conv("render-core", 8)));
    a.live = true;
    a.settings.motion = false;
    keys(&mut a, "<leader>cm<C-j>");
    let before = picker_rows(&a);
    let selected = before[picker_cursor(&a)].value.clone();
    assert!(!before.iter().any(|row| row.label == "GPT-6.2"));
    *setup.wire.model_refresh.lock().unwrap() = Some(parse_reply(
        404,
        Some("1"),
        br#"{"refused":{"code":"not_found","message":"model catalogue unavailable"}}"#,
    ));

    let mut rt = window(a);
    assert!(
        testing::spoken(&rt)
            .iter()
            .any(|node| { node.role == "button" && node.name.starts_with("Refresh models") })
    );
    click(&mut rt, "refresh-models");
    link::pump(&mut rt.state, &mut Tx::default());

    assert!(
        rt.state
            .echo
            .as_deref()
            .is_some_and(|e| e.contains("model catalogue unavailable"))
    );
    assert_eq!(picker_rows(&rt.state), before);
    assert_eq!(before[picker_cursor(&rt.state)].value, selected);
    assert!(writes(&rt.state).is_empty());

    *setup.wire.model_refresh.lock().unwrap() = Some(testing::refreshed_models());
    keys(&mut rt.state, "<C-r>");
    link::pump(&mut rt.state, &mut Tx::default());
    let rows = picker_rows(&rt.state);
    assert_eq!(rows[picker_cursor(&rt.state)].value, selected);
    keys(&mut rt.state, "GPT-6.2<CR>");
    let set = writes(&rt.state);
    assert_eq!(set.len(), 1);
    assert_eq!(set[0].0, tau_client::WriteCall::SetModel);
    assert_eq!(set[0].1["model"], "openai/gpt-6.2");
}

#[test]
fn thinking_picker_does_not_offer_model_refresh() {
    let mut a = at("render-core", 8);
    keys(&mut a, "<leader>ct");
    let rt = window(a);
    assert!(
        !crate::app::testing::spoken(&rt)
            .iter()
            .any(|node| { node.name.starts_with("Refresh models") })
    );
}

#[test]
fn space_ct_lists_the_seven_levels_and_keeps_the_model() {
    let mut a = at("render-core", 8);
    keys(&mut a, "<leader>ct");
    let levels: Vec<String> = picker_rows(&a).into_iter().map(|r| r.label).collect();
    assert_eq!(
        levels,
        ["off", "minimal", "low", "medium", "high", "xhigh", "max"]
    );
    keys(&mut a, "<C-j><C-j><CR>");
    let set: Vec<_> = writes(&a)
        .into_iter()
        .filter(|(c, _)| *c == tau_client::WriteCall::SetModel)
        .collect();
    assert_eq!(set[0].1["thinkingLevel"], "low");
    assert_eq!(set[0].1["model"], "anthropic/claude-sonnet-4-5");
}

#[test]
fn esc_closes_a_picker_without_a_write() {
    let mut a = at("render-core", 8);
    keys(&mut a, "<leader>cm<Esc>");
    assert!(a.floats.is_empty());
    assert!(writes(&a).is_empty());
}

#[test]
fn k_on_a_record_shows_its_data_as_json() {
    let mut a = at("render-core", 3);
    keys(&mut a, "[m");
    while !matches!(cursor(&a), Some(Stop::Head(_)))
        || !record_heads(&a).contains(cursor(&a).as_ref().unwrap())
    {
        keys(&mut a, "[m");
    }
    keys(&mut a, "K");
    let shown = record_float_text(&a).expect("the record's data");
    assert!(shown.contains("\"text\""), "{shown}");
}

fn record_heads(a: &App) -> Vec<Stop> {
    let s = shown(a).unwrap();
    items(a, &s)
        .iter()
        .filter_map(|i| match i {
            Item::Record { head, .. } => Some(Stop::Head(*head)),
            _ => None,
        })
        .collect()
}

#[test]
fn the_caption_says_what_cmd_enter_does_in_the_drawn_state() {
    let failed = ConversationState::Failed {
        reason: "model_error".into(),
    };
    assert_eq!(
        caption(&ConversationState::Idle, "claude-sonnet-4-5"),
        ("send", "starts a run on claude-sonnet-4-5".to_string())
    );
    assert_eq!(
        caption(&ConversationState::Running, "claude-sonnet-4-5"),
        (
            "steer",
            "joins this run after the current tool round".to_string()
        )
    );
    assert_eq!(
        caption(&failed, "claude-sonnet-4-5"),
        ("send", "starts a new run · the last run failed".to_string())
    );
}

#[test]
fn space_tf_toggles_follow() {
    let mut a = at("notes-cli", 4);
    keys(&mut a, "<leader>tf");
    assert!(!following(&a));
    keys(&mut a, "<leader>tf");
    assert!(following(&a));
}

#[test]
fn a_live_thought_draws_the_last_five_steps_in_order_and_the_working_phase() {
    let mut a = App::default();
    crate::screens::start::scenes::fixture_with(&mut a, |f| {
        let live = &mut f["streams"]["open notes-cli #4"]["first"]["ops"][0][1]["docs"]["pi.live"];
        live["tools"] = serde_json::json!([]);
        live["generation"] = serde_json::json!({"message":{"content":[
            {"type":"text","text":"Before my check"},
            {"type":"thinking","thinking":"**One**\n**Two**\n**Three**\n**Four**\n**Five**\n**Six**"}
        ]}});
    });
    on_fixture(&mut a, Stage::Item(conv("notes-cli", 4)));
    let rt = window(a);
    let texts: Vec<_> = rt.elements().into_iter().filter_map(|e| e.text).collect();
    for expected in ["… 1 earlier", "├─ · Two", "└─ • Six"] {
        assert!(
            texts.iter().any(|line| line == expected),
            "missing {expected}"
        );
    }
    assert!(texts.iter().any(|line| line == "· thinking"));
}

#[test]
fn the_view_names_the_conversation_it_shows() {
    let a = at("render-core", 5);
    let s = shown(&a).expect("shown");
    assert_eq!(s.conv, ConvRef::new("render-core", 5));
    assert!(s.up, "the fixture's open stream is live");
}

/// How the view could fail while its stream is down (`spec.md` §4.9): a write segment stays on,
/// the facts line claims a current state, a running count keeps counting, or `␣cx` still sends.
#[test]
fn while_the_open_stream_is_down_writes_read_off_and_the_count_stops() {
    use crate::app::testing::paired;
    use tau_client::sse::EndReason;
    let crate::app::testing::Setup {
        link, wire, clock, ..
    } = paired(false);
    let mut a = App::launch(link);
    a.screens.conversation.clock = Some(tau_client::clock::Clock::now(&clock).wall);
    on_fixture(&mut a, Stage::Item(conv("notes-cli", 4)));
    // Scenes freeze the link after setup; this test watches the stream end, so it pumps.
    a.live = true;
    assert!(shown(&a).unwrap().up);
    let _ = view::page(a.theme(), &a);
    assert!(running_count(&a).is_some(), "the drawn tool counts");
    wire.end_every_stream(EndReason::Failed);
    crate::app::link::pump(&mut a, &mut Tx::default());
    let s = shown(&a).unwrap();
    assert!(!s.up);
    assert!(s.at.is_some(), "the facts line says as of when");
    assert_eq!(segments_of(&a)[0].2, SegmentKind::Off);
    assert_eq!(running_count(&a), None, "the count stops");
    keys(&mut a, "<leader>cx");
    assert!(writes(&a).is_empty());
}

#[test]
fn moving_tracks_folds_and_unsent_inputs_but_not_the_cursor() {
    let mut a = at("notes-cli", 4);
    let before = Conversation.moving(&a);
    keys(&mut a, "[t");
    assert_eq!(Conversation.moving(&a), before);
    keys(&mut a, "za");
    let folded = Conversation.moving(&a);
    assert_ne!(folded, before);
    keys(&mut a, "i");
    typed(&mut a, "Use snapshots.");
    assert_eq!(Conversation.moving(&a), folded, "typing lands");
    keys(&mut a, "<D-CR>");
    assert_ne!(Conversation.moving(&a), folded);
}

#[test]
fn reopening_a_saved_stop_counts_only_new_messages_in_its_badge() {
    use crate::app::testing::{paired, settle};
    use tau_client::engine::StreamEvent;
    use tau_client::sse::Frame;

    let setup = paired(false);
    let mut a = App::launch(setup.link);
    a.screens
        .conversation
        .conv_mut(&ConvRef::new("notes-cli", 4))
        .cursor = Some(Stop::Head(EntryId(9)));
    on_fixture(&mut a, Stage::Item(conv("notes-cli", 4)));
    a.window = [800., 500.];
    let mut rt = crate::app::testing::window_at(a, [800., 500.]);
    rt.poll = Some(crate::app::poll);
    rt.frame(0.02);
    let badge = |rt: &rune::Runtime<App>, label: &str| {
        rt.elements()
            .iter()
            .any(|e| e.text.as_deref() == Some(label))
    };
    rt.frame(0.02);
    assert!(badge(&rt, "↓ latest"));

    let fixture = tau_client::Fixture::design();
    let updates = &fixture.value()["streams"]["open notes-cli #4"]["later"];
    let ops = [2, 3]
        .into_iter()
        .flat_map(|i| updates[i]["ops"].as_array().unwrap().iter().cloned())
        .collect();
    setup
        .wire
        .deliver_to_all(StreamEvent::Frame(Frame::Ops(ops)));
    settle(&mut rt.state.link);
    rt.invalidate();
    rt.frame(0.02);
    assert_eq!(cursor(&rt.state), Some(Stop::Head(EntryId(9))));
    assert!(
        badge(&rt, "1 new ↓"),
        "the new input counts, its preceding tool result does not"
    );
}

#[test]
fn moving_ignores_a_server_entry() {
    use crate::app::testing::{paired, settle};
    use tau_client::engine::StreamEvent;
    use tau_client::sse::Frame;
    let setup = paired(false);
    let mut a = App::launch(setup.link);
    on_fixture(&mut a, Stage::Item(conv("notes-cli", 4)));
    let before = Conversation.moving(&a);
    let count = shown(&a).unwrap().held.unwrap().entries.len();
    let fixture = tau_client::Fixture::design();
    let ops = fixture.value()["streams"]["open notes-cli #4"]["later"][2]["ops"]
        .as_array()
        .unwrap()
        .clone();
    setup
        .wire
        .deliver_to_all(StreamEvent::Frame(Frame::Ops(ops)));
    settle(&mut a.link);
    assert!(shown(&a).unwrap().held.unwrap().entries.len() > count);
    assert_eq!(Conversation.moving(&a), before);
}

#[test]
fn a_send_refused_before_leaving_keeps_the_draft_and_does_not_move() {
    let mut a = at("render-core", 8);
    keys(&mut a, "i");
    typed(&mut a, "Keep this draft.");
    a.link.forget_server();
    let before = Conversation.moving(&a);
    keys(&mut a, "<D-CR>");
    assert_eq!(composer_text(&a), "Keep this draft.");
    assert!(inputs(&a).is_empty());
    assert_eq!(Conversation.moving(&a), before);
    assert!(a.echo.as_deref().unwrap().contains("not connected"));
}

#[test]
fn a_picker_opens_on_the_current_choice() {
    let mut a = at("render-core", 8);
    keys(&mut a, "<leader>cm");
    let rows = picker_rows(&a);
    assert!(rows[picker_cursor(&a)].current, "{rows:?}");
}
