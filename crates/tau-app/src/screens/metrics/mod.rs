mod board;
pub mod chart;
#[cfg(test)]
mod tests;

use super::{Screen, places};
use crate::{
    app::{App, Handler, Stage},
    frame::{Crumb, Place},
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
    undo: Option<(usize, Chart)>,
    loaded: Option<String>,
    unreadable: bool,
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
pub fn selected(a: &App) -> Option<&Chart> {
    let pins = visible(a);
    pins.iter()
        .copied()
        .find(|c| Some(*c) == a.screens.places.metrics.cursor.as_ref())
        .or_else(|| pins.first().copied())
}
pub fn wanted(a: &App) -> BTreeSet<MetricQuery> {
    if a.stage != Stage::Place(Place::Metrics) {
        return BTreeSet::new();
    }
    visible(a).iter().map(|c| c.query(a)).collect()
}
fn select(a: &mut App, c: Option<Chart>) {
    a.screens.places.metrics.cursor = c;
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

pub struct Metrics;
impl Screen for Metrics {
    fn ctx(&self, _: &App) -> Ctx {
        Ctx::Metrics
    }
    fn globals(&self) -> Vec<(&'static str, Handler)> {
        vec![("open.metrics", |a, _, _| {
            a.show(Stage::Place(Place::Metrics))
        })]
    }
    fn commands(&self) -> Vec<(&'static str, Handler)> {
        vec![
            ("metrics.unpin", |a, _, _| unpin(a)),
            ("metrics.restore", |a, _, _| restore(a)),
        ]
    }
    fn keys(&self, a: &mut App, keys: &[Key], count: Option<u32>) -> bool {
        motion(a, keys, count)
    }
    fn shown(&self, a: &mut App) {
        load(a);
        a.link.watch_metrics(wanted(a));
        a.link.refresh_metrics();
    }
    fn poll(&self, a: &mut App, _: f64, _: &mut Tx) -> bool {
        if a.stage == Stage::Place(Place::Metrics) {
            a.link.watch_metrics(wanted(a));
        }
        false
    }
    fn has_peek(&self, _: &App) -> bool {
        true
    }
    fn crumbs(&self, a: &App) -> Vec<Crumb> {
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
    fn view(&self, t: Theme, a: &App) -> El {
        board::view(t, a)
    }
}
