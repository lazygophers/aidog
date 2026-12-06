//! 市场清单缓存：有效期、条件请求、离线回落、强制刷新（本地 127.0.0.1 假上游，禁外网）。

use super::super::market;
use super::*;
use aidog_db::test_support::three_file_db;
use axum::{extract::State, http::{header, HeaderMap, StatusCode}, response::IntoResponse};
use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};
use std::sync::{Arc, Mutex};

const T0: i64 = 1_800_000_000;
const DAY: i64 = 24 * 3600;

struct Upstream {
    base: String,
    hits: Arc<AtomicUsize>,
    not_modified: Arc<AtomicUsize>,
    up: Arc<AtomicBool>,
    version: Arc<AtomicUsize>,
    body: Arc<Mutex<String>>,
    server: tokio::task::JoinHandle<()>,
}

impl Drop for Upstream {
    fn drop(&mut self) {
        self.server.abort();
    }
}

#[derive(Clone)]
struct St {
    hits: Arc<AtomicUsize>,
    not_modified: Arc<AtomicUsize>,
    up: Arc<AtomicBool>,
    version: Arc<AtomicUsize>,
    body: Arc<Mutex<String>>,
}

async fn handler(State(s): State<St>, headers: HeaderMap) -> axum::response::Response {
    s.hits.fetch_add(1, Ordering::SeqCst);
    if !s.up.load(Ordering::SeqCst) {
        return StatusCode::INTERNAL_SERVER_ERROR.into_response();
    }
    let etag = format!("\"v{}\"", s.version.load(Ordering::SeqCst));
    if headers.get(header::IF_NONE_MATCH).and_then(|v| v.to_str().ok()) == Some(etag.as_str()) {
        s.not_modified.fetch_add(1, Ordering::SeqCst);
        return (StatusCode::NOT_MODIFIED, [(header::ETAG, etag)]).into_response();
    }
    let body = s.body.lock().unwrap().clone();
    ([(header::ETAG, etag)], body).into_response()
}

fn index_json(id: &str) -> String {
    format!(r#"{{"name":"M","plugins":[{{"id":"{id}","version":"1.0.0","url":"package","sha256":"00"}}]}}"#)
}

async fn upstream(body: &str) -> Upstream {
    let st = St {
        hits: Arc::default(),
        not_modified: Arc::default(),
        up: Arc::new(AtomicBool::new(true)),
        version: Arc::new(AtomicUsize::new(1)),
        body: Arc::new(Mutex::new(body.to_string())),
    };
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let base = format!("http://{}", listener.local_addr().unwrap());
    let app = axum::Router::new().route("/m/index.json", axum::routing::get(handler)).with_state(st.clone());
    let server = tokio::spawn(async move { axum::serve(listener, app).await.unwrap() });
    Upstream { base, hits: st.hits, not_modified: st.not_modified, up: st.up, version: st.version, body: st.body, server }
}

impl Upstream {
    fn url(&self) -> String {
        format!("{}/m/index.json", self.base)
    }
    fn hits(&self) -> usize {
        self.hits.load(Ordering::SeqCst)
    }
    fn publish(&self, body: &str) {
        *self.body.lock().unwrap() = body.to_string();
        self.version.fetch_add(1, Ordering::SeqCst);
    }
}

fn ids(index: &MarketIndex) -> Vec<String> {
    index.plugins.iter().map(|p| p.entry.id.clone()).collect()
}

#[tokio::test]
async fn fresh_cache_is_used_without_network_within_ttl() {
    let (db, _dir) = three_file_db().await;
    let up = upstream(&index_json("a")).await;
    let urls = [up.url()];
    let (_, first) = fetch_index_any_at(&db, &urls, T0).await.unwrap();
    assert_eq!((ids(&first), first.offline, up.hits()), (vec!["a".to_string()], false, 1));
    up.publish(&index_json("b"));
    let (_, second) = fetch_index_any_at(&db, &urls, T0 + DAY - 1).await.unwrap();
    assert_eq!(ids(&second), vec!["a".to_string()], "有效期内用本地清单");
    assert_eq!(up.hits(), 1, "有效期内不发请求");
}

#[tokio::test]
async fn expired_cache_revalidates_and_reuses_on_304() {
    let (db, _dir) = three_file_db().await;
    let up = upstream(&index_json("a")).await;
    let urls = [up.url()];
    fetch_index_any_at(&db, &urls, T0).await.unwrap();
    let (_, again) = fetch_index_any_at(&db, &urls, T0 + DAY).await.unwrap();
    assert_eq!(ids(&again), vec!["a".to_string()]);
    assert_eq!((up.hits(), up.not_modified.load(Ordering::SeqCst)), (2, 1), "过期后带 ETag 条件请求，304 复用");
    // 304 刷新有效期：新的 24 小时内不再请求。
    fetch_index_any_at(&db, &urls, T0 + DAY + 100).await.unwrap();
    assert_eq!(up.hits(), 2);
}

#[tokio::test]
async fn expired_cache_replaced_when_upstream_changed() {
    let (db, _dir) = three_file_db().await;
    let up = upstream(&index_json("a")).await;
    let urls = [up.url()];
    fetch_index_any_at(&db, &urls, T0).await.unwrap();
    up.publish(&index_json("b"));
    let (_, changed) = fetch_index_any_at(&db, &urls, T0 + DAY).await.unwrap();
    assert_eq!(ids(&changed), vec!["b".to_string()]);
    let row = aidog_db::get_plugin_index_cache(&db, up.url()).await.unwrap().unwrap();
    assert_eq!(row.fetched_at, T0 + DAY);
    assert!(String::from_utf8(row.body).unwrap().contains("\"b\""));
}

#[tokio::test]
async fn network_failure_falls_back_to_stale_cache_marked_offline() {
    let (db, _dir) = three_file_db().await;
    let up = upstream(&index_json("a")).await;
    let urls = [up.url()];
    fetch_index_any_at(&db, &urls, T0).await.unwrap();
    up.up.store(false, Ordering::SeqCst);
    let (url, stale) = fetch_index_any_at(&db, &urls, T0 + 3 * DAY).await.unwrap();
    assert_eq!((url, ids(&stale), stale.offline), (up.url(), vec!["a".to_string()], true));
    // 没有任何缓存时网络失败照常报错。
    let (db2, _dir2) = three_file_db().await;
    assert!(fetch_index_any_at(&db2, &urls, T0).await.is_err());
}

#[tokio::test]
async fn manual_refresh_bypasses_ttl() {
    let (db, _dir) = three_file_db().await;
    let up = upstream(&index_json("a")).await;
    let urls = [up.url()];
    fetch_index_any_at(&db, &urls, T0).await.unwrap();
    up.publish(&index_json("b"));
    assert_eq!(market::market_refresh(&db).await.unwrap(), 1);
    let (_, fresh) = fetch_index_any_at(&db, &urls, T0 + 10).await.unwrap();
    assert_eq!(ids(&fresh), vec!["b".to_string()], "强制刷新后立即重读");
    assert_eq!(up.hits(), 2);
}

#[tokio::test]
async fn invalid_body_is_not_cached() {
    let (db, _dir) = three_file_db().await;
    let up = upstream("not json").await;
    assert!(fetch_index_any_at(&db, &[up.url()], T0).await.is_err());
    assert!(aidog_db::get_plugin_index_cache(&db, up.url()).await.unwrap().is_none());
}

#[tokio::test]
async fn fallback_prefers_later_url_over_stale_cache_of_earlier_url() {
    let (db, _dir) = three_file_db().await;
    let first = upstream(&index_json("a")).await;
    let second = upstream(&index_json("c")).await;
    let urls = [first.url(), second.url()];
    fetch_index_any_at(&db, &urls[..1], T0).await.unwrap();
    first.up.store(false, Ordering::SeqCst);
    let (url, index) = fetch_index_any_at(&db, &urls, T0 + 2 * DAY).await.unwrap();
    assert_eq!((url, ids(&index), index.offline), (second.url(), vec!["c".to_string()], false));
    // 两个地址都不通：用靠前且有缓存的那份。
    second.up.store(false, Ordering::SeqCst);
    let (url, index) = fetch_index_any_at(&db, &urls, T0 + 5 * DAY).await.unwrap();
    assert_eq!((url, ids(&index), index.offline), (first.url(), vec!["a".to_string()], true));
}

#[tokio::test]
async fn removing_a_market_drops_its_cache_row() {
    let (db, _dir) = three_file_db().await;
    let up = upstream(&index_json("a")).await;
    let market = market::market_add(&db, up.url(), None).await.unwrap();
    assert!(aidog_db::get_plugin_index_cache(&db, up.url()).await.unwrap().is_some());
    market::market_remove(&db, market.id).await.unwrap();
    assert!(aidog_db::get_plugin_index_cache(&db, up.url()).await.unwrap().is_none());
}
