use super::{
    chart::{Chart, plot_words, plots, statistic},
    *,
};
use crate::{
    app::Invocation,
    copy::metrics::{amount, range_words},
    floats::{
        Float, Noun,
        project_picker::{Choice, Picker},
    },
    screens::ScreenId,
};
use tau_client::telemetry::{AttrValue, Range, Stat, series};

enum Take {
    Filter(Option<String>),
    NewIn(String),
    New(Chart),
    Edit(Chart),
}
struct Menu {
    title: &'static str,
    subtitle: String,
    noun: Noun,
    meta: Option<String>,
    rows: Vec<Choice>,
    takes: Vec<Take>,
    selected: Option<String>,
}
impl Menu {
    fn new(title: &'static str, subtitle: String, one: &'static str, many: &'static str) -> Self {
        Self {
            title,
            subtitle,
            noun: Noun::new(one, many),
            meta: None,
            rows: vec![],
            takes: vec![],
            selected: None,
        }
    }
    fn add(&mut self, label: &str, take: Take, current: bool) -> &mut Choice {
        let id = self.rows.len().to_string();
        if current && self.selected.is_none() {
            self.selected = Some(id.clone());
        }
        let mut row = Choice::new(id, label, "");
        if current {
            row.note = "current".into();
        }
        self.rows.push(row);
        self.takes.push(take);
        self.rows.last_mut().unwrap()
    }
    fn open(self, a: &mut App) {
        let mut p = Picker::new(
            ScreenId::Metrics,
            self.title,
            self.subtitle,
            self.noun,
            self.rows,
            self.selected,
            Box::new(move |a, id| {
                let Some(take) = id
                    .parse::<usize>()
                    .ok()
                    .and_then(|i| self.takes.into_iter().nth(i))
                else {
                    return;
                };
                match take {
                    Take::Filter(p) => filter(a, p),
                    Take::NewIn(p) => metrics(a, &p, true),
                    Take::New(c) => {
                        let from = crate::nav::here(a);
                        remember(a);
                        let pin = a
                            .screens
                            .metrics
                            .saved
                            .pins
                            .iter()
                            .find(|p| **p == c)
                            .cloned();
                        enter(a, c, pin);
                        crate::nav::left(a, from);
                    }
                    Take::Edit(c) => {
                        let Some(v) = &a.screens.metrics.view else {
                            return;
                        };
                        if v.chart == c {
                            return;
                        }
                        let bucket = (c.range == v.chart.range).then_some(v.cursor.bucket);
                        let from = v.from.clone();
                        enter(a, c, from);
                        if let Some(bucket) = bucket {
                            a.screens.metrics.view.as_mut().unwrap().cursor.bucket = bucket;
                        }
                    }
                }
            }),
        );
        p.meta = self.meta;
        a.open_float(Float::Screen(Box::new(p)));
    }
}
fn caption(c: &Chart) -> String {
    format!("{} in {} · {}", c.metric, c.project, range_words(c.range))
}
pub fn open(a: &mut App, inv: &Invocation, _: &mut Tx) {
    if inv.applies {
        show(a, &inv.command.id);
    }
}
pub fn show(a: &mut App, id: &str) {
    if matches!(id, "chart.new" | "chart.metric")
        && matches!(a.link.server().telemetry, tau_client::Known::Gone { .. })
    {
        a.say(chart::NO_TELEMETRY);
        return;
    }
    let v = a.screens.metrics.view.as_ref();
    let c = v.map(|v| &v.chart);
    match id {
        "chart.new" => {
            let p = c
                .or_else(|| selected(a))
                .map(|c| c.project.clone())
                .or_else(|| a.screens.places.metrics.project.clone())
                .or_else(|| crate::screens::start::named_project(a));
            if let Some(p) = p {
                metrics(a, &p, true)
            } else {
                projects(a, None, true)
            }
        }
        "list.filter_project" => projects(a, None, false),
        "chart.project" => projects(a, c.cloned(), false),
        "chart.metric" => {
            if let Some(c) = c {
                metrics(a, &c.project.clone(), false)
            }
        }
        _ => {
            if let Some(c) = c {
                let menu = match id {
                    "chart.range" => {
                        let mut menu = Menu::new("Range", caption(c), "range", "ranges");
                        for range in Range::ALL {
                            let mut next = c.clone();
                            next.range = range;
                            menu.add(range_words(range), Take::Edit(next), c.range == range);
                        }
                        menu
                    }
                    "chart.plot" => {
                        let mut menu = Menu::new("Plot", caption(c), "plot", "plots");
                        if let Some(kind) = c.kind(a) {
                            let saved = c.plot_in_use(Some(kind)).unwrap();
                            for p in std::iter::once(None).chain(plots(kind).into_iter().map(Some))
                            {
                                let mut next = c.clone();
                                next.plot = p;
                                let used = next.plot_in_use(Some(kind)).unwrap();
                                let is_current =
                                    used.is_default == saved.is_default && used.plot == saved.plot;
                                menu.add(
                                    &plot_words(Some(used), Some(kind), c.range),
                                    Take::Edit(next),
                                    is_current,
                                );
                            }
                        }
                        menu
                    }
                    "chart.split" => split(a, c),
                    "chart.keep" => keep(a, c),
                    _ => return,
                };
                menu.open(a);
            }
        }
    }
}
fn projects(a: &mut App, chart: Option<Chart>, new: bool) {
    let filter = !new && chart.is_none();
    let mut m = Menu::new(
        if filter { "Filter" } else { "Project" },
        chart.as_ref().map_or_else(
            || {
                if new {
                    "for a new chart".into()
                } else {
                    "Metrics".into()
                }
            },
            caption,
        ),
        "project",
        "projects",
    );
    let current = a.screens.places.metrics.project.as_deref();
    if filter {
        m.add("all projects", Take::Filter(None), current.is_none());
    }
    for p in a.link.server().projects.value().into_iter().flatten() {
        let name = p.project.to_string();
        let (take, on) = if new {
            (Take::NewIn(name.clone()), false)
        } else if let Some(c) = &chart {
            let mut next = c.clone();
            next.project = name.clone();
            (Take::Edit(next), c.project == name)
        } else {
            (Take::Filter(Some(name.clone())), current == Some(&name))
        };
        m.add(&name, take, on).project = true;
    }
    m.open(a)
}
fn metrics(a: &mut App, p: &str, new: bool) {
    let v = a.screens.metrics.view.as_ref();
    let mut m = Menu::new(
        "Metric",
        if new {
            format!("for a new chart in {p}")
        } else {
            caption(&v.unwrap().chart)
        },
        "metric",
        "metrics",
    );
    if let Some(c) = &a.screens.metrics.saved.unpinned {
        let row = m.add(&c.metric, Take::New(c.clone()), false);
        row.literal = true;
        row.group = Some("Not pinned".into());
        row.detail = c
            .cut()
            .into_iter()
            .chain([range_words(c.range).into()])
            .collect::<Vec<_>>()
            .join(" · ");
    }
    let s = a.link.server();
    if let (Some(cat), Some(project)) = (
        s.telemetry.value(),
        s.projects
            .value()
            .and_then(|ps| ps.iter().find(|project| project.project.as_str() == p)),
    ) {
        let defs = cat.for_project(project);
        for source in defs.chunk_by(|a, b| a.source == b.source) {
            let mut metrics = source.to_vec();
            metrics.sort_by_key(|d| &d.name);
            for d in metrics {
                let mut c = Chart::new(p, &d.name);
                let take = if new {
                    Take::New(c)
                } else {
                    let prev = &v.unwrap().chart;
                    if prev.metric == d.name {
                        c = prev.clone()
                    } else {
                        c.range = prev.range
                    };
                    Take::Edit(c)
                };
                let row = m.add(
                    &d.name,
                    take,
                    !new && v.is_some_and(|v| v.chart.metric == d.name),
                );
                row.group = Some(d.source.clone());
                row.literal = true;
                row.detail = d.description.clone();
                let kind = view::kind_name(d.kind);
                row.note = match d.unit.as_deref() {
                    Some("token") => format!("{kind} · tokens"),
                    Some(u) => format!("{kind} · {u}"),
                    None => format!("{kind} · no unit"),
                };
            }
        }
    }
    m.open(a)
}
struct Values {
    any: Option<f64>,
    rows: Vec<(Option<AttrValue>, Option<f64>)>,
}
fn values(a: &App, c: &Chart, key: &str, stat: Stat) -> Values {
    let mut filters = c.filters.clone();
    filters.remove(key);
    let mut values = vec![];
    if let Some(d) = c
        .def(a)
        .and_then(|d| d.attributes.iter().find(|d| d.name == key))
    {
        values.extend(d.values.iter().map(|v| (Some(v.clone()), None)));
    }
    let declared = !values.is_empty();
    let mut any = None;
    if let Some(cube) = c.cube(a) {
        let cut = series(cube, &filters, Some(key));
        any = statistic(&cut.all, stat);
        for strip in cut.strips {
            let amount = statistic(&strip.cells, stat);
            if let Some((_, figure)) = values.iter_mut().find(|(v, _)| v == &strip.value) {
                *figure = amount
            } else {
                values.push((strip.value, amount))
            }
        }
    }
    if !declared {
        values.sort_by(|a, b| {
            b.1.unwrap_or(f64::NEG_INFINITY)
                .total_cmp(&a.1.unwrap_or(f64::NEG_INFINITY))
        });
    }
    Values { any, rows: values }
}
fn split(a: &App, c: &Chart) -> Menu {
    let mut m = Menu::new("Split", caption(c), "attribute", "attributes");
    let mut next = c.clone();
    next.by = None;
    m.add("no split", Take::Edit(next), c.by.is_none());
    let stat = c
        .plot_in_use(c.kind(a))
        .map_or(Stat::Total, |p| p.plot.stat);
    for key in c.attributes(a) {
        let mut next = c.clone();
        next.filters.remove(&key);
        next.by = Some(key.clone());
        let n = values(a, c, &key, stat).rows.len();
        m.add(&key, Take::Edit(next), c.by.as_ref() == Some(&key))
            .detail = Noun::new("value", "values").count(n);
    }
    m
}
fn keep(a: &App, c: &Chart) -> Menu {
    let mut m = Menu::new("Keep only", caption(c), "value", "values");
    m.meta =
        c.by.as_ref()
            .map(|k| format!("{k} is the split, so it is not listed"));
    let stat = c
        .plot_in_use(c.kind(a))
        .map_or(Stat::Total, |p| p.plot.stat);
    let unit = if stat == Stat::Count {
        None
    } else {
        c.cube(a).and_then(|b| b.unit.as_deref())
    };
    for key in c
        .attributes(a)
        .into_iter()
        .filter(|key| c.by.as_ref() != Some(key))
    {
        let current = c.filters.get(&key);
        let mut next = c.clone();
        next.filters.remove(&key);
        let row = m.add(&format!("any {key}"), Take::Edit(next), current.is_none());
        row.group = Some(key.clone());
        let cut = values(a, c, &key, stat);
        let note = |current: bool, n: f64| {
            format!(
                "{}{}",
                if current { "current · " } else { "" },
                amount(n, unit)
            )
        };
        if let Some(n) = cut.any {
            row.note = note(current.is_none(), n);
        }
        for (v, fig) in cut.rows {
            let Some(v) = v else { continue };
            let mut next = c.clone();
            next.filters.insert(key.clone(), v.clone());
            let on = current == Some(&v);
            let row = m.add(&v.label(), Take::Edit(next), on);
            row.group = Some(key.clone());
            if let Some(n) = fig {
                row.note = note(on, n);
            }
            if on {
                m.selected = Some(row.value.clone())
            }
        }
    }
    m
}
