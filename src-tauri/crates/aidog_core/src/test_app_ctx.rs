//! 测试态 AppCtx：给吃 `aidog_ctx::db()` / `aidog_ctx::ctx()` 的命令体一个无 Tauri 外壳。
//!
//! - 全测试二进制只 install 一次（`aidog_ctx::install` 重复调用会 panic）；
//! - Db 是进程级内存库，跨用例共享 → 用例一律先取 [`ctx_tests_lock`] 串行；
//! - emit 走 `aidog_ctx::publish_event`（无订阅者 = 丢弃），其余界面能力走 trait 缺省 no-op。

use aidog_ctx::{AppCtx, ProxyHandle};
use aidog_db::Db;
use aidog_middleware::MiddlewareEngine;
use aidog_stats::DbInitTables;
use std::sync::Arc;

struct TestShellCtx {
    db: Db,
    middleware: Arc<MiddlewareEngine>,
    #[allow(dead_code)]
    proxy: ProxyHandle,
}

impl AppCtx for TestShellCtx {
    fn db(&self) -> &Db {
        &self.db
    }
    fn middleware(&self) -> &Arc<MiddlewareEngine> {
        &self.middleware
    }
    fn proxy_handle(&self) -> &ProxyHandle {
        &self.proxy
    }
    fn emit(&self, event: &str, payload: serde_json::Value) {
        aidog_ctx::publish_event(event, &payload);
    }
}

static CTX_TESTS_LOCK: tokio::sync::Mutex<()> = tokio::sync::Mutex::const_new(());

/// 吃 ctx 的用例统一先拿这把锁：共享内存 Db 的状态在用例间不隔离，串行避免互踩。
pub(crate) async fn ctx_tests_lock() -> tokio::sync::MutexGuard<'static, ()> {
    CTX_TESTS_LOCK.lock().await
}

static SHELL: tokio::sync::OnceCell<Arc<TestShellCtx>> = tokio::sync::OnceCell::const_new();

/// 安装（首次）并返回进程级测试 Db。
pub(crate) async fn test_db() -> &'static Db {
    let ctx = SHELL
        .get_or_init(|| async {
            let db = Db::new(":memory:").await.expect("open memory db");
            db.init_tables().await.expect("init tables");
            let ctx = Arc::new(TestShellCtx {
                db,
                middleware: Arc::new(MiddlewareEngine::new()),
                proxy: ProxyHandle::new(),
            });
            aidog_ctx::install(ctx.clone());
            ctx
        })
        .await;
    &ctx.db
}

/// 清掉共享库里本批用例用到的设置键，给需要干净状态的用例用。
pub(crate) async fn wipe_shared_setting_keys(db: &Db) {
    for (scope, key) in [
        ("client_usage", "client_usage_consent"),
        ("client_usage", "transcript_consent"),
        ("global", "claude_plugins"),
    ] {
        let _ = aidog_db::delete_setting(db, scope, key).await;
    }
}
