package main

import "testing"

func TestUIDirectoryOrder(t *testing.T) {
	t.Setenv("AIDOG_UI_DIR", "/from-env")
	if got := uiDirectory("/from-flag"); got != "/from-flag" {
		t.Errorf("flag: %q", got)
	}
	if got := uiDirectory(""); got != "/from-env" {
		t.Errorf("env: %q", got)
	}
}
