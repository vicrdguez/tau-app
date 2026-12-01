use std::cell::RefCell;
use std::collections::HashMap;

use rune::{ClipboardContent, El, Image, SurfaceFit, Tx, col, el, row, text};
use tau_client::{AttachmentSnapshot, DecisionRef, Project};

use super::notes::{Draft, NoteImage};
use super::reader::{self, record};
use crate::app::App;
use crate::content::png_id;
use crate::floats::Float;
use crate::keys::{Ctx, Mode};
use crate::screens::{ScreenFloat, ScreenId};
use crate::theme::Theme;
use crate::ui::{self, Badge, Scope, Shell};

pub(super) type Thumbnails = RefCell<HashMap<(Project, String), Image>>;

pub(super) fn blocked(app: &App, d: &DecisionRef) -> Option<&'static str> {
    if !app.link.supports_attachments() {
        Some("This server does not support note images.")
    } else if !record(app, d).is_some_and(|v| v.decision.annotation_images) {
        Some("This decision does not support note images.")
    } else {
        None
    }
}

pub(super) fn paste(app: &mut App, clip: &ClipboardContent, _: &mut Tx) -> bool {
    let Some(image) = clip.image() else {
        return false;
    };
    let Some(e) = &app.screens.decision.editing else {
        return false;
    };
    if let Some(reason) = blocked(app, &e.decision) {
        app.say(reason);
        return true;
    }
    let all = app
        .screens
        .decision
        .notes
        .of(&e.decision)
        .iter()
        .flat_map(|n| &n.images);
    let (count, bytes) = all.fold((0usize, image.png().len()), |(count, bytes), img| {
        (
            count + 1,
            bytes
                + match img {
                    NoteImage::Captured(s) => s.len(),
                    NoteImage::Recorded(_) => 0,
                },
        )
    });
    if count >= 128 || bytes > 16 * 1024 * 1024 {
        app.say("An answer can include at most 128 files and 16 MiB. Remove an image before adding another.");
        return true;
    }
    match AttachmentSnapshot::from_bytes("Screenshot.png".into(), image.png()) {
        Ok(s) => reader::save_edit(app, |images| images.push(NoteImage::Captured(s))),
        Err(reason) => app.say(reason),
    }
    clip.text().is_empty()
}

pub(super) fn note_images(
    t: Theme,
    app: &App,
    d: &DecisionRef,
    note: &Draft,
    prefix: &str,
    edit: bool,
) -> Vec<El> {
    note.images
        .iter()
        .enumerate()
        .map(|(i, img)| {
            let r = img.reference();
            let key = format!("{prefix}-{i}");
            let thumb = match img {
                NoteImage::Captured(s) => {
                    let image = cached(app, &d.project, &r.id, || app.images.load(s.bytes()));
                    picture(t, image, &r.name, &key, 88.0)
                }
                NoteImage::Recorded(_) => remote(t, app, &d.project, &r.id, &r.name, &key, 88.0),
            };
            if !edit {
                return thumb;
            }
            let remove = ui::control(
                text("Remove").font(t.ty.ui_small).color(t.c.fg.alt).px(4.0),
                format!("Remove {}", r.name),
                true,
                move |a: &mut App, tx| {
                    tx.focus("decision-note", false);
                    reader::save_edit(a, |images| {
                        if i < images.len() {
                            images.remove(i);
                        }
                    });
                },
            )
            .key(format!("note-image-remove-{i}"));
            col().w_full().child(thumb).child(remove)
        })
        .collect()
}

pub(super) fn figure(t: Theme, app: &App, project: &Project, id: &str, alt: &str) -> El {
    col().w_full().child(remote(
        t,
        app,
        project,
        id,
        alt,
        &format!("decision-figure-{id}"),
        180.0,
    ))
}

fn cached(app: &App, project: &Project, id: &str, load: impl FnOnce() -> Image) -> Image {
    app.screens
        .decision
        .thumbnails
        .borrow_mut()
        .entry((project.clone(), id.to_owned()))
        .or_insert_with(load)
        .clone()
}

fn remote(
    t: Theme,
    app: &App,
    project: &Project,
    id: &str,
    alt: &str,
    key: &str,
    height: f32,
) -> El {
    let alt = if alt.is_empty() { "Figure" } else { alt };
    let placeholder = |state| {
        row().w_full().h(height).center_y().child(
            text(format!("{alt} · {state}"))
                .font(t.ty.ui_small)
                .color(t.c.fg.muted)
                .wrap_anywhere(),
        )
    };
    if !png_id(id) {
        return placeholder("Image unavailable");
    }
    match app.link.attachment(project, id) {
        Some(Ok(bytes)) if bytes.starts_with(b"\x89PNG\r\n\x1a\n") => picture(
            t,
            cached(app, project, id, || app.images.load(bytes)),
            alt,
            key,
            height,
        ),
        None if app.link.supports_attachments()
            && app.link.status().phase == tau_client::LinkPhase::Live =>
        {
            let (p, id) = (project.clone(), id.to_owned());
            placeholder("Loading image")
                .key(format!("load-{key}"))
                .on_layout(move |a: &mut App, _| {
                    a.link.fetch_attachment(p.clone(), id.clone());
                })
        }
        _ => placeholder("Image unavailable"),
    }
}

fn picture(t: Theme, image: Image, alt: &str, key: &str, height: f32) -> El {
    let alt = if alt.is_empty() { "Figure" } else { alt }.to_owned();
    let caption = if image.error().is_some() {
        format!("{alt} · Image unavailable")
    } else {
        alt.clone()
    };
    let body = col()
        .w_full()
        .key(key)
        .child(
            el().w_full()
                .h((height - 22.0).max(1.0))
                .pixels_fit(image.pixels(), SurfaceFit::Fit),
        )
        .child(
            text(caption)
                .font(t.ty.ui_small)
                .color(t.c.fg.alt)
                .wrap_anywhere(),
        );
    if image.error().is_some() {
        return body;
    }
    body.role("button")
        .label(format!("Inspect {alt} at full size"))
        .on_press(move |app: &mut App| {
            app.open_float(Float::Screen(Box::new(Inspect {
                alt: alt.clone(),
                image: image.clone(),
            })))
        })
}

pub(super) fn inspect_here(app: &mut App) {
    use pulldown_cmark::{Event, Parser, Tag};
    let Some(d) = reader::shown(app) else { return };
    let Some(super::state::Cursor::Text(at)) = reader::cursor(app, &d) else {
        return;
    };
    let Some(doc) = reader::doc(app, &d) else {
        return;
    };
    let Some(b) = doc.block_of(at) else { return };
    let Some(view) = record(app, &d) else { return };
    let block = &view.text[doc.blocks[b].range.clone()];
    let figures = Parser::new(block)
        .into_offset_iter()
        .filter_map(|(event, range)| {
            if let Event::Start(Tag::Image { dest_url, .. }) = event {
                let id = dest_url.strip_prefix("attachment:")?.to_owned();
                if png_id(&id) {
                    return Some((id, range));
                }
            }
            None
        });
    let Some((id, r)) = figures.min_by_key(|(_, r)| !r.contains(&(at - doc.blocks[b].range.start)))
    else {
        return;
    };
    let alt = Parser::new(&block[r])
        .filter_map(|event| match event {
            Event::Text(s) | Event::Code(s) => Some(s.to_string()),
            _ => None,
        })
        .collect::<String>();
    if let Some(Ok(bytes)) = app.link.attachment(&d.project, &id)
        && bytes.starts_with(b"\x89PNG\r\n\x1a\n")
    {
        let image = cached(app, &d.project, &id, || app.images.load(bytes));
        if image.error().is_none() {
            app.open_float(Float::Screen(Box::new(Inspect { alt, image })));
            return;
        }
    }
    app.say("Image unavailable");
}

pub(super) fn detail_here(app: &mut App) {
    let Some(d) = reader::shown(app) else { return };
    let Some(v) = record(app, &d) else { return };
    let shown: Vec<Draft> = if v.decision.status == tau_client::wire::DecisionStatus::Answered {
        v.decision
            .annotations
            .iter()
            .map(Draft::from_annotation)
            .collect()
    } else {
        app.screens.decision.notes.of(&d).to_vec()
    };
    if let Some(i) = reader::note_at_cursor(app, &d, &shown) {
        let n = &shown[i];
        let quote = n
            .range
            .as_ref()
            .and_then(|r| {
                v.text.get(
                    super::doc::byte_of(&v.text, r.start as usize)?
                        ..super::doc::byte_of(&v.text, r.end as usize)?,
                )
            })
            .unwrap_or("on the whole")
            .to_owned();
        app.open_float(Float::Screen(Box::new(NoteDetail {
            decision: d,
            note: n.clone(),
            quote,
        })));
    } else {
        inspect_here(app);
    }
}

struct NoteDetail {
    decision: DecisionRef,
    note: Draft,
    quote: String,
}
impl ScreenFloat for NoteDetail {
    fn owner(&self) -> ScreenId {
        ScreenId::Decision
    }
    fn scope(&self) -> Scope {
        Scope {
            ctx: Ctx::Peek,
            mode: Mode::Peek,
        }
    }
    fn badge(&self) -> Badge {
        Badge::Peek
    }
    fn view(&self, t: Theme, app: &App) -> El {
        ui::shell(
            t,
            Shell {
                title: ui::title(t, "Note"),
                tag: None,
                subtitle: None,
                meta: None,
                body: col()
                    .w_full()
                    .px(t.l.float.padding_x)
                    .child(
                        text(self.quote.clone())
                            .font(t.ty.ui_small)
                            .color(t.c.fg.muted)
                            .wrap_anywhere(),
                    )
                    .child(
                        text(self.note.text.clone())
                            .font(t.ty.ui)
                            .color(t.c.fg.default)
                            .wrap_anywhere(),
                    )
                    .children(note_images(
                        t,
                        app,
                        &self.decision,
                        &self.note,
                        "note-detail-image",
                        false,
                    )),
                hints: vec![ui::float_hint(t, self.scope(), &["<Esc>"], "return")],
                input: None,
            },
        )
    }
}

struct Inspect {
    alt: String,
    image: Image,
}
impl ScreenFloat for Inspect {
    fn owner(&self) -> ScreenId {
        ScreenId::Decision
    }
    fn scope(&self) -> Scope {
        Scope {
            ctx: Ctx::Peek,
            mode: Mode::Peek,
        }
    }
    fn badge(&self) -> Badge {
        Badge::Peek
    }
    fn view(&self, t: Theme, _: &App) -> El {
        let [w, h] = self.image.size().unwrap_or([1, 1]);
        ui::shell(
            t,
            Shell {
                title: ui::title(t, &self.alt),
                tag: None,
                subtitle: Some(format!("{w} × {h} pixels")),
                meta: None,
                body: col().w_full().scroll_x().child(
                    el().key("decision-image-full")
                        .role("image")
                        .label(self.alt.clone())
                        .size(w as f32, h as f32)
                        .pixels_fit(self.image.pixels(), SurfaceFit::Fit),
                ),
                hints: vec![ui::float_hint(t, self.scope(), &["<Esc>"], "return")],
                input: None,
            },
        )
    }
}
