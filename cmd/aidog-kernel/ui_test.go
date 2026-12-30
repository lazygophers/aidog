package main

import "testing"

func TestUIDirectoryOrder(t *testing.T) {
	t.Setenv("AIDOG_UI_DIR", "/from-env")
	flag := "/from-flag"
	if got := uiDirectory(&flag); got != "/from-flag" {
		t.Errorf("flag: %q", got)
	}
	if got := uiDirectory(nil); got != "/from-env" {
		t.Errorf("env: %q", got)
	}
}
