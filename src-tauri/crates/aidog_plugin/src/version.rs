//! 插件包版本：4 级点分（`major.minor.patch.fix`）。
//!
//! 第 4 级随每次 bug 修复递增；第 3 级只在确认没问题的大版本发布时递增（用户拍板
//! 2026-12-07）。解析兼容存量 3 级字符串（缺第 4 级按 0）；`Display` 按解析输入的
//! 段数回显（3 级输入输出 3 段，4 级输入输出 4 段），既有目录名与已装行不变。
//! 不支持 prerelease / build metadata——插件版本语义就是简单的 4 段递增计数。

use std::fmt;

#[derive(Debug, Clone, Copy)]
pub struct PluginVersion {
    pub major: u64,
    pub minor: u64,
    pub patch: u64,
    pub fix: u64,
    /// 解析输入是否带第 4 级；`Display` 按它决定输出 3 段还是 4 段。不参与相等与排序。
    wide: bool,
}

impl PluginVersion {
    pub const fn new(major: u64, minor: u64, patch: u64, fix: u64) -> Self {
        Self { major, minor, patch, fix, wide: true }
    }

    const fn parts(major: u64, minor: u64, patch: u64, fix: u64, wide: bool) -> Self {
        Self { major, minor, patch, fix, wide }
    }

    /// 解析 `M.m.p` 或 `M.m.p.f`；其余形态（prerelease、build metadata、段数不符、
    /// 非数字段）一律拒绝。
    pub fn parse(text: &str) -> Result<Self, String> {
        let parts: Vec<&str> = text.split('.').collect();
        if parts.len() != 3 && parts.len() != 4 {
            return Err(format!(
                "\"{text}\" is not a valid plugin version (expected major.minor.patch[.fix])"
            ));
        }
        let mut nums = [0u64; 4];
        for (i, part) in parts.iter().enumerate() {
            nums[i] = part.parse::<u64>().map_err(|_| {
                format!("\"{text}\" is not a valid plugin version (expected major.minor.patch[.fix])")
            })?;
        }
        Ok(Self::parts(nums[0], nums[1], nums[2], nums[3], parts.len() == 4))
    }

    /// 与字符串形态的版本比较：解析失败（含空串）按不相等处理。
    pub fn equals_text(&self, text: &str) -> bool {
        Self::parse(text).map(|v| v == *self).unwrap_or(false)
    }
}

/// 相等与排序只看四段数值，`wide` 只是展示形态。
impl PartialEq for PluginVersion {
    fn eq(&self, other: &Self) -> bool {
        let (a, b) = (self.fields(), other.fields());
        a == b
    }
}
impl Eq for PluginVersion {}

impl PartialOrd for PluginVersion {
    fn partial_cmp(&self, other: &Self) -> Option<std::cmp::Ordering> {
        Some(self.cmp(other))
    }
}
impl Ord for PluginVersion {
    fn cmp(&self, other: &Self) -> std::cmp::Ordering {
        self.fields().cmp(&other.fields())
    }
}

impl PluginVersion {
    fn fields(&self) -> [u64; 4] {
        [self.major, self.minor, self.patch, self.fix]
    }
}

impl fmt::Display for PluginVersion {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        if self.wide {
            write!(f, "{}.{}.{}.{}", self.major, self.minor, self.patch, self.fix)
        } else {
            write!(f, "{}.{}.{}", self.major, self.minor, self.patch)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::PluginVersion;

    #[test]
    fn parse_accepts_three_and_four_components() {
        let v3 = PluginVersion::parse("1.2.3").unwrap();
        assert_eq!(v3, PluginVersion::new(1, 2, 3, 0));
        let v4 = PluginVersion::parse("0.0.0.1").unwrap();
        assert_eq!(v4, PluginVersion::new(0, 0, 0, 1));
        assert!(PluginVersion::parse("1.2").is_err());
        assert!(PluginVersion::parse("1.2.3.4.5").is_err());
        assert!(PluginVersion::parse("1.2.3-rc.1").is_err());
        assert!(PluginVersion::parse("1.2.3+build").is_err());
        assert!(PluginVersion::parse("a.b.c").is_err());
        assert!(PluginVersion::parse("").is_err());
    }

    #[test]
    fn display_echoes_input_width() {
        assert_eq!(PluginVersion::parse("1.2.3").unwrap().to_string(), "1.2.3");
        assert_eq!(PluginVersion::parse("0.0.0.1").unwrap().to_string(), "0.0.0.1");
        // 构造函数视为 4 级
        assert_eq!(PluginVersion::new(1, 2, 3, 0).to_string(), "1.2.3.0");
    }

    #[test]
    fn ordering_covers_fix_level() {
        assert!(PluginVersion::parse("0.0.0.2").unwrap() > PluginVersion::parse("0.0.0.1").unwrap());
        assert!(PluginVersion::parse("0.0.1.0").unwrap() > PluginVersion::parse("0.0.0.99").unwrap());
        assert!(PluginVersion::parse("0.1.0.0").unwrap() > PluginVersion::parse("0.0.99.99").unwrap());
        // 3 级与补零 4 级相等
        assert_eq!(PluginVersion::parse("1.0.0").unwrap(), PluginVersion::parse("1.0.0.0").unwrap());
        // wide 不参与相等：3 级形态与 new 构造相等
        assert_eq!(PluginVersion::parse("1.0.0").unwrap(), PluginVersion::new(1, 0, 0, 0));
    }

    #[test]
    fn equals_text_tolerates_legacy_three_level() {
        let v = PluginVersion::new(1, 0, 0, 0);
        assert!(v.equals_text("1.0.0"));
        assert!(v.equals_text("1.0.0.0"));
        assert!(!v.equals_text("1.0.1"));
        assert!(!v.equals_text("garbage"));
    }
}
