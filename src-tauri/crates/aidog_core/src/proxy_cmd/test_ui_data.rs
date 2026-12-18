#![cfg(test)]
use super::*;
use aidog_db::health_state::{PlatformHealthStateRow, upsert_platform_health_state};
use aidog_db::test_support::{insert_test_platform, three_file_db};

/// D1：运行中取实际监听端口 + 启动时刻；未运行回落已保存端口、started_at=0。
#[test]
fn proxy_status_view_running_vs_stopped() {
    mark_proxy_stopped();
    let s = proxy_status_view(false, 9890);
    assert_eq!((s.running, s.port, s.started_at_ms), (false, 9890, 0));
    mark_proxy_started(9911, 1_700_000_000_123);
    let s = proxy_status_view(true, 9890);
    assert_eq!((s.running, s.port, s.started_at_ms), (true, 9911, 1_700_000_000_123));
    // 句柄已清但标记残留不应冒充运行：running=false 时一律回落设置端口。
    let s = proxy_status_view(false, 9890);
    assert_eq!((s.running, s.port, s.started_at_ms), (false, 9890, 0));
    mark_proxy_stopped();
}

/// C2：日预算读写往返；None 清除；非法值拒绝且不覆盖旧值。
#[tokio::test]
async fn daily_budget_roundtrip_and_validation() {
    let (db, _dir) = three_file_db().await;
    assert_eq!(read_daily_budget(&db).await.unwrap(), None);
    write_daily_budget(&db, Some(30.0)).await.unwrap();
    assert_eq!(read_daily_budget(&db).await.unwrap(), Some(30.0));
    for bad in [0.0, -1.0, f64::NAN, f64::INFINITY] {
        assert!(write_daily_budget(&db, Some(bad)).await.is_err(), "{bad}");
    }
    assert_eq!(read_daily_budget(&db).await.unwrap(), Some(30.0));
    write_daily_budget(&db, None).await.unwrap();
    assert_eq!(read_daily_budget(&db).await.unwrap(), None);
}

async fn set_extra(db: &Db, id: u64, extra: &str) {
    let extra = extra.to_string();
    db.call_platform_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute("UPDATE platform SET extra = ?1 WHERE id = ?2", rusqlite::params![extra, id as i64])?;
        Ok(())
    })
    .await
    .unwrap();
}

async fn put_usage(db: &Db, id: u64, key: &str, start: i64, consumed: f64) {
    let key = key.to_string();
    db.call_platform_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute(
            "INSERT INTO quota_window_usage (platform_id, window_key, window_start_at, consumed) VALUES (?1, ?2, ?3, ?4)",
            rusqlite::params![id as i64, key, start, consumed],
        )?;
        Ok(())
    })
    .await
    .unwrap();
}

/// C1：每平台只返回最紧窗口（remaining_ratio 最小）；无窗口平台不返回。
#[tokio::test]
async fn quota_overview_returns_tightest_window_per_platform() {
    let (db, _dir) = three_file_db().await;
    let now = 1_700_000_000_000i64;
    let p1 = insert_test_platform(&db, "Q1").await;
    let _p2 = insert_test_platform(&db, "Q2-none").await;
    set_extra(&db, p1, r#"{"quota_windows":[{"window":3600,"budget_count":2},{"window":7200,"budget_usd":10}]}"#).await;
    put_usage(&db, p1, "3600|count|2", now, 1.0).await;
    put_usage(&db, p1, "7200|usd|10", now, 9.0).await;
    let rows = compute_quota_overview(&db, now).await.unwrap();
    assert_eq!(rows.len(), 1, "无窗口平台不出现");
    assert_eq!((rows[0].platform_id, rows[0].platform_name.as_str()), (p1, "Q1"));
    assert_eq!(rows[0].tightest.key, "7200|usd|10");
    assert!((rows[0].tightest.remaining_ratio - 0.1).abs() < 1e-9);
}

/// A1：各类提醒各一例 + 正常 / 用户手动禁用平台不出现；count == items.len()。
#[tokio::test]
async fn alerts_summary_covers_each_kind() {
    let (db, _dir) = three_file_db().await;
    let now = 1_700_000_000_000i64;
    let mk = |id: u64| PlatformHealthStateRow {
        platform_id: id as i64,
        breaker_state: "closed".into(),
        breaker_until_ms: 0,
        breaker_fails: 0,
        breaker_last_fail_ms: 0,
        quota_cooldown_until_ms: 0,
        quota_verdict_until_ms: 0,
        auth_cooldown_until_ms: 0,
        balance_cooldown_until_ms: 0,
        last_connect_fail_ms: 0,
        updated_at: now,
    };
    let ok = insert_test_platform(&db, "ok").await;
    let cool = insert_test_platform(&db, "cool").await;
    let brk = insert_test_platform(&db, "brk").await;
    let peak = insert_test_platform(&db, "peak").await;
    let exp = insert_test_platform(&db, "exp").await;
    let off = insert_test_platform(&db, "off").await;
    let quota = insert_test_platform(&db, "quota").await;
    let manual = insert_test_platform(&db, "manual").await;
    let _ = ok;
    let mut r = mk(cool);
    r.quota_cooldown_until_ms = now + 30_000;
    upsert_platform_health_state(&db, r).await.unwrap();
    let mut r = mk(brk);
    r.breaker_state = "open".into();
    r.breaker_fails = 2;
    r.breaker_until_ms = now + 60_000;
    upsert_platform_health_state(&db, r).await.unwrap();
    set_extra(&db, peak, r#"{"peak":[{"start_hour":0,"end_hour":24,"multiplier":2.0}],"disable_during_peak":true}"#).await;
    set_extra(&db, quota, r#"{"quota_windows":[{"window":3600,"budget_count":20}]}"#).await;
    put_usage(&db, quota, "3600|count|20", now, 19.0).await;
    db.call_platform_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute("UPDATE platform SET expires_at = ?1 WHERE id = ?2", rusqlite::params![now - 1000, exp as i64])?;
        conn.execute(
            "UPDATE platform SET status = 'auto_disabled', auto_disabled_until = ?1 WHERE id = ?2",
            rusqlite::params![now + 5000, off as i64],
        )?;
        conn.execute("UPDATE platform SET status = 'disabled' WHERE id = ?1", rusqlite::params![manual as i64])?;
        Ok(())
    })
    .await
    .unwrap();

    let s = compute_alerts_summary(&db, now).await.unwrap();
    assert_eq!(s.count as usize, s.items.len());
    let mut got: Vec<(String, String)> = s.items.iter().map(|i| (i.platform_name.clone(), i.kind.clone())).collect();
    got.sort();
    let mut want: Vec<(String, String)> = [
        ("cool", "cooldown"),
        ("brk", "breaker"),
        ("peak", "peak_disabled"),
        ("exp", "expired"),
        ("off", "offline"),
        ("quota", "quota"),
    ]
    .iter()
    .map(|(a, b)| (a.to_string(), b.to_string()))
    .collect();
    want.sort();
    assert_eq!(got, want);
    let cool_item = s.items.iter().find(|i| i.kind == "cooldown").unwrap();
    assert_eq!((cool_item.reason.as_str(), cool_item.value, cool_item.until_ms), ("rate_limit", 30.0, now + 30_000));
    let q = s.items.iter().find(|i| i.kind == "quota").unwrap();
    assert!((q.value - 0.95).abs() < 1e-9, "已用比例 {}", q.value);
    assert_eq!(q.until_ms, now + 3_600_000);
}

/// 平台行实时数据（批量）：每个平台恒有一项；健康 / 额度窗口水位 / 限频占用各自与单平台命令同口径。
#[tokio::test]
async fn platform_live_all_returns_one_item_per_platform() {
    let (db, _dir) = three_file_db().await;
    let now = 1_700_000_000_000i64;
    let plain = insert_test_platform(&db, "plain").await;
    let brk = insert_test_platform(&db, "brk").await;
    let quota = insert_test_platform(&db, "quota").await;
    upsert_platform_health_state(
        &db,
        PlatformHealthStateRow {
            platform_id: brk as i64,
            breaker_state: "open".into(),
            breaker_until_ms: now + 60_000,
            breaker_fails: 2,
            breaker_last_fail_ms: now,
            quota_cooldown_until_ms: now + 30_000,
            quota_verdict_until_ms: 0,
            auth_cooldown_until_ms: 0,
            balance_cooldown_until_ms: 0,
            last_connect_fail_ms: 0,
            updated_at: now,
        },
    )
    .await
    .unwrap();
    set_extra(&db, quota, r#"{"quota_windows":[{"window":3600,"budget_count":20}]}"#).await;
    put_usage(&db, quota, "3600|count|20", now, 5.0).await;

    let rows = compute_platform_live_all(&db, now).await.unwrap();
    assert_eq!(rows.len(), 3, "每个平台一项");
    let by = |id: u64| rows.iter().find(|r| r.platform_id == id).unwrap();
    assert!(!by(plain).health.breaker_open && by(plain).windows.is_empty());
    assert!(by(brk).health.breaker_open);
    assert_eq!((by(brk).health.breaker_fails, by(brk).health.quota_cooldown_secs), (2, 30));
    assert_eq!(by(quota).windows.len(), 1);
    assert!((by(quota).windows[0].remaining_ratio - 0.75).abs() < 1e-9);
    // 与单平台命令同口径
    let single = compute_platform_health_detail_for_test(&db, brk, now).await;
    assert_eq!(single.quota_cooldown_secs, by(brk).health.quota_cooldown_secs);
}

async fn compute_platform_health_detail_for_test(db: &Db, id: u64, now: i64) -> PlatformHealthDetail {
    crate::proxy_cmd::proxy_log::compute_platform_health_detail(db, id, now).await.unwrap()
}
