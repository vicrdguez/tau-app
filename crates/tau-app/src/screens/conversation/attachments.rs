use rune::Tx;
use serde::{Deserialize, Serialize};
use tau_client::{AttachmentSnapshot, ConvRef, WriteId, WriteState};

use super::{shown_conv, state::shown};
use crate::{app::App, screens::start::files::Files};

const STORE: &str = "chat-attachment-drafts.json";

#[derive(Deserialize, Serialize)]
struct Draft {
    conv: ConvRef,
    text: String,
    files: Vec<AttachmentSnapshot>,
    submission: Option<WriteId>,
}

pub(super) fn load(a: &mut App) {
    if a.screens.conversation.attachments_loaded {
        return;
    }
    let drafts = match a.link.store().try_load::<Vec<Draft>>(STORE) {
        Ok(drafts) => drafts.unwrap_or_default(),
        Err(e) => {
            a.say(format!("Could not read attachment drafts: {e}"));
            return;
        }
    };
    a.screens.conversation.attachments_loaded = true;
    for draft in drafts {
        let c = a.screens.conversation.conv_mut(&draft.conv);
        c.files = Files::restore(draft.files);
        c.composer.edit.replace_text(&draft.text);
        c.submission = draft.submission;
    }
}

pub(super) fn save(a: &mut App) {
    if !a.screens.conversation.attachments_loaded {
        return;
    }
    let drafts: Vec<_> = a
        .screens
        .conversation
        .convs
        .iter()
        .filter(|(_, c)| !c.files.is_empty())
        .map(|(conv, c)| Draft {
            conv: conv.clone(),
            text: c.composer.text().into(),
            files: c.files.snapshots(),
            submission: c.submission,
        })
        .collect();
    if let Err(e) = a.link.store().save(STORE, &drafts) {
        a.say(format!(
            "Could not keep attachment drafts on this device: {e}"
        ));
    }
}

pub(super) fn apply_files(a: &mut App, files: Vec<AttachmentSnapshot>) {
    let Some(conv) = shown_conv(a) else {
        return;
    };
    if !a.screens.conversation.attachments_loaded {
        a.say("Could not read the existing attachment drafts. Nothing was added.");
        return;
    }
    let c = a.screens.conversation.conv_mut(&conv);
    if c.submission.is_some() {
        return;
    }
    match c.files.add(files) {
        Ok(()) => save(a),
        Err(e) => a.say(e),
    }
}

pub(super) fn paste(a: &mut App, content: &rune::ClipboardContent, _: &mut Tx) -> bool {
    let Some(image) = content.image() else {
        return false;
    };
    match AttachmentSnapshot::from_bytes("Screenshot.png".into(), image.png()) {
        Ok(snapshot) => apply_files(a, vec![snapshot]),
        Err(e) => a.say(e),
    }
    true
}

pub(super) fn removable(a: &App, submission: Option<WriteId>) -> bool {
    submission
        .and_then(|id| a.link.outbox().get(id))
        .is_none_or(|e| matches!(e.state, WriteState::Refused(_)))
}

pub(super) fn remove(a: &mut App, i: usize) {
    let Some(id) = shown_conv(a) else {
        return;
    };
    let pending = a.screens.conversation.conv_mut(&id).submission;
    if !removable(a, pending) {
        return;
    }
    if let Some(input) = pending {
        a.link.forget(input);
    }
    let c = a.screens.conversation.conv_mut(&id);
    c.submission = None;
    c.files.remove(i);
    if c.files.is_empty() {
        crate::app::local::save(a);
    }
    save(a);
}

pub(super) fn blocker(a: &App) -> Option<&'static str> {
    let shown = shown(a)?;
    let files = &a.screens.conversation.conv(&shown.conv)?.files;
    if files.is_empty() {
        return None;
    }
    if files.has_png() {
        let model = shown.docs.and_then(|d| d.agent.model.as_ref());
        if !a
            .link
            .server()
            .models
            .value()
            .is_some_and(|ms| ms.iter().any(|m| Some(&m.model) == model && m.image_input))
        {
            return Some(
                "This server does not advertise image input for this conversation’s model.",
            );
        }
        if files.invalid_png(a) {
            return Some("The screenshot could not be decoded. Remove it and paste a new one.");
        }
    }
    None
}

pub(super) fn acknowledge(a: &mut App, id: WriteId) {
    let Some(conv) = a.link.outbox().get(id).and_then(|e| e.conversation()) else {
        return;
    };
    let Some(c) = a.screens.conversation.convs.get_mut(&conv) else {
        return;
    };
    if c.submission != Some(id) {
        return;
    }
    c.submission = None;
    c.files = Files::default();
    c.composer.edit.replace_text("");
    crate::app::local::save(a);
    save(a);
}
