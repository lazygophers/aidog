package htmd

import (
	"strings"
	"testing"
	"time"
)

// Many blocks must convert in linear time (the output used to be copied per child).
func TestManyBlocksIsLinear(t *testing.T) {
	src := strings.Repeat("<p>x</p>", 52000)
	start := time.Now()
	got, err := Convert(src)
	if err != nil || !strings.HasPrefix(got, "x\n\nx") {
		t.Fatalf("err=%v got=%.40q", err, got)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestTooDeepIsAnError(t *testing.T) {
	if _, err := Convert(strings.Repeat("<i>", 520) + "x"); err == nil {
		t.Fatal("want parse error")
	}
}
