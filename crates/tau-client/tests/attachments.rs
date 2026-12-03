mod common;

use common::{Harness, PNG_BYTES, fixture, outcome};
use serde_json::{Value, json};
use tau_client::wire::{Annotation, CallName, InputMode};
use tau_client::{
    AttachmentSnapshot, ConvRef, DecisionRef, EntryId, Project, StartWith, Write, WriteState,
};

fn server() -> Harness {
    let mut h = Harness::paired();
    let (hs, _) = h.call(CallName::Handshake);
    h.reply(
        hs,
        outcome(
            &json!({"refused":{"code":"unknown_call","calls":["putAttachment","getAttachment"]}}),
        ),
    );
    let (inbox, _) = h.open(CallName::Inbox);
    h.frame(inbox, &fixture()["streams"]["inbox"]["first"]);
    h
}

fn snapshot() -> AttachmentSnapshot {
    AttachmentSnapshot::from_bytes("folder/a.txt".into(), b"abc").unwrap()
}

const ID: &str = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad.txt";

fn input(files: Vec<AttachmentSnapshot>) -> Write {
    Write::InputAttachments {
        conv: ConvRef::new("p", 4),
        text: "caption".into(),
        mode: InputMode::Steer,
        attachments: files,
    }
}

#[test]
fn draft_snapshot_round_trips_bytes_and_relative_name() {
    let s: AttachmentSnapshot =
        serde_json::from_slice(&serde_json::to_vec(&snapshot()).unwrap()).unwrap();
    assert_eq!(s.bytes(), b"abc");
    assert_eq!(json!(s.reference()), json!({"id":ID,"name":"folder/a.txt"}));
    assert!(AttachmentSnapshot::from_bytes("big".into(), &vec![0; 16 * 1024 * 1024 + 1]).is_err());
}

#[test]
fn upload_then_input_with_same_conversation_mode_and_retry_body() {
    let mut h = server();
    let id = h.e.write(input(vec![snapshot()]), h.now).unwrap();
    let (put, upload) = h.call(CallName::PutAttachment);
    h.no_calls(CallName::Input);
    assert_eq!(
        upload,
        json!({"project":"p","mimeType":"text/plain","data":"YWJj"})
    );
    h.done(put, &json!({"id":ID}));
    let (sent, body) = h.call(CallName::Input);
    assert_eq!(
        body["attachments"],
        json!([{"name":"folder/a.txt","id":ID}])
    );
    assert_eq!(body["text"], "caption");
    assert_eq!(body["conversation"], 4);
    assert_eq!(body["whenBusy"], "steer");
    assert!(body["requestId"].is_string());
    h.unknown(sent);
    let mut setup = Harness::setup();
    setup.outbox =
        serde_json::from_slice(&serde_json::to_vec(&h.e.outbox().persisted()).unwrap()).unwrap();
    let mut restored = Harness::new(setup);
    let (hs, _) = restored.call(CallName::Handshake);
    restored.reply(
        hs,
        outcome(
            &json!({"refused":{"code":"unknown_call","calls":["getAttachment","putAttachment"]}}),
        ),
    );
    let (inbox, _) = restored.open(CallName::Inbox);
    restored.frame(inbox, &fixture()["streams"]["inbox"]["first"]);
    restored.no_calls(CallName::Input);
    restored.e.retry(id, restored.now).unwrap();
    let (put, retry) = restored.call(CallName::PutAttachment);
    assert_eq!(retry, upload);
    restored.done(put, &json!({"id":ID}));
    assert_eq!(restored.call(CallName::Input).1, body);
}

#[test]
fn refused_attachment_input_in_an_existing_conversation_can_retry() {
    let mut h = server();
    let id = h.e.write(input(vec![snapshot()]), h.now).unwrap();
    let (put, _) = h.call(CallName::PutAttachment);
    h.done(put, &json!({"id":ID}));
    let (sent, body) = h.call(CallName::Input);
    h.reply(
        sent,
        outcome(&json!({"refused":{"code":"busy","message":"Busy."}})),
    );
    assert!(h.e.outbox().get(id).unwrap().can_retry());
    h.e.retry(id, h.now).unwrap();
    let (put, _) = h.call(CallName::PutAttachment);
    h.reply(
        put,
        outcome(&json!({"refused":{"code":"bad_request","message":"file refused"}})),
    );
    assert!(
        matches!(&h.e.outbox().get(id).unwrap().state,WriteState::Refused(r) if r.message=="file refused")
    );
    h.e.retry(id, h.now).unwrap();
    let (put, _) = h.call(CallName::PutAttachment);
    h.done(put, &json!({"id":ID}));
    assert_eq!(h.call(CallName::Input).1, body);
}

#[test]
fn starting_with_files_sets_the_requested_thinking_level_before_the_first_input() {
    let mut h = server();
    h.e.write(
        Write::StartAttachments {
            project: "p".into(),
            with: StartWith::Model("faux/echo:high".into()),
            text: "compare".into(),
            attachments: vec![snapshot()],
        },
        h.now,
    )
    .unwrap();
    let (upload, _) = h.call(CallName::PutAttachment);
    h.no_calls(CallName::Create);
    h.done(upload, &json!({"id":ID}));
    let (create, body) = h.call(CallName::Create);
    assert_eq!(body, json!({"project":"p","model":"faux/echo"}));
    h.done(create, &json!({"conversation":7}));
    h.no_calls(CallName::Input);
    let (set, body) = h.call(CallName::SetModel);
    assert_eq!(
        body,
        json!({"project":"p","conversation":7,"model":"faux/echo","thinkingLevel":"high"})
    );
    h.done(set, &json!({}));
    let (_, input) = h.call(CallName::Input);
    assert_eq!(input["conversation"], 7);
    assert_eq!(input["text"], "compare");
    assert_eq!(
        input["attachments"],
        json!([{"id":ID,"name":"folder/a.txt"}])
    );
    h.no_calls(CallName::PutAttachment);
}

#[test]
fn failed_upload_never_creates_a_conversation() {
    let mut h = server();
    let id =
        h.e.write(
            Write::StartAttachments {
                project: "p".into(),
                with: StartWith::Workflow("w".into()),
                text: "".into(),
                attachments: vec![snapshot()],
            },
            h.now,
        )
        .unwrap();
    let (put, _) = h.call(CallName::PutAttachment);
    h.no_calls(CallName::Create);
    h.reply(
        put,
        outcome(&json!({"refused":{"code":"bad_request","message":"invalid file"}})),
    );
    assert!(
        matches!(&h.e.outbox().get(id).unwrap().state, WriteState::Refused(r) if r.message=="invalid file")
    );
    assert_eq!(h.e.outbox().get(id).unwrap().attachments[0].bytes(), b"abc");
    h.no_calls(CallName::Create);
}

#[test]
fn annotated_answer_sends_refs_on_their_notes_not_at_the_top_level() {
    let mut h = server();
    let s = AttachmentSnapshot::from_bytes("note.png".into(), PNG_BYTES).unwrap();
    let a: Annotation = serde_json::from_value(
        json!({"text":"here","range":{"start":1,"end":2},"attachments":[s.reference()]}),
    )
    .unwrap();
    let annotations = json!([a]);
    h.e.write(
        Write::AnswerAttachments {
            decision: DecisionRef {
                project: "p".into(),
                id: "d".into(),
            },
            basis: EntryId(3),
            choice: "revise".into(),
            annotations: vec![a],
            attachments: vec![s.clone()],
        },
        h.now,
    )
    .unwrap();
    let (put, _) = h.call(CallName::PutAttachment);
    h.no_calls(CallName::Answer);
    h.done(put, &json!({"id":s.reference().id}));
    let (_, answer) = h.call(CallName::Answer);
    assert_eq!(
        answer,
        json!({"project":"p","decision":"d","basis":3,"choice":"revise","annotations":annotations})
    );
}

#[test]
fn confirmed_answer_replays_published_refs_without_device_local_bytes() {
    let mut h = server();
    let note = json!({"text":"look here","attachments":[AttachmentSnapshot::from_bytes("screen.png".into(),PNG_BYTES).unwrap().reference()]});
    let annotations = vec![serde_json::from_value::<Annotation>(note.clone()).unwrap()];
    let decision = DecisionRef::new("p", "d");
    let fresh = Write::AnswerAttachments {
        decision: decision.clone(),
        basis: EntryId(3),
        choice: "revise".into(),
        annotations: annotations.clone(),
        attachments: vec![],
    };
    assert!(
        h.e.write(fresh, h.now).is_err(),
        "new screenshots need their captured bytes"
    );
    h.e.write(
        Write::Answer {
            decision,
            basis: EntryId(3),
            choice: "revise".into(),
            annotations,
        },
        h.now,
    )
    .unwrap();
    h.no_calls(CallName::PutAttachment);
    assert_eq!(
        h.call(CallName::Answer).1,
        json!({"project":"p","decision":"d","basis":3,"choice":"revise","annotations":[note]})
    );
}

#[test]
fn old_hosts_receive_preserved_text_and_one_small_inline_png_but_not_binary_files() {
    let (mut h, _) = Harness::connected();
    assert!(!h.e.supports_attachments());
    let png = AttachmentSnapshot::from_bytes("fig.png".into(), PNG_BYTES).unwrap();
    h.e.write(input(vec![snapshot(), png]), h.now).unwrap();
    let (_, body) = h.call(CallName::Input);
    assert_eq!(body["image"]["data"], common::PNG_BASE64);
    let text = body["text"].as_str().unwrap();
    assert!(text.contains("folder/a.txt") && text.contains("abc") && text.contains("caption"));
    assert!(body.get("attachments").is_none());
    assert!(
        h.e.write(
            input(vec![
                AttachmentSnapshot::from_bytes("blob".into(), &[255]).unwrap()
            ]),
            h.now
        )
        .is_err()
    );
    h.no_calls(CallName::Input);
    h.no_calls(CallName::PutAttachment);
}

#[test]
fn invalid_display_names_are_rejected_before_creating_a_draft() {
    for name in [
        "/a", "../a", "a/./b", "a//b", "C:/a", "a\\b", "a\u{85}b", "",
    ] {
        assert!(
            AttachmentSnapshot::from_bytes(name.into(), b"abc").is_err(),
            "{name:?}"
        );
    }
}

#[test]
fn interrupted_upload_retries_without_calling_the_final_input_unknown() {
    let mut h = server();
    let id = h.e.write(input(vec![snapshot()]), h.now).unwrap();
    let (put, first) = h.call(CallName::PutAttachment);
    h.unknown(put);
    assert!(matches!(
        h.e.outbox().get(id).unwrap().state,
        WriteState::Waiting { .. }
    ));
    h.no_calls(CallName::Input);
    h.secs(1.);
    assert_eq!(h.call(CallName::PutAttachment).1, first);
}

#[test]
fn input_queued_before_discovery_uses_inline_compatibility_on_an_old_host() {
    let mut h = Harness::paired();
    let id = h.e.write(input(vec![snapshot()]), h.now).unwrap();
    let request = h.e.outbox().get(id).unwrap().body["requestId"].clone();
    h.connect();
    let (_, body) = h.call(CallName::Input);
    assert_eq!(body["requestId"], request);
    assert!(body["text"].as_str().unwrap().contains("abc"));
    assert!(body.get("attachments").is_none());
    h.no_calls(CallName::PutAttachment);
}

#[test]
fn count_and_total_size_reject_before_upload() {
    let mut h = server();
    for files in [
        vec![snapshot(); 129],
        vec![AttachmentSnapshot::from_bytes("big".into(), &vec![255; 9 * 1024 * 1024]).unwrap(); 2],
    ] {
        assert!(h.e.write(input(files), h.now).is_err());
        h.no_calls(CallName::PutAttachment);
    }
}

#[test]
fn fetch_is_project_scoped_and_a_bad_reply_is_a_visible_cached_error() {
    let mut h = server();
    for (p, data) in [("a", "YWJj"), ("b", "eHl6")] {
        let p = Project::from(p);
        for _ in 0..3 {
            h.e.fetch_attachment(p.clone(), ID.into(), h.now);
        }
        assert!(h.e.attachment(&p, ID).is_none());
        let (get, body) = h.call(CallName::GetAttachment);
        assert_eq!(body, json!({"project":p,"id":ID}));
        h.done(get, &json!({"mimeType":"text/plain","data":data}));
        h.e.fetch_attachment(p, ID.into(), h.now);
        h.no_calls(CallName::GetAttachment);
    }
    assert_eq!(
        h.e.attachment(&Project::from("a"), ID),
        Some(Ok(b"abc".as_slice()))
    );
    assert!(matches!(
        h.e.attachment(&Project::from("b"), ID),
        Some(Err(_))
    ));
}

#[test]
fn missing_image_capability_and_empty_note_attachments_remain_compatible() {
    let a: Annotation = serde_json::from_value(json!({"text":"plain"})).unwrap();
    assert!(a.attachments.is_empty());
    assert_eq!(json!(a), json!({"text":"plain"}));
    let values = fixture()["calls"]["decision"].as_object().unwrap();
    let mut view: Value = values.values().next().unwrap()["result"].clone();
    let parse = |v: Value| serde_json::from_value::<tau_client::wire::DecisionView>(v).unwrap();
    assert!(!parse(view.clone()).decision.annotation_images);
    view["decision"]["annotationImages"] = true.into();
    assert!(parse(view).decision.annotation_images);
}
