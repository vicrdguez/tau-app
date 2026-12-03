//! Local file selection. The host sees nothing until the composer submits its snapshots.
mod files;
#[cfg(test)]
mod tests;
#[cfg(test)]
mod window_tests;

use std::rc::Rc;
use std::sync::mpsc::{self, Receiver, TryRecvError};
use std::time::Duration;

use crate::app::{App, Stage};
use crate::theme::Theme;
use crate::ui;
use files::{Candidate, Kind, MAX_FILES};
use rune::{El, FileDialogOptions, FileDialogResult, Tx, col, row, text};
use tau_client::AttachmentSnapshot;

type Apply = fn(&mut App, Vec<AttachmentSnapshot>);
type Job<T> = Receiver<Result<T, String>>;
const PAGE: usize = 5;

#[derive(Default)]
pub(crate) struct State(Option<Session>);

impl State {
    pub(crate) fn active(&self) -> bool {
        self.0.is_some()
    }
}

struct Session {
    stage: Stage,
    start_project: Option<String>,
    apply: Apply,
    phase: Phase,
}

impl Session {
    fn current(&self, a: &App) -> bool {
        self.stage == a.stage
            && (a.stage != Stage::Start || self.start_project == a.screens.start.project)
    }
}

enum Phase {
    Choosing(Rc<()>),
    Scanning(Job<Vec<Candidate>>),
    Reviewing(Review),
    Copying(Review, Job<Vec<AttachmentSnapshot>>),
}

struct Review {
    rows: Vec<Candidate>,
    checked: Vec<bool>,
    page: usize,
}

impl Review {
    fn new(rows: Vec<Candidate>) -> Self {
        let checked = vec![rows.len() <= MAX_FILES; rows.len()];
        Self {
            rows,
            checked,
            page: 0,
        }
    }
    fn count(&self) -> usize {
        self.checked.iter().filter(|b| **b).count()
    }
}

fn background<T: Send + 'static>(
    tx: &mut Tx,
    work: impl FnOnce() -> Result<T, String> + Send + 'static,
) -> Result<Job<T>, String> {
    let (send, recv) = mpsc::sync_channel(1);
    rune::task::spawn("attachment picker", move || {
        let _ = send.send(work());
    })
    .map_err(|e| e.to_string())?;
    tx.wake_after(Duration::from_millis(30));
    Ok(recv)
}

fn choose(a: &mut App, tx: &mut Tx, kind: Kind, apply: Apply) {
    let ticket = Rc::new(());
    a.attach_files.0 = Some(Session {
        stage: a.stage.clone(),
        start_project: a.screens.start.project.clone(),
        phase: Phase::Choosing(ticket.clone()),
        apply,
    });
    let answer = move |a: &mut App, result: FileDialogResult, tx: &mut Tx| {
        let Some(s) = &a.attach_files.0 else { return };
        if !s.current(a)
            || !matches!(&s.phase, Phase::Choosing(current) if Rc::ptr_eq(current, &ticket))
        {
            return;
        }
        match result.map_err(|e| e.to_string()).and_then(|path| {
            path.map(|p| {
                background(tx, move || {
                    files::scan(&p, kind).map_err(|e| format!("{}: {e}", p.display()))
                })
            })
            .transpose()
        }) {
            Ok(Some(job)) => a.attach_files.0.as_mut().unwrap().phase = Phase::Scanning(job),
            Ok(None) => a.attach_files.0 = None,
            Err(e) => {
                a.attach_files.0 = None;
                a.say(e);
            }
        }
    };
    let options = FileDialogOptions {
        title: match kind {
            Kind::File => "Choose a file",
            Kind::Folder => "Choose a folder",
        }
        .into(),
        ..Default::default()
    };
    match kind {
        Kind::File => tx.open_file(options, answer),
        Kind::Folder => tx.open_folder(options, answer),
    }
}

fn confirm(a: &mut App, tx: &mut Tx) {
    let Some(mut s) = a.attach_files.0.take() else {
        return;
    };
    if !s.current(a) {
        return;
    }
    if let Phase::Reviewing(review) = s.phase {
        let rows: Vec<_> = review
            .rows
            .iter()
            .zip(&review.checked)
            .filter(|(_, checked)| **checked)
            .map(|(row, _)| row.clone())
            .collect();
        s.phase = match background(tx, move || files::capture(&rows)) {
            Ok(job) => Phase::Copying(review, job),
            Err(e) => {
                a.say(e);
                Phase::Reviewing(review)
            }
        };
    }
    a.attach_files.0 = Some(s);
}

fn receive<T>(job: &Job<T>, tx: &mut Tx) -> Option<Result<T, String>> {
    match job.try_recv() {
        Ok(r) => Some(r),
        Err(TryRecvError::Disconnected) => {
            Some(Err("File selection stopped. Choose again.".into()))
        }
        Err(TryRecvError::Empty) => {
            tx.wake_after(Duration::from_millis(30));
            None
        }
    }
}

pub(crate) fn poll(a: &mut App, tx: &mut Tx) -> bool {
    let Some(s) = &a.attach_files.0 else {
        return false;
    };
    if !s.current(a) {
        a.attach_files.0 = None;
        return true;
    }
    match &s.phase {
        Phase::Choosing(_) | Phase::Reviewing(_) => return false,
        Phase::Scanning(job) => match receive(job, tx) {
            None => return false,
            Some(Ok(rows)) => {
                if let Some(first) = rows.first() {
                    tx.focus_when_shown(format!("attach-toggle-{}", first.name), true);
                }
                a.attach_files.0.as_mut().unwrap().phase = Phase::Reviewing(Review::new(rows))
            }
            Some(Err(e)) => {
                a.attach_files.0 = None;
                a.say(e);
            }
        },
        Phase::Copying(_, job) => match receive(job, tx) {
            None => return false,
            Some(Ok(files)) => {
                let apply = s.apply;
                a.attach_files.0 = None;
                apply(a, files);
            }
            Some(Err(e)) => {
                let mut s = a.attach_files.0.take().unwrap();
                let Phase::Copying(review, _) = s.phase else {
                    unreachable!()
                };
                s.phase = Phase::Reviewing(review);
                a.attach_files.0 = Some(s);
                a.say(e);
            }
        },
    }
    true
}

fn control(
    t: Theme,
    key: &str,
    label: &str,
    enabled: bool,
    press: impl Fn(&mut App, &mut Tx) + 'static,
) -> El {
    ui::control(
        text(label.to_owned())
            .font(t.ty.ui_small)
            .color(if enabled {
                t.c.fg.default
            } else {
                t.c.fg.muted
            })
            .px(5.0)
            .py(3.0),
        label.into(),
        enabled,
        press,
    )
    .key(key)
    .focusable(enabled)
}

fn review_mut(a: &mut App) -> Option<&mut Review> {
    if let Phase::Reviewing(review) = &mut a.attach_files.0.as_mut()?.phase {
        Some(review)
    } else {
        None
    }
}

pub(crate) fn button(t: Theme, a: &App, apply: Apply) -> El {
    let Some(s) = a.attach_files.0.as_ref().filter(|s| s.current(a)) else {
        return row()
            .gap(6.0)
            .child(control(
                t,
                "attach-file",
                "Attach file…",
                true,
                move |a, tx| choose(a, tx, Kind::File, apply),
            ))
            .child(control(
                t,
                "attach-folder",
                "Attach folder…",
                true,
                move |a, tx| choose(a, tx, Kind::Folder, apply),
            ));
    };
    let cancel = control(t, "attach-cancel", "Cancel", true, |a, _| {
        a.attach_files.0 = None
    });
    let status = |s: String| text(s).font(t.ty.ui_small).color(t.c.fg.alt);
    let Phase::Reviewing(list) = &s.phase else {
        let words = match &s.phase {
            Phase::Choosing(_) => "Choosing…",
            Phase::Scanning(_) => "Listing files…",
            _ => "Copying selected files…",
        };
        return row().center_y().child(status(words.into())).child(cancel);
    };
    let count = list.count();
    let mut view = col().gap(2.0).child(status(format!(
        "Selected {count} of {} files",
        list.rows.len()
    )));
    let start = list.page * PAGE;
    for (i, file) in list.rows.iter().enumerate().skip(start).take(PAGE) {
        let checked = list.checked[i];
        let label = format!("[{}] {}", if checked { "x" } else { " " }, file.name);
        view = view.child(
            control(
                t,
                &format!("attach-toggle-{}", file.name),
                &label,
                checked || count < MAX_FILES,
                move |a, _| {
                    if let Some(list) = review_mut(a) {
                        list.checked[i] = !list.checked[i];
                    }
                },
            )
            .role("checkbox")
            .checked(checked),
        );
    }
    if list.rows.len() > PAGE {
        view = view.child(
            row()
                .child(control(t, "attach-prev", "Previous", start > 0, |a, _| {
                    if let Some(list) = review_mut(a) {
                        list.page -= 1;
                    }
                }))
                .child(control(
                    t,
                    "attach-next",
                    "Next",
                    start + PAGE < list.rows.len(),
                    |a, _| {
                        if let Some(list) = review_mut(a) {
                            list.page += 1;
                        }
                    },
                )),
        );
    }
    view.child(
        row()
            .gap(4.0)
            .child(control(
                t,
                "attach-confirm",
                "Attach selected",
                count > 0,
                confirm,
            ))
            .child(control(
                t,
                "attach-clear",
                "Clear selection",
                count > 0,
                |a, _| {
                    if let Some(list) = review_mut(a) {
                        list.checked.fill(false);
                    }
                },
            ))
            .child(cancel),
    )
}
