use crate::{OutboxEntry, store::Store};
use std::{sync::mpsc, thread};

/// Once an outbox contains snapshots, serialize its saves and their dependent calls off the frame thread.
pub(super) struct OutboxWriter {
    sender: mpsc::Sender<Job>,
    worker: thread::JoinHandle<()>,
}

type AfterSave = Box<dyn FnOnce(Option<&str>) + Send>;

pub(super) enum Job {
    Save(Store, Vec<OutboxEntry>),
    AfterSave(AfterSave),
}

impl OutboxWriter {
    pub(super) fn start() -> Self {
        let (sender, receiver) = mpsc::channel();
        let worker = thread::spawn(move || {
            let mut error = None;
            for job in receiver {
                match job {
                    Job::Save(store, entries) => {
                        error = store
                            .save(super::OUTBOX, &entries)
                            .err()
                            .map(|e| e.to_string());
                    }
                    Job::AfterSave(send) => send(error.as_deref()),
                }
            }
        });
        Self { sender, worker }
    }

    pub(super) fn push(&self, job: Job) {
        self.sender.send(job).expect("outbox writer running");
    }

    pub(super) fn finish(self) {
        drop(self.sender);
        self.worker.join().expect("outbox writer completed");
    }
}
