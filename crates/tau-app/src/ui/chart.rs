//! Charts of already scaled bucket values. The caller owns the data, scale and cursor.

use rune::{Color, El, LineCap, Shape, col, el, el::canvas, icon, row, text};

use crate::{assets::carbon, content, theme::Theme};

/// One shared time grid. Each strip has the same number of buckets in time order.
/// `filling_from` is the first unsettled index, or the bucket count if all are settled.
pub struct Figure<'a> {
    pub mark: Mark,
    pub strips: &'a [Strip<'a>],
    pub filling_from: usize,
    pub cursor: Option<Cursor>,
    pub description: &'a str,
}

/// One row on the common scale. `figure` is the whole-range figure, not the cursor's value.
pub struct Strip<'a> {
    pub label: &'a str,
    pub figure: &'a str,
    pub buckets: &'a [Bucket],
}

impl Strip<'_> {
    fn wrapped_figure(&self, t: Theme, width: f32) -> Option<(&str, &str)> {
        let parts = self.figure.split_once(" · ")?;
        (label_width(t, self.figure) > width).then_some(parts)
    }
}

/// Full and Pin draw the first strip. Split and Peek draw every strip. Labels are bucket-start
/// indices; ticks are top, middle and bottom. Pin and Peek ignore the time cursor.
#[derive(Clone, Copy)]
pub enum Layout<'a> {
    Full {
        ticks: [&'a str; 3],
        labels: &'a [(usize, String)],
    },
    Split {
        labels: &'a [(usize, String)],
    },
    Pin,
    Peek,
}

pub const PIN_STRIP_HEIGHT: f32 = 48.0;

/// Draw a figure into `width` points of available space, including the label and number columns.
pub fn view(t: Theme, width: f32, figure: &Figure<'_>, layout: Layout<'_>) -> El {
    let single = matches!(layout, Layout::Full { .. } | Layout::Pin);
    let strips = if single {
        figure.strips.get(..1).unwrap_or_default()
    } else {
        figure.strips
    };
    let mut chart = col().w(width).role("group").label(figure.description);
    let Some(first) = strips.first() else {
        return chart;
    };
    let unknown = strips.iter().any(|s| s.buckets.contains(&Bucket::Unknown));
    let strip_columns = |preferred: f32, minimum: f32, gap: f32| {
        let widest = strips
            .iter()
            .map(|s| label_width(t, s.figure))
            .fold(minimum, f32::max);
        let available = width - 2.0 * gap;
        let preferred =
            if matches!(layout, Layout::Split { .. }) && available - preferred - widest < 400.0 {
                120.0
            } else {
                preferred
            };
        let budget = available - width / 4.0;
        let left = (budget - widest).clamp(72.0, preferred);
        let limit = budget - left;
        if widest <= limit {
            return (left, widest);
        }
        let right = strips
            .iter()
            .map(|s| match s.wrapped_figure(t, limit) {
                Some((mean, max)) => label_width(t, mean).max(label_width(t, max)),
                None => label_width(t, s.figure),
            })
            .fold(minimum, f32::max);
        (left, right)
    };
    let (left, right, gap, top, height, foot) = match layout {
        Layout::Full { ticks, .. } => {
            let right = ticks
                .into_iter()
                .map(|tick| label_width(t, tick))
                .fold(56.0, f32::max);
            (
                0.0,
                right,
                16.0,
                t.ty.mono_small.line_height / 2.0,
                280.0,
                0.0,
            )
        }
        Layout::Split { .. } => {
            let (left, right) = strip_columns(180.0, 64.0, 16.0);
            (left, right, 16.0, 6.0, 34.0, 8.0)
        }
        Layout::Pin => {
            let top = 2.0;
            let height = if unknown { 34.0 } else { 40.0 };
            (0.0, 0.0, 0.0, top, height, PIN_STRIP_HEIGHT - top - height)
        }
        Layout::Peek => {
            let (left, right) = strip_columns(140.0, 44.0, 12.0);
            if unknown {
                (left, right, 12.0, 3.0, 19.0, 12.0)
            } else {
                (left, right, 12.0, 3.0, 26.0, 5.0)
            }
        }
    };
    let x = if left > 0.0 { left + gap } else { 0.0 };
    let end = width - if right > 0.0 { right + gap } else { 0.0 };
    let plot = Plot {
        width: (end - x).max(0.0),
        top,
        height,
        foot,
    };
    let cursor = if matches!(layout, Layout::Pin | Layout::Peek) {
        None
    } else {
        figure.cursor
    };
    let full = matches!(layout, Layout::Full { .. });
    let row_h = plot.row_height();
    let mut icons = Vec::new();
    for (i, strip) in strips.iter().enumerate() {
        let selected = cursor.is_some_and(|c| c.strip == i);
        let mut line = el().size(width, row_h);
        if !single && selected {
            line = line.child(
                el().absolute(-12.0, 0.0)
                    .size(width + 24.0, row_h)
                    .fill(t.c.surface.cursor_read),
            );
        }
        let geometry = project(
            figure.mark,
            strip.buckets,
            plot,
            figure.filling_from,
            cursor,
            i,
        );
        for &center in &geometry.unknown {
            let offset = if full {
                7.0
            } else if matches!(layout, Layout::Split { .. }) {
                4.0
            } else {
                1.0
            };
            icons.push(
                icon(&carbon::HELP, 11.0)
                    .color(t.c.state.unknown)
                    .absolute(
                        x + center - 5.5,
                        row_h * i as f32 + plot.baseline() + offset,
                    )
                    .a11y_hidden(),
            );
        }
        let coral = geometry.coral;
        let painting = paint(t, plot, geometry, figure.mark, full);
        let drawing = canvas(painting).size(plot.width, row_h).absolute(x, 0.0);
        let drawing = if single {
            drawing.a11y_hidden()
        } else {
            drawing.label(format!("{}, {}", strip.label, strip.figure))
        };
        line = line.child(drawing);
        if let Some(r) = coral {
            line = line.child(
                el().size(r.w, r.h)
                    .absolute(x + r.x, r.y)
                    .fill(t.c.state.attn),
            );
        }
        if left > 0.0 {
            let fg = if selected { t.c.fg.default } else { t.c.fg.alt };
            line = line.child(
                content::line(t, strip.label, t.ty.ui, fg)
                    .w(left)
                    .absolute(0.0, (row_h - t.ty.ui.line_height) / 2.0)
                    .a11y_hidden(),
            );
            let line_height = t.ty.mono_small.line_height;
            let number = |s: &str, y| {
                row()
                    .w(right)
                    .justify_end()
                    .absolute(width - right, y)
                    .child(text(s.to_owned()).font(t.ty.mono_small).color(fg))
                    .a11y_hidden()
            };
            if let Some((mean, max)) = strip.wrapped_figure(t, right) {
                line = line
                    .child(number(mean, row_h / 2.0 - line_height))
                    .child(number(max, row_h / 2.0));
            } else {
                line = line.child(number(strip.figure, (row_h - line_height) / 2.0));
            }
        }
        if let Layout::Full { ticks, .. } = layout {
            for (tick, y) in ticks
                .into_iter()
                .zip([top, top + height / 2.0, plot.baseline()])
            {
                line = line.child(
                    row()
                        .w(right)
                        .justify_end()
                        .absolute(width - right, y - t.ty.mono_small.line_height / 2.0)
                        .child(axis_text(t, tick)),
                );
            }
        }
        chart = chart.child(line);
    }
    match layout {
        Layout::Full { labels, .. } | Layout::Split { labels } => {
            let gap = if full && unknown { 26.0 } else { 10.0 };
            chart = chart.child(x_axis(t, labels, plot.width, x, gap, first.buckets.len()));
        }
        Layout::Pin | Layout::Peek => {}
    }
    for icon in icons {
        chart = chart.child(icon);
    }
    chart
}

fn x_axis(
    t: Theme,
    labels: &[(usize, String)],
    width: f32,
    left: f32,
    gap: f32,
    buckets: usize,
) -> El {
    let mut axis = el().h(gap + t.ty.mono_small.line_height).w_full();
    let mut previous_end = 0.0;
    for (i, label) in labels.iter().filter(|(i, _)| *i < buckets) {
        let x = *i as f32 * width / buckets as f32;
        let end = x + label_width(t, label);
        if x >= previous_end && end <= width {
            axis = axis.child(axis_text(t, label).absolute(left + x, gap));
            previous_end = end;
        }
    }
    axis
}

fn label_width(t: Theme, label: &str) -> f32 {
    rune::text::measure(label, &[], t.ty.mono_small, None).0
}

fn axis_text(t: Theme, s: &str) -> El {
    text(s.to_owned()).font(t.ty.mono_small).color(t.c.fg.muted)
}

fn paint(t: Theme, plot: Plot, geometry: Geometry, mark: Mark, full: bool) -> Shape {
    let mut shape = Shape::new();
    if let Some(r) = geometry.column {
        shape = shape.fill(r.points(), t.c.surface.cursor_read);
    }
    let rule =
        |shape: Shape, y, color| shape.fill(Rect::new(0.0, y, plot.width, 1.0).points(), color);
    if full {
        shape = rule(shape, plot.top, t.c.border.hairline);
        if !mark.signed() {
            shape = rule(shape, plot.top + plot.height / 2.0, t.c.border.hairline);
        }
    }
    if mark.signed() {
        shape = rule(shape, plot.y(0.0, true), t.c.border.strong);
    }
    if full || !mark.signed() {
        shape = rule(shape, plot.baseline() - 1.0, t.c.border.strong);
    }
    for (ink, r) in geometry.areas {
        shape = match ink {
            Ink::Muted => shape.fill(r.points(), t.c.fg.muted),
            Ink::Foreground => shape.fill(r.points(), t.c.fg.default),
            Ink::Strong => shape.fill(r.points(), t.c.border.strong),
            Ink::Outline => outline(shape, r, t.c.fg.muted),
        };
    }
    for run in geometry.lines {
        if let [[x, y]] = run.as_slice() {
            shape = shape.line(
                [x - 0.75, *y],
                [x + 0.75, *y],
                1.5,
                LineCap::Butt,
                t.c.fg.default,
            );
        } else {
            shape = shape.stroke(run, 1.5, t.c.fg.default);
        }
    }
    for [a, b] in geometry.dashes {
        shape = shape.line(a, b, 1.5, LineCap::Butt, t.c.fg.default);
    }
    shape
}

fn outline(shape: Shape, r: Rect, color: Color) -> Shape {
    if r.w <= 1.0 || r.h <= 1.0 {
        return shape.fill(r.points(), color);
    }
    let r = Rect::new(r.x + 0.5, r.y + 0.5, r.w - 1.0, r.h - 1.0);
    shape.stroke_with(r.points(), true, 1.0, LineCap::Butt, color)
}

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

    fn points(self) -> Vec<Point> {
        let (right, bottom) = (self.x + self.w, self.y + self.h);
        vec![
            [self.x, self.y],
            [right, self.y],
            [right, bottom],
            [self.x, bottom],
        ]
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
            (Mark::Bars | Mark::SignedBars, Bucket::Value(v)) => {
                let (zero, value) = (y(0.0), y(v));
                let ink = if filling {
                    Ink::Outline
                } else if hot {
                    Ink::Foreground
                } else {
                    Ink::Muted
                };
                let rect = if v == 0.0 {
                    let top = if mark.signed() { zero } else { zero - 1.0 };
                    span(top, top + 1.0)
                } else {
                    span(zero.min(value), zero.max(value))
                };
                out.areas.push((ink, rect));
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
mod layout_tests;

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn split_layout_narrows_its_label_slot_and_keeps_only_x_labels_with_room() {
        let fonts =
            rune::text::TextSystem::new(crate::assets::fonts().unwrap(), crate::theme::FAMILIES);
        let mut rt = rune::Runtime::with_text(
            (),
            |_, _| {
                let theme = Theme::of(crate::theme::Variant::Ember);
                let buckets = [Bucket::Gap; 40];
                let strips = [Strip {
                    label: "model A",
                    figure: "98.7 k",
                    buckets: &buckets,
                }];
                let labels = [(0, "Nov 8".into()), (39, "Nov 14".into())];
                let figure = Figure {
                    mark: Mark::Bars,
                    strips: &strips,
                    filling_from: 40,
                    cursor: None,
                    description: "Total over all models",
                };
                rune::col()
                    .child(view(
                        theme,
                        650.0,
                        &figure,
                        Layout::Split { labels: &labels },
                    ))
                    .child(view(
                        theme,
                        700.0,
                        &figure,
                        Layout::Split { labels: &labels },
                    ))
            },
            (700.0, 200.0),
            rune::Env::new(true, 1.0),
            fonts,
        );
        rt.frame(0.0);
        fn collect<'a>(
            node: &'a serde_json::Value,
            name: &str,
            found: &mut Vec<&'a serde_json::Value>,
        ) {
            if node["name"] == name {
                found.push(node);
            }
            for child in node["children"].as_array().into_iter().flatten() {
                collect(child, name, found);
            }
        }
        let tree = rt.accessibility_json();
        let named = |name| {
            let mut found = Vec::new();
            collect(&tree, name, &mut found);
            found
        };
        let strips = named("model A, 98.7 k");
        let bounds = |i: usize, axis: usize| strips[i]["bounds"][axis].as_f64().unwrap();
        assert_eq!(strips.len(), 2);
        assert_eq!(
            [bounds(0, 0), bounds(0, 2), bounds(0, 3)],
            [136.0, 434.0, 48.0]
        );
        assert_eq!(
            [bounds(1, 0), bounds(1, 2), bounds(1, 3)],
            [196.0, 424.0, 48.0]
        );
        assert_eq!(named("Total over all models").len(), 2);
        assert_eq!(named("Nov 8").len(), 2);
        assert!(named("Nov 14").is_empty());
    }

    #[test]
    fn full_tick_column_grows_to_fit_its_widest_label() {
        let short = ["100 k", "50 k", "0"];
        let long = ["$0.000000025", "$0.0000000125", "0"];
        let render = |ticks| chart_elements(Layout::Full { ticks, labels: &[] }, ["", ""]);
        let (short_plot, short_column) = number_column_bounds(&render(short), &short, 16.0);
        let (long_plot, long_column) = number_column_bounds(&render(long), &long, 16.0);
        assert_eq!(short_column, 56.0);
        assert!(long_plot < short_plot);
        assert_eq!(short_plot - long_plot, long_column - short_column);
    }

    #[test]
    fn split_figure_column_grows_to_fit_its_widest_strip_figure() {
        assert_strip_figure_column(Layout::Split { labels: &[] }, 64.0, 16.0);
    }

    #[test]
    fn peek_figure_column_grows_to_fit_its_widest_strip_figure() {
        assert_strip_figure_column(Layout::Peek, 44.0, 12.0);
    }

    fn assert_strip_figure_column(layout: Layout<'static>, min_width: f32, gap: f32) {
        let short = ["100 k", "50 k"];
        let long = ["100 k", "mean 340 ms · max 920 ms"];
        let (short_plot, short_column) =
            number_column_bounds(&chart_elements(layout, short), &short, gap);
        let (long_plot, long_column) =
            number_column_bounds(&chart_elements(layout, long), &long, gap);
        assert_eq!(short_column, min_width);
        assert!(long_plot < short_plot);
        assert_eq!(short_plot - long_plot, long_column - short_column);
    }

    const CHART_WIDTH: f32 = 800.0;

    fn chart_elements(
        layout: Layout<'static>,
        figures: [&'static str; 2],
    ) -> Vec<rune::ElementInfo> {
        let fonts =
            rune::text::TextSystem::new(crate::assets::fonts().unwrap(), crate::theme::FAMILIES);
        let mut rt = rune::Runtime::with_text(
            (layout, figures),
            |&(layout, figures), _| {
                let buckets = [Bucket::Value(0.92)];
                let strips =
                    [("model A", figures[0]), ("model B", figures[1])].map(|(label, figure)| {
                        Strip {
                            label,
                            figure,
                            buckets: &buckets,
                        }
                    });
                let figure = Figure {
                    mark: Mark::Bars,
                    strips: &strips,
                    filling_from: 1,
                    cursor: None,
                    description: "Request metrics",
                };
                view(
                    Theme::of(crate::theme::Variant::Ember),
                    CHART_WIDTH,
                    &figure,
                    layout,
                )
            },
            (CHART_WIDTH, 320.0),
            rune::Env::new(true, 1.0),
            fonts,
        );
        rt.frame(0.0);
        rt.elements()
    }

    fn number_column_bounds(
        elements: &[rune::ElementInfo],
        labels: &[&str],
        gap: f32,
    ) -> (f32, f32) {
        let mut plots = elements.iter().filter(|e| e.role == "image");
        let [plot_x, _, plot_w, _] = plots.next().unwrap().rect;
        assert!(plots.all(|p| p.rect[0] == plot_x && p.rect[2] == plot_w));
        let plot_right = plot_x + plot_w;
        for &label in labels {
            let text = elements
                .iter()
                .find(|e| e.text.as_deref() == Some(label))
                .unwrap();
            let [x, _, w, _] = text.rect;
            let [column_x, _, column_w, _] = elements[text.parent.unwrap()].rect;
            assert_eq!(column_x, plot_right + gap);
            assert_eq!(column_x + column_w, CHART_WIDTH);
            assert!(
                x > plot_right && x >= column_x,
                "{label:?} starts at {x}, before its column at {column_x}"
            );
            assert_eq!(x + w, CHART_WIDTH, "{label:?} is not right-aligned");
        }
        (plot_w, CHART_WIDTH - plot_right - gap)
    }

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
    fn bars_mark_a_measured_zero_but_leave_a_gap_empty() {
        use Bucket::*;
        let buckets = [Value(0.65), Gap, Value(0.0), Value(0.65)];
        for (mark, bar_top, bar_height, zero_top) in [
            (Mark::Bars, 13.0, 13.0, 25.0),
            (Mark::SignedBars, 9.5, 6.5, 16.0),
        ] {
            let marks = project(mark, &buckets, plot(40.0), 4, None, 0);
            assert_eq!(
                marks.areas,
                [
                    (Ink::Muted, Rect::new(0.5, bar_top, 9.0, bar_height)),
                    (Ink::Muted, Rect::new(20.5, zero_top, 9.0, 1.0)),
                    (Ink::Muted, Rect::new(30.5, bar_top, 9.0, bar_height)),
                ],
                "{mark:?}"
            );
        }
    }

    #[test]
    fn a_zero_bar_uses_the_cursor_or_filling_ink_like_other_bars() {
        let cursor = Some(Cursor {
            bucket: 0,
            strip: 0,
            has_keys: false,
        });
        for (filling_from, expected) in [(1, Ink::Foreground), (0, Ink::Outline)] {
            let marks = project(
                Mark::Bars,
                &[Bucket::Value(0.0)],
                plot(10.0),
                filling_from,
                cursor,
                0,
            );
            assert_eq!(marks.areas, [(expected, Rect::new(0.5, 25.0, 9.0, 1.0))]);
        }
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
