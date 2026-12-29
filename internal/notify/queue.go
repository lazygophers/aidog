package notify

import (
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/db"
	platformrow "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
)

// One FIFO for every source: one notification runs, 256 wait, more are refused.
var jobs = sync.OnceValue(func() chan func() {
	ch := make(chan func(), 256)
	go func() {
		for job := range ch {
			func() {
				defer func() {
					if p := recover(); p != nil {
						applog.Report(p)
						slog.Error("notify: delivery panicked", "panic", p)
					}
				}()
				job()
			}()
		}
	}()
	return ch
})

var errFull = errors.New("notification queue unavailable or full")

func submit(job func()) error {
	select {
	case jobs() <- job:
		return nil
	default:
		return errFull
	}
}

// Enqueue accepts a notification; delivery happens on the queue.
func Enqueue(d *db.DB, shell bool, event *string, typ string, content *string, vars map[string]string) error {
	return submit(func() { Dispatch(d, shell, event, typ, content, vars) })
}

// FromHook queues what /api/notify received: an unknown type is an event of its own.
func FromHook(d *db.DB, event *string, typ string, content *string, vars map[string]string) error {
	if event != nil && *event == "" {
		event = nil
	}
	if event == nil && typ != "" && typeOrDefault(typ) != typ {
		name := typ
		event, typ = &name, ""
	}
	return Enqueue(d, true, event, typ, content, vars)
}

// semantic queues a proxy side event; a refusal is logged.
func semantic(d *db.DB, event string, vars map[string]string) {
	warn("notify: semantic emit enqueue rejected", Enqueue(d, true, &event, "", nil, vars))
}

// BreakerEvent reports breaker_on or breaker_off of a platform. It does not block the caller.
func BreakerEvent(d *db.DB, platform int64, event string) {
	go func() {
		defer applog.Keep()
		var typ string
		if p, err := d.Platform.Reader.Platform.Query().Where(platformrow.ID(platform)).Select(platformrow.FieldPlatformType).First(db.Bg); err == nil {
			typ = p.PlatformType
		}
		semantic(d, event, map[string]string{"platform": typ, "platform_id": strconv.FormatInt(platform, 10)})
	}()
}

// forecastSent keeps one forecast per platform, tier and window.
var forecastSent sync.Map

// Forecast warns when a coding plan tier will run out within 30 minutes at the current speed.
func Forecast(d *db.DB, platform int64, platformType string) {
	var raw string
	if p, err := d.Platform.Reader.Platform.Query().Where(platformrow.ID(platform)).Select(platformrow.FieldEstCodingPlan).First(db.Bg); err == nil {
		raw = p.EstCodingPlan
	}
	var plan struct {
		Tiers []struct {
			Name        string  `json:"name"`
			Utilization float64 `json:"est_utilization"`
			WindowStart int64   `json:"window_start"`
		} `json:"tiers"`
	}
	if json.Unmarshal([]byte(raw), &plan) != nil {
		return
	}
	now := time.Now().UnixMilli()
	for _, t := range plan.Tiers {
		elapsed := now - t.WindowStart
		if !(t.Utilization >= 0 && t.Utilization < 100) || t.WindowStart <= 0 || elapsed < 5*60_000 {
			continue
		}
		mins := (100 - t.Utilization) / (t.Utilization / float64(elapsed)) / 60_000
		if !(mins <= 30) {
			continue
		}
		key := strconv.FormatInt(platform, 10) + "\x00" + t.Name
		if old, ok := forecastSent.Swap(key, t.WindowStart); ok && old == t.WindowStart {
			continue
		}
		semantic(d, "quota_exhaust_forecast", map[string]string{"platform": platformType, "platform_id": strconv.FormatInt(platform, 10),
			"tier": t.Name, "minutes": strconv.FormatInt(int64(math.Round(mins)), 10)})
	}
}
