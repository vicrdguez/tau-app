//! Keys, from rune's event to what they do: the keymap engine resolves each key for the region
//! that has the keys; a command goes to its handler, and what is left goes to the region's own
//! handler (the sidebar's motions, a float's input).

#[cfg(test)]
mod motion_tests;

use rune::{KeyEvent, Spring, Tx};

use super::bottom::Closed;
use super::commands::{self, Invocation};
use super::{App, Focus, Stage};
use crate::floats::Float;
use crate::frame::{Row, SidebarPlace};
use crate::keys::{Code, Key, Outcome, from_rune};
use crate::screens;

#[derive(Clone, PartialEq)]
struct Moving {
    /// A float or which-key shows.
    float: bool,
    sidebar: Option<SidebarPlace>,
    details: bool,
    stage: Stage,
    page: u64,
}

impl Moving {
    fn of(app: &App) -> Self {
        Self {
            float: !app.floats.is_empty() || app.which_key(),
            sidebar: app.sidebar_place().filter(|_| screens::page(app).framed()),
            details: app.details_visible && screens::page(app).has_details(app),
            stage: app.stage.clone(),
            page: screens::page(app).moving(app),
        }
    }

    /// Whether a key's change moves: the float's edge whenever a float shows before or after it,
    /// since any key may change its height, and the frame's panels. A page change lands whole.
    fn moved_since(&self, before: &Self) -> bool {
        self.stage == before.stage
            && (self.float
                || before.float
                || self.sidebar != before.sidebar
                || self.details != before.details
                || self.page != before.page)
    }
}

/// Keys animate only the user-driven changes listed in visual-language.md §7.
pub fn on_key(app: &mut App, ev: &KeyEvent, tx: &mut Tx) -> bool {
    let before = Moving::of(app);
    let which_key = app
        .which_key()
        .then(|| (app.keys.pending().to_vec(), app.scope()));
    let handled = match from_rune(ev, tx.key_base()) {
        Some(key) => press(app, key, tx.key_repeat(), tx),
        None => false,
    };
    if let Some((keys, scope)) = which_key
        && !app.which_key()
        && app.floats.is_empty()
    {
        app.leave(Closed::WhichKey(keys, scope), before.stage.clone());
    }
    // Each float moves its cursor in its own handler, and every one of them runs from here.
    if !app.floats.is_empty() {
        reveal_float_cursor(tx);
    }
    let after = Moving::of(app);
    if app.theme().motion.on && after.moved_since(&before) {
        tx.animated();
        if before.float || after.float {
            float_moves(app.theme(), tx);
        }
    } else if app.keys.is_idle() {
        // Not for a key that leaves its sequence pending: it moves nothing, and must not snap the
        // key it shares a frame with (`␣;` typed at once still raises the palette).
        tx.instant();
    }
    handled
}

/// The float's edge, and what rides it, move together on the `panel` spring; the float's own
/// rows, cursor and colours land at once.
pub(super) fn float_moves(t: crate::theme::Theme, tx: &mut Tx) {
    tx.animated();
    tx.motion(t.motion.panel);
    tx.color_motion(Spring::NONE);
    tx.follow_edge();
}

/// Scrolls the top float's body just far enough to show its whole selected row, once the
/// commit this change causes is laid out.
pub fn reveal_float_cursor(tx: &mut Tx) {
    tx.scroll_into_view(crate::ui::FLOAT_CURSOR);
}

/// A focused field's `on_input_key`: the same keys, before the field types them.
pub fn on_field_key(app: &mut App, ev: &KeyEvent, tx: &mut Tx) -> bool {
    on_key(app, ev, tx)
}

/// One key. False hands it on (a float's field types it).
pub fn press(app: &mut App, key: Key, repeat: bool, tx: &mut Tx) -> bool {
    if crate::floats::settings::capturing(app) {
        return crate::floats::settings::capture(app, key, repeat);
    }
    if app.keys.is_idle() {
        app.echo = None;
        if crate::yank::key(app, key, tx) {
            return true;
        }
        if let Some(screen) = screens::holder(app)
            && screens::get(screen).object_key(app, key)
        {
            return true;
        }
    }
    let scope = app.scope();
    let handled = match app.keys.press(
        app.settings.keymap,
        scope.mode,
        scope.ctx,
        key,
        repeat,
        app.now,
    ) {
        Outcome::Pending => {
            tx.wake_after(super::which_key_delay(app.settings.keymap));
            true
        }
        Outcome::Cancelled | Outcome::Ignored => true,
        Outcome::Command {
            command,
            count,
            applies,
            keys,
        } => {
            commands::run(
                app,
                &Invocation {
                    command,
                    count,
                    applies,
                    keys,
                },
                tx,
            );
            true
        }
        Outcome::Builtin { keys, count } | Outcome::Unbound { keys, count } => {
            let from = crate::nav::is_jump(&keys).then(|| crate::nav::here(app));
            let taken = region(app, &keys, count);
            if let Some(from) = from {
                crate::nav::left(app, from);
            }
            taken
        }
    };
    if let Some(screen) = screens::holder(app) {
        screens::get(screen).reveal(app, tx);
    }
    handled
}

/// Keys no command took, for the region that has them: a screen family's (its page or its float),
/// a frame float's, or the sidebar's.
fn region(app: &mut App, keys: &[Key], count: Option<u32>) -> bool {
    if app.hints.is_some() {
        return true;
    }
    if let Some(screen) = screens::holder(app) {
        return screens::get(screen).keys(app, keys, count);
    }
    if matches!(app.floats.last(), Some((Float::Settings(_), _))) {
        return crate::floats::settings::other_keys(app, keys);
    }
    if let Some((f, _)) = app.floats.last_mut() {
        return float_keys(f, &app.history, keys);
    }
    if app.focus == Focus::Sidebar {
        sidebar_motion(app, keys, count.unwrap_or(1));
    }
    true
}

/// A float's own keys: typing goes to its field; Up and Down walk the `:` line's history.
fn float_keys(f: &mut Float, history: &[String], keys: &[Key]) -> bool {
    let [key] = keys else { return true };
    match f {
        Float::CmdLine(c) if matches!(key.code, Code::Up | Code::Down) => {
            let back = if key.code == Code::Up {
                (c.back + 1).min(history.len())
            } else {
                c.back.saturating_sub(1)
            };
            c.back = back;
            let line = if back == 0 {
                String::new()
            } else {
                history[history.len() - back].clone()
            };
            c.line.replace_text(line);
            c.cursor = 0;
            true
        }
        Float::Picker(p) => {
            p.cursor = 0;
            false
        }
        Float::Sheet(s) => {
            s.cursor = 0;
            false
        }
        Float::CmdLine(c) => {
            c.cursor = 0;
            false
        }
        Float::Confirm(_) | Float::Settings(_) | Float::Screen(_) => true,
    }
}

/// `j k gg G` over the sidebar's rows.
fn sidebar_motion(app: &mut App, keys: &[Key], count: u32) {
    let (rows, _) = app.sidebar_rows();
    let at = rows
        .iter()
        .position(|r| *r == app.sidebar_cursor)
        .unwrap_or(0);
    let last = rows.len() - 1;
    let to = match keys {
        [k] if *k == Key::char('j') => (at + count as usize).min(last),
        [k] if *k == Key::char('k') => at.saturating_sub(count as usize),
        [g, h] if *g == Key::char('g') && *h == Key::char('g') => 0,
        [k] if *k == Key::char('G') => last,
        _ => at,
    };
    app.sidebar_cursor = rows[to].clone();
}

/// Moves the sidebar's cursor to a row that still exists after an item closed.
pub(super) fn keep_cursor(app: &mut App, was: usize) {
    let (rows, _) = app.sidebar_rows();
    if !rows.contains(&app.sidebar_cursor) {
        app.sidebar_cursor = rows
            .get(was)
            .cloned()
            .filter(|r| *r != Row::Server)
            .or_else(|| rows.get(was.saturating_sub(1)).cloned())
            .unwrap_or(Row::New);
    }
}
