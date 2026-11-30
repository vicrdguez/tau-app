use super::{
    chart::{Drawn, plot_words, plots, read},
    *,
};
use crate::{
    assets::carbon,
    content::line,
    copy::metrics::{bucket_words, range_words},
    ui::{self, chart as plot},
};
use rune::{col, icon, row};
use tau_client::telemetry::{Kind, Range};

pub fn limits(a: &App, c: &Chart) -> String {
    if c.def(a).is_none() && c.cube(a).is_some() {
        return "not in the server's schemas now".into();
    }
    match c.kind(a){
        Some(Kind::Counter)=>format!("The server keeps totals per interval, not the value of one measurement or a rate finer than {}.",bucket_words(c.range).trim_start_matches("per ")),
        Some(Kind::Histogram)=>"The server keeps count, sum, min and max, not percentiles, a median or the distribution's shape.".into(),
        Some(Kind::UpDownCounter)=>"The server keeps changes without an opening value, so it can't show the level.".into(),
        None=>crate::screens::NOTHING_RECEIVED.into()
    }
}
pub(super) fn kind_name(k: Kind) -> &'static str {
    match k {
        Kind::Counter => "counter",
        Kind::UpDownCounter => "upDownCounter",
        Kind::Histogram => "histogram",
    }
}
fn words(t: Theme, s: &str) -> El {
    line(t, s, t.ty.ui_small, t.c.fg.alt).w_full().wrap()
}
pub(super) fn summary(t: Theme, s: &chart::Shown, font: rune::TextStyle) -> El {
    rune::rich(
        s.summary.clone(),
        s.figures
            .iter()
            .map(|r| rune::Span::new(r.start, r.end).color(t.c.fg.default))
            .collect(),
    )
    .font(font)
    .color(t.c.fg.alt)
    .wrap()
    .w_full()
}
pub(super) fn readout(t: Theme, s: &str) -> El {
    let time = s.find(" · ").unwrap_or(s.len());
    rune::rich(
        s.to_owned(),
        vec![rune::Span::new(0, time).mono().color(t.c.fg.alt)],
    )
    .font(t.ty.ui_small)
    .color(t.c.fg.default)
    .wrap()
    .w_full()
}
pub fn details(t: Theme, a: &App) -> El {
    let mut body = col().pt(28.).px(t.l.details.padding).w_full();
    let Some(v) = &a.screens.metrics.view else {
        return body;
    };
    let c = &v.chart;
    let def = c.def(a);
    let bucket = bucket_words(c.range).trim_start_matches("per ");
    let head = |s: &str| ui::group_head(t, s, None);
    body = body.child(head("About"));
    for (k, val) in [
        ("metric", c.metric.as_str()),
        ("from", def.map_or("not set", |d| &d.source)),
        ("kind", c.kind(a).map_or("not set", kind_name)),
        (
            "unit",
            def.and_then(|d| d.unit.as_deref())
                .or_else(|| c.cube(a).and_then(|b| b.unit.as_deref()))
                .unwrap_or("none"),
        ),
        ("bucket", bucket),
        (
            "refresh",
            match c.range {
                Range::Hour => "every 10 s",
                Range::Day => "every 1 min",
                Range::Week => "every 5 min",
            },
        ),
    ] {
        body = body.child(
            col()
                .gap(2.)
                .mb(8.)
                .child(line(t, k, t.ty.ui_small, t.c.kind.you))
                .child(
                    line(
                        t,
                        val,
                        if k == "metric" {
                            t.ty.mono_small
                        } else {
                            t.ty.ui_small
                        },
                        t.c.fg.default,
                    )
                    .shrink()
                    .min_w(0.),
                ),
        );
    }
    for (h, s) in [
        (
            "Description",
            def.map_or("not in the server's schemas now", |d| &d.description)
                .to_owned(),
        ),
        ("Attributes", c.attributes(a).join(" · ")),
        ("It can't show", limits(a, c)),
    ] {
        body = body.child(head(h).mt(18.)).child(words(t, &s));
    }
    body.scroll(rune::ScrollSpec {
        stick_bottom: false,
    })
}
pub fn view(t: Theme, a: &App, v: &ChartView) -> El {
    let c = &v.chart;
    let drawn = read(a, c, Some(v.cursor.clone()));
    let kind = c.kind(a);
    let drawn_plot = match kind {
        Some(k) => c.plot.filter(|p| plots(k).contains(p)),
        None => c.plot,
    };
    let plot_words = plot_words(drawn_plot, kind, c.range);
    let keep = if c.filters.is_empty() {
        "every value".into()
    } else {
        c.filters
            .iter()
            .map(|(k, v)| format!("{k} {}", v.label()))
            .collect::<Vec<_>>()
            .join(", ")
    };
    let mut facts = row().w_full().center_y().flex_wrap().gap(7.);
    for (part, value, changed, id) in [
        (
            "range",
            range_words(c.range),
            v.from.as_ref().is_some_and(|p| p.range != c.range),
            "chart.range",
        ),
        (
            "split",
            c.by.as_deref().unwrap_or("none"),
            v.from.as_ref().is_some_and(|p| p.by != c.by),
            "chart.split",
        ),
        (
            "keep",
            &keep,
            v.from.as_ref().is_some_and(|p| p.filters != c.filters),
            "chart.keep",
        ),
        (
            "plot",
            &plot_words,
            v.from.as_ref().is_some_and(|p| p.plot != c.plot),
            "chart.plot",
        ),
    ] {
        if part != "range" {
            facts = facts.child(line(t, "·", t.ty.ui_small, t.c.fg.muted))
        }
        let mut el = row().gap(4.).center_y().key(format!("metric-{part}"));
        if changed {
            el = el.child(icon(&carbon::EDIT, 12.).color(t.c.kind.worker));
        }
        facts = facts.child(
            el.child(line(t, part, t.ty.ui_small, t.c.kind.you))
                .child(line(t, value, t.ty.ui_small, t.c.fg.default))
                .on_press(move |a: &mut App| {
                    if a.floats.is_empty() {
                        pickers::show(a, id)
                    }
                }),
        );
    }
    facts = facts.child(rune::spacer()).child(
        line(
            t,
            if a.details_visible {
                "details ‹"
            } else {
                "details ›"
            },
            t.ty.ui_small,
            t.c.fg.muted,
        )
        .on_press(|a: &mut App| {
            if a.floats.is_empty() {
                a.details_visible = !a.details_visible
            }
        }),
    );
    let right = if a.details_visible {
        t.l.details.padding
    } else {
        40.
    };
    let mut body = col()
        .pl(40.)
        .pr(right)
        .pt(28.)
        .pb(28.)
        .w_full()
        .child(line(t, &c.metric, t.ty.title_page, t.c.state.attn))
        .child(facts.mt(4.));
    body = match drawn {
        Drawn::Line(msg) => body.child(words(t, &msg).mt(24.)),
        Drawn::Chart(s) => {
            body = body.child(summary(t, &s, t.ty.ui).mt(24.));
            if let Some(by) = &c.by {
                body = body.child(
                    words(
                        t,
                        &format!("one strip per {by}, on one scale from {}", s.scale),
                    )
                    .mt(4.),
                );
            }
            let layout = if c.by.is_none() {
                plot::Layout::Full {
                    ticks: s.ticks.each_ref().map(String::as_str),
                    labels: &s.labels,
                }
            } else {
                plot::Layout::Split { labels: &s.labels }
            };
            let cursor = plot::Cursor {
                bucket: v.cursor.bucket,
                strip: v.cursor.strip,
                has_keys: a.scope().ctx == Ctx::Chart && a.hints.is_none(),
            };
            let w = super::super::home::list::stage_width(a)
                - 40.
                - right
                - if a.details_visible {
                    t.l.details.width
                } else {
                    0.
                };
            body = body
                .child(board::plot(t, w.max(1.), &s, layout, Some(cursor)).mt(18.))
                .child(readout(t, &s.readout).mt(14.));
            for msg in &s.unknown {
                body = body.child(
                    row()
                        .mt(6.)
                        .gap(6.)
                        .center_y()
                        .child(icon(&carbon::HELP, 12.).color(t.c.state.unknown))
                        .child(line(t, msg, t.ty.ui_small, t.c.fg.alt)),
                );
            }
            body
        }
    };
    body.h_full()
        .scroll(rune::ScrollSpec {
            stick_bottom: false,
        })
        .key("metric-chart")
}
