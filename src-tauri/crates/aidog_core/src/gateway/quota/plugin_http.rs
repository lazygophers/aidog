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
