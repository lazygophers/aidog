use crate::Db;
use hmac::{Hmac, KeyInit, Mac};
use rusqlite::{Connection, OptionalExtension, params};
use serde::{Deserialize, Serialize};
use sha2::Sha256;

const TTL: i64 = 7 * 24 * 60 * 60;

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct RedactionRecord {
    pub id: i64,
    pub original: String,
    pub placeholder: String,
    pub last_used_at: i64,
    pub expires_at: i64,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct RedactionFixedRecord {
    pub id: i64,
    pub rule_id: i64,
    pub rule_name: String,
    pub created_at: i64,
    pub expires_at: i64,
}

pub(crate) fn init(conn: &Connection) -> rusqlite::Result<()> {
    conn.execute_batch(
        "CREATE TABLE IF NOT EXISTS redaction_mapping (
        id INTEGER PRIMARY KEY AUTOINCREMENT, digest BLOB NOT NULL UNIQUE,
        original TEXT NOT NULL, placeholder TEXT NOT NULL UNIQUE,
        last_used_at INTEGER NOT NULL, expires_at INTEGER NOT NULL);
        CREATE INDEX IF NOT EXISTS redaction_expiry ON redaction_mapping(expires_at);
        CREATE TABLE IF NOT EXISTS redaction_fixed (
        id INTEGER PRIMARY KEY AUTOINCREMENT, request_id TEXT NOT NULL,
        rule_id INTEGER NOT NULL, rule_name TEXT NOT NULL, created_at INTEGER NOT NULL,
        expires_at INTEGER NOT NULL, UNIQUE(request_id, rule_id));
        CREATE INDEX IF NOT EXISTS redaction_fixed_expiry ON redaction_fixed(expires_at);
        CREATE TABLE IF NOT EXISTS middleware_hit_stat (
        rule_id INTEGER NOT NULL, month TEXT NOT NULL, rule_name TEXT NOT NULL,
        hits INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(rule_id, month));",
    )
}

fn row_record(row: &rusqlite::Row<'_>) -> rusqlite::Result<RedactionRecord> {
    Ok(RedactionRecord {
        id: row.get(0)?,
        original: row.get(1)?,
        placeholder: row.get(2)?,
        last_used_at: row.get(3)?,
        expires_at: row.get(4)?,
    })
}

pub async fn redaction_get_or_create_batch(
    db: &Db,
    originals: Vec<String>,
    now: i64,
) -> Result<Vec<RedactionRecord>, String> {
    let key = *crate::crypt::master_key()?;
    db.10.call(move |conn| {
        let tx = conn.transaction_with_behavior(rusqlite::TransactionBehavior::Immediate)?;
        let mut records = Vec::with_capacity(originals.len());
        for original in originals {
            let mut mac = <Hmac<Sha256> as KeyInit>::new_from_slice(&key).map_err(|_| rusqlite::Error::InvalidQuery)?;
            mac.update(b"redaction-index-v1\0");
            mac.update(original.as_bytes());
            let digest = mac.finalize().into_bytes().to_vec();
            tx.execute("DELETE FROM redaction_mapping WHERE digest=?1 AND expires_at<=?2", params![digest, now])?;
            let found = tx.query_row("SELECT id,original,placeholder,last_used_at,expires_at FROM redaction_mapping WHERE digest=?1", params![digest], row_record).optional()?;
            let record = if let Some(record) = found {
                if record.original.as_bytes() != original.as_bytes() { return Err(rusqlite::Error::InvalidQuery); }
                record
            } else {
                let placeholder = format!("{{{{PII_MASK_{}}}}}", uuid::Uuid::new_v4().simple());
                let expires_at = now.saturating_add(TTL);
                tx.execute("INSERT INTO redaction_mapping(digest,original,placeholder,last_used_at,expires_at) VALUES(?1,?2,?3,?4,?5)", params![digest, original, placeholder, now, expires_at])?;
                RedactionRecord { id: tx.last_insert_rowid(), original, placeholder, last_used_at: now, expires_at }
            };
            records.push(record);
        }
        tx.commit()?;
        Ok(records)
    }).await.map_err(|e| format!("redaction storage: {e}"))
}

pub async fn redaction_touch_batch(db: &Db, ids: Vec<i64>, now: i64) -> Result<usize, String> {
    db.10.call(move |conn| -> rusqlite::Result<usize> {
        let tx = conn.transaction()?;
        let mut count = 0;
        for id in ids {
            count += tx.execute("UPDATE redaction_mapping SET last_used_at=MAX(last_used_at,?2), expires_at=MAX(expires_at,?3) WHERE id=?1 AND expires_at>?2", params![id, now, now.saturating_add(TTL)])?;
        }
        tx.commit()?;
        Ok(count)
    }).await.map_err(|e| format!("redaction touch: {e}"))
}

/// Atomically validate and renew only mappings still active at execution time.
pub async fn redaction_use_batch(db: &Db, ids: Vec<i64>) -> Result<Vec<i64>, String> {
    db.10.call(move |conn| -> rusqlite::Result<Vec<i64>> {
        let tx = conn.transaction_with_behavior(rusqlite::TransactionBehavior::Immediate)?;
        let now = crate::now() / 1000;
        let mut used = Vec::with_capacity(ids.len());
        for id in ids {
            if tx.execute(
                "UPDATE redaction_mapping SET last_used_at=MAX(last_used_at,?2), expires_at=MAX(expires_at,?3) WHERE id=?1 AND expires_at>?2",
                params![id, now, now.saturating_add(TTL)],
            )? != 0 {
                used.push(id);
            }
        }
        tx.commit()?;
        Ok(used)
    }).await.map_err(|_| "could not renew redaction mappings".into())
}

pub async fn redaction_get(db: &Db, id: i64, now: i64) -> Result<Option<RedactionRecord>, String> {
    db.10.call(move |conn| conn.query_row("SELECT id,original,placeholder,last_used_at,expires_at FROM redaction_mapping WHERE id=?1 AND expires_at>?2", params![id, now], row_record).optional()).await.map_err(|e| format!("redaction get: {e}"))
}

pub async fn redaction_list(
    db: &Db,
    now: i64,
    offset: i64,
    limit: i64,
) -> Result<Vec<RedactionRecord>, String> {
    db.10.call(move |conn| {
        let mut stmt = conn.prepare("SELECT id,original,placeholder,last_used_at,expires_at FROM redaction_mapping WHERE expires_at>?1 ORDER BY last_used_at DESC,id DESC LIMIT ?2 OFFSET ?3")?;
        stmt.query_map(params![now, limit.max(0), offset.max(0)], row_record)?.collect()
    }).await.map_err(|e| format!("redaction list: {e}"))
}

pub async fn redaction_record_fixed(
    db: &Db,
    request_id: String,
    rule_id: i64,
    rule_name: String,
    now: i64,
) -> Result<(), String> {
    db.10.call(move |conn| -> rusqlite::Result<()> {
        let n = conn.execute("INSERT OR IGNORE INTO redaction_fixed(request_id,rule_id,rule_name,created_at,expires_at) VALUES(?1,?2,?3,?4,?5)", params![request_id, rule_id, rule_name, now, now.saturating_add(TTL)])?;
        // 命中计数（迁移 20261128-02，redaction.db 内 CREATE IF NOT EXISTS）：同请求同规则只在首次插入时 +1。
        if n > 0 {
            conn.execute(
                "INSERT INTO middleware_hit_stat(rule_id,month,rule_name,hits) VALUES(?1,?2,?3,1) \
                 ON CONFLICT(rule_id,month) DO UPDATE SET hits=hits+1, rule_name=excluded.rule_name",
                params![rule_id, local_month_key(now.saturating_mul(1000)), rule_name],
            )?;
        }
        Ok(())
    }).await.map_err(|e| format!("redaction fixed: {e}"))
}

/// 本地时区 `YYYY-MM`（毫秒时间戳）。
pub fn local_month_key(ms: i64) -> String {
    use chrono::{Local, TimeZone};
    Local.timestamp_millis_opt(ms).single().map(|d| d.format("%Y-%m").to_string()).unwrap_or_default()
}

/// 本地时区当月 1 日 0 点的毫秒戳。
pub fn local_month_start_ms(ms: i64) -> i64 {
    use chrono::{Datelike, Local, TimeZone};
    let Some(d) = Local.timestamp_millis_opt(ms).single() else { return ms };
    Local
        .with_ymd_and_hms(d.year(), d.month(), 1, 0, 0, 0)
        .earliest()
        .map(|s| s.timestamp_millis())
        .unwrap_or(ms)
}

/// 某月（`YYYY-MM`）各规则固定遮罩命中数，按命中数降序。
pub async fn redaction_month_hits(db: &Db, month: String) -> Result<Vec<crate::models::MiddlewareRuleHit>, String> {
    db.10.call(move |conn| {
        let mut stmt = conn.prepare("SELECT rule_id,rule_name,hits FROM middleware_hit_stat WHERE month=?1 ORDER BY hits DESC, rule_id")?;
        stmt.query_map(params![month], |r| Ok(crate::models::MiddlewareRuleHit { rule_id: r.get(0)?, rule_name: r.get(1)?, hits: r.get(2)? }))?.collect()
    }).await.map_err(|e| format!("redaction month hits: {e}"))
}

/// 未过期的可还原占位符数。
pub async fn redaction_active_count(db: &Db, now: i64) -> Result<i64, String> {
    db.10.call(move |conn| conn.query_row("SELECT COUNT(*) FROM redaction_mapping WHERE expires_at>?1", params![now], |r| r.get(0)))
        .await.map_err(|e| format!("redaction active count: {e}"))
}

pub async fn redaction_list_fixed(
    db: &Db,
    now: i64,
    offset: i64,
    limit: i64,
) -> Result<Vec<RedactionFixedRecord>, String> {
    db.10.call(move |conn| {
        let mut stmt = conn.prepare("SELECT id,rule_id,rule_name,created_at,expires_at FROM redaction_fixed WHERE expires_at>?1 ORDER BY created_at DESC,id DESC LIMIT ?2 OFFSET ?3")?;
        stmt.query_map(params![now, limit.max(0), offset.max(0)], |row| Ok(RedactionFixedRecord { id: row.get(0)?, rule_id: row.get(1)?, rule_name: row.get(2)?, created_at: row.get(3)?, expires_at: row.get(4)? }))?.collect()
    }).await.map_err(|e| format!("redaction fixed list: {e}"))
}

pub async fn redaction_cleanup(db: &Db, now: i64) -> Result<usize, String> {
    db.10.call(move |conn| -> rusqlite::Result<usize> {
        let tx = conn.transaction()?;
        let n = tx.execute(
            "DELETE FROM redaction_mapping WHERE expires_at<=?1",
            params![now],
        )? + tx.execute(
            "DELETE FROM redaction_fixed WHERE expires_at<=?1",
            params![now],
        )?;
        tx.commit()?;
        Ok(n)
    })
    .await
    .map_err(|e| format!("redaction cleanup: {e}"))
}
#[cfg(test)]
mod tests {
    use super::*;

    #[tokio::test]
    async fn expiration_and_reuse() {
        let (db, _dir) = crate::test_support::three_file_db().await;
        let first = redaction_get_or_create_batch(&db, vec!["synthetic-value".into()], 100)
            .await
            .unwrap()
            .remove(0);
        let again = redaction_get_or_create_batch(&db, vec!["synthetic-value".into()], 101)
            .await
            .unwrap()
            .remove(0);
        assert_eq!(first.placeholder, again.placeholder);
        assert_eq!(
            redaction_touch_batch(&db, vec![first.id], 102)
                .await
                .unwrap(),
            1
        );
        assert!(
            redaction_get(&db, first.id, 102 + TTL)
                .await
                .unwrap()
                .is_none()
        );
        assert_eq!(
            redaction_touch_batch(&db, vec![first.id], 102 + TTL)
                .await
                .unwrap(),
            0
        );
        let next = redaction_get_or_create_batch(&db, vec!["synthetic-value".into()], 102 + TTL)
            .await
            .unwrap()
            .remove(0);
        assert_ne!(first.placeholder, next.placeholder);
    }

    #[tokio::test]
    async fn reopen_and_competing_cleanup() {
        let (db, dir) = crate::test_support::three_file_db().await;
        let first = redaction_get_or_create_batch(&db, vec!["reopen-value".into()], 100)
            .await
            .unwrap()
            .remove(0);
        assert_eq!(crate::test_support::raw_count(&db, "SELECT COUNT(*) FROM sqlite_master WHERE name IN ('redaction_mapping','redaction_fixed')").await, 0);
        let encrypted = std::fs::read(dir.path().join("redaction.db")).unwrap();
        assert!(!encrypted.windows(b"reopen-value".len()).any(|w| w == b"reopen-value"));
        let raw = rusqlite::Connection::open(dir.path().join("redaction.db")).unwrap();
        assert!(raw.query_row("SELECT count(*) FROM sqlite_master", [], |r| r.get::<_, i64>(0)).is_err());
        drop(raw);
        drop(db);
        let path = dir.path().join("aidog.db");
        let reopened = Db::new(path.to_str().unwrap()).await.unwrap();
        let record = redaction_get(&reopened, first.id, 101)
            .await
            .unwrap()
            .unwrap();
        assert_eq!(record.placeholder, first.placeholder);
        let (touch, clean) = tokio::join!(
            redaction_touch_batch(&reopened, vec![first.id], 100 + TTL - 1),
            redaction_cleanup(&reopened, 100 + TTL - 1)
        );
        assert_eq!(touch.unwrap(), 1);
        assert_eq!(clean.unwrap(), 0);
        assert!(
            redaction_get(&reopened, first.id, 100 + TTL)
                .await
                .unwrap()
                .is_some()
        );
    }

    #[tokio::test]
    async fn existing_encrypted_main_gains_independent_store() {
        crate::test_support::ensure_test_master_key();
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("aidog.db");
        let old = crate::sqlcipher::open_keyed_conn(&path).unwrap();
        old.execute_batch("CREATE TABLE old_marker(value TEXT); INSERT INTO old_marker VALUES ('preserved');").unwrap();
        drop(old);
        let db = Db::new(path.to_str().unwrap()).await.unwrap();
        assert_eq!(crate::test_support::raw_count(&db, "SELECT count(*) FROM old_marker WHERE value='preserved'").await, 1);
        assert!(dir.path().join("redaction.db").exists());
        assert_eq!(redaction_list(&db, 100, 0, 10).await.unwrap().len(), 0);
    }

    #[tokio::test]
    async fn concurrent_mapping_and_fixed_cleanup() {
        let (db, dir) = crate::test_support::three_file_db().await;
        let other = Db::new(dir.path().join("aidog.db").to_str().unwrap()).await.unwrap();
        let (a, b) = tokio::join!(
            redaction_get_or_create_batch(&db, vec!["same".into()], 100),
            redaction_get_or_create_batch(&other, vec!["same".into()], 100)
        );
        assert_eq!(a.unwrap()[0].placeholder, b.unwrap()[0].placeholder);
        redaction_record_fixed(&db, "request".into(), 1, "rule".into(), 100)
            .await
            .unwrap();
        redaction_record_fixed(&db, "request".into(), 1, "rule".into(), 100)
            .await
            .unwrap();
        assert_eq!(
            redaction_list_fixed(&db, 100, 0, 10).await.unwrap().len(),
            1
        );
        assert_eq!(redaction_cleanup(&db, 100 + TTL).await.unwrap(), 2);
        assert!(
            redaction_list_fixed(&db, 100 + TTL, 0, 10)
                .await
                .unwrap()
                .is_empty()
        );
        assert!(
            redaction_list(&db, 100 + TTL, 0, 10)
                .await
                .unwrap()
                .is_empty()
        );
    }
}

