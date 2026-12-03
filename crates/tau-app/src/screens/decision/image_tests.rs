use super::*;
use serde_json::json;
use std::sync::Mutex;
use tau_client::transport::{Deliver, Reply, StreamHandle, Target, Transport};
use tau_client::wire::{Outcome, Request};
use tau_client::{Fixture, Link, LinkConfig};

const PNG: &str = "89504e470d0a1a0a0000000d49484452000000040000000308020000003b9639910000001049444154789c63f8cfc000470c383900f5310bf5357bfb820000000049454e44ae426082";
const BASE64: &str = "iVBORw0KGgoAAAANSUhEUgAAAAQAAAADCAIAAAA7ljmRAAAAEElEQVR4nGP4z8AARww4OQD1MQv1NXv7ggAAAABJRU5ErkJggg==";
const ID: &str = "099d6c9b9262f6ebac0dc90b193c75796c9f4008f2c7b859f593f03e61fe0d35.png";

struct Host {
    fixture: tau_client::fixture::FixtureTransport,
    requests: Mutex<Vec<(String, Value)>>,
}
impl Transport for Host {
    fn call(&self, target: &Target, req: Request, reply: Reply) {
        let name = req.call.path();
        self.requests
            .lock()
            .unwrap()
            .push((name.to_owned(), req.body.clone()));
        match name {
            "getAttachment" if req.body["id"] == ID => reply(Outcome::Done(
                json!({"mimeType":"image/png", "data": BASE64}),
            )),
            "getAttachment" => reply(parse_reply(
                404,
                Some("1"),
                br#"{"refused":{"code":"not_found","message":"missing"}}"#,
            )),
            "putAttachment" => reply(Outcome::Done(json!({"id": ID}))),
            _ => self.fixture.call(target, req, reply),
        }
    }
    fn open(&self, t: &Target, req: Request, deliver: Deliver) -> Box<dyn StreamHandle> {
        self.fixture.open(t, req, deliver)
    }
}

fn fixture(
    images: bool,
    calls: bool,
    answered: bool,
) -> (rune::Runtime<App>, Arc<Host>, crate::app::testing::Setup) {
    let mut f = FIXTURE.clone();
    if calls {
        let methods = f["server"]["discovery"]["reply"]["refused"]["calls"]
            .as_array_mut()
            .unwrap();
        methods.extend([json!("putAttachment"), json!("getAttachment")]);
    }
    let v = &mut f["calls"]["decision"]["render-core/w1:3:design#2"]["result"];
    v["decision"]["annotationImages"] = json!(images);
    let missing = format!("{}.png", "1".repeat(64));
    v["text"] = json!(format!(
        "First passage.\n\nSecond passage.\n\nBefore ![Layout](attachment:{ID}) after.\n\n![Missing](attachment:{missing})\n\n![Outside](https://example.com/a.png)\n\n![Path](attachment:../{ID})"
    ));
    if answered {
        v["decision"]["status"] = json!("answered");
        v["decision"]["choice"] = json!("approve");
        v["decision"]["annotations"] = json!([{ "text":"", "range":{"start":16,"end":31}, "attachments":[{"id":ID,"name":"proof.png"}]}]);
    }
    let f = Fixture::parse(&f.to_string()).unwrap();
    let secrets = tau_client::store::Secrets::memory();
    secrets.save(&f.url(), &f.token()).unwrap();
    let setup = paired(false);
    let host = Arc::new(Host {
        fixture: tau_client::fixture::FixtureTransport::new(f),
        requests: Default::default(),
    });
    let link = Link::with_transport(
        LinkConfig {
            dir: Some(setup.dir.path().into()),
            secrets,
            clock: Arc::new(setup.clock.clone()),
        },
        host.clone(),
    );
    let mut a = App::launch(link);
    a.window = [1512.0, 982.0];
    a.show(Stage::Item(Item::Decision {
        project: "render-core".into(),
        id: "w1:3:design#2".into(),
    }));
    let mut rt = window(a);
    frames(&mut rt);
    (rt, host, setup)
}
fn frames(rt: &mut rune::Runtime<App>) {
    for _ in 0..8 {
        tick(rt, 2.0);
        rt.invalidate();
        rt.frame(0.02);
    }
}
fn has(rt: &rune::Runtime<App>, key: &str) -> bool {
    rt.elements()
        .iter()
        .any(|el| el.key.as_deref() == Some(key) && !el.exiting)
}
fn paste(rt: &mut rune::Runtime<App>) {
    let bytes = (0..PNG.len())
        .step_by(2)
        .map(|i| u8::from_str_radix(&PNG[i..i + 2], 16).unwrap())
        .collect::<Vec<_>>();
    rt.paste_content(
        rune::ClipboardContent::new("").with_image(rune::ClipboardImage::from_png(bytes).unwrap()),
    );
    frames(rt);
}

#[test]
fn published_figures_use_only_project_png_ids_and_close_back_to_the_page() {
    let (mut rt, host, _setup) = fixture(true, true, true);
    let gets: Vec<_> = host
        .requests
        .lock()
        .unwrap()
        .iter()
        .filter(|(n, _)| n == "getAttachment")
        .map(|(_, b)| b.clone())
        .collect();
    assert_eq!(
        gets.len(),
        2,
        "only the two unique project PNGs, never paths or URLs: {gets:?}"
    );
    assert!(gets.iter().all(|b| b["project"] == "render-core"));
    assert!(rt.elements().iter().any(|e| {
        e.text
            .as_deref()
            .is_some_and(|s| s.contains("Missing") && s.contains("unavailable"))
    }));
    assert!(
        has(&rt, "note-image-0"),
        "answered note fetched from the record"
    );
    press(&mut rt, "jj");
    let passage = reader::cursor(&rt.state, &review());
    click(&mut rt, &format!("decision-figure-{ID}"));
    assert!(has(&rt, "decision-image-full"));
    press(&mut rt, "<Esc>");
    tick(&mut rt, 5.0);
    rt.invalidate();
    rt.frame(0.02);
    assert!(!has(&rt, "decision-image-full"));
    assert_eq!(reader::cursor(&rt.state, &review()), passage);
}

#[test]
fn note_screenshot_survives_cancel_and_restart_and_sends_only_on_its_passage() {
    let (mut rt, host, _setup) = fixture(true, true, false);
    press(&mut rt, "jcc");
    paste(&mut rt);
    assert!(has(&rt, "note-image-0"));
    click(&mut rt, "note-image-remove-0");
    assert!(!has(&rt, "note-image-0"));
    paste(&mut rt);
    press(&mut rt, "<Esc><Esc>");
    let mut restored = State::default();
    restored.notes.load(rt.state.link.store());
    rt.state.screens.decision = restored;
    press(&mut rt, "<leader>ad");
    assert!(has(&rt, "readback-image-0-0"));
    press(&mut rt, "K");
    assert!(has(&rt, "readback-image-0-0"));
    press(&mut rt, "<Esc>");
    assert!(
        !host
            .requests
            .lock()
            .unwrap()
            .iter()
            .any(|(n, _)| n == "putAttachment")
    );
    press(&mut rt, "<leader>ad1");
    tick(&mut rt, 3.0);
    tick(&mut rt, 3.5);
    press(&mut rt, "y");
    frames(&mut rt);
    let requests = host.requests.lock().unwrap();
    let upload = &requests
        .iter()
        .find(|(n, _)| n == "putAttachment")
        .unwrap()
        .1;
    assert_eq!(upload["data"], BASE64);
    let sent = &requests.iter().find(|(n, _)| n == "answer").unwrap().1;
    assert_eq!(
        sent["annotations"],
        json!([{ "text":"", "range":{"start":16,"end":31},"attachments":[{"id":ID,"name":"Screenshot.png"}]}])
    );
}

#[test]
fn unsupported_decision_or_host_explains_why_the_paste_is_blocked() {
    for (images, calls) in [(false, true), (true, false)] {
        let (mut rt, _, _setup) = fixture(images, calls, false);
        press(&mut rt, "cc");
        paste(&mut rt);
        assert!(!has(&rt, "note-image-0"));
        assert!(
            rt.state
                .echo
                .as_deref()
                .is_some_and(|s| s.contains("does not support"))
        );
    }
}
