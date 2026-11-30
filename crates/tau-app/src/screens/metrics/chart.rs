use crate::{app::App, copy::metrics::*, ui::chart as ui};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use tau_client::{
    Known, MetricRead, Wall,
    telemetry::{
        AttrValue, Attrs, Bucket, Cube, Kind, MetricDef, MetricQuery, Range, Stat, series,
    },
    wire::RefusalCode,
};

pub const NO_TELEMETRY: &str = "This server has no telemetry. It may be older than this client.";

/// A question, never an answer. Equal questions identify the same pin.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Chart {
    pub project: String,
    pub metric: String,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub filters: Attrs,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub by: Option<String>,
    #[serde(default)]
    pub range: Range,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub plot: Option<Plot>,
}
impl Chart {
    pub fn new(project: &str, metric: &str) -> Self {
        Self {
            project: project.into(),
            metric: metric.into(),
            range: Range::Week,
            filters: Attrs::new(),
            by: None,
            plot: None,
        }
    }
    pub fn query(&self, app: &App) -> MetricQuery {
        MetricQuery {
            project: self.project.as_str().into(),
            metric: self.metric.clone(),
            range: self.range,
            utc_offset_min: crate::time::utc_offset_min(app.link.wall_now()),
        }
    }
    pub fn def<'a>(&self, app: &'a App) -> Option<&'a MetricDef> {
        app.link.server().telemetry.value()?.get(&self.metric)
    }
    pub fn cube<'a>(&self, app: &'a App) -> Option<&'a Cube> {
        match app.link.server().metrics.get(&self.query(app))? {
            MetricRead::Have { cube, .. } => Some(cube),
            _ => None,
        }
    }
    pub fn kind(&self, app: &App) -> Option<Kind> {
        self.cube(app)
            .and_then(|c| c.kind)
            .or_else(|| self.def(app).map(|d| d.kind))
    }
    pub(super) fn plot_in_use(&self, kind: Option<Kind>) -> Option<PlotInUse> {
        match self
            .plot
            .filter(|p| kind.is_none_or(|k| plots(k).contains(p)))
        {
            Some(plot) => Some(PlotInUse {
                plot,
                is_default: false,
            }),
            None => kind.map(|k| PlotInUse {
                plot: default_plot(k),
                is_default: true,
            }),
        }
    }
    pub fn cut(&self) -> Vec<String> {
        self.by
            .iter()
            .map(|k| format!("by {k}"))
            .chain(
                self.filters
                    .iter()
                    .map(|(k, v)| format!("{k} {}", v.label())),
            )
            .collect()
    }
    pub fn attributes(&self, app: &App) -> Vec<String> {
        let mut keys: Vec<_> = self
            .def(app)
            .into_iter()
            .flat_map(|d| d.attributes.iter().map(|a| a.name.clone()))
            .collect();
        if let Some(cube) = self.cube(app) {
            for key in cube.keys() {
                if !keys.contains(&key) {
                    keys.push(key);
                }
            }
        }
        keys
    }
}
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum PlotMark {
    Bars,
    Line,
    Band,
}
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Plot {
    pub stat: Stat,
    pub mark: PlotMark,
}
pub fn plots(kind: Kind) -> Vec<Plot> {
    use PlotMark::*;
    use Stat::*;
    let pairs: &[_] = match kind {
        Kind::Counter => &[(Total, Bars), (Total, Line), (Count, Bars)],
        Kind::Histogram => &[
            (Mean, Band),
            (Mean, Line),
            (Min, Line),
            (Max, Line),
            (Count, Bars),
            (Total, Bars),
        ],
        Kind::UpDownCounter => &[(Total, Bars), (Total, Line)],
    };
    pairs
        .iter()
        .map(|&(stat, mark)| Plot { stat, mark })
        .collect()
}
pub fn default_plot(kind: Kind) -> Plot {
    plots(kind)[0]
}
pub(super) struct PlotInUse {
    pub plot: Plot,
    pub is_default: bool,
}
pub(super) fn plot_words(used: Option<PlotInUse>, kind: Option<Kind>, range: Range) -> String {
    let Some(PlotInUse {
        plot: p,
        is_default,
    }) = used
    else {
        return "default".into();
    };
    let stat = match p.stat {
        Stat::Total if kind == Some(Kind::UpDownCounter) => "net change",
        Stat::Total => "total",
        Stat::Count => "measurements",
        Stat::Mean => "mean",
        Stat::Min => "min",
        Stat::Max => "max",
    };
    let mark = match p.mark {
        PlotMark::Band => "over min to max",
        PlotMark::Bars => "as bars",
        PlotMark::Line => "as a line",
    };
    format!(
        "{}{stat} {} {mark}",
        if is_default { "default: " } else { "" },
        bucket_words(range)
    )
}
#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct ChartCursor {
    pub bucket: usize,
    pub strip: usize,
    pub order: Vec<Option<AttrValue>>,
}
impl ChartCursor {
    pub fn new(c: &Chart) -> Self {
        Self {
            bucket: c.range.buckets() - 1,
            strip: 0,
            order: vec![],
        }
    }
}
pub enum Drawn {
    Chart(Box<Shown>),
    Line(String),
}
pub struct Track {
    pub label: String,
    pub figure: String,
    pub buckets: Vec<ui::Bucket>,
}
pub struct Shown {
    pub mark: ui::Mark,
    pub filling_from: usize,
    pub ticks: [String; 3],
    pub labels: Vec<(usize, String)>,
    pub all: Track,
    pub strips: Vec<Track>,
    pub order: Vec<Option<AttrValue>>,
    pub summary: String,
    pub figures: Vec<std::ops::Range<usize>>,
    pub figure: String,
    pub scale: String,
    pub readout: String,
    pub unknown: Vec<String>,
}
pub fn strip_order(
    old: &[Option<AttrValue>],
    sorted: &[Option<AttrValue>],
) -> Vec<Option<AttrValue>> {
    old.iter()
        .filter(|v| sorted.contains(v))
        .chain(sorted.iter().filter(|v| !old.contains(v)))
        .cloned()
        .collect()
}
fn list(words: &[String]) -> String {
    match words.split_last() {
        None => String::new(),
        Some((last, [])) => last.clone(),
        Some((last, head)) => format!("{} and {last}", head.join(", ")),
    }
}
/// Merge known cells before taking a mean. The measurement count includes even the unknown cells.
pub fn known(cells: &[Option<Bucket>]) -> (u64, Option<Bucket>) {
    (
        cells.iter().flatten().map(|b| b.count).sum(),
        cells
            .iter()
            .flatten()
            .filter(|b| b.sum.is_some() && b.min.is_some() && b.max.is_some())
            .copied()
            .reduce(Bucket::merge),
    )
}
pub fn statistic(cells: &[Option<Bucket>], stat: Stat) -> Option<f64> {
    let (n, b) = known(cells);
    if stat == Stat::Count {
        (n > 0).then_some(n as f64)
    } else {
        b.and_then(|b| stat.of(&b))
    }
}
fn amount_of(stat: Stat, b: Option<&Bucket>, unit: Option<&str>) -> String {
    b.and_then(|b| stat.of(b))
        .map(|v| amount(v, unit))
        .unwrap_or_else(|| "unknown".into())
}
fn histogram(b: Option<&Bucket>, unit: Option<&str>) -> String {
    format!(
        "mean {} · max {}",
        amount_of(Stat::Mean, b, unit),
        amount_of(Stat::Max, b, unit)
    )
}
fn net(b: Option<&Bucket>, unit: Option<&str>) -> String {
    let s = amount_of(Stat::Total, b, unit);
    if b.and_then(|b| b.sum).is_some_and(|v| v > 0.) {
        format!("+{s}")
    } else {
        s
    }
}
fn measurement(n: u64) -> String {
    format!(
        "{} measurement{}",
        amount(n as f64, None),
        if n == 1 { "" } else { "s" }
    )
}

pub fn read(app: &App, c: &Chart, cursor: Option<ChartCursor>) -> Drawn {
    let server = app.link.server();
    let q = c.query(app);
    let p = &c.project;
    let m = &c.metric;
    let range = range_words(c.range);
    let board = cursor.is_none();
    if matches!(server.telemetry, Known::Gone { .. }) {
        return Drawn::Line(NO_TELEMETRY.into());
    }
    let (cube, at, stale) = match server.metrics.get(&q) {
        Some(MetricRead::Have {
            cube,
            at,
            no_reply_since,
        }) => (cube, *at, no_reply_since.is_some()),
        Some(MetricRead::NoReply { .. }) => {
            return Drawn::Line("No reply from the server. Asking again.".into());
        }
        Some(MetricRead::Refused { code, message }) => {
            return Drawn::Line(match code {
                RefusalCode::TelemetryUnavailable if board => {
                    format!("{p} opened without telemetry")
                }
                RefusalCode::TelemetryUnavailable => format!(
                    "The server opened {p} without telemetry, so it keeps no metrics for it. Its log names the cause in a line that starts with tau: telemetry {p}."
                ),
                RefusalCode::UnknownProject => format!("{p} is gone from the server"),
                _ => message.clone(),
            });
        }
        None => return Drawn::Line(crate::screens::NOTHING_RECEIVED.into()),
    };
    let mut s = series(cube, &c.filters, c.by.as_deref());
    let Some(kind) = cube.kind.filter(|_| s.whole.is_some()) else {
        return Drawn::Line(if cube.unreadable > 0 {
            format!("{} unreadable rows", cube.unreadable)
        } else if board {
            format!("No measurements in the {range}")
        } else {
            format!("No measurements of {m} in {p} in the {range}.")
        });
    };
    let unit = cube.unit.as_deref();
    let (count, b) = known(&s.all);
    let b = b.as_ref();
    let mut fig = match kind {
        Kind::Histogram => histogram(b, unit),
        Kind::UpDownCounter => format!("net {}", net(b, unit)),
        Kind::Counter => amount_of(Stat::Total, b, unit),
    };
    let primary = match kind {
        Kind::Histogram => measurement(count),
        Kind::UpDownCounter => format!("net change {}", net(b, unit)),
        Kind::Counter => fig.clone(),
    };
    let mut summary = format!("{primary} in the {range}");
    let mut figures = Vec::from_iter(std::iter::once(0..primary.len()));
    if !c.filters.is_empty() {
        summary += &format!(
            " where {}",
            list(
                &c.filters
                    .iter()
                    .map(|(k, v)| format!("{k} is {}", v.label()))
                    .collect::<Vec<_>>()
            )
        );
    }
    let merged = list(
        &c.attributes(app)
            .into_iter()
            .filter(|k| !c.filters.contains_key(k) && c.by.as_ref() != Some(k))
            .collect::<Vec<_>>(),
    );
    if !merged.is_empty() {
        summary += &format!(
            ", {} over every {merged}",
            if kind == Kind::Histogram {
                "merged"
            } else {
                "summed"
            }
        );
    }
    if kind == Kind::Histogram {
        for (name, stat) in [("mean", Stat::Mean), ("max", Stat::Max), ("min", Stat::Min)] {
            summary += &format!(" · {name} ");
            let start = summary.len();
            summary += &amount_of(stat, b, unit);
            figures.push(start..summary.len());
        }
    }
    for note in [
        c.def(app)
            .is_none()
            .then(|| "not in the server's schemas now".into()),
        (cube.unreadable > 0).then(|| format!("{} unreadable rows", cube.unreadable)),
        stale.then(|| format!("as of {}", crate::time::clock(at))),
    ]
    .into_iter()
    .flatten()
    {
        summary += &format!(" · {note}");
        fig = format!("{note} · {fig}");
    }
    let plot = c.plot_in_use(Some(kind)).unwrap().plot;
    let unit = if plot.stat == Stat::Count { None } else { unit };
    let signed = kind == Kind::UpDownCounter;
    let mark = match plot.mark {
        PlotMark::Bars if signed => ui::Mark::SignedBars,
        PlotMark::Bars => ui::Mark::Bars,
        PlotMark::Band => ui::Mark::Band,
        PlotMark::Line => ui::Mark::Line { signed },
    };
    let largest = |cells: &[Option<Bucket>]| {
        cells
            .iter()
            .flatten()
            .filter_map(|b| {
                if plot.mark == PlotMark::Band {
                    b.max
                } else {
                    plot.stat.of(b)
                }
            })
            .map(f64::abs)
            .fold(0., f64::max)
    };
    let scale = |v| scale_top(v, unit);
    let all_top = scale(largest(&s.all));
    let top = if c.by.is_none() {
        all_top
    } else {
        scale(
            s.strips
                .iter()
                .map(|s| largest(&s.cells))
                .fold(0., f64::max),
        )
    };
    let track = |label: String, figure: String, cells: &[Option<Bucket>], top: f64| Track {
        label,
        figure,
        buckets: cells
            .iter()
            .map(|b| {
                let Some(b) = b else { return ui::Bucket::Gap };
                let frac = |v: f64| (v / top) as f32;
                if plot.mark == PlotMark::Band {
                    match (b.min, Stat::Mean.of(b), b.max) {
                        (Some(l), Some(m), Some(h)) => ui::Bucket::Band {
                            min: frac(l),
                            mean: frac(m),
                            max: frac(h),
                        },
                        _ => ui::Bucket::Unknown,
                    }
                } else {
                    plot.stat
                        .of(b)
                        .map_or(ui::Bucket::Unknown, |v| ui::Bucket::Value(frac(v)))
                }
            })
            .collect(),
    };
    let whole = |cells: &[Option<Bucket>]| statistic(cells, plot.stat);
    s.strips.sort_by(|a, b| {
        whole(&b.cells)
            .unwrap_or(f64::NEG_INFINITY)
            .total_cmp(&whole(&a.cells).unwrap_or(f64::NEG_INFINITY))
    });
    let sorted: Vec<_> = s.strips.iter().map(|s| s.value.clone()).collect();
    let cur = cursor.unwrap_or_else(|| ChartCursor::new(c));
    let order = strip_order(&cur.order, &sorted);
    s.strips
        .sort_by_key(|s| order.iter().position(|v| v == &s.value));
    let strips: Vec<_> = s
        .strips
        .iter()
        .map(|s| {
            track(
                s.value
                    .as_ref()
                    .map_or_else(|| "not set".into(), AttrValue::label),
                whole(&s.cells).map_or_else(|| "unknown".into(), |v| figure(v, unit)),
                &s.cells,
                top,
            )
        })
        .collect();
    let all = track(String::new(), fig.clone(), &s.all, all_top);
    let i = cur.bucket.min(cube.buckets - 1);
    let span = |i: usize| {
        let start = cube.start.0 + cube.width_ms * i as i64;
        bucket_span(
            Wall(start),
            Wall(start + cube.width_ms),
            at,
            q.utc_offset_min,
            i >= cube.settled,
        )
    };
    let describe = |b: Option<&Bucket>| match b {
        None => "no measurements".into(),
        Some(b) if plot.stat == Stat::Count => measurement(b.count),
        Some(b) if kind == Kind::Histogram => {
            let value = match plot.stat {
                Stat::Mean => histogram(Some(b), unit),
                stat => format!(
                    "{} {}",
                    match stat {
                        Stat::Min => "min",
                        Stat::Max => "max",
                        _ => "total",
                    },
                    amount_of(stat, Some(b), unit)
                ),
            };
            format!("{} · {value}", measurement(b.count))
        }
        b => amount_of(plot.stat, b, unit),
    };
    let value = describe(s.all[i].as_ref());
    let value = if !board
        && let (Some(by), Some(s), Some(t)) =
            (&c.by, s.strips.get(cur.strip), strips.get(cur.strip))
    {
        format!(
            "{} {} · every {by} {value}",
            t.label,
            describe(s.cells[i].as_ref())
        )
    } else {
        value
    };
    let readout = format!(
        "{} · {}{value}",
        span(i),
        if i >= cube.settled { "so far " } else { "" }
    );
    let unknown = s
        .all
        .iter()
        .enumerate()
        .filter(|(_, b)| b.is_some_and(|b| b.min.is_none() || b.max.is_none() || b.sum.is_none()))
        .map(|(i, _)| {
            format!(
                "{} · unknown: a measurement was not a finite number",
                span(i)
            )
        })
        .collect();
    let ticks = [
        tick(top, unit),
        tick(if signed { 0. } else { top / 2. }, unit),
        tick(if signed { -top } else { 0. }, unit),
    ];
    let scale = format!(
        "{} to {} {}",
        ticks[2],
        if unit == Some("token") {
            format!("{} tokens", ticks[0])
        } else {
            amount(top, unit)
        },
        bucket_words(c.range)
    );
    Drawn::Chart(Box::new(Shown {
        summary,
        figures,
        figure: fig,
        readout,
        unknown,
        all,
        strips,
        order,
        scale,
        mark,
        filling_from: cube.settled,
        ticks,
        labels: x_labels(cube.start, cube.width_ms, cube.buckets, q.utc_offset_min),
    }))
}
