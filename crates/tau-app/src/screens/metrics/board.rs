use super::{
    chart::{Drawn, Shown, Track, read},
    *,
};
use crate::{content::line, copy::metrics::range_words, ui::chart as ui};
use rune::{col, row, text};

pub(super) fn plot(
    t: Theme,
    w: f32,
    s: &Shown,
    layout: ui::Layout,
    cursor: Option<ui::Cursor>,
) -> El {
    let tracks =
        if matches!(layout, ui::Layout::Full { .. } | ui::Layout::Pin) || s.strips.is_empty() {
            std::slice::from_ref(&s.all)
        } else {
            &s.strips
        };
    let strips = tracks
        .iter()
        .map(
            |Track {
                 label,
                 figure,
                 buckets,
             }| ui::Strip {
                label,
                figure,
                buckets,
            },
        )
        .collect::<Vec<_>>();
    ui::view(
        t,
        w,
        &ui::Figure {
            mark: s.mark,
            strips: &strips,
            filling_from: s.filling_from,
            cursor,
            description: &s.summary,
        },
        layout,
    )
}
pub fn view(t: Theme, a: &App) -> El {
    let rows = visible(a);
    let mut body = col().w_full().pt(28.).px(28.).child(
        text("Metrics")
            .font(t.ty.title_page)
            .color(t.c.state.attn)
            .mx(12.),
    );
    if rows.is_empty() || a.screens.metrics.unreadable {
        let msg = if a.screens.metrics.unreadable {
            UNREADABLE
        } else {
            "No pinned charts yet · ␣mn makes one"
        };
        return body.child(line(t, msg, t.ty.ui, t.c.fg.alt).mx(12.).mt(14.));
    }
    let width = super::super::home::list::width(a);
    let selected = selected(a);
    for (i, c) in rows.iter().enumerate() {
        if i == 0 || rows[i - 1].project != c.project {
            let count = rows[i..]
                .iter()
                .take_while(|p| p.project == c.project)
                .count();
            body = body.child(
                row()
                    .mt(18.)
                    .mx(12.)
                    .center_y()
                    .gap(8.)
                    .h(26.)
                    .child(line(t, &c.project, t.ty.group, t.c.kind.worker))
                    .child(line(
                        t,
                        &format!("{count} chart{}", if count == 1 { "" } else { "s" }),
                        t.ty.ui_small,
                        t.c.fg.muted,
                    )),
            );
        }
        let on = selected == Some(*c);
        let mut head = row().h(28.).w_full().center_y().gap(8.).child(
            line(t, &c.metric, t.ty.mono_small, t.c.kind.literal)
                .shrink()
                .min_w(0.),
        );
        let cut = c.cut().join(" · ");
        if !cut.is_empty() {
            head = head.child(line(t, &cut, t.ty.ui_small, t.c.fg.alt));
        }
        head = head
            .child(line(t, range_words(c.range), t.ty.ui_small, t.c.fg.muted))
            .child(rune::spacer());
        let mut pin = col().w_full().px(12.).mb(12.);
        if on {
            pin = pin.fill(t.c.surface.cursor_read);
            if a.scope().ctx == Ctx::Metrics {
                pin = pin.child(
                    rune::el()
                        .absolute(0., 0.)
                        .size(2., 76.)
                        .fill(t.c.state.attn),
                );
            }
        }
        let d = read(a, c, None);
        let fig = match &d {
            Drawn::Line(l) => l,
            Drawn::Chart(s) => &s.figure,
        };
        pin = pin
            .label(format!(
                "{} {}, {}, {fig}",
                c.metric,
                cut,
                range_words(c.range)
            ))
            .child(head.child(line(
                t,
                fig,
                t.ty.mono_small,
                if on { t.c.fg.default } else { t.c.fg.alt },
            )));
        if let Drawn::Chart(s) = d {
            pin = pin.child(plot(t, width, &s, ui::Layout::Pin, None));
        }
        let c = (*c).clone();
        body = body.child(
            pin.key(format!("metrics-pin-{i}"))
                .on_press(move |a: &mut App| {
                    if a.floats.is_empty() {
                        let from = crate::nav::here(a);
                        select(a, Some(c.clone()));
                        open_selected(a);
                        crate::nav::left(a, from);
                    }
                }),
        );
    }
    body.pb(28.)
        .h_full()
        .scroll(rune::ScrollSpec {
            stick_bottom: false,
        })
        .key("metrics-board")
}
