//! The start page owns a device-local draft, its launch choice, and one pending create.
//! Server outcomes remain in tau-client; model rows in the Workflow picker follow the catalogue.

pub(crate) mod files;
pub(crate) mod scenes;
#[cfg(test)]
mod tests;
mod view;

use self::files::Files;
use super::{Screen, ScreenId};
use crate::app::{App, Focus, Handler, Invocation, Stage};
use crate::copy;
use crate::editor::{EditMode, Editor, Lines, Reply};
use crate::floats::{
    Float,
    project_picker::{self, Choice, Picker},
};
use crate::frame::{Crumb, Room, Row};
use crate::keys::{Code, Ctx, Key, Mode};
use crate::open::Item;
use crate::theme::Theme;
use rune::{El, Tx};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use tau_client::outbox::{StartWith, WriteCall, WriteState};
use tau_client::wire::{CallName, ModelChoice, RefusalCode, ThinkingLevel};
use tau_client::{AttachmentSnapshot, ConvRef, LinkEvent, PngSnapshot, Write, WriteId};

#[derive(Default, Clone, PartialEq, Serialize, Deserialize)]
struct Saved {
    text: String,
    project: Option<String>,
    with: Option<StartWith>,
    last_project: Option<String>,
    last_with: BTreeMap<String, StartWith>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    image: Option<PngSnapshot>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    attachments: Vec<AttachmentSnapshot>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    creating: Option<WriteId>,
    #[serde(
        default,
        alias = "submitted_image",
        skip_serializing_if = "Option::is_none"
    )]
    submitted: Option<SubmittedInput>,
}

#[derive(Clone, PartialEq, Serialize, Deserialize)]
struct SubmittedInput {
    input: WriteId,
    conv: ConvRef,
}

pub struct State {
    pub editor: Editor,
    pub project: Option<String>,
    pub with: Option<StartWith>,
    pub pending: Option<WriteId>,
    pub failure: Option<String>,
    files: Files,
    submitted: Option<SubmittedInput>,
    saved: Saved,
    loaded: bool,
}
impl Default for State {
    fn default() -> Self {
        Self {
            editor: Editor::inserting("", Lines::Multi),
            project: None,
            with: None,
            pending: None,
            failure: None,
            files: Files::default(),
            submitted: None,
            saved: Saved::default(),
            loaded: false,
        }
    }
}
impl State {
    fn frozen(&self) -> bool {
        !self.loaded || self.pending.is_some() || self.submitted.is_some()
    }
}

#[derive(Debug, PartialEq)]
pub(crate) enum Blocker {
    Ready,
    Loading,
    ChooseProject,
    NoProjects,
    NoModels,
    Missing(String),
    Options(String),
    ImageUnsupported(&'static str),
}

pub struct Start;
impl Screen for Start {
    fn ctx(&self, _: &App) -> Ctx {
        Ctx::Start
    }
    fn mode(&self, a: &App) -> Mode {
        editor_mode(&a.screens.start.editor)
    }
    fn crumbs(&self, _: &App) -> Vec<Crumb> {
        vec![Crumb::Text("New conversation".into())]
    }
    fn view(&self, t: Theme, a: &App) -> El {
        view::view(t, a)
    }
    fn room(&self, _: &App) -> Room {
        Room::Lift(Some(view::BLOCK.into()))
    }
    fn globals(&self) -> Vec<(&'static str, Handler)> {
        vec![("conv.new", new)]
    }
    fn commands(&self) -> Vec<(&'static str, Handler)> {
        vec![
            ("start.send", send),
            ("start.project", |a, _, _| {
                project_picker(a, ProjectPurpose::Start)
            }),
            ("start.workflow", |a, _, _| workflow_picker(a)),
            ("editor.newline", |a, _, _| {
                if !a.screens.start.frozen() {
                    a.screens.start.editor.newline();
                }
            }),
            ("picker.keys", project_picker::keys),
        ]
    }
    fn keys(&self, a: &mut App, keys: &[Key], count: Option<u32>) -> bool {
        if !a.floats.is_empty() {
            return project_picker::typing(a);
        }
        if a.screens.start.frozen() {
            if keys == [Key::plain(Code::Esc)] {
                a.screens.start.editor.insert(Key::plain(Code::Esc), a.now);
            }
            return true;
        }
        let ed = &mut a.screens.start.editor;
        if ed.mode() == EditMode::Insert {
            keys.iter().all(|k| ed.insert(*k, a.now) == Reply::Handled)
        } else {
            for k in keys {
                ed.normal(count, *k);
            }
            true
        }
    }
    fn shown(&self, a: &mut App) {
        load(a);
        a.screens.start.editor.enter_insert();
        a.screens.start.editor.edit.focused = true;
        a.link.refresh_catalogue();
        resolve(a);
        if let Some(p) = &a.screens.start.project {
            a.link.fetch_options(p.as_str().into());
        }
    }
    fn poll(&self, a: &mut App, now: f64, tx: &mut Tx) -> bool {
        if !a.screens.start.loaded {
            return false;
        }
        let changed = resolve(a);
        let ed = &mut a.screens.start.editor;
        if let Some(due) = ed.jk_deadline() {
            tx.wake_after(std::time::Duration::from_secs_f64((due - now).max(0.0)));
        }
        ed.tick(now) || changed
    }
    fn on_focus(&self, a: &mut App, focused: bool) {
        if !focused && a.screens.start.loaded {
            persist(a);
        }
    }
    fn on_event(&self, a: &mut App, event: &LinkEvent) {
        match event {
            LinkEvent::Started {
                conv,
                with,
                create,
                input,
            } if a.screens.start.pending == Some(*create) => {
                let s = &mut a.screens.start;
                s.pending = None;
                if !s.files.is_empty() {
                    s.submitted = Some(SubmittedInput {
                        input: *input,
                        conv: conv.clone(),
                    });
                    persist(a);
                } else {
                    finish(a, conv, with);
                }
            }
            LinkEvent::Write {
                id,
                call: WriteCall::Input,
                state,
            } if a
                .screens
                .start
                .submitted
                .as_ref()
                .is_some_and(|s| s.input == *id) =>
            {
                input_event(a, state);
            }
            LinkEvent::Write {
                id,
                call: WriteCall::Create,
                state,
            } if a.screens.start.pending == Some(*id) => match state {
                WriteState::Unknown { .. } => {
                    if a.screens.start.files.is_empty() {
                        a.screens.start.pending = None;
                    }
                    a.screens.start.failure = Some(copy::start_unknown(
                        &serde_json::json!({"project":a.screens.start.project}),
                    ));
                }
                WriteState::Refused(r) => {
                    a.screens.start.pending = None;
                    let body = a
                        .link
                        .outbox()
                        .get(*id)
                        .map(|e| e.body.clone())
                        .unwrap_or_default();
                    a.screens.start.failure =
                        copy::refusal(CallName::Create, &body, r, copy::AnswerAction::Answer)
                            .message;
                    persist(a);
                    if r.code == RefusalCode::OptionsInvalid
                        && a.stage == Stage::Start
                        && let Some(p) = a.screens.start.project.clone()
                    {
                        super::project::open_options(a, p, true);
                    }
                }
                _ => {}
            },
            _ => {}
        }
    }
    fn scenes(&self) -> Vec<crate::app::scenes::Scene> {
        scenes::all()
    }
}

pub(crate) fn editor_mode(ed: &Editor) -> Mode {
    match ed.mode() {
        EditMode::Insert => Mode::Insert,
        EditMode::Normal => Mode::Normal,
        _ => Mode::Visual,
    }
}
fn load(a: &mut App) {
    let s = &mut a.screens.start;
    if s.loaded {
        return;
    }
    s.saved = match a.link.store().try_load("start.json") {
        Ok(saved) => saved.unwrap_or_default(),
        Err(e) => {
            s.failure = Some(format!("Could not read this start draft: {e}"));
            return;
        }
    };
    s.loaded = true;
    s.project = s.saved.project.clone();
    s.with = s.saved.with.clone();
    s.editor.edit.replace_text(&s.saved.text);
    s.files = Files::restore(s.saved.attachments.clone());
    if let Some(old) = &s.saved.image
        && let Err(e) = AttachmentSnapshot::from_bytes("Screenshot.png".into(), &old.bytes())
            .and_then(|snapshot| s.files.add(vec![snapshot]).map_err(str::to_owned))
    {
        s.loaded = false;
        s.failure = Some(format!("Could not restore screenshot: {e}"));
        return;
    }
    s.pending = s.saved.creating;
    if let Some(id) = s.pending {
        match a.link.outbox().get(id).map(|e| &e.state) {
            Some(WriteState::Refused(r)) => {
                s.failure = Some(r.message.clone());
                s.pending = None;
            }
            _ => s.failure = Some("Creation was not confirmed. Check the project before removing these attachments and starting again.".into()),
        }
    }
    s.submitted = s.saved.submitted.clone();
    if let Some(submitted) = &s.submitted {
        match a.link.outbox().get(submitted.input).map(|e| &e.state) {
            Some(WriteState::Done { .. }) => {
                clear_draft(s);
                persist(a);
            }
            None => {
                s.failure = Some(format!(
                    "No receipt for these attachments. Check {} #{} before starting another chat.",
                    submitted.conv.project, submitted.conv.id.0
                ));
            }
            Some(WriteState::Refused(r)) => s.failure = Some(input_refused(&r.message)),
            Some(_) => s.failure = Some(INPUT_UNKNOWN.into()),
        }
    }
}
fn persist(a: &mut App) {
    let s = &mut a.screens.start;
    let next = Saved {
        text: s.editor.text().into(),
        project: s.project.clone(),
        with: s.with.clone(),
        last_project: s.saved.last_project.clone(),
        last_with: s.saved.last_with.clone(),
        image: None,
        attachments: s.files.snapshots(),
        creating: s.pending.filter(|_| !s.files.is_empty()),
        submitted: s.submitted.clone(),
    };
    if next != s.saved {
        match a.link.store().save("start.json", &next) {
            Ok(()) => s.saved = next,
            Err(e) => a.say(format!(
                "Could not keep the start draft on this device: {e}"
            )),
        }
    }
}

const INPUT_UNKNOWN: &str =
    "The attachment send was not confirmed. Retry to send it to the same conversation.";

fn input_refused(message: &str) -> String {
    format!(
        "The server did not accept the attachments. Retry to send it to the same conversation. {message}"
    )
}

fn clear_draft(s: &mut State) {
    s.failure = None;
    s.editor.edit.replace_text("");
    s.files = Files::default();
    s.submitted = None;
}

fn finish(a: &mut App, conv: &ConvRef, with: &StartWith) {
    let s = &mut a.screens.start;
    clear_draft(s);
    s.saved.last_project = Some(conv.project.to_string());
    s.saved
        .last_with
        .insert(conv.project.to_string(), with.clone());
    persist(a);
    let item = Item::Conversation {
        project: conv.project.to_string(),
        id: conv.id.0,
    };
    if a.stage == Stage::Start {
        a.show(Stage::Item(item));
    } else {
        a.open.open(item);
    }
}

fn input_event(a: &mut App, state: &WriteState) {
    let s = &mut a.screens.start;
    match state {
        WriteState::Done { .. } => {
            if let (Some(submitted), Some(with)) = (s.submitted.clone(), s.with.clone()) {
                finish(a, &submitted.conv, &with);
            }
        }
        WriteState::Refused(r) => s.failure = Some(input_refused(&r.message)),
        WriteState::Unknown { .. } => s.failure = Some(INPUT_UNKNOWN.into()),
        _ => {}
    }
}

fn paste(a: &mut App, content: &rune::ClipboardContent, _: &mut Tx) -> bool {
    let Some(image) = content.image() else {
        return false;
    };
    if !a.link.supports_attachments() && a.screens.start.files.has_png() {
        a.say("Remove the attached screenshot before pasting another on this server.");
        return true;
    }
    match AttachmentSnapshot::from_bytes("Screenshot.png".into(), image.png()) {
        Ok(snapshot) => apply_files(a, vec![snapshot]),
        Err(e) => a.say(e),
    }
    true
}

fn apply_files(a: &mut App, files: Vec<AttachmentSnapshot>) {
    if a.stage != Stage::Start || a.screens.start.frozen() {
        return;
    }
    match a.screens.start.files.add(files) {
        Ok(()) => {
            a.screens.start.failure = None;
            persist(a);
        }
        Err(e) => a.say(e),
    }
}

fn removable_files(a: &App) -> bool {
    let s = &a.screens.start;
    a.stage == Stage::Start
        && a.focus == Focus::Stage
        && a.floats.is_empty()
        && s.pending
            .is_none_or(|id| a.link.outbox().get(id).is_none_or(|e| e.is_unknown()))
        && s.submitted.as_ref().is_none_or(|submission| {
            a.link
                .outbox()
                .get(submission.input)
                .is_none_or(|entry| matches!(entry.state, WriteState::Refused(_)))
        })
}

fn remove_file(a: &mut App, index: usize) {
    if removable_files(a) {
        let s = &mut a.screens.start;
        s.pending = None;
        if let Some(submission) = s.submitted.take() {
            a.link.forget(submission.input);
        }
        s.files.remove(index);
        s.failure = None;
        persist(a);
    }
}

fn retryable_input(a: &App) -> bool {
    a.screens
        .start
        .submitted
        .as_ref()
        .and_then(|submission| a.link.outbox().get(submission.input))
        .is_some_and(|entry| entry.can_retry())
}
/// Project selection shared by New, Options, and Add extensions.
pub(crate) fn named_project(a: &App) -> Option<String> {
    if a.focus == Focus::Sidebar {
        if let Row::Item(i) = &a.sidebar_cursor {
            return Some(i.project().into());
        }
    } else if let Stage::Item(i) = &a.stage {
        return Some(i.project().into());
    }
    if a.stage == Stage::Start
        && let Some(p) = &a.screens.start.project
    {
        return Some(p.clone());
    }
    a.screens.start.saved.last_project.clone().or_else(|| {
        let ps = a.link.server().projects.value()?;
        (ps.len() == 1).then(|| ps[0].project.to_string())
    })
}
fn new(a: &mut App, _: &Invocation, _: &mut Tx) {
    load(a);
    let context = if a.focus == Focus::Sidebar {
        match &a.sidebar_cursor {
            Row::Item(i) => Some(i.project().to_string()),
            _ => None,
        }
    } else {
        match &a.stage {
            Stage::Item(i) => Some(i.project().to_string()),
            _ => None,
        }
    };
    let project = context
        .or_else(|| a.screens.start.project.clone())
        .or_else(|| named_project(a));
    if !a.screens.start.frozen()
        && let Some(p) = project
    {
        set_project(a, p);
    }
    a.show(Stage::Start);
}
fn resolve(a: &mut App) -> bool {
    if a.screens.start.frozen() {
        return false;
    }
    if a.screens.start.project.is_none() {
        let p = a.screens.start.saved.last_project.clone().or_else(|| {
            let ps = a.link.server().projects.value()?;
            (ps.len() == 1).then(|| ps[0].project.to_string())
        });
        if let Some(p) = p {
            set_project(a, p);
            return true;
        }
    }
    if a.screens.start.with.is_none()
        && let Some(p) = a.screens.start.project.clone()
    {
        a.screens.start.with = default_with(a, &p);
        return a.screens.start.with.is_some();
    }
    false
}
fn default_with(a: &App, p: &str) -> Option<StartWith> {
    if let Some(w) = a.screens.start.saved.last_with.get(p) {
        return Some(w.clone());
    }
    let server = a.link.server();
    let project = server
        .projects
        .value()?
        .iter()
        .find(|x| x.project.as_str() == p)?;
    let extensions = server.extensions.value()?;
    let workflows: Vec<_> = extensions
        .iter()
        .filter(|e| e.workflow && project.extensions.contains(&e.name))
        .collect();
    if workflows.len() == 1 {
        Some(StartWith::Workflow(workflows[0].name.clone()))
    } else {
        server.models.value()?.first().map(|m| {
            StartWith::Model(ModelChoice {
                model: m.model.clone(),
                thinking: ThinkingLevel::Off,
            })
        })
    }
}
pub(crate) fn set_project(a: &mut App, p: String) {
    if a.screens.start.project.as_ref() != Some(&p) {
        a.screens.start.with = default_with(a, &p);
        a.screens.start.failure = None;
    }
    a.screens.start.project = Some(p.clone());
    a.link.fetch_options(p.as_str().into());
}
pub(crate) fn blocker(a: &App) -> Blocker {
    let s = &a.screens.start;
    let Some(projects) = a.link.server().projects.value() else {
        return Blocker::Loading;
    };
    if projects.is_empty() {
        return Blocker::NoProjects;
    }
    let Some(p) = s.project.as_ref() else {
        return Blocker::ChooseProject;
    };
    let Some(project) = projects.iter().find(|x| x.project.as_str() == p) else {
        return Blocker::ChooseProject;
    };
    if s.files.has_png() {
        match &s.with {
            Some(StartWith::Workflow(_)) => {
                return Blocker::ImageUnsupported("Screenshots need a bare agent, not a workflow.");
            }
            Some(StartWith::Model(model))
                if let Some(models) = a.link.server().models.value()
                    && !models
                        .iter()
                        .any(|m| m.model == model.model && m.image_input) =>
            {
                return Blocker::ImageUnsupported(
                    "This server does not advertise image input for the selected model.",
                );
            }
            _ => {}
        }
    }
    match &s.with {
        Some(StartWith::Workflow(w)) => {
            if project.missing.contains(w) {
                return Blocker::Missing(w.clone());
            }
            let Some(opts) = super::project::options(a, project.project.as_str()) else {
                return Blocker::Loading;
            };
            if let Some(o) = opts.iter().find(|o| &o.extension == w)
                && !o.errors.is_empty()
            {
                return Blocker::Options(super::project::option_errors(o));
            }
            Blocker::Ready
        }
        Some(StartWith::Model(_)) => match a.link.server().models.value() {
            None => Blocker::Loading,
            Some(models) if models.is_empty() => Blocker::NoModels,
            Some(_) => Blocker::Ready,
        },
        None if a.link.server().models.value().is_none() => Blocker::Loading,
        None => Blocker::NoModels,
    }
}
fn send(a: &mut App, _: &Invocation, _: &mut Tx) {
    if a.attach_files.active() {
        a.say("Attach the selected files or cancel before sending.");
        return;
    }
    let s = &a.screens.start;
    if let Some(submitted) = &s.submitted {
        let id = submitted.input;
        if retryable_input(a) {
            match a.link.retry(id) {
                Ok(()) => a.screens.start.failure = None,
                Err(e) => {
                    if let Some(words) = copy::project_not_sent(&e, true) {
                        a.say(words);
                    }
                }
            }
        } else if a.link.outbox().get(id).is_none() {
            a.say("No receipt. Check the conversation before removing these attachments.");
        }
        return;
    }
    if s.frozen() {
        return;
    }
    match blocker(a) {
        Blocker::NoProjects => {
            super::project::bind(a);
            return;
        }
        Blocker::ChooseProject => {
            project_picker(a, ProjectPurpose::Start);
            return;
        }
        Blocker::Options(_) => {
            if let Some(p) = s.project.clone() {
                super::project::open_options(a, p, true);
            }
            return;
        }
        Blocker::Missing(w) => {
            a.say(format!("the server has no code for {w}"));
            return;
        }
        Blocker::NoModels => {
            a.say("bare agent · no models on the server");
            return;
        }
        Blocker::Loading => {
            a.say(super::NOTHING_RECEIVED);
            return;
        }
        Blocker::ImageUnsupported(words) => {
            a.say(words);
            return;
        }
        Blocker::Ready => {}
    }
    let s = &a.screens.start;
    let (Some(p), Some(w)) = (&s.project, &s.with) else {
        return;
    };
    let project = p.as_str().into();
    let text = s.editor.text().into();
    if s.files.invalid_png(a) {
        a.say("The screenshot could not be decoded. Remove it and paste a new one.");
        return;
    }
    let write = if s.files.is_empty() {
        Write::Start {
            project,
            with: w.clone(),
            text,
        }
    } else {
        Write::StartAttachments {
            project,
            with: w.clone(),
            text,
            attachments: s.files.snapshots(),
        }
    };
    match a.link.write(write) {
        Ok(id) => {
            a.screens.start.pending = Some(id);
            a.screens.start.failure = None;
            persist(a);
        }
        Err(e) => {
            if let Some(words) = copy::project_not_sent(&e, true) {
                a.say(words);
            }
        }
    }
}
#[derive(Clone, Copy)]
pub(crate) enum ProjectPurpose {
    Start,
    Options,
    Add,
    Remove,
}
impl ProjectPurpose {
    pub(crate) fn choose(self, a: &mut App, p: String) {
        match self {
            Self::Start => set_project(a, p),
            Self::Options => super::project::open_options(a, p, false),
            Self::Add => super::project::add(a, p),
            Self::Remove => super::project::remove(a, p),
        }
    }
}
pub(crate) fn project_picker(a: &mut App, purpose: ProjectPurpose) {
    if matches!(purpose, ProjectPurpose::Start) && a.screens.start.frozen() {
        return;
    }
    a.link.refresh_catalogue();
    let current = named_project(a);
    let mut rows = Vec::new();
    for p in a.link.server().projects.value().into_iter().flatten() {
        let mut r = Choice::new(
            p.project.to_string(),
            p.project.to_string(),
            if p.extensions.is_empty() {
                "bare agent only".into()
            } else {
                p.extensions.join(" · ")
            },
        );
        r.path = p.workdir.clone();
        r.project = true;
        if Some(p.project.as_str()) == a.screens.start.saved.last_project.as_deref() {
            r.note = "last used".into();
        }
        rows.push(r);
    }
    rows.sort_by_key(|r| Some(&r.value) != current.as_ref());
    let (owner, sub) = match purpose {
        ProjectPurpose::Start => (ScreenId::Start, "for the new conversation"),
        ProjectPurpose::Options => (ScreenId::Project, "to set options"),
        ProjectPurpose::Add => (ScreenId::Project, "to add extensions"),
        ProjectPurpose::Remove => (ScreenId::Project, "to remove extensions"),
    };
    a.open_float(Float::Screen(Box::new(Picker::new(
        owner,
        "Project",
        sub.into(),
        crate::floats::Noun::new("project", "projects"),
        rows,
        current,
        Box::new(move |a, p| purpose.choose(a, p)),
    ))));
}
/// The seven thinking levels, after a model is chosen on the start page or in a model option (`spec.md` §6).
pub(crate) fn thinking_picker(
    a: &mut App,
    owner: ScreenId,
    subtitle: String,
    current: ThinkingLevel,
    choose: impl FnOnce(&mut App, ThinkingLevel) + 'static,
) {
    let rows = ThinkingLevel::ALL
        .into_iter()
        .map(|l| Choice::new(l.word(), l.word(), ""))
        .collect();
    a.open_float(Float::Screen(Box::new(Picker::new(
        owner,
        "Thinking",
        subtitle,
        crate::floats::Noun::new("level", "levels"),
        rows,
        Some(current.word().into()),
        Box::new(move |a, word| {
            if let Some(level) = ThinkingLevel::ALL.into_iter().find(|l| l.word() == word) {
                choose(a, level);
            }
        }),
    ))));
}
fn workflow_picker(a: &mut App) {
    if a.screens.start.frozen() {
        return;
    }
    let Some(p) = a.screens.start.project.clone() else {
        project_picker(a, ProjectPurpose::Start);
        return;
    };
    a.link.refresh_catalogue();
    a.link.fetch_options(p.as_str().into());
    let server = a.link.server();
    let Some(project) = server
        .projects
        .value()
        .and_then(|ps| ps.iter().find(|x| x.project.as_str() == p))
    else {
        return;
    };
    let mut rows = Vec::new();
    for e in server.extensions.value().into_iter().flatten().filter(|e| {
        e.workflow && project.extensions.contains(&e.name) && !project.missing.contains(&e.name)
    }) {
        let mut r = Choice::new(
            format!("w:{}", e.name),
            format!("{} · workflow", e.name),
            "",
        );
        if let Some(o) = server
            .options
            .get(&project.project)
            .and_then(|o| o.value())
            .and_then(|os| os.iter().find(|o| o.extension == e.name))
        {
            r.detail = super::project::option_errors(o);
            r.error = !o.errors.is_empty();
        }
        rows.push(r);
    }
    let selected = a.screens.start.with.as_ref().map(|w| match w {
        StartWith::Workflow(w) => format!("w:{w}"),
        StartWith::Model(m) => format!("m:{}", m.model),
    });
    let subtitle = format!("for the new conversation in {p}");
    let picker = Picker::new(
        ScreenId::Start,
        "Workflow",
        subtitle.clone(),
        crate::floats::Noun::new("choice", "choices"),
        rows,
        selected,
        Box::new(move |a, v| {
            a.screens.start.failure = None;
            if let Some(w) = v.strip_prefix("w:") {
                a.screens.start.with = Some(StartWith::Workflow(w.into()));
                return;
            }
            let thinking = match &a.screens.start.with {
                Some(StartWith::Model(m)) => m.thinking,
                _ => ThinkingLevel::Off,
            };
            let bare = move |a: &mut App, thinking| {
                a.screens.start.with = Some(StartWith::Model(ModelChoice {
                    model: v[2..].into(),
                    thinking,
                }));
            };
            bare(a, thinking);
            thinking_picker(a, ScreenId::Start, subtitle, thinking, bare);
        }),
    )
    .with_model_rows(|a| {
        a.link
            .server()
            .models
            .value()
            .into_iter()
            .flatten()
            .map(|m| Choice::new(format!("m:{}", m.model), "bare agent", m.name.clone()))
            .collect()
    });
    a.open_float(Float::Screen(Box::new(picker)));
}
