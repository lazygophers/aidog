package proxy

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The two copied tables must not drift from the Rust sources while they exist.
func TestClientTablesMatchRust(t *testing.T) {
	src, err := os.ReadFile("../../src-tauri/crates/aidog_db/src/client_types_const.rs")
	if err != nil {
		t.Skip("Rust tree removed")
	}
	_, rest, _ := bytes.Cut(src, []byte(`r##"`))
	want, _, _ := bytes.Cut(rest, []byte(`"##;`))
	if !bytes.Equal(want, clientTypesJSON) {
		t.Error("client_types.json differs from client_types_const.rs")
	}
	vocab, err := os.ReadFile("../../src-tauri/crates/aidog_core/src/client_vocab.rs")
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, m := range regexp.MustCompile(`(?m)^\s*(?:cat|var)\("(\w+)",.*?&\[M::`).FindAllStringSubmatch(string(vocab), -1) {
		codes = append(codes, m[1])
	}
	var have []string
	for _, c := range clients {
		have = append(have, c.code)
	}
	if strings.Join(codes, " ") != strings.Join(have, " ") {
		t.Errorf("client codes: rust %v, go %v", codes, have)
	}
}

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
