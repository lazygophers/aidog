use std::sync::Arc;
use std::time::Duration;

const MAX_BODY: usize = 256 * 1024;
const TIMEOUT: Duration = Duration::from_secs(30);

/// The endpoint index refers to the validated manifest; scripts cannot choose URLs or headers.
pub async fn plugin_quota_http(
    db: &Arc<aidog_db::Db>,
    platform_extra: &str,
    endpoints: &[String],
    endpoint_index: usize,
    method: &str,
    body: &[u8],
    credential: &str,
) -> Result<Vec<u8>, String> {
    tokio::time::timeout(TIMEOUT, async {
        let endpoint = endpoints.get(endpoint_index).ok_or("quota endpoint denied")?;
        let url = reqwest::Url::parse(endpoint).map_err(|_| "quota endpoint denied")?;
        if url.scheme() != "https" || url.host_str().is_none() || !url.username().is_empty()
            || url.password().is_some() || url.query().is_some() || url.fragment().is_some()
            || url.as_str() != endpoint
        {
            return Err("quota endpoint denied".to_string());
        }
        let client = crate::gateway::http_client::build_http_client_scoped_no_redirect(
            db, Some(platform_extra),
        ).await.map_err(|_| "quota client unavailable")?;
        request(&client, url, method, body, credential).await
    }).await.map_err(|_| "quota request timed out".to_string())?
}

async fn request(
    client: &reqwest::Client,
    url: reqwest::Url,
    method: &str,
    body: &[u8],
    credential: &str,
) -> Result<Vec<u8>, String> {
    if body.len() > MAX_BODY {
        return Err("quota request too large".into());
    }
    let method = match method {
        "GET" if body.is_empty() => reqwest::Method::GET,
        "POST" => reqwest::Method::POST,
        _ => return Err("quota method denied".into()),
    };
    let mut request = client.request(method, url).body(body.to_vec());
    if !credential.is_empty() {
        request = request.bearer_auth(credential);
    }
    let mut response = request.send().await.map_err(|_| "quota request failed")?;
    if !response.status().is_success() {
        return Err("quota request failed".into());
    }
    if response.content_length().is_some_and(|n| n > MAX_BODY as u64) {
        return Err("quota response too large".into());
    }
    let mut result = Vec::new();
    while let Some(chunk) = response.chunk().await.map_err(|_| "quota request failed")? {
        if chunk.len() > MAX_BODY - result.len() {
            return Err("quota response too large".into());
        }
        result.extend_from_slice(&chunk);
    }
    if !credential.is_empty() && result.windows(credential.len()).any(|w| w == credential.as_bytes()) {
        return Err("quota response rejected".into());
    }
    Ok(result)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::atomic::{AtomicUsize, Ordering};

    // 生产入口闸门回归：非 https / 带查询串端点在出站前拒绝，凭据不外带。
    #[tokio::test]
    async fn plugin_quota_http_denies_non_https_and_qualified_endpoints() {
        let db = Arc::new(aidog_db::test_support::test_db().await);
        for endpoint in [
            "http://127.0.0.1:9/quota",
            "https://example.com/quota?x=1",
            "https://u:p@example.com/quota",
            "https://example.com/quota#frag",
        ] {
            let err = plugin_quota_http(&db, "{}", &[endpoint.to_string()], 0, "GET", b"", "secret")
                .await
                .unwrap_err();
            assert_eq!(err, "quota endpoint denied", "endpoint: {endpoint}");
        }
        assert_eq!(
            plugin_quota_http(&db, "{}", &[], 0, "GET", b"", "secret").await.unwrap_err(),
            "quota endpoint denied"
        );
    }

    #[tokio::test]
    async fn quota_client_obeys_platform_proxy_and_no_proxy() {
        let upstream = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let upstream_addr = upstream.local_addr().unwrap();
        // 占一个空闲端口后立刻释放：走代理的请求连这个已关闭端口，连接拒绝 = 流量确实经过了代理。
        let dead_proxy = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let proxy_port = dead_proxy.local_addr().unwrap().port();
        drop(dead_proxy);
        tokio::spawn(async move {
            axum::serve(upstream, axum::Router::new().fallback(|| async { "direct" })).await.unwrap();
        });
        let db = Arc::new(aidog_db::test_support::test_db().await);
        let url = reqwest::Url::parse(&format!("http://{upstream_addr}/quota")).unwrap();
        for (enabled, no_proxy, expect_proxy) in [
            (true, "example.invalid", true),
            (false, "example.invalid", false),
            (true, "127.0.0.1", false),
        ] {
            aidog_db::set_setting(&db, aidog_db::models::SetSettingInput {
                scope: "proxy".into(),
                key: "proxy_client".into(),
                value: serde_json::json!({"proxy_type": "http", "host": "127.0.0.1", "port": proxy_port, "no_proxy": no_proxy}),
            }).await.unwrap();
            let extra = serde_json::json!({"proxy_enabled": enabled}).to_string();
            let client = crate::gateway::http_client::build_http_client_scoped_no_redirect(&db, Some(&extra)).await.unwrap();
            let result = request(&client, url.clone(), "GET", b"", "").await;
            if expect_proxy {
                assert!(result.is_err(), "proxy_enabled=true 且目标不在免代理名单时应经代理（连接拒绝）失败");
            } else {
                assert_eq!(result.unwrap(), b"direct");
            }
        }
    }

    #[tokio::test]
    async fn request_enforces_bounds_and_never_follows_redirect() {
        let hits = Arc::new(AtomicUsize::new(0));
        let target_hits = hits.clone();
        let app = axum::Router::new()
            .route("/redirect", axum::routing::get(|| async { axum::response::Redirect::temporary("/target") }))
            .route("/ok", axum::routing::post(|headers: axum::http::HeaderMap, body: String| async move {
                assert_eq!(headers.get("authorization").unwrap(), "Bearer secret");
                assert_eq!(body, "query");
                "ok"
            }))
            .route("/large", axum::routing::get(|| async { "x".repeat(MAX_BODY + 1) }))
            .route("/target", axum::routing::get(move || async move {
                target_hits.fetch_add(1, Ordering::SeqCst);
                "secret"
            }));
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();
        tokio::spawn(async move { axum::serve(listener, app).await.ok() });
        let db = Arc::new(aidog_db::test_support::test_db().await);
        let client = crate::gateway::http_client::build_http_client_scoped_no_redirect(&db, Some("{}")).await.unwrap();
        let url = reqwest::Url::parse(&format!("http://{addr}/redirect")).unwrap();
        assert!(request(&client, url.clone(), "GET", b"", "secret").await.is_err());
        assert_eq!(hits.load(Ordering::SeqCst), 0);
        assert!(request(&client, url.clone(), "DELETE", b"", "secret").await.is_err());
        assert!(request(&client, url.clone(), "POST", &vec![0; MAX_BODY + 1], "secret").await.is_err());
        let ok = reqwest::Url::parse(&format!("http://{addr}/ok")).unwrap();
        assert_eq!(request(&client, ok, "POST", b"query", "secret").await.unwrap(), b"ok");
        let large = reqwest::Url::parse(&format!("http://{addr}/large")).unwrap();
        assert_eq!(request(&client, large, "GET", b"", "secret").await.unwrap_err(), "quota response too large");
        let target = reqwest::Url::parse(&format!("http://{addr}/target")).unwrap();
        assert_eq!(request(&client, target, "GET", b"", "secret").await.unwrap_err(), "quota response rejected");
    }
}
