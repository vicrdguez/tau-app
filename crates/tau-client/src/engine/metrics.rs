use super::*;
use crate::model::MetricRead;
use crate::telemetry::Cube;
use std::collections::BTreeSet;

impl Engine {
    /// Declare the queries on screen. Dropping a watch stops its timer, not its pending reply.
    pub fn watch_metrics(&mut self, queries: BTreeSet<MetricQuery>, now: Now) {
        self.metrics_due.retain(|key, _| queries.contains(key));
        for key in queries {
            self.metrics_due.entry(key).or_insert(Some(now.mono));
        }
        self.tick_metrics(now);
    }

    /// Ask again for every watched query, including those the server refused.
    pub fn refresh_metrics(&mut self, now: Now) {
        for due in self.metrics_due.values_mut() {
            *due = Some(now.mono);
        }
        self.tick_metrics(now);
    }

    pub(super) fn scheduled_metrics(&self) -> impl Iterator<Item = (&MetricQuery, Mono)> {
        self.metrics_due.iter().filter_map(|(q, due)| {
            due.filter(|_| !self.in_flight(|p| matches!(p, Purpose::Metrics(key) if key == q)))
                .map(|at| (q, at))
        })
    }

    pub(super) fn tick_metrics(&mut self, now: Now) {
        if self.conn != Conn::Ready || !self.focused {
            return;
        }
        let due: Vec<_> = self
            .scheduled_metrics()
            .filter(|(_, at)| *at <= now.mono)
            .map(|(q, _)| q.clone())
            .collect();
        for q in due {
            *self.metrics_due.get_mut(&q).expect("watched metric") = None;
            let body = q.body(now.wall);
            self.call(
                Purpose::Metrics(q),
                Request {
                    call: CallName::Metrics,
                    body,
                },
                now,
            );
        }
    }

    pub(super) fn on_metrics(&mut self, query: MetricQuery, outcome: Outcome, now: Now) {
        let (read, retry) = match outcome {
            Outcome::Done(ref result) if let Some(items) = result["items"].as_array() => {
                let def = self
                    .server
                    .telemetry
                    .value()
                    .and_then(|c| c.get(&query.metric))
                    .map(|d| (d.kind, d.unit.as_deref()));
                let cube = Cube::build(items, &query, now.wall, def);
                (
                    MetricRead::Have {
                        cube,
                        at: now.wall,
                        no_reply_since: None,
                    },
                    Some(query.range.refresh()),
                )
            }
            Outcome::Refused(r) => (
                MetricRead::Refused {
                    code: r.code,
                    message: r.message,
                },
                None,
            ),
            Outcome::Unknown(_) | Outcome::Done(_) => {
                let read = match self.server.metrics.remove(&query) {
                    Some(MetricRead::Have {
                        cube,
                        at,
                        no_reply_since,
                    }) => MetricRead::Have {
                        cube,
                        at,
                        no_reply_since: no_reply_since.or(Some(now.wall)),
                    },
                    Some(read @ MetricRead::NoReply { .. }) => read,
                    _ => MetricRead::NoReply { since: now.wall },
                };
                (read, Some(Duration::from_secs(30)))
            }
        };
        if let Some(due) = self.metrics_due.get_mut(&query)
            && due.is_none()
        {
            *due = retry.map(|d| now.mono.after(d));
        }
        self.server.metrics.insert(query, read);
    }
}
