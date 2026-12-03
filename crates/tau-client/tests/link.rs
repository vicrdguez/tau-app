use std::sync::atomic::{AtomicUsize, Ordering};
mod common;

use common::{PNG_BASE64, PNG_BYTES};
use std::sync::{Arc, mpsc};
use std::time::Duration;
use tau_client::clock::{Clock, ManualClock, Mono, Now, Wall};
use tau_client::fixture::FixtureTransport;
use tau_client::model::{Known, Label};
use tau_client::shapes::label;
use tau_client::store::{ClientConfig, Secrets, Store};
use tau_client::wire::InputMode;
use tau_client::{ConvRef, Fixture, Link, LinkConfig, LinkPhase, Project, Slot, Write, WriteState};

use serde_json::{Value, json};
use tau_client::transport::{Target, Transport};
use tau_client::wire::{CallName, Outcome, RefusalCode, Request};

#[test]
fn fixture_filters_shifted_intervals_and_metric_attributes() {
    let rows = [
        (0, 1, "a"),
        (10_000, 1, "a"),
        (20_000, 1, "a"),
        (30_000, 1, "a"),
        (10_000, 2, "a"),
        (10_000, 1, "b"),
    ]
    .map(|(at, x, y)| json!({"intervalMs":at,"name":"work","attributes":{"x":x,"y":y}}));
    let fixture = Fixture::parse(
        &json!({"now":30_000,"calls":{
            "telemetry":{"result":{"items":[{"source":"tau"}]}},
            "projects":{"result":{"items":[{"project":"p"},{"project":"empty"}]}},
            "metrics p work":{"result":{"items":rows}},
            "metrics p":{"refused":{"code":"telemetry_unavailable","message":"No store."}}
        }})
        .to_string(),
    )
    .unwrap();
    for (clock, lower, upper) in [(30_000, 10_000, 20_000), (46_500, 30_000, 40_000)] {
        let transport = FixtureTransport::at(fixture.clone(), Wall(clock));
        let call = |call, body: Value| {
            let (tx, rx) = mpsc::channel();
            transport.call(
                &Target {
                    url: String::new(),
                    token: None,
                },
                Request { call, body },
                Box::new(move |o| tx.send(o).unwrap()),
            );
            rx.recv().unwrap()
        };
        assert_eq!(
            call(CallName::Telemetry, json!({})),
            Outcome::Done(json!({"items":[{"source":"tau"}]}))
        );
        let out = call(
            CallName::Metrics,
            json!({"project":"p","name":"work","startMin":lower,"startMax":upper,"attributes":{"x":1,"y":"a"}}),
        );
        let Outcome::Done(out) = out else {
            panic!("expected rows")
        };
        assert_eq!(
            out["items"]
                .as_array()
                .unwrap()
                .iter()
                .map(|r| r["intervalMs"].as_i64().unwrap())
                .collect::<Vec<_>>(),
            [lower, upper]
        );
        let Outcome::Refused(r) = call(CallName::Metrics, json!({"project":"p","name":"other"}))
        else {
            panic!("expected refusal")
        };
        assert_eq!(
            (r.code, r.message.as_str()),
            (RefusalCode::TelemetryUnavailable, "No store.")
        );
        assert_eq!(
            call(CallName::Metrics, json!({"project":"empty","name":"work"})),
            Outcome::Done(json!({"items":[]}))
        );
        assert!(
            matches!(call(CallName::Metrics,json!({"project":"gone","name":"work"})), Outcome::Refused(r) if r.code == RefusalCode::UnknownProject)
        );
    }
}

#[test]
fn fixture_can_show_a_server_without_telemetry() {
    let mut value = Fixture::design().value().clone();
    value["calls"]["telemetry"] =
        json!({"refused":{"code":"unknown_call","message":"No telemetry call."}});
    let mut link = Link::fixture(Fixture::parse(&value.to_string()).unwrap());
    link.set_focused(true);
    settle(&mut link);

    assert_eq!(
        link.server().telemetry,
        Known::Gone {
            message: "No telemetry call.".into()
        }
    );
}

#[test]
fn demo_link_shows_fixed_date_metrics_on_the_system_clock() {
    use tau_client::telemetry::{Attrs, MetricQuery, Range, series};
    let f = Fixture::parse(&json!({"now":90_000, "server":{"url":"demo","discovery":{"reply":{"result":{}}}},
        "streams":{"inbox":{"first":{"ops":[["r",{}]]}}},"calls":{"metrics p work":{"result":{"items":[{
        "intervalMs":60_000,"kind":"counter","attributes":{},"count":1,"sum":4,"min":4,"max":4,"name":"work"}]}}}}).to_string()).unwrap();
    let mut link = Link::fixture(f);
    let q = MetricQuery {
        project: "p".into(),
        metric: "work".into(),
        range: Range::Hour,
        utc_offset_min: 0,
    };
    link.watch_metrics([q.clone()].into());
    link.set_focused(true);
    settle(&mut link);
    let tau_client::MetricRead::Have { cube, .. } = &link.server().metrics[&q] else {
        panic!("missing demo chart")
    };
    assert_eq!(
        series(cube, &Attrs::new(), None).whole.unwrap().sum,
        Some(4.)
    );
}

#[test]
fn metric_timeout_tells_the_frame_to_redraw() {
    use tau_client::telemetry::{MetricQuery, Range};
    use tau_client::transport::{Deliver, Reply, StreamHandle};
    struct SilentMetrics(FixtureTransport);
    impl Transport for SilentMetrics {
        fn call(&self, t: &Target, req: Request, reply: Reply) {
            if req.call != CallName::Metrics {
                self.0.call(t, req, reply)
            }
        }
        fn open(&self, t: &Target, req: Request, deliver: Deliver) -> Box<dyn StreamHandle> {
            self.0.open(t, req, deliver)
        }
    }
    let f = Fixture::design();
    let clock = ManualClock::new(Now::default());
    let config = LinkConfig {
        dir: None,
        clock: Arc::new(clock.clone()),
        secrets: Secrets::memory(),
    };
    let url = f.url();
    let mut link = Link::with_transport(config, Arc::new(SilentMetrics(FixtureTransport::new(f))));
    link.pair(&url, "1234");
    settle(&mut link);
    let q = MetricQuery {
        project: "render-core".into(),
        metric: "work".into(),
        range: Range::Week,
        utc_offset_min: 0,
    };
    link.set_focused(true);
    link.watch_metrics([q.clone()].into());
    settle(&mut link);
    link.set_focused(false);
    clock.advance(Duration::from_secs(21));
    let changed = link.pump();
    assert_eq!(
        link.server().metrics[&q],
        tau_client::MetricRead::NoReply {
            since: Wall(21_000)
        }
    );
    assert!(
        changed,
        "a local timeout changed the chart even though no message arrived"
    );
    assert!(!link.pump());
}

/// Pumps until nothing changes, as a UI does frame after frame.
fn settle(link: &mut Link) {
    for _ in 0..20 {
        if !link.pump() {
            return;
        }
    }
    panic!("the link never settled");
}

/// A link paired with the fixture's server, its files in a temp dir, on a clock that moves when told.
fn paired(dir: &std::path::Path) -> (Link, ManualClock) {
    let fixture = Fixture::design();
    let store = Store::at(dir.to_path_buf());
    let config = ClientConfig {
        server: Some(fixture.url()),
        device: Some(fixture.device()),
    };
    store.save_client(&config).unwrap();
    let secrets = Secrets::memory();
    secrets.save(&fixture.url(), &fixture.token()).unwrap();
    let clock = ManualClock::new(Now {
        mono: Mono(1_000_000),
        wall: Wall(fixture.value()["now"].as_i64().unwrap()),
    });
    let config = LinkConfig {
        dir: Some(dir.to_path_buf()),
        secrets,
        clock: Arc::new(clock.clone()),
    };
    (
        Link::with_transport(config, Arc::new(FixtureTransport::new(fixture))),
        clock,
    )
}

#[test]
fn server_messages_wait_for_pump() {
    let dir = tempfile::tempdir().unwrap();
    let (mut link, _) = paired(dir.path());
    assert_eq!(link.server().projects, Known::NotYet);
    link.pump();
    assert_eq!(
        link.server().projects,
        Known::NotYet,
        "replies that came during a pump wait for the next"
    );
    assert_eq!(link.server().inbox, Known::NotYet);
    link.pump();
    assert!(matches!(link.server().projects, Known::Have { .. }));
    settle(&mut link);
    assert_eq!(link.server().open_decisions(), Some(3));
    assert_eq!(link.status().phase, LinkPhase::Live);
}

#[test]
fn the_waker_is_called() {
    let dir = tempfile::tempdir().unwrap();
    let (mut link, _) = paired(dir.path());
    let woken = Arc::new(AtomicUsize::new(0));
    let count = woken.clone();
    link.set_waker(move || {
        count.fetch_add(1, Ordering::SeqCst);
    });
    link.pump();
    assert!(woken.load(Ordering::SeqCst) > 0);
}

#[test]
fn the_timer_wakes_at_the_deadline() {
    let dir = tempfile::tempdir().unwrap();
    let (mut link, clock) = paired(dir.path());
    settle(&mut link);
    let due = link.next_deadline().expect("streams fall silent in 45 s");
    assert!(due <= Duration::from_secs(45));
    let (tx, woken) = mpsc::channel();
    link.set_waker(move || {
        let _ = tx.send(());
    });
    while woken.try_recv().is_ok() {}
    clock.advance(due + Duration::from_secs(1));
    woken
        .recv_timeout(Duration::from_secs(2))
        .expect("the timer wakes the UI");
    assert!(link.pump());
}

#[test]
fn the_fixture_link_shows_the_design_data() {
    let mut link = Link::fixture(Fixture::design());
    link.set_focused(true);
    settle(&mut link);
    let server = link.server();
    assert_eq!(link.status().phase, LinkPhase::Live);
    assert_eq!(server.open_decisions(), Some(3));
    assert_eq!(server.projects.value().unwrap().len(), 3);
    let rows = server.conversations[&Project::from("render-core")]
        .value()
        .unwrap();
    assert_eq!(
        rows.iter().map(|r| r.conversation.0).collect::<Vec<_>>(),
        [8, 7, 6, 5, 4, 3, 2]
    );
    assert!(matches!(
        server.faults[&Project::from("render-core")],
        Known::Have { .. }
    ));
    let nc4 = ConvRef::new("notes-cli", 4);
    link.show(Slot::Stage, Some(nc4.clone()));
    settle(&mut link);
    assert_eq!(link.server().transcripts[&nc4].entries.len(), 13);
    let rc5 = ConvRef::new("render-core", 5);
    link.want_label(rc5.clone());
    settle(&mut link);
    let first = Fixture::design().value()["local"]["firstInput"]["render-core"]["5"]
        .as_str()
        .unwrap()
        .to_owned();
    assert_eq!(link.server().label(&rc5), Label::Found(label(&first)));
}

#[test]
fn writes_through_the_fixture() {
    let mut link = Link::fixture(Fixture::design());
    settle(&mut link);
    let id = link
        .write(Write::Input {
            conv: ConvRef::new("notes-cli", 4),
            text: "go".into(),
            mode: InputMode::Steer,
        })
        .unwrap();
    assert_eq!(link.outbox().get(id).unwrap().state, WriteState::Sending);
    settle(&mut link);
    assert!(matches!(
        link.outbox().get(id).unwrap().state,
        WriteState::Done { .. }
    ));
    let start = Write::Start {
        project: Project::from("render-core"),
        with: tau_client::StartWith::Workflow("w1".into()),
        text: "Design the retention flag.".into(),
    };
    link.write(start).unwrap();
    settle(&mut link);
    let started = link.take_events().into_iter().find_map(|e| match e {
        tau_client::LinkEvent::Started { conv, .. } => Some(conv),
        _ => None,
    });
    assert_eq!(
        started.map(|c| c.project),
        Some(Project::from("render-core"))
    );
}

#[test]
fn refused_first_image_input_survives_link_restart() {
    use std::sync::Mutex;
    use tau_client::transport::{Deliver, Reply, StreamHandle};
    use tau_client::{LinkEvent, PngSnapshot};

    struct RefuseFirstImage {
        fixture: FixtureTransport,
        writes: Mutex<Vec<Request>>,
    }

    impl Transport for RefuseFirstImage {
        fn call(&self, t: &Target, request: Request, reply: Reply) {
            if matches!(request.call, CallName::Create | CallName::Input) {
                let mut writes = self.writes.lock().unwrap();
                let refuse = request.call == CallName::Input && writes.len() == 1;
                writes.push(request.clone());
                if refuse {
                    reply(common::outcome(
                        &json!({"refused":{"code":"busy", "message":"Try again."}}),
                    ));
                    return;
                }
            }
            self.fixture.call(t, request, reply);
        }

        fn open(&self, t: &Target, request: Request, deliver: Deliver) -> Box<dyn StreamHandle> {
            self.fixture.open(t, request, deliver)
        }
    }

    let dir = tempfile::tempdir().unwrap();
    let mut fixture = Fixture::design().value().clone();
    fixture["calls"]["models"]["result"]["items"] = json!([
        {"model":"vision", "name":"Vision", "imageInput":true}
    ]);
    let fixture = Fixture::parse(&fixture.to_string()).unwrap();
    let url = fixture.url();
    let transport = Arc::new(RefuseFirstImage {
        fixture: FixtureTransport::new(fixture),
        writes: Mutex::new(Vec::new()),
    });
    let config = LinkConfig {
        dir: Some(dir.path().to_path_buf()),
        secrets: Secrets::memory(),
        clock: Arc::new(ManualClock::new(Now::default())),
    };
    let open = || Link::with_transport(config.clone(), transport.clone());
    let mut link = open();
    link.pair(&url, "1234");
    settle(&mut link);
    link.write(Write::StartImage {
        project: "notes-cli".into(),
        model: "vision".into(),
        text: "Look here.".into(),
        image: PngSnapshot::from_bytes(PNG_BYTES).unwrap(),
    })
    .unwrap();
    settle(&mut link);
    let input = link
        .take_events()
        .into_iter()
        .find_map(|event| match event {
            LinkEvent::Started { input, .. } => Some(input),
            _ => None,
        })
        .unwrap();
    assert!(matches!(
        link.outbox().get(input).unwrap().state,
        WriteState::Refused(_)
    ));
    drop(link);

    let mut link = open();
    settle(&mut link);
    assert_eq!(
        transport.writes.lock().unwrap().len(),
        2,
        "no automatic resend on restore"
    );
    let refused = link.outbox().get(input).unwrap();
    assert!(refused.can_retry());
    assert_eq!(refused.text(), Some("Look here."));
    assert_eq!(refused.image().unwrap().bytes(), PNG_BYTES);
    link.retry(input).unwrap();
    settle(&mut link);
    assert!(matches!(
        link.outbox().get(input).unwrap().state,
        WriteState::Done { .. }
    ));
    let writes = transport.writes.lock().unwrap();
    assert_eq!(writes.len(), 3);
    assert_eq!(writes[2], writes[1]);
    assert_eq!(
        writes[2].body["image"],
        json!({"mimeType":"image/png", "data":PNG_BASE64})
    );
}

#[test]
fn uploader_starts_with_the_snapshot_already_on_disk_off_the_ui_thread() {
    use tau_client::transport::{Deliver, Reply, StreamHandle};
    use tau_client::{AttachmentSnapshot, OutboxEntry};
    struct InspectUpload {
        fixture: FixtureTransport,
        store: Store,
        observed: mpsc::Sender<(std::thread::ThreadId, Vec<u8>)>,
    }
    impl Transport for InspectUpload {
        fn call(&self, target: &Target, request: Request, reply: Reply) {
            if request.call == CallName::PutAttachment {
                let rows: Vec<OutboxEntry> = self.store.load("outbox.json").unwrap();
                self.observed
                    .send((std::thread::current().id(), rows[0].attachments[0].bytes()))
                    .unwrap();
                reply(common::outcome(
                    &json!({"refused":{"code":"bad_request","message":"invalid"}}),
                ));
            } else {
                self.fixture.call(target, request, reply);
            }
        }
        fn open(
            &self,
            target: &Target,
            request: Request,
            deliver: Deliver,
        ) -> Box<dyn StreamHandle> {
            self.fixture.open(target, request, deliver)
        }
    }
    let dir = tempfile::tempdir().unwrap();
    let mut value = Fixture::design().value().clone();
    value["server"]["discovery"]["reply"]["refused"]["calls"] =
        json!(["putAttachment", "getAttachment"]);
    let fixture = Fixture::parse(&value.to_string()).unwrap();
    let url = fixture.url();
    let mut store = Store::at(dir.path().to_owned());
    store.use_server(&url);
    let config = LinkConfig {
        dir: Some(dir.path().to_owned()),
        secrets: Secrets::memory(),
        clock: Arc::new(ManualClock::new(Now::default())),
    };
    let (observed, reports) = mpsc::channel();
    let mut link = Link::with_transport(
        config,
        Arc::new(InspectUpload {
            fixture: FixtureTransport::new(fixture),
            store,
            observed,
        }),
    );
    link.pair(&url, "1234");
    settle(&mut link);
    link.write(Write::InputAttachments {
        conv: ConvRef::new("notes-cli", 4),
        text: "abc".into(),
        mode: InputMode::Send,
        attachments: vec![AttachmentSnapshot::from_bytes("a".into(), b"from draft").unwrap()],
    })
    .unwrap();
    let (thread, bytes) = reports.recv_timeout(Duration::from_secs(3)).unwrap();
    assert_eq!(bytes, b"from draft");
    assert_ne!(thread, std::thread::current().id());
}

#[test]
fn a_fresh_link_replays_image_pixels_in_a_transcript() {
    use tau_client::EntryId;
    use tau_client::shapes::{Content, EntryBody};

    let mut fixture = Fixture::design().value().clone();
    fixture["streams"]["open notes-cli #6"] = json!({"first":{"ops":[["r", {
        "conversation": {"id":6},
        "entries": [{"id":3, "conversationId":6, "kind":"pi.user", "model":[
            {"role":"user", "content":[{"type":"image", "mimeType":"image/png", "data":PNG_BASE64}]}
        ]}],
        "docs": {}
    }]]}});
    let mut link = Link::fixture(Fixture::parse(&fixture.to_string()).unwrap());
    let conv = ConvRef::new("notes-cli", 6);
    link.show(Slot::Stage, Some(conv.clone()));
    settle(&mut link);
    assert!(link.outbox().entries().is_empty());
    let transcript = &link.server().transcripts[&conv];
    assert!(matches!(
        &transcript.entries[&EntryId(3)].body,
        EntryBody::User { content, .. }
            if content == &[Content::Image { mime_type: "image/png".into(), bytes: Some(PNG_BYTES.to_vec()) }]
    ));
}

#[test]
fn the_system_clock_moves_on() {
    let clock = tau_client::clock::SystemClock;
    let a = clock.now();
    std::thread::sleep(Duration::from_millis(20));
    let b = clock.now();
    assert!(b.mono.since(a.mono) >= Duration::from_millis(15));
    assert!(b.wall.0 - a.wall.0 >= 15);
}

/// A decision watched before the handshake answers (a window opened on it at launch) is fetched
/// once the link is ready, not left unfetched until something else asks.
#[test]
fn a_decision_watched_before_the_handshake_is_fetched_once_ready() {
    let dir = tempfile::tempdir().unwrap();
    let (mut link, _) = paired(dir.path());
    let d = tau_client::DecisionRef::new("render-core", "w1:3:design#2");
    link.watch_decision(Some(d.clone()));
    settle(&mut link);
    assert!(
        matches!(link.server().decisions.get(&d), Some(Known::Have { .. })),
        "the watched decision was fetched"
    );
}
