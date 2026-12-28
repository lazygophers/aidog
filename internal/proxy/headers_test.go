package proxy

import (
	"testing"
)

func TestDetectClient(t *testing.T) {
	for ua, want := range map[string]string{
		"claude-cli/2.0 (external, claude-vscode)": "claude_code_vscode",
		"claude-cli/2.0 (external, cli)":           "claude_code",
		"curl/8.0":                                 "curl", "OpenViking/1.2": "ua:OpenViking", "a!b@c": "ua:abc", "(compatible)": "other", "": "other",
	} {
		if got := detectClient(ua); got != want {
			t.Errorf("%q: got %q, want %q", ua, got, want)
		}
	}
}
