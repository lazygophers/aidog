package router

import (
	"encoding/json"
	"testing"
	"time"
)

func TestBreakerBackoffDoublesAndStaleStreakResets(t *testing.T) {
	s := &State{health: map[int64]*health{}}
	aware := thresholds{failures: 5, halfOpen: 2, healthAware: true}
	const now = int64(10_000_000)
	for i := 0; i < 3; i++ {
		h := s.entry(1)
		s.breakerFailure(h, aware, now)
	}
	if s.admit(1, aware, now+3999) || !s.admit(1, aware, now+4000) {
		t.Error("third failure must block for four seconds")
	}
	s.entry(1).breakerHint = 0
	if !s.admit(1, aware, now+breakerResetMs+1) || s.entry(1).breakerFails != 0 {
		t.Error("an hour without failures clears the streak")
	}
}

func TestThresholdModeHalfOpensAfterAMinute(t *testing.T) {
	s := &State{health: map[int64]*health{}}
	th := thresholds{failures: 2, halfOpen: 1}
	const now = int64(10_000_000)
	s.breakerFailure(s.entry(1), th, now)
	if !s.admit(1, th, now) {
		t.Error("below the threshold")
	}
	s.breakerFailure(s.entry(1), th, now)
	if s.admit(1, th, now+breakerOpenFixedMs-1) || !s.admit(1, th, now+breakerOpenFixedMs) || s.admit(1, th, now+breakerOpenFixedMs) {
		t.Error("open for a minute, then one probe")
	}
}

func TestVerdictEffects(t *testing.T) {
	names := func(v verdict) string {
		var out []string
		for _, e := range v.effects {
			out = append(out, e.name)
		}
		b, _ := json.Marshal(out)
		return string(b)
	}
	for _, c := range []struct {
		status        int
		body          string
		aware         bool
		class, effect string
		next          next
	}{
		{429, `{"error":{"message":"20 requests per minute"}}`, true, "service", `["cooldown_minute"]`, switchPlatform},
		{429, `{"error":{"message":"slow down"}}`, true, "service", `["penalty_server","cooldown_rate_limit"]`, switchPlatform},
		{402, `{}`, true, "service", `["penalty_client","cooldown_balance"]`, switchPlatform},
		{403, `{}`, false, "service", `["penalty_client","cooldown_auth"]`, switchPlatform},
		{400, `{"error":{"message":"bad"}}`, true, "unknown", `["penalty_client"]`, respond},
		{503, `{"error":{"message":"no available channel"}}`, true, "model", `null`, switchPlatform},
		{400, `{"error":{"type":"censorship_blocked"}}`, true, "service", `["disabled_censorship"]`, switchPlatform},
	} {
		v := judge(Failure{Status: c.status, Body: c.body, Wire: "openai"}, judgeCtx{healthAware: c.aware, now: 1})
		if v.class != c.class || names(v) != c.effect || v.next != c.next {
			t.Errorf("%d %s: %s %s %d", c.status, c.body, v.class, names(v), v.next)
		}
	}
}

func TestPeakWindowsAndCalendar(t *testing.T) {
	at := func(s string) int64 {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v.UnixMilli()
	}
	w := []Window{{StartHour: 14, EndHour: 18, Multiplier: 3, DayType: "workday", Calendar: "CN", Timezone: "Asia/Shanghai", Models: []string{"glm*"}}}
	// 2026-10-01 is a Thursday and a Chinese holiday; 2026-09-24 is a plain Thursday.
	for _, c := range []struct {
		when, model string
		want        float64
	}{{"2026-09-24T15:00:00+08:00", "glm-5", 3}, {"2026-09-24T18:00:00+08:00", "glm-5", 1},
		{"2026-09-24T15:00:00+08:00", "other", 1}, {"2026-10-01T15:00:00+08:00", "glm-5", 1}} {
		if got := multiplier(w, at(c.when), c.model); got != c.want {
			t.Errorf("%s %s = %v", c.when, c.model, got)
		}
	}
	night := []Window{{StartHour: 22, EndHour: 2}}
	if !inWindow(night, at("2026-01-01T23:00:00Z"), "") || !inWindow(night, at("2026-01-01T01:59:00Z"), "") || inWindow(night, at("2026-01-01T12:00:00Z"), "") {
		t.Error("a window may cross midnight")
	}
}
