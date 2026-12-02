use std::{future::Future, pin::Pin};

pub(crate) type Job = Pin<Box<dyn Future<Output = ()> + Send + 'static>>;

pub(crate) struct Queue(tokio::sync::mpsc::Sender<Job>);

impl Queue {
    pub(crate) fn new() -> Self {
        let (tx, mut rx) = tokio::sync::mpsc::channel::<Job>(256);
        tokio::spawn(async move {
            while let Some(job) = rx.recv().await {
                job.await;
            }
        });
        Self(tx)
    }

    pub(crate) fn submit(&self, job: Job) -> Result<(), &'static str> {
        self.0.try_send(job).map_err(|_| "notification queue unavailable or full")
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::Arc;
    use tokio::sync::{mpsc, Semaphore};

    #[tokio::test]
    async fn fifo_and_full_preserve_accepted_jobs() {
        let queue = Queue::new();
        let gate = Arc::new(Semaphore::new(0));
        let (started_tx, mut started_rx) = mpsc::unbounded_channel();
        let (done_tx, mut done_rx) = mpsc::unbounded_channel();
        let blocker = gate.clone();
        queue.submit(Box::pin(async move {
            started_tx.send(()).unwrap();
            blocker.acquire().await.unwrap().forget();
        })).unwrap();
        started_rx.recv().await.unwrap();
        for i in 0..256 {
            let tx = done_tx.clone();
            queue.submit(Box::pin(async move { tx.send(i).unwrap(); })).unwrap();
        }
        assert!(queue.submit(Box::pin(async {})).is_err());
        gate.add_permits(1);
        for i in 0..256 {
            assert_eq!(done_rx.recv().await, Some(i));
        }
    }
}
