use super::*;
use crate::attachment::not_sent as local_refusal;
use crate::{
    AttachmentSnapshot, NotSent, attachment,
    wire::{Annotation, BODY_LIMIT},
};
use serde_json::json;

pub(super) fn check_submission(files: &[AttachmentSnapshot]) -> Result<(), NotSent> {
    if files.len() > 128
        || files.iter().map(AttachmentSnapshot::len).sum::<usize>() > attachment::LIMIT
    {
        Err(NotSent::Attachments(
            "Select at most 128 files and 16 MiB total.".into(),
        ))
    } else {
        Ok(())
    }
}

pub(super) fn check_answer_files(
    notes: &[Annotation],
    files: &[AttachmentSnapshot],
) -> Result<(), NotSent> {
    let refs: Vec<_> = notes.iter().flat_map(|n| &n.attachments).collect();
    if refs.len() > 128
        || refs.iter().any(|r| {
            !r.id.ends_with(".png") || !files.iter().any(|f| f.id() == r.id && f.name() == r.name)
        })
        || files
            .iter()
            .any(|f| !refs.iter().any(|r| f.id() == r.id && f.name() == r.name))
    {
        return Err(NotSent::Attachments(
            "Each annotation image must have a matching screenshot.".into(),
        ));
    }
    Ok(())
}

impl Engine {
    pub fn supports_attachments(&self) -> bool {
        self.attachment_calls == Some(true)
    }

    pub fn attachment(&self, project: &Project, id: &str) -> Option<Result<&[u8], &str>> {
        Some(
            self.attachments
                .get(project)?
                .get(id)?
                .as_ref()
                .map(Vec::as_slice)
                .map_err(String::as_str),
        )
    }

    pub fn fetch_attachment(&mut self, project: Project, id: String, now: Now) {
        if self.conn != Conn::Ready
            || self.attachment(&project, &id).is_some()
            || self.in_flight(
                |p| matches!(p, Purpose::Attachment(pr, i) if *pr == project && *i == id),
            )
        {
            return;
        }
        let error = if !self.supports_attachments() {
            Some("This server does not support attachment downloads.")
        } else if attachment::mime_for_id(&id).is_none() {
            Some("Invalid attachment ID.")
        } else {
            None
        };
        if let Some(message) = error {
            self.attachments
                .entry(project)
                .or_default()
                .insert(id, Err(message.into()));
            return;
        }
        let request = Request {
            call: CallName::GetAttachment,
            body: json!({"project":project,"id":id}),
        };
        self.call(Purpose::Attachment(project, id), request, now);
    }

    pub(super) fn attach_input(
        &self,
        body: &mut Value,
        files: &[AttachmentSnapshot],
    ) -> Result<(), NotSent> {
        if files.is_empty() {
            return Ok(());
        }
        if self.attachment_calls == Some(false) {
            let mut text = body["text"].as_str().unwrap_or_default().to_owned();
            for file in files {
                if file.len() > BODY_LIMIT {
                    return Err(NotSent::TooLarge);
                }
                match file.mime() {
                    "text/plain" => {
                        text.push_str("\n\n");
                        text.push_str(file.name());
                        text.push_str(":\n");
                        text.push_str(&String::from_utf8(file.bytes()).expect("UTF-8 snapshot"));
                        if text.len() > BODY_LIMIT {
                            return Err(NotSent::TooLarge);
                        }
                    }
                    "image/png" if body.get("image").is_none() => {
                        body["image"] = json!({"mimeType":file.mime(),"data":file.data()});
                    }
                    _ => {
                        return Err(NotSent::Attachments(
                            "This server accepts text files and one inline PNG only.".into(),
                        ));
                    }
                }
            }
            body["text"] = text.into();
        } else {
            body["attachments"] = json!(
                files
                    .iter()
                    .map(AttachmentSnapshot::reference)
                    .collect::<Vec<_>>()
            );
        }
        if body.to_string().len() > BODY_LIMIT {
            return Err(NotSent::TooLarge);
        }
        Ok(())
    }

    pub(super) fn upload_next(&mut self, id: WriteId, index: usize, now: Now) {
        let Some(entry) = self.outbox.get(id) else {
            return;
        };
        if !self.supports_attachments() || self.conn != Conn::Ready {
            self.upload_failed(
                id,
                Outcome::Refused(local_refusal(
                    "This server cannot upload these attachments.",
                )),
                now,
            );
            return;
        }
        let Some(file) = entry.attachments.get(index) else {
            self.send_final(id, now);
            return;
        };
        let body = file.upload(&entry.project().expect("attachment write has a project"));
        self.call(
            Purpose::Upload(id, index),
            Request {
                call: CallName::PutAttachment,
                body,
            },
            now,
        );
    }

    pub(super) fn uploaded(&mut self, id: WriteId, index: usize, outcome: Outcome, now: Now) {
        let Some(file) = self.outbox.get(id).and_then(|e| e.attachments.get(index)) else {
            return;
        };
        match outcome {
            Outcome::Done(v) if v["id"].as_str() == Some(file.id()) => {
                self.upload_next(id, index + 1, now)
            }
            Outcome::Done(_) => self.upload_failed(
                id,
                Outcome::Refused(local_refusal(
                    "The server returned the wrong attachment ID.",
                )),
                now,
            ),
            failure => self.upload_failed(id, failure, now),
        }
    }

    fn upload_failed(&mut self, id: WriteId, failure: Outcome, now: Now) {
        let Some(entry) = self.outbox.get(id) else {
            return;
        };
        if entry.sent_at.is_some() {
            // This upload failed, but an earlier submission of the final body could have landed.
            self.on_write_reply(
                id,
                Outcome::Unknown(Unknown::Transport(
                    "Could not upload attachments for retry.".into(),
                )),
                now,
            );
        } else if entry.call == WriteCall::Input && matches!(&failure, Outcome::Unknown(_)) {
            let next = self.schedule(entry, now);
            self.set_state(id, WriteState::Waiting { next });
        } else {
            let r = match failure {
                Outcome::Refused(r) => r,
                _ => {
                    local_refusal("Attachment upload was interrupted. The submission was not sent.")
                }
            };
            self.on_write_reply(id, Outcome::Refused(r), now);
        }
    }
}
