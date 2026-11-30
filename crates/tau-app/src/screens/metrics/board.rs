use super::{
    chart::{Drawn, Shown, Track, read},
    *,
};
use crate::{content::line, copy::metrics::range_words, screens::home::list, ui::chart as ui};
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
pub fn peek(t: Theme, a: &App) -> El {
    let Some(c) = selected(a) else { return col() };
    let mut body = col()
        .w_full()
        .child(line(t, &c.metric, t.ty.mono, t.c.kind.literal));
    let cut = c
        .cut()
        .into_iter()
        .chain([range_words(c.range).into()])
        .collect::<Vec<_>>()
        .join(" · ");
    body = body.child(
        row()
            .gap(5.)
            .center_y()
            .mt(4.)
            .child(line(t, &c.project, t.ty.ui_small, t.c.kind.worker))
            .child(line(t, &format!("· {cut}"), t.ty.ui_small, t.c.fg.alt)),
    );
    let desc = |s: &str| {
        text(s.to_owned())
            .font(t.ty.ui)
            .color(t.c.fg.alt)
            .wrap()
            .w_full()
    };
    let head = |s: &str, meta: &str| {
        row()
            .w_full()
            .mt(18.)
            .center_y()
            .child(line(t, s, t.ty.group, t.c.kind.you))
            .child(rune::spacer())
            .child(line(t, meta, t.ty.ui_small, t.c.fg.muted))
    };
    match read(a, c, None) {
        Drawn::Line(msg) => body.child(desc(&msg).mt(16.)),
        Drawn::Chart(s) => {
            body = body.child(super::view::summary(t, &s, t.ty.ui_small).mt(10.));
            if let Some(by) = &c.by {
                body = body.child(head(
                    &format!("by {by}"),
                    &format!(
                        "one scale, {} to {} {}",
                        s.ticks[2],
                        s.ticks[0],
                        crate::copy::metrics::bucket_words(c.range)
                    ),
                ));
            }
            let w = if a.scope().ctx == Ctx::Peek {
                super::super::stage_width(t, a) - 72.
            } else {
                t.l.peek.width - 56.
            };
            body.child(
                plot(
                    t,
                    w,
                    &s,
                    if c.by.is_some() {
                        ui::Layout::Peek
                    } else {
                        ui::Layout::Pin
                    },
                    None,
                )
                .mt(8.),
            )
            .child(head("newest bucket", "still filling"))
            .child(super::view::readout(t, &s.readout).mt(6.))
        }
    }
}

fn pin_key(i: usize) -> String {
    format!("metrics-pin-{i}")
}

pub(super) fn selected_key(a: &App) -> Option<String> {
    selected_index(a, &visible(a)).map(pin_key)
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
            line(t, UNREADABLE, t.ty.ui, t.c.fg.alt)
        } else if matches!(a.link.server().telemetry, tau_client::Known::Gone { .. }) {
            line(t, chart::NO_TELEMETRY, t.ty.ui, t.c.fg.alt)
        } else {
            row()
                .center_y()
                .gap(6.)
                .child(line(t, "No pinned charts yet ·", t.ty.ui, t.c.fg.alt))
                .child(crate::ui::chip(t, a.scope(), "<leader>mn", false))
                .child(line(t, "makes one", t.ty.ui, t.c.fg.alt))
                .on_press(|a: &mut App| {
                    if a.scope().ctx == Ctx::Metrics {
                        super::pickers::show(a, "chart.new")
                    }
                })
        };
        return body.child(msg.mx(12.).mt(14.));
    }
    let width = list::width(a);
    let head_height = 28.;
    let selected = selected_index(a, &rows);
    for (i, c) in rows.iter().enumerate() {
        if i == 0 || rows[i - 1].project != c.project {
            let count = rows[i..]
                .iter()
                .take_while(|p| p.project == c.project)
                .count();
            body = body.child(
                row()
                    .mt(14.)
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
        let on = selected == Some(i);
        let mut head = row().h(head_height).w_full().center_y().gap(8.).child(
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
        let same_group = rows
            .get(i + 1)
            .is_some_and(|next| next.project == c.project);
        let mut pin = col()
            .w_full()
            .h(head_height + ui::PIN_STRIP_HEIGHT)
            .px(12.)
            .mb(if same_group { 12. } else { 0. });
        if on {
            pin = pin.fill(t.c.surface.cursor_read);
            if list::cursor_active(a) && a.hints.is_none() {
                pin = pin.child(
                    rune::el()
                        .absolute(0., 0.)
                        .w(2.)
                        .h_full()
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
            pin.key(pin_key(i))
                .on_press(move |a: &mut App| {
                    if a.floats.is_empty() {
                        a.focus = crate::app::Focus::Stage;
                        select(a, Some(c.clone()));
                    }
                })
                .on_double_press(|a: &mut App| {
                    if a.floats.is_empty() {
                        let from = crate::nav::here(a);
                        open_selected(a);
                        crate::nav::left(a, from)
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
