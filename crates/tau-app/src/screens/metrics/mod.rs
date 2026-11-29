pub mod chart;
#[cfg(test)]
mod tests;
use super::Screen;
use crate::{
    app::{App, Handler, Stage},
    frame::Place,
    keys::Ctx,
    theme::Theme,
};
use rune::El;

pub struct Metrics;

impl Screen for Metrics {
    fn ctx(&self, _: &App) -> Ctx {
        Ctx::Metrics
    }
    fn globals(&self) -> Vec<(&'static str, Handler)> {
        vec![("open.metrics", |a, _, _| {
            a.show(Stage::Place(Place::Metrics))
        })]
    }
    fn view(&self, t: Theme, _: &App) -> El {
        super::stub(t, "Metrics", "No pinned charts yet · ␣mn makes one")
    }
}
