use serde::{Deserialize, Serialize};

const PAGE_SIZE: i64 = 25;
const MAX_TRANSFORM_BYTES: usize = 2 * 1024 * 1024;
const TRANSFORM_SCAN_LIMIT: i64 = 1_000_000;

#[derive(Deserialize)]
pub struct RedactionListInput {
    offset: i64,
}

#[derive(Serialize)]
pub struct RedactionPage {
    mappings: Vec<aidog_db::RedactionRecord>,
    fixed_events: Vec<FixedEvent>,
    has_more: bool,
}

#[derive(Serialize)]
struct FixedEvent {
    rule_name: String,
    matched_at: i64,
}

#[derive(Deserialize)]
pub struct RedactionTransformInput {
    text: String,
    direction: Direction,
}

#[derive(Serialize)]
pub struct RedactionTransformOutput {
    output: String,
    matched_id: Option<i64>,
}

#[derive(Deserialize)]
#[serde(rename_all = "snake_case")]
enum Direction {
    Mask,
    Restore,
}

crate::tauri_command! {
pub async fn middleware_redaction_list(input: RedactionListInput) -> Result<RedactionPage, String> {
    if input.offset < 0 {
        return Err("Invalid redaction page offset".into());
    }
    let db = aidog_ctx::db();
    let now = aidog_db::now() / 1000;
    let limit = PAGE_SIZE + 1;
    let (mut mappings, mut fixed_events) = tokio::try_join!(
        aidog_db::redaction_list(db, now, input.offset, limit),
        aidog_db::redaction_list_fixed(db, now, input.offset, limit),
    )?;
    let has_more = mappings.len() > PAGE_SIZE as usize || fixed_events.len() > PAGE_SIZE as usize;
    mappings.truncate(PAGE_SIZE as usize);
    fixed_events.truncate(PAGE_SIZE as usize);
    let fixed_events = fixed_events.into_iter().map(|row| FixedEvent {
        rule_name: row.rule_name,
        matched_at: row.created_at,
    }).collect();
    Ok(RedactionPage { mappings, fixed_events, has_more })
}
}

crate::tauri_command! {
pub async fn middleware_redaction_transform(input: RedactionTransformInput) -> Result<RedactionTransformOutput, String> {
    if input.text.len() > MAX_TRANSFORM_BYTES {
        return Err("Redaction input is too large".into());
    }
    let db = aidog_ctx::db();
    let now = aidog_db::now() / 1000;
    let mappings = aidog_db::redaction_list(db, now, 0, TRANSFORM_SCAN_LIMIT).await?;
    let mut match_record: Option<aidog_db::RedactionRecord> = None;
    for record in mappings {
        let pattern = match input.direction {
            Direction::Mask => record.original.as_str(),
            Direction::Restore => record.placeholder.as_str(),
        };
        if pattern.is_empty() || !input.text.contains(pattern) {
            continue;
        }
        if match_record.is_some() {
            // 输入同时命中多条映射，无法唯一确定改写对象：不改写、不续期。
            return Ok(RedactionTransformOutput { output: input.text, matched_id: None });
        }
        match_record = Some(record);
    }
    let Some(record) = match_record else {
        return Ok(RedactionTransformOutput { output: input.text, matched_id: None });
    };
    let (pattern, replacement) = match input.direction {
        Direction::Mask => (record.original.as_str(), record.placeholder.as_str()),
        Direction::Restore => (record.placeholder.as_str(), record.original.as_str()),
    };
    let matches = input.text.matches(pattern).count();
    let additional = matches.saturating_mul(replacement.len().saturating_sub(pattern.len()));
    if input.text.len().saturating_add(additional) > MAX_TRANSFORM_BYTES {
        return Err("Redaction result is too large".into());
    }
    let output = input.text.replace(pattern, replacement);
    if aidog_db::redaction_use_batch(db, vec![record.id]).await?.is_empty() {
        return Err("Redaction mapping has expired or is unavailable".into());
    }
    Ok(RedactionTransformOutput { output, matched_id: Some(record.id) })
}
}

/// Keep cleanup independent of proxy log retention settings.
pub async fn run_redaction_cleanup(db: &aidog_db::Db) {
    let mut interval = tokio::time::interval(std::time::Duration::from_secs(3600));
    interval.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Skip);
    loop {
        interval.tick().await;
        if aidog_db::redaction_cleanup(db, aidog_db::now() / 1000)
            .await
            .is_err()
        {
            tracing::warn!("failed to clean up expired redaction records");
        }
    }
}
