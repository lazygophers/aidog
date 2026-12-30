package main

import "testing"

func TestGeneratedTypesMatchFiles(t *testing.T) {
	total, differ, err := run("../..", "../../src/services/api/types/generated", false)
	if err != nil {
		t.Fatal(err)
	}
	// Lower this only when a type is dropped on purpose.
	if total < 138 {
		t.Errorf("only %d types are generated", total)
	}
	if len(differ) > 0 {
		t.Errorf("out of date (go run ./tools/tsgen -check): %v", differ)
	}
}
