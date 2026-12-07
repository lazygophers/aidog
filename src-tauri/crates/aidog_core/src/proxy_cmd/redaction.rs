use serde::{Deserialize, Serialize};

const PAGE_SIZE: i64 = 25;
const MAX_TRANSFORM_BYTES: usize = 2 * 1024 * 1024;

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
    id: i64,
    text: String,
    direction: Direction,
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
pub async fn middleware_redaction_transform(input: RedactionTransformInput) -> Result<String, String> {
    if input.text.len() > MAX_TRANSFORM_BYTES {
        return Err("Redaction input is too large".into());
    }
    let db = aidog_ctx::db();
    let record = aidog_db::redaction_get(db, input.id, aidog_db::now() / 1000)
        .await?
        .ok_or("Redaction mapping has expired or is unavailable")?;
    let (pattern, replacement) = match input.direction {
        Direction::Mask => (&record.original, &record.placeholder),
        Direction::Restore => (&record.placeholder, &record.original),
    };
    let matches = input.text.matches(pattern.as_str()).count();
    if matches == 0 || pattern.is_empty() {
        return Ok(input.text);
    }
    let additional = matches.saturating_mul(replacement.len().saturating_sub(pattern.len()));
    if input.text.len().saturating_add(additional) > MAX_TRANSFORM_BYTES {
        return Err("Redaction result is too large".into());
    }
    let output = input.text.replace(pattern.as_str(), replacement);
    if aidog_db::redaction_use_batch(db, vec![record.id]).await?.is_empty() {
        return Err("Redaction mapping has expired or is unavailable".into());
    }
    Ok(output)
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
