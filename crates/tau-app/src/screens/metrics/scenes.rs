use super::*;
use crate::app::{
    link,
    scenes::{Scene, on_fixture},
};
use std::sync::Arc;
use tau_client::{Fixture, Link, Mono, Now, Wall, clock::ManualClock, telemetry::Range};

pub(super) fn board(a: &mut App) {
    let f = Fixture::design();
    let wall = Wall(f.value()["now"].as_i64().unwrap());
    a.link = Link::fixture_on(
        f,
        Arc::new(ManualClock::new(Now {
            wall,
            mono: Mono(0),
        })),
    );
    on_fixture(a, Stage::Place(Place::Metrics));
}
fn chart(a: &mut App, c: Chart, from: Option<Chart>) {
    enter(a, c, from);
    link::settle(a);
    sync(a);
}
fn full(a: &mut App) {
    board(a);
    let c = Chart::new("render-core", "pi.ai.tokens");
    chart(a, c, None);
    let v = a.screens.metrics.view.as_ref().unwrap();
    let chart::Drawn::Chart(s) = chart::read(a, &v.chart, None) else {
        unreachable!()
    };
    let bucket = s
        .all
        .buckets
        .iter()
        .enumerate()
        .filter_map(|(i, b)| match b {
            crate::ui::chart::Bucket::Value(n) => Some((i, n)),
            _ => None,
        })
        .max_by(|(_, a), (_, b)| a.total_cmp(b))
        .unwrap()
        .0;
    a.screens.metrics.view.as_mut().unwrap().cursor.bucket = bucket;
    a.details_visible = true;
}
fn split(a: &mut App) {
    board(a);
    let pin = a.screens.metrics.saved.pins[0].clone();
    let mut c = pin.clone();
    c.range = Range::Week;
    chart(a, c, Some(pin));
    let v = a.screens.metrics.view.as_mut().unwrap();
    v.cursor.bucket = 70;
    v.cursor.strip = v
        .cursor
        .order
        .iter()
        .position(|v| v.as_ref().is_some_and(|v| v.label() == "claude-sonnet-4-5"))
        .unwrap();
}
pub(super) fn all() -> Vec<Scene> {
    vec![
        ("metrics-board", board),
        ("metrics-board-light", |a| {
            board(a);
            a.settings.theme = crate::theme::Variant::EmberLight
        }),
        ("metrics-board-empty", |a| {
            board(a);
            a.screens.metrics.saved.pins.clear();
            a.link.watch_metrics(wanted(a));
        }),
        ("metrics-board-no-rows", |a| {
            board(a);
            let mut with_rows = Chart::new("notes-cli", "pi.ai.tokens");
            with_rows.range = Range::Day;
            a.screens.metrics.saved.pins =
                vec![Chart::new("notes-cli", "tau.decision.wait"), with_rows];
            a.link.watch_metrics(wanted(a));
            link::settle(a);
        }),
        ("metrics-chart", full),
        ("metrics-chart-split", split),
        ("metrics-chart-histogram", |a| {
            board(a);
            let c = a.screens.metrics.saved.pins[2].clone();
            chart(a, c.clone(), Some(c))
        }),
        ("metrics-metric-picker", |a| {
            board(a);
            pickers::show(a, "chart.new")
        }),
        ("metrics-keep-picker", |a| {
            split(a);
            pickers::show(a, "chart.keep")
        }),
    ]
}
