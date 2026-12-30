package main

import (
	"math"
	"runtime/debug"
	"testing"
)

func TestApplyDefaultMemLimit(t *testing.T) {
	defer debug.SetMemoryLimit(math.MaxInt64)
	debug.SetMemoryLimit(math.MaxInt64)
	if applyDefaultMemLimit(func(string) string { return "300MiB" }) {
		t.Fatal("GOMEMLIMIT set: default must not apply")
	}
	if got := debug.SetMemoryLimit(-1); got != math.MaxInt64 {
		t.Fatalf("limit changed to %d with GOMEMLIMIT set", got)
	}
	if !applyDefaultMemLimit(func(string) string { return "" }) {
		t.Fatal("GOMEMLIMIT unset: default must apply")
	}
	if got := debug.SetMemoryLimit(-1); got != defaultMemLimit {
		t.Fatalf("limit = %d, want %d", got, defaultMemLimit)
	}
}
