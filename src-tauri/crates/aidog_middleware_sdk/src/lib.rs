//! Pure text matching and masking for middleware guests.

mod validators;

pub use regex::Regex;
pub use validators::validate;

/// Compile a matcher with bounded regex and DFA storage.
pub fn matcher(pattern: &str) -> Result<Regex, regex::Error> {
    regex::RegexBuilder::new(pattern)
        .size_limit(1 << 20)
        .dfa_size_limit(1 << 20)
        .build()
}

/// Replace matching text with a literal mask. Captures are never copied into the output.
pub fn mask<'a>(matcher: &Regex, text: &'a str, replacement: &str) -> std::borrow::Cow<'a, str> {
    matcher.replace_all(text, regex::NoExpand(replacement))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn replacement_never_expands_captures() {
        let re = matcher(r"(value\d+)").unwrap();
        assert!(re.is_match("value42"));
        assert_eq!(mask(&re, "prefix value42", "$1"), "prefix $1");
        assert_eq!(mask(&re, "prefix", "****"), "prefix");
    }
}
