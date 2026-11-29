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

#[test]
fn old_places_files_keep_existing_filters_and_default_the_board() {
    let list = serde_json::json!({"project":"notes-cli","state":null,"search":"","show_hidden":false,"cursor":{"id":null}});
    let old = serde_json::json!({"conversations":list,"timeline":list,"faults":list});
    let p: crate::screens::places::State = serde_json::from_value(old).unwrap();
    assert_eq!(p.timeline.project.as_deref(), Some("notes-cli"));
    assert_eq!(p.metrics.project, None);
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

fn fixture() -> App {
    let setup = testing::paired(false);
    let mut app = App::launch(setup.link);
    link::settle(&mut app);
    app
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
    let mut a = fixture();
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
    let mut a = fixture();
    let mut c = Chart::new("forecasts", "pi.durable.tasks.active");
    c.range = Range::Day;
    fetch(&mut a, &c);
    let s = drawn(&a, &c);
    assert_eq!(s.figure, "net +1");
    assert!(s.summary.contains("net change +1"));
    assert!(s.plot_words.contains("net change"));
    let mut c = Chart::new("render-core", "pi.ai.tokens");
    c.by = Some("model".into());
    fetch(&mut a, &c);
    assert_eq!(
        drawn(&a, &c).summary,
        "1.24 M tokens in the last 7 days, summed over every provider and kind"
    );
}

#[test]
fn refusal_names_the_project_and_log_instead_of_claiming_it_is_empty() {
    let mut a = fixture();
    let c = Chart::new("scratch", "pi.ai.tokens");
    fetch(&mut a, &c);
    assert!(matches!(read(&a,&c,None), Drawn::Line(s) if s == "scratch opened without telemetry"));
    assert!(
        matches!(read(&a,&c,Some(ChartCursor::new(&c))), Drawn::Line(s) if s == "The server opened scratch without telemetry, so it keeps no metrics for it. Its log names the cause in a line that starts with tau: telemetry scratch.")
    );
}

#[test]
fn refresh_preserves_strip_identity_until_the_chart_reopens() {
    let a = Some(tau_client::telemetry::AttrValue::from_json(&"a".into()).unwrap());
    let b = Some(tau_client::telemetry::AttrValue::from_json(&"b".into()).unwrap());
    assert_eq!(
        strip_order(&[a.clone(), b.clone()], &[b.clone(), a.clone(), None]),
        vec![a.clone(), b.clone(), None]
    );
    assert_eq!(strip_order(&[], &[b.clone(), a.clone()]), vec![b, a]);
}
