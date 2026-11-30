//! Telemetry as the Metrics place reads it: the server's metric definitions, one fetch per project, metric and
//! range, and the reply rolled into display buckets once so a chart's filters and split never refetch.
//! Pure: no clock, no I/O. See `design/metrics.md`.

use crate::clock::Wall;
use crate::ids::Project;
use crate::wire::ProjectView;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::collections::{BTreeMap, BTreeSet};
use std::time::Duration;

/// A metric's instrument kind, from its schema or its rows.
#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord, Hash, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum Kind {
    Counter,
    UpDownCounter,
    Histogram,
}

/// An attribute value as its canonical JSON text (`"output"`, `12`, `true`, `["a","b"]`), so equal values compare
/// equal and a map of them orders. It serializes as the JSON value itself.
#[derive(Clone, Debug, PartialEq, Eq, PartialOrd, Ord, Hash)]
pub struct AttrValue(String);

pub type Attrs = BTreeMap<String, AttrValue>;

impl AttrValue {
    /// A string, number, boolean or array of them. `None` for null and objects.
    pub fn from_json(value: &Value) -> Option<AttrValue> {
        let scalar = |v: &Value| matches!(v, Value::String(_) | Value::Number(_) | Value::Bool(_));
        (scalar(value) || value.as_array().is_some_and(|a| a.iter().all(scalar)))
            .then(|| AttrValue(value.to_string()))
    }

    pub fn json(&self) -> Value {
        serde_json::from_str(&self.0).expect("AttrValue holds JSON")
    }

    /// How a label shows it: a string without quotes, anything else as JSON.
    pub fn label(&self) -> String {
        match self.json() {
            Value::String(label) => label,
            _ => self.0.clone(),
        }
    }
}

impl Serialize for AttrValue {
    fn serialize<S: serde::Serializer>(&self, s: S) -> Result<S::Ok, S::Error> {
        self.json().serialize(s)
    }
}

impl<'de> Deserialize<'de> for AttrValue {
    fn deserialize<D: serde::Deserializer<'de>>(d: D) -> Result<Self, D::Error> {
        let value = Value::deserialize(d)?;
        AttrValue::from_json(&value)
            .ok_or_else(|| serde::de::Error::custom("expected a string, number, boolean or array"))
    }
}

/// How far back a chart looks. Each range fixes its bucket width and refresh cadence (`design/metrics.md`).
#[derive(
    Clone, Copy, Debug, Default, PartialEq, Eq, PartialOrd, Ord, Hash, Serialize, Deserialize,
)]
pub enum Range {
    #[serde(rename = "1h")]
    Hour,
    #[serde(rename = "24h")]
    Day,
    #[default]
    #[serde(rename = "7d")]
    Week,
}

impl Range {
    pub const ALL: [Range; 3] = [Range::Hour, Range::Day, Range::Week];

    pub fn length_ms(self) -> i64 {
        self.bucket_ms() * self.buckets() as i64
    }

    pub fn bucket_ms(self) -> i64 {
        match self {
            Range::Hour => 60_000,
            Range::Day => 15 * 60_000,
            Range::Week => 2 * 3_600_000,
        }
    }

    pub fn buckets(self) -> usize {
        match self {
            Range::Hour => 60,
            Range::Day => 96,
            Range::Week => 84,
        }
    }

    /// How often a shown chart of this range asks again while the window is focused.
    pub fn refresh(self) -> Duration {
        match self {
            Range::Hour => Duration::from_secs(10),
            Range::Day => Duration::from_secs(60),
            Range::Week => Duration::from_secs(300),
        }
    }
}

/// One fetch: one project, one metric, one range, buckets on one local grid. It keys the slot its reply fills, so
/// a reply can only land in the slot of the query that asked for it.
#[derive(Clone, Debug, PartialEq, Eq, PartialOrd, Ord, Hash)]
pub struct MetricQuery {
    pub project: Project,
    pub metric: String,
    pub range: Range,
    /// Minutes east of UTC. Bucket edges sit on local time, so a 2-hour bucket starts at an even local hour.
    pub utc_offset_min: i16,
}

impl MetricQuery {
    /// `[start, end)` at `now`: `end` is the first bucket edge on the local grid strictly after `now`, so the newest
    /// bucket holds `now`, and `start` is `end` less the range's length.
    pub fn window(&self, now: Wall) -> (Wall, Wall) {
        let width = self.range.bucket_ms();
        let local = now.0 + i64::from(self.utc_offset_min) * 60_000;
        let end = now.0 + (width - local.rem_euclid(width));
        (Wall(end - self.range.length_ms()), Wall(end))
    }

    /// The `metrics` body at `now`: `{"project", "name", "startMin": start}`, with no attribute filter.
    pub fn body(&self, now: Wall) -> Value {
        serde_json::json!({"project":self.project,"name":self.metric,"startMin":self.window(now).0})
    }
}

/// Every metric definition the server's `telemetry` call lists.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Catalogue {
    /// In the server's order: pi-durable, pi-ai, tau, then each loaded extension.
    pub metrics: Vec<MetricDef>,
}

#[derive(Clone, Debug, PartialEq)]
pub struct MetricDef {
    pub name: String,
    /// The schema's `source`: `pi-durable`, `pi-ai`, `tau`, or an extension's name.
    pub source: String,
    pub kind: Kind,
    pub unit: Option<String>,
    pub description: String,
    /// In the schema's order.
    pub attributes: Vec<AttrDef>,
}

#[derive(Clone, Debug, PartialEq)]
pub struct AttrDef {
    pub name: String,
    pub description: String,
    pub values: Vec<AttrValue>,
}

impl Catalogue {
    /// The `telemetry` call's `result`. Lenient: an item or a metric that doesn't parse is left out, never the
    /// whole catalogue.
    pub fn parse(result: &Value) -> Catalogue {
        let mut metrics = Vec::new();
        for item in result["items"].as_array().into_iter().flatten() {
            let (Some(source), Some(defs)) = (
                item["source"].as_str(),
                item["schema"]["metrics"].as_object(),
            ) else {
                continue;
            };
            for (name, def) in defs {
                let (Ok(kind), Some(description)) =
                    (Kind::deserialize(&def["kind"]), def["description"].as_str())
                else {
                    continue;
                };
                let attributes = def["attributes"]
                    .as_object()
                    .into_iter()
                    .flatten()
                    .filter_map(|(name, a)| {
                        Some(AttrDef {
                            name: name.clone(),
                            description: a["description"].as_str()?.into(),
                            values: a["values"]
                                .as_array()
                                .into_iter()
                                .flatten()
                                .filter_map(AttrValue::from_json)
                                .collect(),
                        })
                    })
                    .collect();
                metrics.push(MetricDef {
                    name: name.clone(),
                    source: source.into(),
                    kind,
                    unit: def["unit"].as_str().map(String::from),
                    description: description.into(),
                    attributes,
                });
            }
        }
        Catalogue { metrics }
    }

    pub fn get(&self, name: &str) -> Option<&MetricDef> {
        self.metrics.iter().find(|def| def.name == name)
    }

    /// The metrics `project` can record: those of its bound extensions in the project's order, then `tau`,
    /// `pi-ai` and `pi-durable`.
    pub fn for_project<'a>(&'a self, project: &ProjectView) -> Vec<&'a MetricDef> {
        project
            .extensions
            .iter()
            .map(String::as_str)
            .chain(["tau", "pi-ai", "pi-durable"])
            .flat_map(|source| self.metrics.iter().filter(move |m| m.source == source))
            .collect()
    }
}

/// Measurements merged exactly: counts and sums add, min and max take the extreme. A bucket exists only when it
/// holds at least one measurement. `None` means a null arrived (a nonfinite measurement), which poisons that
/// statistic for every merge that includes it but never the count.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Bucket {
    pub count: u64,
    pub sum: Option<f64>,
    pub min: Option<f64>,
    pub max: Option<f64>,
}

impl Bucket {
    pub fn merge(self, other: Bucket) -> Bucket {
        Bucket {
            count: self.count + other.count,
            sum: self.sum.zip(other.sum).map(|(a, b)| a + b),
            min: self.min.zip(other.min).map(|(a, b)| a.min(b)),
            max: self.max.zip(other.max).map(|(a, b)| a.max(b)),
        }
    }
}

/// What a number on a chart is. There is no percentile on purpose: rows keep count, sum, min and max only.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Stat {
    /// The sum of the values: a counter's total, an upDownCounter's net change, a histogram's total.
    Total,
    /// The number of measurements.
    Count,
    Mean,
    Min,
    Max,
}

impl Stat {
    /// `None` when a null poisoned the statistic. `Count` is always known.
    pub fn of(self, bucket: &Bucket) -> Option<f64> {
        match self {
            Stat::Total => bucket.sum,
            Stat::Count => Some(bucket.count as f64),
            Stat::Mean => bucket.sum.map(|sum| sum / bucket.count as f64),
            Stat::Min => bucket.min,
            Stat::Max => bucket.max,
        }
    }

    /// Only these may be drawn as bars or summed across buckets and groups.
    pub fn adds_up(self) -> bool {
        matches!(self, Stat::Total | Stat::Count)
    }
}

/// A `metrics` reply rolled into its query's buckets, one track per distinct attribute set.
#[derive(Clone, Debug, PartialEq)]
pub struct Cube {
    /// The rows' kind, else the definition's; `None` with neither.
    pub kind: Option<Kind>,
    /// The newest row's unit, else the definition's.
    pub unit: Option<String>,
    pub start: Wall,
    pub width_ms: i64,
    pub buckets: usize,
    /// Buckets from this index on are still filling: the newest, and any that ended less than 11 s before the
    /// reply (a 10-second interval plus the server's 1-second flush).
    pub settled: usize,
    /// Rows this client couldn't read. They are left out and named on screen.
    pub unreadable: usize,
    tracks: Vec<Track>,
}

#[derive(Clone, Debug, PartialEq)]
struct Track {
    attrs: Attrs,
    cells: Vec<Option<Bucket>>,
}

fn read_row(row: &Value) -> Option<(Attrs, Bucket)> {
    let stat = |key| Option::<f64>::deserialize(row.get(key)?).ok();
    let count = row["count"].as_u64()?;
    if count == 0 {
        return None;
    }
    Some((
        Attrs::deserialize(row.get("attributes")?).ok()?,
        Bucket {
            count,
            sum: stat("sum")?,
            min: stat("min")?,
            max: stat("max")?,
        },
    ))
}

fn add(cell: &mut Option<Bucket>, bucket: Bucket) {
    *cell = Some(cell.map_or(bucket, |held| held.merge(bucket)));
}

impl Cube {
    /// Rolls the reply's `items` into `query`'s window at `now` (the time the reply arrived). Rows outside the
    /// window are dropped; an unreadable row is counted in `unreadable`, never fatal. `def` is the catalogue's
    /// kind and unit for the metric, when it has one.
    pub fn build(
        items: &[Value],
        query: &MetricQuery,
        now: Wall,
        def: Option<(Kind, Option<&str>)>,
    ) -> Cube {
        let (start, end) = query.window(now);
        let width_ms = query.range.bucket_ms();
        let buckets = query.range.buckets();
        let mut tracks = BTreeMap::new();
        let mut unreadable = 0;
        let mut newest = None;
        for row in items {
            let Some(at) = row["intervalMs"].as_i64() else {
                unreadable += 1;
                continue;
            };
            if !(start.0..end.0).contains(&at) {
                continue;
            }
            let (Ok(kind), Ok(unit), Some((attrs, bucket))) = (
                Option::<Kind>::deserialize(&row["kind"]),
                Option::<&str>::deserialize(&row["unit"]),
                read_row(row),
            ) else {
                unreadable += 1;
                continue;
            };
            if newest.is_none_or(|(time, _, _)| at >= time) {
                newest = Some((at, kind, unit));
            }
            let cells = tracks.entry(attrs).or_insert_with(|| vec![None; buckets]);
            add(&mut cells[((at - start.0) / width_ms) as usize], bucket);
        }
        Cube {
            kind: newest.and_then(|(_, k, _)| k).or(def.map(|(k, _)| k)),
            unit: newest
                .and_then(|(_, _, u)| u)
                .or(def.and_then(|(_, u)| u))
                .map(String::from),
            settled: ((now.0 - start.0 - 11_000) / width_ms) as usize,
            start,
            width_ms,
            buckets,
            unreadable,
            tracks: tracks
                .into_iter()
                .map(|(attrs, cells)| Track { attrs, cells })
                .collect(),
        }
    }

    /// Attribute names seen in any row.
    pub fn keys(&self) -> BTreeSet<String> {
        self.tracks
            .iter()
            .flat_map(|t| t.attrs.keys().cloned())
            .collect()
    }
}

/// A cube cut by a chart: the tracks `keep` matches, merged, and split by one attribute.
#[derive(Clone, Debug, PartialEq)]
pub struct Series {
    /// Every kept track merged, per bucket. `None` is a bucket with no measurements.
    pub all: Vec<Option<Bucket>>,
    /// `all` over the whole window.
    pub whole: Option<Bucket>,
    /// With a split: one strip per value, in `AttrValue` order, then the rows without the attribute. Empty
    /// without a split.
    pub strips: Vec<Strip>,
}

#[derive(Clone, Debug, PartialEq)]
pub struct Strip {
    /// `None` for rows that lack the attribute (`not set`).
    pub value: Option<AttrValue>,
    pub cells: Vec<Option<Bucket>>,
    pub whole: Option<Bucket>,
}

/// Keeps a track when every `keep` pair is present in it and equal, merges the kept tracks, and splits them by
/// `by`.
pub fn series(cube: &Cube, keep: &Attrs, by: Option<&str>) -> Series {
    let mut all = vec![None; cube.buckets];
    let mut groups = BTreeMap::new();
    for track in &cube.tracks {
        if !keep.iter().all(|(k, v)| track.attrs.get(k) == Some(v)) {
            continue;
        }
        let mut strip = by.map(|key| {
            groups
                .entry(track.attrs.get(key))
                .or_insert_with(|| vec![None; cube.buckets])
        });
        for (i, cell) in track.cells.iter().enumerate() {
            if let Some(bucket) = *cell {
                add(&mut all[i], bucket);
                if let Some(cells) = strip.as_mut() {
                    add(&mut cells[i], bucket);
                }
            }
        }
    }
    let whole = all.iter().flatten().copied().reduce(Bucket::merge);
    let missing = groups.remove(&None);
    let strips = groups
        .into_iter()
        .chain(missing.map(|cells| (None, cells)))
        .map(|(value, cells)| Strip {
            value: value.cloned(),
            whole: cells.iter().flatten().copied().reduce(Bucket::merge),
            cells,
        })
        .collect();
    Series { all, whole, strips }
}
