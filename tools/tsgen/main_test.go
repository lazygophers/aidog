package main

import (
	"os"
	"testing"
)

func TestGeneratedTypesMatchFiles(t *testing.T) {
	got, err := generate("../../internal/db", "../../internal/mgmt")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ApiCallLog.ts", "ApiTestResult.ts"} {
		want, err := os.ReadFile("../../src/services/api/types/generated/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if got[name] != string(want) {
			t.Errorf("%s differs\n got %q\nwant %q", name, got[name], want)
		}
	}
}
