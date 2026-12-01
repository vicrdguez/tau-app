use std::cell::OnceCell;

use rune::{El, col, row, text};
use tau_client::AttachmentSnapshot;

use crate::{app::App, screens::screenshot, theme::Theme, ui};

#[derive(Default)]
pub(crate) struct Files(Vec<File>);

struct File {
    snapshot: AttachmentSnapshot,
    png: bool,
    excerpt: Option<String>,
    preview: OnceCell<rune::Image>,
}

impl File {
    fn new(snapshot: AttachmentSnapshot) -> Self {
        let reference = snapshot.reference();
        let excerpt = reference.id.ends_with(".txt").then(|| {
            let bytes = snapshot.bytes();
            String::from_utf8_lossy(&bytes[..bytes.len().min(512)])
                .lines()
                .next()
                .unwrap_or_default()
                .chars()
                .take(100)
                .collect()
        });
        Self {
            png: reference.id.ends_with(".png"),
            excerpt,
            snapshot,
            preview: OnceCell::new(),
        }
    }

    fn image(&self, app: &App) -> &rune::Image {
        self.preview
            .get_or_init(|| app.images.load(self.snapshot.bytes()))
    }
}

impl Files {
    pub(crate) fn restore(snapshots: Vec<AttachmentSnapshot>) -> Self {
        Self(snapshots.into_iter().map(File::new).collect())
    }

    pub(crate) fn snapshots(&self) -> Vec<AttachmentSnapshot> {
        self.0.iter().map(|f| f.snapshot.clone()).collect()
    }

    pub(crate) fn add(&mut self, snapshots: Vec<AttachmentSnapshot>) -> Result<(), &'static str> {
        if self.0.len() + snapshots.len() > 128 {
            return Err("Choose at most 128 attachments per message.");
        }
        let size = self.0.iter().map(|f| f.snapshot.len()).sum::<usize>()
            + snapshots.iter().map(AttachmentSnapshot::len).sum::<usize>();
        if size > 16 * 1024 * 1024 {
            return Err("Attachments exceed 16 MiB in total. Nothing was added.");
        }
        self.0.extend(snapshots.into_iter().map(File::new));
        Ok(())
    }

    pub(crate) fn remove(&mut self, index: usize) {
        if index < self.0.len() {
            self.0.remove(index);
        }
    }

    pub(crate) fn is_empty(&self) -> bool {
        self.0.is_empty()
    }
    pub(crate) fn has_png(&self) -> bool {
        self.0.iter().any(|f| f.png)
    }
    pub(crate) fn invalid_png(&self, app: &App) -> bool {
        self.0
            .iter()
            .any(|f| f.png && f.image(app).error().is_some())
    }

    pub(crate) fn view(
        &self,
        t: Theme,
        app: &App,
        prefix: &str,
        removable: bool,
        remove: fn(&mut App, usize),
    ) -> El {
        let mut list = col().w_full().gap(4.0);
        for (i, file) in self.0.iter().enumerate() {
            let legacy = prefix == "start" && i == 0 && file.png;
            let key = |kind: &str| {
                if legacy {
                    format!("start-image-{kind}")
                } else {
                    format!("{prefix}-attachment-{kind}-{i}")
                }
            };
            let mut item = row().w_full().center_y().gap(8.0);
            if file.png {
                item = item.child(screenshot::thumbnail(
                    t,
                    file.image(app),
                    &key("preview"),
                    96.0,
                    64.0,
                ));
            }
            let mut label = col()
                .grow(1.0)
                .min_w(0.0)
                .child(
                    text(file.snapshot.name().to_owned())
                        .font(t.ty.ui_small)
                        .color(t.c.fg.default),
                )
                .child(
                    text(format!("{} bytes", file.snapshot.len()))
                        .font(t.ty.ui_small)
                        .color(t.c.fg.muted),
                );
            if let Some(excerpt) = &file.excerpt {
                label = label.child(
                    text(excerpt.clone())
                        .font(t.ty.mono_small)
                        .color(t.c.fg.alt),
                );
            }
            list = list.child(
                item.child(label).child(
                    ui::control(
                        text("Remove")
                            .font(t.ty.ui_small)
                            .color(t.c.fg.alt)
                            .px(8.0)
                            .h(24.0),
                        format!("Remove {}", file.snapshot.name()),
                        removable,
                        move |a: &mut App, _| remove(a, i),
                    )
                    .key(key("remove")),
                ),
            );
        }
        if !app.link.supports_attachments() {
            list = list.child(
                text("Legacy server: text files go in the prompt; one small PNG can go inline.")
                    .font(t.ty.ui_small)
                    .color(t.c.fg.muted),
            );
        }
        col()
            .key(format!("{prefix}-attachments"))
            .w_full()
            .max_h(184.0)
            .scroll(rune::ScrollSpec {
                stick_bottom: false,
            })
            .child(list)
    }
}
