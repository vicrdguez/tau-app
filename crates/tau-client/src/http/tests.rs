use super::*;
use crate::clock::{ManualClock, Now};
use crate::fixture::{Fixture, FixtureTransport};
use crate::store::Secrets;
use crate::telemetry::{MetricQuery, Range};
use crate::wire::CallName;
use crate::{Link, LinkConfig};
use std::net::TcpListener;
use std::sync::mpsc;
use std::time::Instant;

const SHORT: Duration = Duration::from_millis(200);
const TOLERANCE: Duration = Duration::from_millis(200);

fn loopback() -> (TcpListener, Target) {
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    listener.set_nonblocking(true).unwrap();
    let url = format!("http://{}", listener.local_addr().unwrap());
    (listener, Target { url, token: None })
}

fn accept(listener: &TcpListener) -> Option<TcpStream> {
    match listener.accept() {
        Ok((socket, _)) => Some(socket),
        Err(e) if e.kind() == io::ErrorKind::WouldBlock => None,
        Err(e) => panic!("accept: {e}"),
    }
}

fn slow_reply(listener: &TcpListener) -> TcpStream {
    let start = Instant::now();
    loop {
        if let Some(mut socket) = accept(listener) {
            socket
                .write_all(
                    b"HTTP/1.1 200 OK\r\nTau-Protocol: 1\r\nContent-Length: 1000000\r\n\r\n{",
                )
                .unwrap();
            socket.set_nonblocking(true).unwrap();
            return socket;
        }
        assert!(start.elapsed() < Duration::from_secs(2), "missing request");
        thread::sleep(Duration::from_millis(2));
    }
}

fn peer_closed(socket: &mut TcpStream) -> bool {
    match io::copy(socket, &mut io::sink()) {
        Ok(_) => true,
        Err(e) if e.kind() == io::ErrorKind::ConnectionReset => true,
        Err(e) if e.kind() == io::ErrorKind::WouldBlock => false,
        Err(e) => panic!("read: {e}"),
    }
}

#[test]
fn trickling_body_times_out_and_closes_the_connection() {
    let (listener, target) = loopback();
    let request = Request {
        call: CallName::Projects,
        body: serde_json::json!({}),
    };
    let (tx, rx) = mpsc::channel();
    let start = Instant::now();
    HttpTransport.call_with_timeout(
        &target,
        request,
        Box::new(move |o| tx.send(o).unwrap()),
        SHORT,
    );
    let mut socket = slow_reply(&listener);
    while !peer_closed(&mut socket) {
        assert!(
            start.elapsed() < SHORT + TOLERANCE,
            "trickling reply kept the connection open"
        );
        let _ = socket.write_all(b" ");
        thread::sleep(Duration::from_millis(5));
    }
    assert_eq!(
        rx.recv_timeout(TOLERANCE).unwrap(),
        Outcome::Unknown(Unknown::Timeout)
    );
    assert!(start.elapsed() < SHORT + TOLERANCE);
}

struct MetricsHttp {
    target: Target,
    fixture: FixtureTransport,
}

impl Transport for MetricsHttp {
    fn call(&self, target: &Target, request: Request, reply: Reply) {
        if request.call == CallName::Metrics {
            HttpTransport.call_with_timeout(&self.target, request, reply, SHORT);
        } else {
            self.fixture.call(target, request, reply);
        }
    }

    fn open(&self, target: &Target, request: Request, deliver: Deliver) -> Box<dyn StreamHandle> {
        self.fixture.open(target, request, deliver)
    }
}

#[test]
fn refresh_waits_for_the_trickling_connection_to_close() {
    let (listener, target) = loopback();
    let fixture = Fixture::design();
    let url = fixture.url();
    let clock = ManualClock::new(Now::default());
    let mut link = Link::with_transport(
        LinkConfig {
            clock: Arc::new(clock.clone()),
            dir: None,
            secrets: Secrets::memory(),
        },
        Arc::new(MetricsHttp {
            target,
            fixture: FixtureTransport::new(fixture),
        }),
    );
    link.pair(&url, "1234");
    link.set_focused(true);
    while link.pump() {}
    link.watch_metrics(
        [MetricQuery {
            project: "render-core".into(),
            metric: "work".into(),
            range: Range::Week,
            utc_offset_min: 0,
        }]
        .into(),
    );
    let mut first = slow_reply(&listener);
    link.refresh_metrics();
    // Reach the production HTTP deadline without waiting 20 s in the test.
    clock.advance(Duration::from_secs(20));
    let start = Instant::now();
    loop {
        link.pump();
        if accept(&listener).is_some() {
            assert!(
                peer_closed(&mut first),
                "two connections open for the same query"
            );
            break;
        }
        assert!(
            start.elapsed() < SHORT + TOLERANCE,
            "missing queued refresh"
        );
        let _ = first.write_all(b" ");
        thread::sleep(Duration::from_millis(5));
    }
}
