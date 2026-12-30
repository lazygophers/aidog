package aidogsdk

import "regexp"

// Matcher compiles a pattern (RE2 syntax).
func Matcher(pattern string) (*regexp.Regexp, error) { return regexp.Compile(pattern) }

// Mask replaces every match with replacement as it is: `$1` is not expanded.
func Mask(matcher *regexp.Regexp, text, replacement string) string {
	return matcher.ReplaceAllLiteralString(text, replacement)
}
