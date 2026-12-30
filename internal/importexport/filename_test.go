package importexport

import (
	"strings"
	"testing"
)

func plainWith(t *testing.T, profiles, groups []namedText) []byte {
	t.Helper()
	var p payload
	p.Manifest.Scopes = []string{}
	p.CodexProfiles, p.ClaudeCodeGroupSettings = profiles, groups
	b, err := p.sealed()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParsePayloadRefusesPathNames(t *testing.T) {
	if _, err := parseImport(plainWith(t, []namedText{{Name: "work", Text: "x"}}, []namedText{{Name: "g1", Text: "{}"}})); err != nil {
		t.Fatalf("plain names refused: %v", err)
	}
	for _, bad := range []string{"../../evil", "a/b", "a\\b", "..", ".", ""} {
		if _, err := parseImport(plainWith(t, nil, []namedText{{Name: bad, Text: "{}"}})); err == nil || !strings.Contains(err.Error(), "claude code group") {
			t.Errorf("group %q: err = %v", bad, err)
		}
		if _, err := parseImport(plainWith(t, []namedText{{Name: bad, Text: "x"}}, nil)); err == nil || !strings.Contains(err.Error(), "codex profile") {
			t.Errorf("profile %q: err = %v", bad, err)
		}
	}
}
