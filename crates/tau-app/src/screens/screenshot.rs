use crate::theme::Theme;
use rune::{El, Image, SurfaceFit, el, text};

pub(super) fn thumbnail(t: Theme, image: &Image, key: &str, width: f32, height: f32) -> El {
    if image.error().is_some() {
        return unavailable(t);
    }
    let name = image.size().map_or_else(
        || "Screenshot".into(),
        |[w, h]| format!("Screenshot, {w} × {h} pixels"),
    );
    el().key(key)
        .label(name)
        .role("image")
        .w(width)
        .h(height)
        .radius(t.l.radius.surface)
        .fill(t.c.surface.read)
        .pixels_fit(image.pixels(), SurfaceFit::Fit)
}

pub(super) fn unavailable(t: Theme) -> El {
    text("Screenshot unavailable")
        .font(t.ty.ui_small)
        .color(t.c.fg.muted)
}
