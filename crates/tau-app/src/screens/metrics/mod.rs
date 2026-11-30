mod board;
pub mod chart;
mod pickers;
mod scenes;
#[cfg(test)]
mod tests;
mod view;

use super::{Screen, places};
use crate::{
    app::{App, Handler, Stage},
    frame::{Crumb, Place, Room},
    keys::{Ctx, Key},
    theme::Theme,
};
use chart::Chart;
use rune::{El, Tx};
use serde::{Deserialize, Serialize};
use std::collections::BTreeSet;
use tau_client::telemetry::MetricQuery;

const UNREADABLE: &str = "Pinned charts on this device couldn't be read.";
#[derive(Default, Serialize, Deserialize)]
pub struct Board {
    pub project: Option<String>,
    pub cursor: Option<Chart>,
}
#[derive(Default, Serialize, Deserialize)]
pub struct Saved {
    pub pins: Vec<Chart>,
    #[serde(default)]
    pub unpinned: Option<Chart>,
}
#[derive(Default)]
pub struct State {
    pub saved: Saved,
    pub view: Option<ChartView>,
    undo: Option<(usize, Chart)>,
    loaded: Option<String>,
    unreadable: bool,
    reveal: bool,
}
fn load(a: &mut App) {
    places::load(a);
    let url = a.link.server().url.clone();
    if a.screens.metrics.loaded == url {
        return;
    }
    let saved = if a.link.store().root().is_none() {
        Ok(serde_json::from_value(
            tau_client::Fixture::design().value()["local"]["metrics"].clone(),
        )
        .expect("fixture pins"))
    } else {
        a.link.store().try_load("metrics.json")
    };
    a.screens.metrics = State {
        loaded: url,
        ..State::default()
    };
    match saved {
        Ok(saved) => a.screens.metrics.saved = saved.unwrap_or_default(),
        Err(_) => a.screens.metrics.unreadable = true,
    }
}
fn save(a: &mut App) {
    if a.screens.metrics.unreadable {
        a.say(UNREADABLE);
        return;
    }
    if let Err(e) = a
        .link
        .store()
        .save("metrics.json", &a.screens.metrics.saved)
    {
        a.say(format!("Could not save pinned charts on this device: {e}"))
    }
}
pub fn filter(a: &mut App, project: Option<String>) {
    load(a);
    a.screens.places.metrics = Board {
        project,
        cursor: None,
    };
    places::save(a);
}
fn visible(a: &App) -> Vec<&Chart> {
    let mut groups: Vec<(&str, Vec<&Chart>)> = vec![];
    for c in &a.screens.metrics.saved.pins {
        if a.screens
            .places
            .metrics
            .project
            .as_ref()
            .is_some_and(|p| p != &c.project)
        {
            continue;
        }
        if let Some((_, pins)) = groups.iter_mut().find(|(p, _)| *p == c.project) {
            pins.push(c)
        } else {
            groups.push((&c.project, vec![c]))
        }
    }
    groups.into_iter().flat_map(|(_, pins)| pins).collect()
}
fn selected_index(a: &App, pins: &[&Chart]) -> Option<usize> {
    pins.iter()
        .position(|&c| Some(c) == a.screens.places.metrics.cursor.as_ref())
        .or_else(|| (!pins.is_empty()).then_some(0))
}
pub fn selected(a: &App) -> Option<&Chart> {
    let pins = visible(a);
    selected_index(a, &pins).map(|i| pins[i])
}
pub fn wanted(a: &App) -> BTreeSet<MetricQuery> {
    if a.stage != Stage::Place(Place::Metrics) {
        return BTreeSet::new();
    }
    if let Some(v) = &a.screens.metrics.view {
        return [v.chart.query(a)].into();
    }
    visible(a).iter().map(|c| c.query(a)).collect()
}
fn select(a: &mut App, c: Option<Chart>) {
    a.screens.places.metrics.cursor = c;
    a.screens.metrics.reveal = true;
    places::save(a);
}
fn unpin(a: &mut App) {
    let Some(c) = selected(a).cloned() else {
        return;
    };
    let rows = visible(a);
    let at = rows.iter().position(|p| **p == c).unwrap();
    let next = rows
        .get(at + 1)
        .or_else(|| at.checked_sub(1).and_then(|i| rows.get(i)))
        .map(|p| (*p).clone());
    let pins = &mut a.screens.metrics.saved.pins;
    let i = pins.iter().position(|p| *p == c).unwrap();
    pins.remove(i);
    a.say(format!("Unpinned {} {}", c.metric, c.cut().join(", ")).trim_end());
    a.screens.metrics.undo = Some((i, c));
    select(a, next);
    save(a);
}
fn restore(a: &mut App) {
    if let Some((i, c)) = a.screens.metrics.undo.take() {
        let pins = &mut a.screens.metrics.saved.pins;
        if !pins.contains(&c) {
            pins.insert(i.min(pins.len()), c.clone());
        }
        select(a, Some(c));
        save(a);
    }
}
pub fn pin(a: &mut App, c: &Chart, from: Option<&Chart>) {
    if a.screens.metrics.unreadable {
        a.say(UNREADABLE);
        return;
    }
    let saved = &mut a.screens.metrics.saved;
    if !saved.pins.contains(c) {
        if let Some(i) = saved.pins.iter().position(|p| Some(p) == from) {
            saved.pins[i] = c.clone();
            a.say("Pin updated");
        } else {
            saved.pins.push(c.clone());
            a.say("Pinned to the board");
        }
    }
    if a.screens.metrics.saved.unpinned.as_ref() == Some(c) {
        a.screens.metrics.saved.unpinned = None;
    }
    select(a, Some(c.clone()));
    save(a);
}
pub fn motion(a: &mut App, keys: &[Key], count: Option<u32>) -> bool {
    let rows = visible(a);
    if rows.is_empty() {
        return true;
    }
    let at = rows
        .iter()
        .position(|p| Some(*p) == selected(a))
        .unwrap_or(0);
    let n = count.unwrap_or(1) as usize;
    let to = if keys == [Key::char('j')] {
        at.saturating_add(n)
    } else if keys == [Key::char('k')] {
        at.saturating_sub(n)
    } else if keys == [Key::char('g'), Key::char('g')] {
        0
    } else if keys == [Key::char('G')] {
        rows.len() - 1
    } else {
        return true;
    };
    let c = rows[to.min(rows.len() - 1)].clone();
    select(a, Some(c));
    true
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct ChartView {
    pub chart: Chart,
    pub from: Option<Chart>,
    pub cursor: chart::ChartCursor,
    #[serde(skip)]
    sorted_at: Option<tau_client::Wall>,
}
fn enter(a: &mut App, c: Chart, from: Option<Chart>) {
    let cursor = chart::ChartCursor::new(&c);
    a.screens.metrics.view = Some(ChartView {
        chart: c,
        from,
        cursor,
        sorted_at: None,
    });
    a.link.watch_metrics(wanted(a));
    sync(a);
}
pub fn open_selected(a: &mut App) {
    if let Some(c) = selected(a).cloned() {
        enter(a, c.clone(), Some(c));
    }
}
pub fn remember(a: &mut App) {
    let Some(v) = &a.screens.metrics.view else {
        return;
    };
    if !a.screens.metrics.saved.pins.contains(&v.chart)
        && a.screens.metrics.saved.unpinned.as_ref() != Some(&v.chart)
    {
        a.screens.metrics.saved.unpinned = Some(v.chart.clone());
        save(a);
    }
}
fn sync(a: &mut App) -> bool {
    let Some(v) = &a.screens.metrics.view else {
        return false;
    };
    let Some(tau_client::MetricRead::Have { at, .. }) =
        a.link.server().metrics.get(&v.chart.query(a))
    else {
        return false;
    };
    if Some(*at) == v.sorted_at {
        return false;
    }
    let at = *at;
    let order = match chart::read(a, &v.chart, Some(v.cursor.clone())) {
        chart::Drawn::Chart(s) => s.order,
        _ => vec![],
    };
    let v = a.screens.metrics.view.as_mut().unwrap();
    v.sorted_at = Some(at);
    let selected = v.cursor.order.get(v.cursor.strip);
    v.cursor.strip = selected
        .and_then(|key| order.iter().position(|v| v == key))
        .unwrap_or(0);
    v.cursor.order = order;
    true
}
fn move_cursor(a: &mut App, inv: &crate::app::Invocation, tx: &mut Tx) {
    sync(a);
    let Some(v) = a.screens.metrics.view.as_mut() else {
        return;
    };
    let Some(&key) = inv.keys.last() else { return };
    let n = inv.count.unwrap_or(1) as usize;
    if key == Key::char('h') {
        v.cursor.bucket = v.cursor.bucket.saturating_sub(n)
    }
    if key == Key::char('l') {
        v.cursor.bucket = v
            .cursor
            .bucket
            .saturating_add(n)
            .min(v.chart.range.buckets() - 1)
    }
    if key == Key::char('j') {
        v.cursor.strip = v
            .cursor
            .strip
            .saturating_add(n)
            .min(v.cursor.order.len().saturating_sub(1))
    }
    if key == Key::char('k') {
        v.cursor.strip = v.cursor.strip.saturating_sub(n)
    }
    let v = a.screens.metrics.view.as_ref().unwrap();
    if let chart::Drawn::Chart(s) = chart::read(a, &v.chart, Some(v.cursor.clone())) {
        tx.announce(s.readout, rune::LiveRegion::Polite)
    }
}

pub use board::peek;

pub struct Metrics;
impl Screen for Metrics {
    fn ctx(&self, a: &App) -> Ctx {
        if a.screens.metrics.view.is_some() {
            Ctx::Chart
        } else {
            Ctx::Metrics
        }
    }
    fn globals(&self) -> Vec<(&'static str, Handler)> {
        vec![("open.metrics", |a, _, _| {
            a.show(Stage::Place(Place::Metrics))
        })]
    }
    fn commands(&self) -> Vec<(&'static str, Handler)> {
        vec![
            ("metrics.unpin", |a, inv, _| {
                if inv.applies {
                    unpin(a)
                }
            }),
            ("metrics.restore", |a, inv, _| {
                if inv.applies {
                    restore(a)
                }
            }),
            ("list.open", |a, inv, _| {
                if inv.applies {
                    open_selected(a)
                }
            }),
            ("chart.new", pickers::open),
            ("chart.metric", pickers::open),
            ("chart.range", pickers::open),
            ("chart.plot", pickers::open),
            ("chart.project", pickers::open),
            ("list.filter_project", pickers::open),
            ("chart.split", pickers::open),
            ("chart.keep", pickers::open),
            ("picker.keys", crate::floats::project_picker::keys),
            ("chart.time", move_cursor),
            ("chart.strip", move_cursor),
            ("chart.limits", |a, _, _| {
                if let Some(v) = &a.screens.metrics.view {
                    a.say(view::limits(a, &v.chart));
                }
            }),
            ("chart.pin", |a, _, _| {
                if let Some(v) = a.screens.metrics.view.clone() {
                    pin(a, &v.chart, v.from.as_ref());
                    if !a.screens.metrics.unreadable {
                        a.screens.metrics.view.as_mut().unwrap().from = Some(v.chart);
                    }
                }
            }),
        ]
    }
    fn keys(&self, a: &mut App, keys: &[Key], count: Option<u32>) -> bool {
        if !a.floats.is_empty() {
            return crate::floats::project_picker::typing(a);
        }
        a.screens.metrics.view.is_some() || motion(a, keys, count)
    }
    fn shown(&self, a: &mut App) {
        load(a);
        a.link.watch_metrics(wanted(a));
        a.link.refresh_metrics();
    }
    fn poll(&self, a: &mut App, _: f64, tx: &mut Tx) -> bool {
        if a.stage == Stage::Place(Place::Metrics) {
            if a.screens.metrics.view.is_none()
                && std::mem::take(&mut a.screens.metrics.reveal)
                && let Some(key) = board::selected_key(a)
            {
                tx.scroll_into_view(key);
            }
            a.link.watch_metrics(wanted(a));
            return sync(a);
        }
        false
    }
    fn room(&self, a: &App) -> Room {
        Room::Lift(if a.screens.metrics.view.is_none() {
            board::selected_key(a)
        } else {
            None
        })
    }
    fn has_peek(&self, a: &App) -> bool {
        a.screens.metrics.view.is_none()
    }
    fn crumbs(&self, a: &App) -> Vec<Crumb> {
        if let Some(v) = &a.screens.metrics.view {
            return vec![
                Crumb::Text("Metrics".into()),
                Crumb::Project(v.chart.project.clone()),
                Crumb::Id(v.chart.metric.clone()),
            ];
        }
        let p = &a.screens.places.metrics.project;
        let mut parts = vec![
            Crumb::Text("Metrics".into()),
            Crumb::Text(p.as_deref().unwrap_or("all projects").into()),
        ];
        if p.is_some() {
            parts.push(Crumb::ShowAll(|a| filter(a, None)))
        }
        parts
    }
    fn scenes(&self) -> Vec<crate::app::scenes::Scene> {
        scenes::all()
    }
    fn has_details(&self, a: &App) -> bool {
        a.screens.metrics.view.is_some()
    }
    fn details(&self, t: Theme, a: &App) -> El {
        view::details(t, a)
    }
    fn segments(&self, a: &App) -> Vec<crate::frame::Segment> {
        let Some(v) = &a.screens.metrics.view else {
            return vec![];
        };
        if a.screens.metrics.saved.pins.contains(&v.chart) {
            return vec![];
        }
        vec![crate::frame::Segment {
            seq: "<leader>mp",
            word: if v.from.is_some() {
                "update pin"
            } else {
                "pin"
            }
            .into(),
            kind: crate::frame::SegmentKind::Quiet,
        }]
    }
    fn anchor(&self, a: &App) -> Option<super::Anchor> {
        Some(serde_json::json!({"view":a.screens.metrics.view}))
    }
    fn land(&self, a: &mut App, anchor: &super::Anchor) {
        if let Some(part) = anchor.as_str() {
            pickers::show(a, part);
            return;
        }
        if let Ok(view) = serde_json::from_value(anchor["view"].clone()) {
            a.screens.metrics.view = view;
            a.link.watch_metrics(wanted(a));
        }
    }
    fn targets(&self, a: &App) -> Vec<super::HintTarget> {
        if a.screens.metrics.view.is_none() {
            return vec![];
        }
        ["range", "split", "keep", "plot"]
            .map(|p| super::HintTarget {
                key: format!("metric-{p}"),
                at: [0., 0.],
                within: "metric-chart",
                anchor: format!("chart.{p}").into(),
            })
            .into()
    }
    fn view(&self, t: Theme, a: &App) -> El {
        if let Some(v) = &a.screens.metrics.view {
            view::view(t, a, v)
        } else {
            board::view(t, a)
        }
    }
}
