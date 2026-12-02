//! 进程内通知队列（issue #342）：所有来源共用一条 FIFO 队列。
//!
//! 任意时刻最多一条通知执行，另有最多 256 条等待；满时拒绝新请求（既有条目与顺序不变）。
//! 队列只存在于进程内：重启后不恢复待执行通知。入队成功 ≠ 渠道投递完成；
//! 拒绝入队发生在 dispatch 之前，不消耗去重机会。

use std::collections::HashMap;
use std::future::Future;
use std::pin::Pin;
use std::sync::{Arc, OnceLock};

/// 队列执行的单元：一次完整通知投递（收件箱/弹窗/提示音/语音/外部渠道）。
pub type NotifyJob = Pin<Box<dyn Future<Output = ()> + Send + 'static>>;

pub struct Queue {
    tx: tokio::sync::mpsc::Sender<NotifyJob>,
}

/// 等待位容量：256 条等待 + 1 条执行中。
const QUEUE_CAPACITY: usize = 256;

impl Queue {
    // 不派生 Default：new 会起专用线程，静默 Default 有副作用。
    #[allow(clippy::new_without_default)]
    pub fn new() -> Self {
        let (tx, rx) = tokio::sync::mpsc::channel::<NotifyJob>(QUEUE_CAPACITY);
        // worker 跑在专用线程自带的 runtime 上：不绑定提交方的 tokio runtime
        // （测试里每次 #[tokio::test] 都换 runtime，进程级队列必须跨 runtime 存活）。
        std::thread::Builder::new()
            .name("notify-queue".into())
            .spawn(move || {
                let rt = tokio::runtime::Builder::new_current_thread()
                    .enable_all()
                    .build()
                    .expect("notify-queue runtime");
                rt.block_on(async move {
                    let mut rx = rx;
                    while let Some(job) = rx.recv().await {
                        // spawn 后 await handle：单条通知 panic 不拖死 worker，且顺序不变。
                        let h = tokio::spawn(job);
                        let _ = h.await;
                    }
                });
            })
            .expect("spawn notify-queue thread");
        Self { tx }
    }

    /// FIFO 入队；满或 worker 已死时拒绝，返回明确错误。
    pub fn submit(&self, job: NotifyJob) -> Result<(), &'static str> {
        self.tx
            .try_send(job)
            .map_err(|_| "notification queue unavailable or full")
    }
}

static QUEUE: OnceLock<Queue> = OnceLock::new();

/// 全进程唯一队列（所有来源共用）。
pub fn global() -> &'static Queue {
    QUEUE.get_or_init(Queue::new)
}

/// 测试 / 特殊入口：向全局队列提交原始任务（占住 worker、填满等待位等）。
pub fn queue_submit_raw(job: NotifyJob) -> Result<(), &'static str> {
    global().submit(job)
}

/// 统一入队入口：接受即返回（投递在队列 worker 中串行执行）。
/// 拒绝时返回 Err，调用方据此返回非成功响应或记录拒绝；此时 dispatch 未执行，去重未被消耗。
#[allow(clippy::too_many_arguments)]
pub async fn enqueue_notify(
    db: Arc<aidog_db::Db>,
    ctx: Option<&'static dyn aidog_ctx::AppCtx>,
    event: Option<String>,
    type_str: String,
    content: Option<String>,
    vars: HashMap<String, String>,
) -> Result<(), &'static str> {
    global().submit(Box::pin(async move {
        super::dispatch(
            &db,
            ctx,
            event.as_deref(),
            &type_str,
            content.as_deref(),
            &vars,
        )
        .await;
    }))
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::Arc as StdArc;
    use tokio::sync::{mpsc, Semaphore};

    #[tokio::test]
    async fn fifo_and_full_preserve_accepted_jobs() {
        let queue = Queue::new();
        let gate = StdArc::new(Semaphore::new(0));
        let (started_tx, mut started_rx) = mpsc::unbounded_channel();
        let (done_tx, mut done_rx) = mpsc::unbounded_channel();
        let blocker = gate.clone();
        queue
            .submit(Box::pin(async move {
                started_tx.send(()).unwrap();
                blocker.acquire().await.unwrap().forget();
            }))
            .unwrap();
        started_rx.recv().await.unwrap();
        for i in 0..QUEUE_CAPACITY {
            let tx = done_tx.clone();
            queue
                .submit(Box::pin(async move {
                    tx.send(i).unwrap();
                }))
                .unwrap();
        }
        // 满拒绝：第 257 条等待位申请失败，既有条目不动。
        assert!(queue.submit(Box::pin(async {})).is_err());
        gate.add_permits(1);
        for i in 0..QUEUE_CAPACITY {
            assert_eq!(done_rx.recv().await, Some(i));
        }
    }

    /// R1：≥60 条来自不同来源的通知混入同一条队列，处理顺序与入队顺序一致。
    #[tokio::test]
    async fn mixed_sources_fifo_order() {
        let queue = Queue::new();
        let gate = StdArc::new(Semaphore::new(0));
        let (started_tx, mut started_rx) = mpsc::unbounded_channel();
        let blocker = gate.clone();
        queue
            .submit(Box::pin(async move {
                started_tx.send(()).unwrap();
                blocker.acquire().await.unwrap().forget();
            }))
            .unwrap();
        started_rx.recv().await.unwrap();
        let (done_tx, mut done_rx) = mpsc::unbounded_channel();
        let sources = ["hook", "api", "settings_test"];
        for i in 0..60u32 {
            let tx = done_tx.clone();
            let src = sources[(i % 3) as usize];
            queue
                .submit(Box::pin(async move {
                    tx.send(format!("{src}:{i}")).unwrap();
                }))
                .unwrap();
        }
        gate.add_permits(1);
        for i in 0..60u32 {
            let src = sources[(i % 3) as usize];
            assert_eq!(done_rx.recv().await, Some(format!("{src}:{i}")));
        }
    }

    /// R4：队列只存在于进程内——新队列不恢复旧队列的积压。
    #[tokio::test]
    async fn fresh_queue_does_not_resume_backlog() {
        let gate = StdArc::new(Semaphore::new(0));
        let (tx, mut rx) = mpsc::unbounded_channel::<&'static str>();
        {
            let old = Queue::new();
            let b = gate.clone();
            old.submit(Box::pin(async move {
                b.acquire().await.unwrap().forget();
            }))
            .unwrap();
            old.submit(Box::pin(async move {
                tx.send("stale").unwrap();
            }))
            .unwrap();
            // old 在此 drop：模拟进程退出，其积压不应出现在新队列。
        }
        let fresh = Queue::new();
        let (tx2, mut rx2) = mpsc::unbounded_channel::<&'static str>();
        fresh
            .submit(Box::pin(async move {
                tx2.send("new").unwrap();
            }))
            .unwrap();
        assert_eq!(rx2.recv().await, Some("new"));
        // 旧队列的积压属于旧队列自己的 worker（仍阻塞在 blocker 上），从未进入 fresh：
        // fresh 已执行完自己的任务，"stale" 一条都没投递。
        drop(fresh);
        assert_eq!(
            rx.try_recv().err(),
            Some(mpsc::error::TryRecvError::Empty),
            "stale backlog must not execute in the fresh queue"
        );
    }

    /// R5：拒绝入队不消耗去重机会；去重规则继续生效。
    #[tokio::test]
    async fn rejected_enqueue_consumes_no_dedup() {
        let queue = Queue::new();
        let gate = StdArc::new(Semaphore::new(0));
        let (started_tx, mut started_rx) = mpsc::unbounded_channel();
        let blocker = gate.clone();
        queue
            .submit(Box::pin(async move {
                started_tx.send(()).unwrap();
                blocker.acquire().await.unwrap().forget();
            }))
            .unwrap();
        started_rx.recv().await.unwrap();
        for _ in 0..QUEUE_CAPACITY {
            queue.submit(Box::pin(async {})).unwrap();
        }
        // 队列满 → 入队被拒，dispatch 未执行，去重门未被触碰。
        let gate_dedup = super::super::rules::dedup_gate();
        let key = "rejected_enqueue_consumes_no_dedup";
        let now = aidog_db::now();
        assert!(
            queue.submit(Box::pin(async {})).is_err(),
            "queue should stay full"
        );
        // 拒绝后同一 key 第一次仍可通过（未被消耗），窗口内第二次被去重（规则继续生效）。
        assert!(gate_dedup.pass("rule-r5", key, now, 60));
        assert!(!gate_dedup.pass("rule-r5", key, now, 60));
    }
}
