//! The conversation view's own state, per conversation, and what the drawn frame says of the one
//! the stage shows.

use std::cell::RefCell;
use std::collections::HashMap;

use rune::TextEdit;
use tau_client::clock::{Clock, SystemClock};
use tau_client::model::Transcript as Held;
use tau_client::shapes::{Content, ConversationState, Docs, EntryBody};
use tau_client::streams::{Phase, StreamKey};
use tau_client::{ConvRef, ConversationId, EntryId, TaskId, Wall};

use super::transcript::{Folds, Item, Stop, build, stops};
use crate::app::{App, Stage, conv_ref};
use crate::editor::{Editor, Lines};

#[derive(Default)]
pub struct State {
    pub(super) convs: HashMap<ConvRef, Conv>,
    pub(super) attachments_loaded: bool,
    thumbnails: RefCell<Thumbnails>,
    /// The wall clock, pinned by scenes and tests to the fixture's `now`.
    pub clock: Option<Wall>,
    /// Where the transcript scrolls on the next frame.
    pub reveal: Option<Reveal>,
    /// The running count last drawn, so `poll` redraws only when it reads differently.
    pub ticked: Option<String>,
    pub(super) pulse: Pulse,
}

pub(super) struct Pulse {
    pub glyph: rune::LiveText,
    pub elapsed: rune::LiveText,
    pub verb: &'static str,
}

impl Default for Pulse {
    fn default() -> Self {
        Self {
            glyph: rune::LiveText::new("✦"),
            elapsed: rune::LiveText::new(""),
            verb: "",
        }
    }
}

#[derive(Default)]
struct Thumbnails {
    conv: Option<ConvRef>,
    images: HashMap<(EntryId, usize), rune::Image>,
}

/// A scroll applied by the input transaction, or by poll for a lifecycle change.
#[derive(Clone, Debug, PartialEq)]
pub enum Reveal {
    /// The stop at the transcript's top: a scene's starting view.
    Top(Stop),
    /// Just far enough to show the stop.
    Into(Stop),
    /// Reopen a saved stop once the transcript is loaded.
    Restore(Stop),
    Bottom,
}

#[derive(Default)]
pub enum Follow {
    #[default]
    On,
    Off {
        since: Option<EntryId>,
        /// `␣tf` paused it, so only `G`, `␣tf` or the badge resume it, not reaching the end.
        held: bool,
    },
}

impl Follow {
    pub fn on(&self) -> bool {
        matches!(self, Self::On)
    }
}

/// One conversation's view on this device.
pub struct Conv {
    /// The composer's draft, kept when the view closes (`spec.md` §3.3).
    pub composer: Editor,
    pub(super) files: crate::screens::start::files::Files,
    pub(super) submission: Option<tau_client::WriteId>,
    /// The composer has the keys.
    pub composing: bool,
    /// The reader's stop. None tracks the last stop.
    pub cursor: Option<Stop>,
    pub follow: Follow,
    pub folds: Folds,
    /// The run `␣cx` was sent for: stop stays off until the view shows it gone or a new one.
    pub stop_sent: Option<TaskId>,
}

impl Default for Conv {
    fn default() -> Self {
        Conv {
            composer: Editor::new("", Lines::Multi),
            files: Default::default(),
            submission: None,
            composing: false,
            cursor: None,
            follow: Follow::On,
            folds: Folds::new(),
            stop_sent: None,
        }
    }
}

impl State {
    pub(crate) fn saved(&self) -> Vec<(ConvRef, String, Option<Stop>)> {
        self.convs
            .iter()
            .map(|(id, c)| (id.clone(), c.composer.text().into(), c.cursor.clone()))
            .collect()
    }

    pub fn conv(&self, c: &ConvRef) -> Option<&Conv> {
        self.convs.get(c)
    }

    pub fn conv_mut(&mut self, c: &ConvRef) -> &mut Conv {
        self.convs.entry(c.clone()).or_default()
    }

    pub(super) fn thumbnail(
        &self,
        cache: &rune::ImageCache,
        shown: &Shown<'_>,
        id: EntryId,
        part: usize,
    ) -> Option<rune::Image> {
        let EntryBody::User { content, .. } = &shown.held?.entries.get(&id)?.body else {
            return None;
        };
        let Content::Image {
            mime_type,
            bytes: Some(bytes),
        } = content.get(part)?
        else {
            return None;
        };
        if mime_type != "image/png" || !bytes.starts_with(b"\x89PNG\r\n\x1a\n") {
            return None;
        }
        let mut thumbs = self.thumbnails.borrow_mut();
        if thumbs.conv.as_ref() != Some(&shown.conv) {
            thumbs.images.clear();
            thumbs.conv = Some(shown.conv.clone());
        }
        Some(
            thumbs
                .images
                .entry((id, part))
                .or_insert_with(|| cache.load(bytes.as_slice()))
                .clone(),
        )
    }

    pub fn now(&self) -> Wall {
        self.clock.unwrap_or_else(|| SystemClock.now().wall)
    }
}

/// The conversation the stage shows, as the drawn frame has it.
pub struct Shown<'a> {
    pub conv: ConvRef,
    pub held: Option<&'a Held>,
    pub docs: Option<&'a Docs>,
    pub state: ConversationState,
    /// Its `open` stream is live, so `pi.live` is current (`spec.md` §4.9).
    pub up: bool,
    /// When its documents last came.
    pub at: Option<Wall>,
    pub owner: Option<ConversationId>,
}

impl Shown<'_> {
    pub fn run_age(&self, now: Wall) -> Option<std::time::Duration> {
        let first = self.docs?.live.run.as_ref()?.first?;
        let at = match &self.held?.entries.get(&first)?.body {
            EntryBody::User { timestamp, .. } => (*timestamp)?,
            EntryBody::Assistant(m) => m.timestamp?,
            _ => return None,
        };
        Some(crate::time::between(Wall(at), now))
    }
}

pub fn shown(app: &App) -> Option<Shown<'_>> {
    let Stage::Item(item) = &app.stage else {
        return None;
    };
    let conv = conv_ref(item)?;
    let server = app.link.server();
    let held = server.transcripts.get(&conv);
    let docs = held.and_then(|h| h.docs.value());
    let up =
        app.link.status().streams.iter().any(|(k, s)| {
            *k == StreamKey::Open(conv.clone()) && matches!(s.phase, Phase::Live { .. })
        });
    let owner = server
        .conversations
        .get(&conv.project)
        .and_then(|k| k.value())
        .and_then(|rows| rows.iter().find(|r| r.conversation == conv.id))
        .and_then(|r| r.owner.as_ref())
        .map(|o| o.conversation);
    Some(Shown {
        state: docs.map_or(ConversationState::Idle, |d| d.live.state()),
        at: held.and_then(|h| h.docs.at()),
        held,
        docs,
        up,
        owner,
        conv,
    })
}

/// The transcript's items under this device's folds.
pub fn items(app: &App, s: &Shown) -> Vec<Item> {
    let folds = app.screens.conversation.conv(&s.conv).map(|c| &c.folds);
    match (s.held, folds) {
        (Some(h), Some(f)) => build(h, f),
        (Some(h), None) => build(h, &Folds::new()),
        (None, _) => Vec::new(),
    }
}

/// The stop the cursor is on: where it was left, or the last if unset or gone.
pub fn current_stop(app: &App, s: &Shown) -> Option<Stop> {
    let all = stops(&items(app, s));
    let left = app
        .screens
        .conversation
        .conv(&s.conv)
        .and_then(|c| c.cursor.as_ref());
    left.filter(|c| all.contains(c))
        .or_else(|| all.last())
        .cloned()
}

/// Whether the transcript follows its end.
pub fn following(app: &App) -> bool {
    shown(app).is_none_or(|s| {
        app.screens
            .conversation
            .conv(&s.conv)
            .is_none_or(|c| c.follow.on())
    })
}

/// The shown conversation's composer, for its field's `on_edit`.
pub fn composer_edit(app: &mut App) -> &mut TextEdit {
    let conv = match &app.stage {
        Stage::Item(item) => conv_ref(item),
        _ => None,
    };
    match conv {
        Some(c) => &mut app.screens.conversation.conv_mut(&c).composer.edit,
        None => {
            &mut app
                .screens
                .conversation
                .conv_mut(&ConvRef::new("", 0))
                .composer
                .edit
        }
    }
}

#[cfg(test)]
pub fn composer_text(app: &App) -> String {
    shown(app)
        .and_then(|s| app.screens.conversation.conv(&s.conv))
        .map(|c| c.composer.text().to_string())
        .unwrap_or_default()
}
