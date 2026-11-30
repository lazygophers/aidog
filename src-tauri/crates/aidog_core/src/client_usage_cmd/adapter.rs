//! 客户端会话读取的格式差异；调用方须先检查同意开关。
use std::path::{Path, PathBuf};

use super::{reader, reader_codex, reader_gemini, reader_opencode};

#[derive(Clone, Copy, PartialEq, Eq)]
pub(super) enum ProgressMode {
    Incremental,
    Replace,
}

pub(super) enum Scan {
    Incremental(reader::ScanOut),
    Replace(reader_opencode::ScanOutOc),
}

pub(super) enum ScanError {
    Reader(reader::ScanErr),
    Other(String),
}

pub(super) trait Adapter: Sync {
    fn root(&self) -> Option<PathBuf>;
    fn billing_platform(&self) -> &'static str;
    fn mode(&self) -> ProgressMode {
        ProgressMode::Incremental
    }
    fn enumerate(&self, root: &Path) -> Vec<PathBuf> {
        super::enumerate_files(root)
    }
    fn enumerate_transcripts(&self, root: &Path) -> Vec<PathBuf> {
        super::enumerate_transcript_files(root)
    }
    fn accepts_event(&self, path: &Path) -> bool {
        path.extension().and_then(|e| e.to_str()) == Some("jsonl")
    }
    fn scan(&self, path: &Path, offset: u64, last_id: &str, root: &Path)
        -> Result<Scan, ScanError>;
    fn transcript(
        &self,
        path: &Path,
        code: &str,
        session: &str,
    ) -> Result<Vec<super::ClientUsageTranscriptEntry>, String> {
        if path.extension().and_then(|e| e.to_str()) == Some("jsonl") {
            super::read_jsonl_transcript(path, code, session)
        } else {
            Ok(Vec::new())
        }
    }
}

struct Claude;
struct Codex;
struct Gemini;
struct OpenCode;

impl Adapter for Claude {
    fn root(&self) -> Option<PathBuf> {
        dirs::home_dir().map(|h| h.join(".claude/projects"))
    }
    fn billing_platform(&self) -> &'static str {
        "anthropic"
    }
    fn scan(&self, path: &Path, offset: u64, last_id: &str, _: &Path) -> Result<Scan, ScanError> {
        reader::scan_file(path, offset, last_id)
            .map(Scan::Incremental)
            .map_err(ScanError::Reader)
    }
}
impl Adapter for Codex {
    fn root(&self) -> Option<PathBuf> {
        let home = std::env::var("CODEX_HOME")
            .ok()
            .map(PathBuf::from)
            .or_else(dirs::home_dir)?;
        Some(home.join("sessions"))
    }
    fn billing_platform(&self) -> &'static str {
        "openai"
    }
    fn scan(
        &self,
        path: &Path,
        offset: u64,
        last_id: &str,
        root: &Path,
    ) -> Result<Scan, ScanError> {
        reader_codex::scan_file(path, offset, last_id, Some(root))
            .map(Scan::Incremental)
            .map_err(ScanError::Reader)
    }
}
impl Adapter for Gemini {
    fn root(&self) -> Option<PathBuf> {
        dirs::home_dir().map(|h| h.join(".gemini/tmp"))
    }
    fn billing_platform(&self) -> &'static str {
        "gemini"
    }
    fn scan(&self, path: &Path, offset: u64, last_id: &str, _: &Path) -> Result<Scan, ScanError> {
        reader_gemini::scan_file(path, offset, last_id)
            .map(Scan::Incremental)
            .map_err(ScanError::Reader)
    }
}
impl Adapter for OpenCode {
    fn root(&self) -> Option<PathBuf> {
        reader_opencode::preferred_root()
    }
    fn billing_platform(&self) -> &'static str {
        ""
    }
    fn mode(&self) -> ProgressMode {
        ProgressMode::Replace
    }
    fn enumerate(&self, root: &Path) -> Vec<PathBuf> {
        reader_opencode::enumerate(root)
    }
    fn accepts_event(&self, path: &Path) -> bool {
        matches!(
            path.extension().and_then(|e| e.to_str()),
            Some("jsonl" | "json" | "db" | "db-wal")
        )
    }
    fn scan(&self, path: &Path, _: u64, _: &str, root: &Path) -> Result<Scan, ScanError> {
        reader_opencode::scan(path, root)
            .map(Scan::Replace)
            .map_err(ScanError::Other)
    }
    fn transcript(
        &self,
        path: &Path,
        code: &str,
        session: &str,
    ) -> Result<Vec<super::ClientUsageTranscriptEntry>, String> {
        match path.extension().and_then(|e| e.to_str()) {
            Some("db") => super::read_opencode_transcript(path, session),
            Some("json" | "jsonl") => super::read_jsonl_transcript(path, code, session),
            _ => Ok(Vec::new()),
        }
    }
}

pub(super) static REGISTRY: &[(&str, &dyn Adapter)] = &[
    ("claude_code", &Claude),
    ("codex", &Codex),
    ("gemini_cli", &Gemini),
    ("opencode", &OpenCode),
];

pub(super) fn codes() -> impl Iterator<Item = &'static str> {
    REGISTRY.iter().map(|(code, _)| *code)
}

pub(super) fn get(code: &str) -> Option<&'static dyn Adapter> {
    REGISTRY.iter().find(|(name, _)| *name == code).map(|(_, adapter)| *adapter)
}
