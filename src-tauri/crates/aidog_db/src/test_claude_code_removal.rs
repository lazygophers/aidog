#![cfg(test)]
//! claude_code 订阅平台下线迁移：platform.db 删平台行与绑定、log.db 删订阅 / 隧道历史行。
//! 三独立文件库：错走主库会 `no such table`（db-pool-routing.md）。
use super::test_support::*;
use super::*;

async fn platform_scalar(db: &Db, sql: &'static str) -> i64 {
    db.call_read_platform_traced(None, std::panic::Location::caller(), move |c| {
        c.query_row(sql, [], |r| r.get::<_, i64>(0))
    })
    .await
    .unwrap()
}

async fn log_scalar(db: &Db, sql: &'static str) -> i64 {
    db.call_read_proxy_log_traced(None, std::panic::Location::caller(), move |c| {
        c.query_row(sql, [], |r| r.get::<_, i64>(0))
    })
    .await
    .unwrap()
}

#[tokio::test]
async fn purge_claude_code_platform_rows_deletes_rows_and_bindings_keeps_groups() {
    let (db, _dir) = three_file_db().await;
    let cc_a = create_platform(&db, sample_platform("cc-a")).await.unwrap();
    let cc_b = create_platform(&db, sample_platform("cc-b")).await.unwrap();
    let keep = create_platform(&db, sample_platform("keep")).await.unwrap();
    let g_cc = create_group(&db, sample_group("g-cc", vec![])).await.unwrap();
    let g_keep = create_group(&db, sample_group("g-keep", vec![])).await.unwrap();
    let mk = |id: u64| GroupPlatformInput { platform_id: id, priority: Some(0), weight: Some(1), level_priority: None };
    set_group_platforms(&db, g_cc.id, &[mk(cc_a.id), mk(cc_b.id)]).await.unwrap();
    set_group_platforms(&db, g_keep.id, &[mk(keep.id)]).await.unwrap();
    // 老库两种持久形态：JSON 带引号与裸串。
    let (a, b) = (cc_a.id as i64, cc_b.id as i64);
    db.call_platform_traced(None, std::panic::Location::caller(), move |c| {
        c.execute("UPDATE platform SET platform_type = '\"claude_code\"' WHERE id = ?1", [a])?;
        c.execute("UPDATE platform SET platform_type = 'claude_code' WHERE id = ?1", [b])
    })
    .await
    .unwrap();

    db.call_platform_traced(None, std::panic::Location::caller(), |c| {
        crate::schema_late::purge_claude_code_platform_rows(c);
        Ok(())
    })
    .await
    .unwrap();

    assert_eq!(platform_scalar(&db, "SELECT COUNT(*) FROM platform WHERE platform_type LIKE '%claude_code%'").await, 0);
    assert_eq!(
        platform_scalar(&db, "SELECT COUNT(*) FROM group_platform gp JOIN \"group\" g ON g.id = gp.group_id WHERE g.name = 'g-cc'").await,
        0,
        "绑定随平台行删除"
    );
    assert_eq!(platform_scalar(&db, "SELECT COUNT(*) FROM \"group\" WHERE name = 'g-cc'").await, 1, "变空的分组保留");
    assert_eq!(platform_scalar(&db, "SELECT COUNT(*) FROM platform WHERE name = 'keep'").await, 1);
    assert_eq!(
        platform_scalar(&db, "SELECT COUNT(*) FROM group_platform gp JOIN \"group\" g ON g.id = gp.group_id WHERE g.name = 'g-keep'").await,
        1
    );
}

#[tokio::test]
async fn purge_claude_code_log_rows_deletes_subscription_and_connect_rows_only() {
    let (db, _dir) = three_file_db().await;
    db.call_proxy_log_traced(None, std::panic::Location::caller(), |c| {
        for (id, src, tgt, pid) in [
            ("cc-src", "claude_code", "", 7),
            ("cc-tgt", "", "claude_code", 7),
            ("connect-ai", "http-connect", "", 7),
            ("anthropic-ok", "anthropic", "anthropic", 7),
            ("openai-ok", "openai", "openai", 8),
        ] {
            c.execute(
                "INSERT INTO proxy_log (id, source_protocol, target_protocol, platform_id) VALUES (?1, ?2, ?3, ?4)",
                rusqlite::params![id, src, tgt, pid],
            )?;
        }
        crate::schema_late::delete_claude_code_log_rows(c)?;
        Ok(())
    })
    .await
    .unwrap();

    assert_eq!(log_scalar(&db, "SELECT COUNT(*) FROM proxy_log WHERE id IN ('cc-src','cc-tgt','connect-ai')").await, 0);
    assert_eq!(log_scalar(&db, "SELECT COUNT(*) FROM proxy_log WHERE id IN ('anthropic-ok','openai-ok')").await, 2);
}
