use super::chart::*;
use crate::app::{App, link, testing};
use tau_client::telemetry::{Kind, Range, Stat};

fn press(a: &mut App, seq: &str) {
    for key in crate::keys::parse_seq(seq).unwrap() {
        crate::app::input::press(a, key, false, &mut rune::Tx::default());
    }
}

#[test]
fn board_keys_unpin_and_restore_at_the_original_index_once() {
    let mut a = App::default();
    a.show(crate::app::Stage::Place(crate::frame::Place::Metrics));
    let pins = a.screens.metrics.saved.pins.clone();
    assert_eq!(pins.len(), 5);
    press(&mut a, "jx");
    assert_eq!(super::selected(&a), Some(&pins[2]));
    assert_eq!(a.screens.metrics.saved.pins.len(), 4);
    press(&mut a, "uu");
    assert_eq!(a.screens.metrics.saved.pins, pins);
    assert_eq!(super::selected(&a), Some(&pins[1]));
}

fn element<'a>(els: &'a [rune::ElementInfo], key: &str) -> &'a rune::ElementInfo {
    els.iter()
        .find(|e| e.key.as_deref() == Some(key))
        .unwrap_or_else(|| panic!("no {key} on screen"))
}

fn assert_full_pin_cursor(rt: &rune::Runtime<App>, message: &str) -> [f32; 4] {
    let els = rt.elements();
    let t = rt.state.theme();
    let pin = element(&els, "metrics-pin-0");
    let prefix = format!("{}/", pin.path);
    let content = |e: &&rune::ElementInfo| e.path.starts_with(&prefix);
    assert!(
        els.iter()
            .filter(content)
            .any(|e| e.text.as_deref() == Some(message))
    );
    let bar = els
        .iter()
        .filter(content)
        .find(|e| e.fill == t.c.state.attn)
        .unwrap();
    let [x, y, w, h] = pin.rect;
    let [bx, by, bw, bh] = bar.rect;
    assert!(
        bx >= x && by >= y && bx + bw <= x + w && by + bh <= y + h,
        "{message}: cursor bar {:?} extends outside pin {:?}",
        bar.rect,
        pin.rect
    );
    assert_eq!(pin.fill, t.c.surface.cursor_read, "{message}");
    assert_eq!(bar.rect, [x, y, 2., 76.], "{message}");
    assert_eq!(h, 76., "{message}");
    pin.rect
}

#[test]
fn a_pin_without_rows_keeps_its_cursor_above_the_next_plot() {
    let mut a = App::default();
    super::scenes::board(&mut a);
    let with_rows = a.screens.metrics.saved.pins[3].clone();
    a.screens.metrics.saved.pins = vec![Chart::new("notes-cli", "tau.decision.wait"), with_rows];
    press(&mut a, "<leader>om");
    link::settle(&mut a);
    let rt = testing::window(a);
    let els = rt.elements();
    let next = element(&els, "metrics-pin-1");
    assert!(
        els.iter()
            .any(|e| e.path.starts_with(&next.path) && e.text.as_deref() == Some("412 k tokens"))
    );
    let [_, y, _, h] = assert_full_pin_cursor(&rt, "No measurements in the last 7 days");
    assert_eq!(next.rect[1], y + h + 12.);
}

#[test]
fn pins_keep_full_cursors_when_the_link_cannot_supply_a_plot() {
    use tau_client::wire::{Outcome, Refusal, RefusalCode, Unknown};
    let refused = |code, message: &str| {
        Outcome::Refused(Refusal {
            code,
            message: message.into(),
            extra: Default::default(),
        })
    };
    for (outcome, message) in [
        (
            Some(refused(RefusalCode::Unauthorized, "Not authorized.")),
            "Not authorized.",
        ),
        (None, "Nothing received from the server yet"),
        (
            Some(Outcome::Unknown(Unknown::Timeout)),
            "No reply from the server. Asking again.",
        ),
        (
            Some(refused(
                RefusalCode::TelemetryUnavailable,
                "telemetry unavailable",
            )),
            "render-core opened without telemetry",
        ),
        (
            Some(refused(RefusalCode::UnknownProject, "unknown project")),
            "render-core is gone from the server",
        ),
        (
            Some(refused(RefusalCode::UnknownCall, "unknown call")),
            "This server has no telemetry. It may be older than this client.",
        ),
    ] {
        let setup = testing::paired(false);
        let mut a = App::launch(setup.link);
        link::settle(&mut a);
        if outcome.is_none() {
            setup
                .wire
                .silent
                .store(true, std::sync::atomic::Ordering::SeqCst);
        }
        *setup.wire.refuse.lock().unwrap() = outcome;
        a.link.refresh_catalogue();
        link::settle(&mut a);
        press(&mut a, "<Esc><leader>om");
        a.screens.metrics.saved.pins = vec![Chart::new("render-core", "pi.ai.tokens")];
        a.link.watch_metrics(super::wanted(&a));
        link::settle(&mut a);
        assert_full_pin_cursor(&testing::window(a), message);
    }
}

#[test]
fn old_places_files_keep_existing_filters_and_default_the_board() {
    let list = serde_json::json!({"project":"notes-cli","state":null,"search":"","show_hidden":false,"cursor":{"id":null}});
    let old = serde_json::json!({"conversations":list,"timeline":list,"faults":list});
    let p: crate::screens::places::State = serde_json::from_value(old).unwrap();
    assert_eq!(p.timeline.project.as_deref(), Some("notes-cli"));
    assert_eq!(p.metrics.project, None);
}

#[test]
fn an_empty_board_on_an_older_server_explains_why_a_chart_cannot_be_made() {
    use tau_client::wire::{Outcome, Refusal, RefusalCode};
    let setup = testing::paired(false);
    let mut a = App::launch(setup.link);
    link::settle(&mut a);
    *setup.wire.refuse.lock().unwrap() = Some(Outcome::Refused(Refusal {
        code: RefusalCode::UnknownCall,
        message: "unknown call".into(),
        extra: Default::default(),
    }));
    a.link.refresh_catalogue();
    link::settle(&mut a);
    a.show(crate::app::Stage::Place(crate::frame::Place::Metrics));
    let mut rt = testing::window(a);
    let msg = "This server has no telemetry. It may be older than this client.";
    assert!(rt.elements().iter().any(|e| e.text.as_deref() == Some(msg)));
    rt.update(|a, _| {
        press(a, "<leader>mn");
        assert!(a.floats.is_empty());
        assert_eq!(a.echo.as_deref(), Some(msg));
    });
}

fn assert_plot_fact(rt: &rune::Runtime<App>, expected: &str) {
    let els = rt.elements();
    let plot = element(&els, "metric-plot");
    let words: Vec<_> = els
        .iter()
        .filter(|e| e.path.starts_with(&plot.path))
        .filter_map(|e| e.text.as_deref())
        .collect();
    assert_eq!(words, ["plot", expected]);
}

#[test]
fn chart_facts_name_the_saved_plot_without_a_catalogue() {
    use tau_client::wire::{Outcome, Refusal, RefusalCode};
    let setup = testing::paired(false);
    let mut a = App::launch(setup.link);
    link::settle(&mut a);
    *setup.wire.refuse.lock().unwrap() = Some(Outcome::Refused(Refusal {
        code: RefusalCode::UnknownCall,
        message: "unknown call".into(),
        extra: Default::default(),
    }));
    a.link.refresh_catalogue();
    link::settle(&mut a);
    press(&mut a, "<Esc><leader>om");
    let default = Chart::new("render-core", "pi.ai.tokens");
    let line = Chart {
        plot: Some(Plot {
            stat: Stat::Total,
            mark: PlotMark::Line,
        }),
        ..default.clone()
    };
    a.screens.metrics.saved.pins = vec![default, line];
    press(&mut a, "<CR>");
    let mut rt = testing::window(a);
    assert!(rt.elements().iter().any(|e| e.text.as_deref()
        == Some("This server has no telemetry. It may be older than this client.")));
    assert_plot_fact(&rt, "default");
    rt.update(|a, _| press(a, "<C-o>j<CR>"));
    rt.frame(1.0);
    assert_plot_fact(&rt, "total per 2 h as a line");
}

fn open_incompatible_plot_pin() -> (App, tempfile::TempDir) {
    let (mut a, dir) = fixture();
    press(&mut a, "<Esc><leader>om");
    a.screens.metrics.saved.pins = vec![Chart {
        plot: Some(Plot {
            stat: Stat::Mean,
            mark: PlotMark::Line,
        }),
        ..Chart::new("render-core", "pi.ai.tokens")
    }];
    press(&mut a, "<CR>");
    link::settle(&mut a);
    (a, dir)
}

#[test]
fn chart_facts_say_default_when_the_saved_plot_does_not_fit_the_kind() {
    let (a, _dir) = open_incompatible_plot_pin();
    assert_plot_fact(&testing::window(a), "default: total per 2 h as bars");
}

fn picker_row_words(rt: &rune::Runtime<App>, label: &str) -> Vec<String> {
    let els = rt.elements();
    let body = element(&els, crate::ui::FLOAT_BODY);
    let row = els
        .iter()
        .find(|e| e.path.starts_with(&body.path) && e.text.as_deref() == Some(label))
        .unwrap_or_else(|| panic!("no {label} in the picker"))
        .parent;
    els.iter()
        .filter(|e| e.parent == row)
        .filter_map(|e| e.text.as_ref().filter(|s| !s.is_empty()).cloned())
        .collect()
}

#[test]
fn keep_picker_previews_the_fallback_plot_for_an_incompatible_saved_plot() {
    let (mut a, _dir) = open_incompatible_plot_pin();
    press(&mut a, "<leader>mf");
    a.float_edit().replace_text("output");
    let mut rt = testing::window(a);
    assert_eq!(picker_row_words(&rt, "output"), ["output", "223 k tokens"]);
    rt.update(|a, _| press(a, "<CR>"));
    rt.frame(1.0);
    assert!(
        rt.elements()
            .iter()
            .filter_map(|e| e.text.as_deref())
            .any(|s| s.starts_with("223 k tokens in the last 7 days where kind is output"))
    );
}

#[test]
fn plot_picker_marks_the_fallback_current_for_an_incompatible_saved_plot() {
    let (mut a, _dir) = open_incompatible_plot_pin();
    press(&mut a, "<leader>mt");
    let rt = testing::window(a);
    let default = "default: total per 2 h as bars";
    assert_eq!(picker_row_words(&rt, default), [default, "current"]);
}

#[test]
fn plot_picker_keeps_an_explicit_plot_that_equals_the_default() {
    let (mut a, _dir) = fixture();
    press(&mut a, "<Esc><leader>om");
    let explicit = Plot {
        stat: Stat::Total,
        mark: PlotMark::Bars,
    };
    a.screens.metrics.saved.pins = vec![Chart {
        plot: Some(explicit),
        ..Chart::new("render-core", "pi.ai.tokens")
    }];
    press(&mut a, "<CR>");
    link::settle(&mut a);
    press(&mut a, "<leader>mt");
    let mut rt = testing::window(a);
    let own = "total per 2 h as bars";
    let default = "default: total per 2 h as bars";
    assert_eq!(picker_row_words(&rt, own), [own, "current"]);
    assert_eq!(picker_row_words(&rt, default), [default]);
    rt.update(|a, _| press(a, "<CR>"));
    assert_eq!(
        rt.state.screens.metrics.view.as_ref().unwrap().chart.plot,
        Some(explicit)
    );
}

#[test]
fn unreadable_pins_survive_a_save_attempt_byte_for_byte() {
    let dir = tempfile::tempdir().unwrap();
    let mut a = testing::launch(dir.path(), "test");
    let path = dir.path().join("servers/test/metrics.json");
    std::fs::create_dir_all(path.parent().unwrap()).unwrap();
    std::fs::write(&path, b"not json").unwrap();
    a.show(crate::app::Stage::Place(crate::frame::Place::Metrics));
    super::pin(&mut a, &Chart::new("demo", "count"), None);
    assert_eq!(std::fs::read(path).unwrap(), b"not json");
    assert_eq!(
        a.echo.as_deref(),
        Some("Pinned charts on this device couldn't be read.")
    );
}

fn choose(a: &mut App, key: &str, query: &str) {
    press(a, key);
    assert_eq!(a.scope().ctx, crate::keys::Ctx::Picker);
    for ch in query.chars() {
        let handled = crate::app::input::press(
            a,
            crate::keys::Key::char(ch),
            false,
            &mut rune::Tx::default(),
        );
        assert!(!handled);
        let q = format!("{}{ch}", a.float_edit().text);
        a.float_edit().replace_text(q);
    }
    press(a, "<CR>");
}

#[test]
fn new_chart_split_keep_pin_and_jump_back_selects_the_new_pin() {
    let (mut a, _dir) = fixture();
    a.show(crate::app::Stage::Place(crate::frame::Place::Home));
    press(&mut a, "<leader>om");
    choose(&mut a, "<leader>pf", "render-core");
    choose(&mut a, "<leader>mn", "pi.ai.tokens");
    link::settle(&mut a);
    choose(&mut a, "<leader>mg", "model");
    choose(&mut a, "<leader>mf", "output");
    press(&mut a, "<leader>mp<C-o>");
    assert_eq!(a.scope().ctx, crate::keys::Ctx::Metrics);
    let c = super::selected(&a).unwrap();
    assert_eq!(
        (c.metric.as_str(), c.range, c.by.as_deref()),
        ("pi.ai.tokens", Range::Week, Some("model"))
    );
    assert_eq!(c.filters["kind"].label(), "output");
    assert_eq!(super::wanted(&a).len(), 1);
    press(&mut a, "<CR>hjuK");
    let v = a.screens.metrics.view.as_ref().unwrap();
    assert_eq!(v.cursor.bucket, 82);
    assert_eq!(v.cursor.strip, 1);
    assert!(a.echo.as_deref().unwrap().contains("one measurement"));
    press(&mut a, "<leader>om");
    assert_eq!(a.scope().ctx, crate::keys::Ctx::Metrics);
}

#[test]
fn unpinned_chart_leads_the_metric_picker_after_restart_and_pinning_clears_it() {
    let dir = tempfile::tempdir().unwrap();
    let launch = || {
        let mut a = testing::launch(dir.path(), "test");
        link::settle(&mut a);
        a.show(crate::app::Stage::Place(crate::frame::Place::Metrics));
        a
    };
    let mut a = launch();
    super::filter(&mut a, Some("render-core".into()));
    choose(&mut a, "<leader>mn", "pi.ai.cost");
    choose(&mut a, "<leader>mr", "last hour");
    press(&mut a, "<leader>om");
    drop(a);
    let mut a = launch();
    press(&mut a, "<leader>mn");
    let mut rt = testing::window(a);
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.text.as_deref() == Some("Not pinned"))
    );
    rt.update(|a, _| {
        press(a, "<CR><leader>mp");
        let c = &a.screens.metrics.saved.pins[0];
        assert_eq!((c.metric.as_str(), c.range), ("pi.ai.cost", Range::Hour));
        assert!(a.screens.metrics.saved.unpinned.is_none());
    });
}

#[test]
fn editing_a_pin_replaces_it_and_project_and_plot_pick_the_actual_query() {
    let mut a = App::default();
    link::settle(&mut a);
    a.show(crate::app::Stage::Place(crate::frame::Place::Metrics));
    press(&mut a, "<CR>");
    choose(&mut a, "<leader>mr", "last hour");
    choose(&mut a, "<leader>mt", "line");
    choose(&mut a, "<leader>pf", "forecasts");
    link::settle(&mut a);
    press(&mut a, "<leader>mp");
    let pins = &a.screens.metrics.saved.pins;
    assert_eq!(pins.len(), 5);
    assert_eq!(pins[0].project, "forecasts");
    assert_eq!(pins[0].plot.unwrap().mark, PlotMark::Line);
    assert_eq!(pins[0].range, Range::Hour);
    assert!(
        matches!(read(&a,&pins[0],Some(ChartCursor::new(&pins[0]))),Drawn::Line(s) if s == "No measurements of pi.ai.tokens in forecasts in the last hour.")
    );
    choose(&mut a, "<leader>mm", "tau.decision.wait");
    let v = a.screens.metrics.view.as_ref().unwrap();
    assert_eq!(v.chart.metric, "tau.decision.wait");
    assert!(v.chart.by.is_none() && v.chart.filters.is_empty() && v.chart.plot.is_none());
}

#[test]
fn unanswered_refresh_keeps_the_figure_and_labels_its_time() {
    use tau_client::wire::Outcome;
    let setup = testing::paired(false);
    let mut a = App::launch(setup.link);
    link::settle(&mut a);
    let c = Chart::new("render-core", "pi.ai.cost");
    fetch(&mut a, &c);
    *setup.wire.refuse.lock().unwrap() = Some(Outcome::Done(serde_json::json!({})));
    a.link.refresh_metrics();
    link::settle(&mut a);
    let s = drawn(&a, &c);
    let stamp = format!(
        "as of {}",
        crate::time::clock(tau_client::Wall(1794674400000))
    );
    assert_eq!(s.figure, format!("{stamp} · $14.20"));
    assert!(s.summary.ends_with(&stamp));
}

#[test]
fn narrow_peek_uses_the_board_selection_and_opens_that_pin() {
    let mut a = App::default();
    super::scenes::board(&mut a);
    a.window = [800., 600.];
    link::settle(&mut a);
    let mut rt = testing::window_at(a, [800., 600.]);
    let cursors: Vec<_> = [("K", "metrics-pin-0"), ("j", "metrics-pin-1")]
        .into_iter()
        .map(|(keys, pin)| {
            rt.update(|a, _| press(a, keys));
            rt.frame(1.0);
            assert_eq!(rt.state.scope().ctx, crate::keys::Ctx::Peek);
            let els = rt.elements();
            let pin = element(&els, pin);
            let coral: Vec<_> = els
                .iter()
                .filter(|e| {
                    e.fill == rt.state.theme().c.state.attn && e.rect[2] == 2. && e.rect[3] > 2.
                })
                .collect();
            (
                coral.len(),
                coral.first().is_some_and(|e| e.path.starts_with(&pin.path)),
            )
        })
        .collect();
    assert_eq!(
        cursors,
        [(1, true), (1, true)],
        "coral cursor after K and K j"
    );
    assert!(
        rt.elements()
            .iter()
            .filter_map(|e| e.text.as_deref())
            .any(|s| s.contains("$14.20 in the last 7 days"))
    );
    rt.update(|a, _| {
        press(a, "<CR>");
        assert_eq!(a.scope().ctx, crate::keys::Ctx::Chart);
        assert_eq!(
            a.screens.metrics.view.as_ref().unwrap().chart.metric,
            "pi.ai.cost"
        );
    });
}

#[test]
fn chart_scenes_put_the_only_plot_cursor_on_the_selected_strip_when_the_stage_has_keys() {
    for (name, side, count) in [
        ("metrics-chart-split", false, 1),
        ("metrics-chart-split", true, 0),
        ("metrics-keep-picker", false, 0),
    ] {
        let mut a = App::default();
        crate::app::scenes::all()
            .iter()
            .find(|(n, _)| *n == name)
            .expect(name)
            .1(&mut a);
        if side {
            press(&mut a, "<C-h>");
        }
        let rt = testing::window(a);
        let els = rt.elements();
        let root = els
            .iter()
            .find(|e| e.key.as_deref() == Some("metric-chart"))
            .unwrap();
        let bars: Vec<_> = els
            .iter()
            .filter(|e| e.path.starts_with(&root.path) && e.fill == rt.state.theme().c.state.attn)
            .collect();
        assert_eq!(bars.len(), count, "{name} sidebar={side}");
        if name == "metrics-keep-picker" {
            assert!(
                els.iter()
                    .any(|e| e.text.as_deref() == Some("current · 223 k tokens"))
            );
            assert!(
                els.iter()
                    .any(|e| e.text.as_deref() == Some("1.24 M tokens"))
            );
        }
        if let Some(bar) = bars.first() {
            let label = els
                .iter()
                .find(|e| e.text.as_deref() == Some("claude-sonnet-4-5"))
                .unwrap();
            assert_eq!(bar.rect[3], 2.);
            assert!((bar.rect[1] - label.rect[1]).abs() < 48.);
        }
    }
}

#[test]
fn full_chart_scene_uses_the_fixture_week_not_todays_clock() {
    let mut a = App::default();
    crate::app::scenes::all()
        .iter()
        .find(|(n, _)| *n == "metrics-chart")
        .unwrap()
        .1(&mut a);
    assert!(a.details_visible);
    let v = a.screens.metrics.view.as_ref().unwrap();
    let Drawn::Chart(s) = read(&a, &v.chart, Some(v.cursor.clone())) else {
        panic!("no measurements")
    };
    assert_eq!(s.figure, "1.24 M tokens");
    assert!(s.readout.ends_with("76.5 k tokens"));
    let els = testing::window(a).elements();
    let label = els
        .iter()
        .find(|e| e.text.as_deref() == Some("refresh"))
        .unwrap();
    let value = els
        .iter()
        .find(|e| e.text.as_deref() == Some("every 5 min"))
        .unwrap();
    assert!(value.rect[1] >= label.rect[1] + label.rect[3]);
}

#[test]
fn pin_press_selects_for_peek_without_opening_the_chart() {
    let mut a = App::default();
    a.show(crate::app::Stage::Place(crate::frame::Place::Metrics));
    link::settle(&mut a);
    let mut rt = testing::window(a);
    testing::click(&mut rt, "metrics-pin-1");
    assert_eq!(rt.state.scope().ctx, crate::keys::Ctx::Metrics);
    assert_eq!(super::selected(&rt.state).unwrap().metric, "pi.ai.cost");
}

#[test]
fn histogram_total_readout_reports_the_plotted_total_not_the_mean() {
    let (mut a, _dir) = fixture();
    let mut c: Chart =
        serde_json::from_value(testing::fixture().value()["local"]["metrics"]["pins"][2].clone())
            .unwrap();
    c.plot = Some(Plot {
        stat: Stat::Total,
        mark: PlotMark::Bars,
    });
    fetch(&mut a, &c);
    assert!(
        drawn(&a, &c)
            .readout
            .ends_with("so far 9 measurements · total 25 m")
    );
}

fn fixture() -> (App, tempfile::TempDir) {
    let setup = testing::paired(false);
    let mut app = App::launch(setup.link);
    link::settle(&mut app);
    (app, setup.dir)
}
fn fetch(app: &mut App, chart: &Chart) {
    app.link.watch_metrics([chart.query(app)].into());
    link::settle(app);
}
fn drawn(app: &App, chart: &Chart) -> Box<Shown> {
    match read(app, chart, Some(ChartCursor::new(chart))) {
        Drawn::Chart(s) => s,
        Drawn::Line(s) => panic!("{s}"),
    }
}

#[test]
fn only_additive_statistics_offer_bars() {
    for kind in [Kind::Counter, Kind::Histogram, Kind::UpDownCounter] {
        let ps = plots(kind);
        assert_eq!(ps[0], default_plot(kind));
        assert!(
            ps.iter()
                .all(|p| p.mark != PlotMark::Bars || matches!(p.stat, Stat::Total | Stat::Count))
        );
    }
}

#[test]
fn histogram_reports_all_counts_and_only_known_bucket_figures() {
    let (mut a, _dir) = fixture();
    let c: Chart =
        serde_json::from_value(testing::fixture().value()["local"]["metrics"]["pins"][2].clone())
            .unwrap();
    fetch(&mut a, &c);
    let s = drawn(&a, &c);
    assert_eq!(s.figure, "mean 2 m · max 7 m");
    assert_eq!(
        s.summary,
        "297 measurements in the last 24 hours where phase is implement, merged over every task and outcome · mean 2 m · max 7 m · min 1 m"
    );
    assert!(
        s.unknown
            .iter()
            .any(|s| s.ends_with("unknown: a measurement was not a finite number"))
    );
}

#[test]
fn net_change_is_not_a_level_and_the_cut_names_every_merged_attribute() {
    let (mut a, _dir) = fixture();
    let mut c = Chart::new("forecasts", "pi.durable.tasks.active");
    c.range = Range::Day;
    fetch(&mut a, &c);
    let s = drawn(&a, &c);
    assert_eq!(s.figure, "net +1");
    assert!(s.summary.contains("net change +1"));
    let mut tokens = Chart::new("render-core", "pi.ai.tokens");
    tokens.by = Some("model".into());
    fetch(&mut a, &tokens);
    assert_eq!(
        drawn(&a, &tokens).summary,
        "1.24 M tokens in the last 7 days, summed over every provider and kind"
    );
    press(&mut a, "<Esc><leader>om");
    a.screens.metrics.saved.pins = vec![c];
    press(&mut a, "<CR>");
    assert_plot_fact(
        &testing::window(a),
        "default: net change per 15 min as bars",
    );
}

#[test]
fn refusal_names_the_project_and_log_instead_of_claiming_it_is_empty() {
    let (mut a, _dir) = fixture();
    let c = Chart::new("scratch", "pi.ai.tokens");
    fetch(&mut a, &c);
    assert!(matches!(read(&a,&c,None), Drawn::Line(s) if s == "scratch opened without telemetry"));
    assert!(
        matches!(read(&a,&c,Some(ChartCursor::new(&c))), Drawn::Line(s) if s == "The server opened scratch without telemetry, so it keeps no metrics for it. Its log names the cause in a line that starts with tau: telemetry scratch.")
    );
}

#[test]
fn refresh_preserves_strip_identity_until_the_chart_reopens() {
    use tau_client::wire::Outcome;
    let setup = testing::paired(false);
    let now = setup.clock_now();
    let mut a = App::launch(setup.link);
    link::settle(&mut a);
    a.show(crate::app::Stage::Place(crate::frame::Place::Metrics));
    let mut c = Chart::new("render-core", "pi.ai.tokens");
    c.by = Some("model".into());
    let reply = |rows: &[(&str, i64)]| {
        Outcome::Done(
            serde_json::json!({"items":rows.iter().map(|(name,n)|serde_json::json!({"intervalMs":now.0-10000,"kind":"counter","unit":"token","count":1,"sum":n,"min":n,"max":n,"attributes":{"model":name}})).collect::<Vec<_>>() }),
        )
    };
    super::pin(&mut a, &c, None);
    *setup.wire.refuse.lock().unwrap() = Some(reply(&[("a", 20), ("b", 10)]));
    press(&mut a, "<CR>");
    link::settle(&mut a);
    press(&mut a, "j");
    let order = |a: &App| {
        let v = a.screens.metrics.view.as_ref().unwrap();
        let Drawn::Chart(s) = read(a, &v.chart, Some(v.cursor.clone())) else {
            panic!("no chart")
        };
        (
            s.strips.iter().map(|s| s.label.clone()).collect::<Vec<_>>(),
            s.strips[v.cursor.strip].label.clone(),
        )
    };
    assert_eq!(order(&a), (vec!["a".into(), "b".into()], "b".into()));
    *setup.wire.refuse.lock().unwrap() = Some(reply(&[("a", 5), ("b", 30), ("new", 50)]));
    a.link.refresh_metrics();
    link::settle(&mut a);
    assert_eq!(
        order(&a),
        (vec!["a".into(), "b".into(), "new".into()], "b".into())
    );
    press(&mut a, "<leader>om<CR>");
    assert_eq!(
        order(&a),
        (vec!["new".into(), "b".into(), "a".into()], "new".into())
    );
}
