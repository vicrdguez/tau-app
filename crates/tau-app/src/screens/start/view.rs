use super::{Blocker, StartWith, ThinkingLevel, blocker};
use crate::{
    app::{App, Focus},
    assets::carbon,
    content::line,
    theme::Theme,
    ui,
};
use rune::{El, col, icon, row, text, text_input};

/// One of the page's controls (`spec.md` §5.2): `seq` printed in it, and a press that does what
/// that key does, while it is lit.
fn control(t: Theme, scope: ui::Scope, seq: &'static str, id: &str, name: &str, body: El) -> El {
    let key = t.keymap.chip(seq, scope.mode, scope.ctx);
    ui::control(
        body,
        ui::with_keys(name, &[&key]),
        key.lit,
        move |a: &mut App, tx| crate::app::commands::press_key(a, seq, tx),
    )
    .key(id)
}

/// The wordmark, the composer and the start line, which ride a float's edge if it would cover
/// them.
pub(super) const BLOCK: &str = "start-block";

pub(super) fn view(t: Theme, a: &App) -> El {
    let s = &a.screens.start;
    let stage_keys = a.focus == Focus::Stage && a.floats.is_empty();
    let active = stage_keys && !s.frozen();
    let retry = super::retryable_image(a);
    let insert = active && super::editor_mode(&s.editor) == crate::keys::Mode::Insert;
    let block = blocker(a);
    let mut edit = s.editor.edit.clone();
    edit.focused = insert;
    let input = text_input(&edit, t.ty.prose)
        .wrap_anywhere()
        .caret(t.c.state.attn, t.c.surface.selection)
        .color(t.c.fg.default)
        .placeholder("What do you want to work on?", t.c.fg.muted)
        .on_edit(|a: &mut App| &mut a.screens.start.editor.edit)
        .on_input_key(crate::app::input::on_field_key)
        .on_input_paste(super::paste)
        .label("What do you want to work on?")
        .key("start-composer")
        .w_full()
        .min_h(60.0)
        .max_h(252.0);
    let input = if active { input } else { input.inert() };
    let scope = if active {
        a.scope()
    } else {
        ui::Scope {
            ctx: crate::keys::Ctx::Confirm,
            mode: crate::keys::Mode::Readback,
        }
    };
    let footer = if s.frozen() && !retry {
        let words = if s.pending.is_some() {
            "starting…"
        } else {
            "sending screenshot…"
        };
        text(words).font(t.ty.ui_small).color(t.c.fg.alt)
    } else if !a.floats.is_empty() {
        rune::el().h(16.0)
    } else {
        let word = if retry {
            "retry screenshot"
        } else {
            match block {
                Blocker::Options(_) => "set its options",
                Blocker::NoProjects => "bind a project",
                _ => "start",
            }
        };
        let scope = if retry && stage_keys {
            a.scope()
        } else {
            scope
        };
        let hint = row()
            .center_y()
            .gap(6.0)
            .child(ui::hint(t, scope, "<D-CR>"))
            .child(text(word).font(t.ty.ui_small).color(t.c.fg.muted));
        let mut r =
            row()
                .center_y()
                .gap(6.0)
                .child(control(t, scope, "<D-CR>", "start-send", word, hint));
        if super::editor_mode(&s.editor) == crate::keys::Mode::Normal {
            r = r.child(text("· i writes").font(t.ty.hint).color(t.c.fg.muted));
        }
        r
    };
    let mut composer = col()
        .w_full()
        .min_h(112.0)
        .px(15.0)
        .pt(19.0)
        .pb(11.0)
        .gap(6.0)
        .fill(t.c.surface.raised)
        .border(
            1.0,
            if insert {
                t.c.state.attn
            } else {
                t.c.border.hairline
            },
        )
        .radius(t.l.radius.surface)
        .child(input);
    if let Some(draft) = &s.image {
        let image = draft.preview(&a.images);
        let preview =
            super::super::screenshot::thumbnail(t, image, "start-image-preview", 144.0, 96.0);
        let remove = ui::control(
            text("Remove")
                .font(t.ty.ui_small)
                .color(if super::removable_image(a) {
                    t.c.fg.default
                } else {
                    t.c.fg.muted
                })
                .px(8.0)
                .h(24.0),
            "Remove screenshot".into(),
            super::removable_image(a),
            super::remove_image,
        )
        .key("start-image-remove");
        composer = composer.child(row().gap(8.0).center_y().child(preview).child(remove));
        if let Blocker::ImageUnsupported(words) = block
            && s.submitted_image.is_none()
        {
            composer = composer.child(
                text(words)
                    .wrap()
                    .font(t.ty.ui_small)
                    .color(t.c.text.failed),
            );
        }
    }
    let composer = composer.child(row().child(rune::spacer()).child(footer));
    let part = || row().center_y().gap(8.0);
    let project = |name: &str, body: El| {
        control(
            t,
            scope,
            "<M-p>",
            "start-project",
            name,
            body.child(ui::hint(t, scope, "<M-p>")),
        )
    };
    let mut startline = part().mt(12.0).px(4.0);
    match block {
        Blocker::NoProjects => {
            startline = startline.child(
                text("No projects yet")
                    .font(t.ty.ui_small)
                    .color(t.c.fg.alt),
            )
        }
        Blocker::ChooseProject => {
            startline = startline.child(project(
                "Choose a project",
                part().child(
                    text("choose a project")
                        .font(t.ty.ui_small)
                        .color(t.c.fg.alt),
                ),
            ))
        }
        _ => {
            let p = s.project.as_deref().unwrap_or("");
            startline = startline
                .child(project(
                    &format!("Project: {p}"),
                    part()
                        .child(icon(&carbon::FOLDER, 13.0).color(t.c.fg.muted))
                        .child(line(t, p, t.ty.ui_small, t.c.kind.worker)),
                ))
                .child(text("·").font(t.ty.ui_small).color(t.c.fg.muted));
            let mut workflow = part();
            let mut name = "Workflow: ".to_string();
            match &s.with {
                Some(StartWith::Workflow(w)) => {
                    name.push_str(&format!("{w} workflow"));
                    workflow = workflow
                        .child(line(t, w, t.ty.mono_small, t.c.fg.default))
                        .child(text("workflow").font(t.ty.ui_small).color(t.c.fg.alt));
                }
                Some(StartWith::Model(m)) if block != Blocker::NoModels => {
                    let model = m.model.rsplit('/').next().unwrap_or(&m.model);
                    name.push_str(&format!("bare agent, {model}"));
                    workflow = workflow
                        .child(text("bare agent ·").font(t.ty.ui_small).color(t.c.fg.alt))
                        .child(line(t, model, t.ty.mono_small, t.c.fg.default));
                    if m.thinking != ThinkingLevel::Off {
                        let thinking = format!("thinking {}", m.thinking.word());
                        name.push_str(&format!(", {thinking}"));
                        workflow = workflow.child(
                            text(format!("· {thinking}"))
                                .font(t.ty.ui_small)
                                .color(t.c.fg.alt),
                        );
                    }
                }
                _ => {
                    let words = if block == Blocker::Loading {
                        super::super::NOTHING_RECEIVED
                    } else {
                        "bare agent · no models on the server"
                    };
                    name.push_str(&words.replace(" · ", ", "));
                    workflow = workflow.child(text(words).font(t.ty.ui_small).color(t.c.fg.alt));
                }
            }
            let error = match &block {
                Blocker::Options(s) => Some(s.as_str()),
                Blocker::Missing(_) => Some("missing on the server"),
                _ => None,
            };
            if let Some(error) = error {
                name.push_str(&format!(", {error}"));
                workflow = workflow
                    .child(text("·").font(t.ty.ui_small).color(t.c.fg.muted))
                    .child(line(t, error, t.ty.ui_small, t.c.text.failed));
            }
            startline = startline.child(control(
                t,
                scope,
                "<M-w>",
                "start-workflow",
                &name,
                workflow.child(ui::hint(t, scope, "<M-w>")),
            ));
        }
    }
    let mut content = col()
        .key(BLOCK)
        .w(640.0)
        .max_w((a.window[0] - 32.0).max(0.0))
        .mt(-80.0)
        .child(row().justify_center().child(ui::wordmark(t, 44.0)).mb(36.0))
        .child(composer)
        .child(startline);
    if let Some(failure) = &s.failure {
        content = content.child(
            row()
                .gap(6.0)
                .mt(10.0)
                .px(4.0)
                .child(icon(&carbon::HELP, 12.0).color(t.c.state.unknown))
                .child(
                    line(
                        t,
                        failure.strip_prefix("? ").unwrap_or(failure),
                        t.ty.ui_small,
                        t.c.fg.default,
                    )
                    .wrap()
                    .grow(1.0)
                    .min_w(0.0),
                ),
        );
    }
    // 32.5 % of the stage's height: a float never takes room from it (`Room::Lift`).
    col()
        .w_full()
        .h_full()
        .child(col().grow(0.325).min_h(104.0))
        .child(col().grow(0.675).min_h(0.0).items_center().child(content))
}
