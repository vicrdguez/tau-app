//! Charts of already scaled bucket values. The caller owns the data, scale and cursor.

/// The plot's mark. Signed forms use `-1..=1`; others use `0..=1`.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Mark {
    Bars,
    SignedBars,
    Line { signed: bool },
    Band,
}

impl Mark {
    fn signed(self) -> bool {
        matches!(self, Self::SignedBars | Self::Line { signed: true })
    }
}

/// One bucket. Use `Band` for a band plot and `Value` for other marks.
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Bucket {
    Gap,
    Unknown,
    Value(f32),
    Band { min: f32, mean: f32, max: f32 },
}

/// The crossing of a time column and selected strip. Only `has_keys` adds coral.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Cursor {
    pub bucket: usize,
    pub strip: usize,
    pub has_keys: bool,
}

#[derive(Clone, Copy)]
struct Plot {
    width: f32,
    top: f32,
    height: f32,
    foot: f32,
}

impl Plot {
    fn baseline(self) -> f32 {
        self.top + self.height
    }

    fn row_height(self) -> f32 {
        self.baseline() + self.foot
    }

    fn y(self, value: f32, signed: bool) -> f32 {
        let fraction = if signed { (1.0 + value) / 2.0 } else { value };
        self.top + (1.0 - fraction) * self.height
    }
}

type Point = [f32; 2];

#[derive(Clone, Copy, Debug, PartialEq)]
struct Rect {
    x: f32,
    y: f32,
    w: f32,
    h: f32,
}

impl Rect {
    fn new(x: f32, y: f32, w: f32, h: f32) -> Self {
        Self { x, y, w, h }
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Ink {
    Muted,
    Foreground,
    Strong,
    Outline,
}

#[derive(Default)]
struct Geometry {
    areas: Vec<(Ink, Rect)>,
    lines: Vec<Vec<Point>>,
    dashes: Vec<[Point; 2]>,
    unknown: Vec<f32>,
    column: Option<Rect>,
    coral: Option<Rect>,
}

fn project(
    mark: Mark,
    buckets: &[Bucket],
    plot: Plot,
    filling_from: usize,
    cursor: Option<Cursor>,
    strip: usize,
) -> Geometry {
    let mut out = Geometry::default();
    if plot.width <= 0.0 || buckets.is_empty() {
        return out;
    }
    let step = plot.width / buckets.len() as f32;
    let gap = 1.0_f32.min(step * 0.9);
    let selected = cursor.filter(|c| c.strip == strip);
    if let Some(c) = cursor.filter(|c| c.bucket < buckets.len()) {
        let left = c.bucket as f32 * step;
        out.column = Some(Rect::new(left, 0.0, step, plot.row_height()));
        if c.strip == strip && c.has_keys {
            out.coral = Some(Rect::new(left, plot.baseline() + 2.0, step, 2.0));
        }
    }

    let y = |v| plot.y(v, mark.signed());
    let mut run = Vec::new();
    let mut prev = None;
    for (i, bucket) in buckets.iter().enumerate() {
        let left = i as f32 * step;
        let center = left + step / 2.0;
        let span = |top, bottom| Rect::new(left + gap / 2.0, top, step - gap, bottom - top);
        let filling = i >= filling_from;
        let hot = selected.is_some_and(|c| c.bucket == i);
        let point = match (mark, *bucket) {
            (_, Bucket::Unknown) => {
                out.unknown.push(center);
                None
            }
            (Mark::Bars | Mark::SignedBars, Bucket::Value(v)) if v != 0.0 => {
                let (zero, value) = (y(0.0), y(v));
                let ink = if filling {
                    Ink::Outline
                } else if hot {
                    Ink::Foreground
                } else {
                    Ink::Muted
                };
                out.areas
                    .push((ink, span(zero.min(value), zero.max(value))));
                None
            }
            (Mark::Band, Bucket::Band { min, mean, max }) => {
                let top = y(max).min(plot.baseline() - 1.0);
                let bottom = y(min).max(top + 1.0);
                let ink = if filling {
                    Ink::Outline
                } else if hot {
                    Ink::Muted
                } else {
                    Ink::Strong
                };
                out.areas.push((ink, span(top, bottom)));
                Some([center, y(mean)])
            }
            (Mark::Line { .. }, Bucket::Value(v)) => {
                let value = y(v);
                if filling {
                    let w = (step - gap).min(4.0);
                    let top = (value - 2.0).clamp(plot.top, plot.baseline() - 4.0);
                    out.areas
                        .push((Ink::Outline, Rect::new(center - w / 2.0, top, w, 4.0)));
                }
                Some([center, value])
            }
            _ => None,
        };
        if !filling && let Some(point) = point {
            run.push(point);
        } else if !run.is_empty() {
            out.lines.push(std::mem::take(&mut run));
        }
        if filling && let (Some(a), Some(b)) = (prev, point) {
            dash(a, b, &mut out.dashes);
        }
        prev = point;
    }
    if !run.is_empty() {
        out.lines.push(run);
    }
    out
}

fn dash(a: Point, b: Point, into: &mut Vec<[Point; 2]>) {
    let [dx, dy] = [b[0] - a[0], b[1] - a[1]];
    let len = dx.hypot(dy);
    let dash = (len / 2.0).min(3.0);
    let point = |d: f32| [a[0] + dx * (d / len), a[1] + dy * (d / len)];
    let mut start = 0.0;
    while start < len {
        into.push([point(start), point((start + dash).min(len))]);
        start += 2.0 * dash;
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn plot(width: f32) -> Plot {
        Plot {
            width,
            top: 6.0,
            height: 20.0,
            foot: 8.0,
        }
    }

    #[test]
    fn bars_keep_a_pixel_gap_and_do_not_draw_missing_or_unknown_buckets() {
        use Bucket::*;
        let marks = project(
            Mark::Bars,
            &[Value(0.5), Gap, Unknown, Value(1.0)],
            plot(40.0),
            3,
            Some(Cursor {
                bucket: 0,
                strip: 0,
                has_keys: false,
            }),
            0,
        );
        assert_eq!(
            marks.areas,
            [
                (Ink::Foreground, Rect::new(0.5, 16.0, 9.0, 10.0)),
                (Ink::Outline, Rect::new(30.5, 6.0, 9.0, 20.0)),
            ]
        );
        assert_eq!(marks.unknown, [25.0]);
    }

    #[test]
    fn signed_bars_extend_in_both_directions_from_zero_at_mid_height() {
        let marks = project(
            Mark::SignedBars,
            &[Bucket::Value(0.5), Bucket::Value(-0.5)],
            plot(20.0),
            2,
            None,
            0,
        );
        assert_eq!(
            marks.areas,
            [
                (Ink::Muted, Rect::new(0.5, 11.0, 9.0, 5.0)),
                (Ink::Muted, Rect::new(10.5, 16.0, 9.0, 5.0)),
            ]
        );
    }

    #[test]
    fn a_real_zero_joins_a_line_but_a_gap_or_unknown_breaks_it() {
        use Bucket::*;
        let marks = project(
            Mark::Line { signed: false },
            &[
                Value(0.5),
                Value(0.0),
                Gap,
                Value(1.0),
                Unknown,
                Value(0.5),
                Value(0.25),
            ],
            plot(70.0),
            7,
            None,
            0,
        );
        assert_eq!(
            marks.lines,
            [
                vec![[5.0, 16.0], [15.0, 26.0]],
                vec![[35.0, 6.0]],
                vec![[55.0, 16.0], [65.0, 21.0]]
            ]
        );
        assert_eq!(marks.unknown, [45.0]);
    }

    #[test]
    fn band_polygons_do_not_bridge_gaps_and_only_the_selected_bucket_changes_fill() {
        use Bucket::*;
        let sample = Band {
            min: 0.25,
            mean: 0.5,
            max: 0.75,
        };
        let marks = project(
            Mark::Band,
            &[sample, Gap, sample, Unknown, sample],
            plot(50.0),
            4,
            Some(Cursor {
                bucket: 2,
                strip: 0,
                has_keys: true,
            }),
            0,
        );
        assert_eq!(
            marks.areas,
            [
                (Ink::Strong, Rect::new(0.5, 11.0, 9.0, 10.0)),
                (Ink::Muted, Rect::new(20.5, 11.0, 9.0, 10.0)),
                (Ink::Outline, Rect::new(40.5, 11.0, 9.0, 10.0)),
            ]
        );
        assert_eq!(marks.lines, [vec![[5.0, 16.0]], vec![[25.0, 16.0]]]);
        assert!(marks.dashes.is_empty(), "do not dash across an unknown");
    }

    #[test]
    fn the_mean_line_dashes_where_it_enters_the_filling_bucket() {
        let sample = Bucket::Band {
            min: 0.25,
            mean: 0.5,
            max: 0.75,
        };
        let marks = project(
            Mark::Band,
            &[sample, sample, sample],
            plot(30.0),
            2,
            None,
            0,
        );
        assert_eq!(marks.lines, [vec![[5.0, 16.0], [15.0, 16.0]]]);
        assert_eq!(
            marks.dashes,
            [[[15.0, 16.0], [18.0, 16.0]], [[21.0, 16.0], [24.0, 16.0]]]
        );
    }

    #[test]
    fn the_column_persists_but_only_the_selected_strip_with_keys_draws_the_coral_bar() {
        let cursor = |has_keys| {
            Some(Cursor {
                bucket: 1,
                strip: 1,
                has_keys,
            })
        };
        let buckets = [Bucket::Gap; 4];
        for (strip, keys, expected) in [
            (0, true, None),
            (1, true, Some(Rect::new(10.0, 28.0, 10.0, 2.0))),
            (1, false, None),
        ] {
            let marks = project(Mark::Bars, &buckets, plot(40.0), 4, cursor(keys), strip);
            assert_eq!(marks.column, Some(Rect::new(10.0, 0.0, 10.0, 34.0)));
            assert_eq!(marks.coral, expected);
        }
    }
}
