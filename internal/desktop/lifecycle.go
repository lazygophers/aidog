package desktop

// The parts of the Tauri shell (deep_link.rs, ui_window.rs, app_setup.rs) and of the desktop-only
// core (update_check.rs, ui_notice.rs) that need no window.

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/rest"
	"github.com/lazygophers/aidog/internal/router"
)

// DeepLink is the payload of the aidog-deep-link event.
type DeepLink struct {
	Entity string `json:"entity"`
	Action string `json:"action"`
	Data   string `json:"data"`
}

// ParseDeepLink reads aidog://<entity>/<action>?data=<base64>.
func ParseDeepLink(raw string) (DeepLink, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "aidog" || u.Host == "" {
		return DeepLink{}, false
	}
	action, _, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	if action == "" {
		action = "import"
	}
	return DeepLink{u.Host, action, u.Query().Get("data")}, true
}

// Inbox holds links until the page listens: the window is created on demand.
type Inbox struct {
	mu      sync.Mutex
	ready   bool
	pending []DeepLink
}

// Deliver opens the window and emits, or queues while the page is not ready.
func (i *Inbox) Deliver(l DeepLink, open func(), emit func(DeepLink)) {
	i.mu.Lock()
	ready := i.ready
	if !ready {
		i.pending = append(i.pending, l)
	}
	i.mu.Unlock()
	open()
	if ready {
		emit(l)
	}
}

// Ready is the page's aidog-ui-ready.
func (i *Inbox) Ready(emit func(DeepLink)) {
	i.mu.Lock()
	i.ready = true
	pending := i.pending
	i.pending = nil
	i.mu.Unlock()
	for _, l := range pending {
		emit(l)
	}
}

// Closed is the window going away: its listeners go with it.
func (i *Inbox) Closed() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.ready = false
}

// HasPending reports links waiting for a page.
func (i *Inbox) HasPending() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return len(i.pending) > 0
}

// CloseGuard destroys a window whose page does not answer a close request.
type CloseGuard struct {
	asked, acked atomic.Uint64
	listeners    atomic.Int64
}

// Listeners is the page's aidog-close-listeners: how many close-requested listeners it holds.
func (g *CloseGuard) Listeners(n int64) { g.listeners.Store(n) }

// Listening reports a page that handles close requests. Without one the window closes at once,
// as a Tauri window with no close-requested listener does.
func (g *CloseGuard) Listening() bool { return g.listeners.Load() > 0 }

// Request starts the clock of one close request.
func (g *CloseGuard) Request(timeout time.Duration, destroy func()) {
	n := g.asked.Add(1)
	time.AfterFunc(timeout, func() {
		defer applog.Keep()
		if g.acked.Load() < n {
			slog.Warn("close ack timed out, destroying main window")
			destroy()
		}
	})
}

// Ack is the page's aidog-close-ack.
func (g *CloseGuard) Ack() { g.acked.Store(g.asked.Load()) }

// HasCountdown reports a reset countdown in the menu bar, which changes every minute.
func HasCountdown(c platform.TrayConfig) bool {
	for _, i := range c.Items {
		if !i.Enabled || i.ItemType != "platform" || i.Metrics == nil {
			continue
		}
		for _, m := range *i.Metrics {
			if strings.HasPrefix(m, "reset_time:") || strings.HasPrefix(m, "reset_in:") {
				return true
			}
		}
	}
	return false
}

// TrayDelay is the wait until the menu bar title changes on its own: the next minute with a
// countdown, else midnight.
func TrayDelay(countdown bool, secondsIntoMinute int, toMidnight time.Duration) time.Duration {
	if countdown {
		return min(time.Duration(max(60-secondsIntoMinute, 1))*time.Second, toMidnight)
	}
	return toMidnight
}

const (
	updateEvent  = "aidog-update-available"
	lastCheckKey = "last_update_check"
	pendingKey   = "pending_update_version"
	throttle     = int64(24 * time.Hour / time.Millisecond)
)

// Notices are the daily update check and the notifications sent while no window is there.
type Notices struct {
	D        *db.DB
	UIExists func() bool
	Popup    func(title, body string) bool
	Emit     func(event string, payload any)
}

func (n *Notices) get(key string) any {
	raw, ok := router.RawSetting(n.D, "app", key)
	if !ok {
		return nil
	}
	var v any
	_ = json.Unmarshal([]byte(raw), &v)
	return v
}

func (n *Notices) put(key string, v any) {
	b, err := json.Marshal(v)
	if err == nil {
		err = db.SetSetting(n.D, "app", key, string(b))
	}
	if err != nil {
		slog.Warn("persist setting failed", "key", key, "error", err)
	}
	router.InvalidateSettings(n.D)
}

func (n *Notices) text(key string) string {
	raw, _ := router.RawSetting(n.D, "app", "locale")
	var v struct{ Locale string }
	_ = json.Unmarshal([]byte(raw), &v)
	l := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(v.Locale)), "_", "-")
	for name := range messages {
		if l != "" && (l == strings.ToLower(name) || l == name[:2] || l == "zh-cn" && name == "zh-Hans") {
			return messages[name][key]
		}
	}
	return messages["en-US"][key]
}

// DailyCheck asks check for a newer version at most once a day while auto update is on.
func (n *Notices) DailyCheck(now int64, check func() (string, error)) {
	if !rest.AutoUpdate(n.D) {
		return
	}
	// A stamp in the future (clock moved back) does not hold the check.
	if last, ok := n.get(lastCheckKey).(float64); ok && int64(last) <= now && now-int64(last) < throttle {
		return
	}
	n.put(lastCheckKey, now)
	version, err := check()
	switch {
	case err != nil:
		slog.Debug("daily update check failed (silent)", "error", err)
	case version != "":
		// Kept until the page confirms: a hung or closing window loses the event.
		n.put(pendingKey, version)
		if n.UIExists() {
			n.Emit(updateEvent, map[string]string{"version": version})
		} else {
			n.Popup("AiDog", n.text("UpdateAvailable"))
		}
	}
}

// FlushPending repeats an unconfirmed update to a page that just became ready.
func (n *Notices) FlushPending() {
	if v, ok := n.get(pendingKey).(string); ok {
		n.Emit(updateEvent, map[string]string{"version": v})
	}
}

// Ack is the page's aidog-update-ack.
func (n *Notices) Ack() { n.put(pendingKey, nil) }

// NextCheckDelay is the time until the next check; false while auto update is off.
func (n *Notices) NextCheckDelay(now int64) (time.Duration, bool) {
	if !rest.AutoUpdate(n.D) {
		return 0, false
	}
	last, ok := n.get(lastCheckKey).(float64)
	if !ok {
		return time.Duration(throttle) * time.Millisecond, true
	}
	if int64(last) > now {
		return 0, true
	}
	return time.Duration(max(int64(last)+throttle-now, 0)) * time.Millisecond, true
}

// FirstTrayClose tells once that closing the window left the app running.
func (n *Notices) FirstTrayClose() {
	if n.get("tray_close_notified") == true {
		return
	}
	n.put("tray_close_notified", true)
	n.Popup("AiDog", n.text("TrayStillRunning"))
}

// ProxyStartFailed is the notification of a proxy that could not listen.
func (n *Notices) ProxyStartFailed(port uint16, err error) {
	key := "ProxyStartOther"
	if errors.Is(err, syscall.EADDRINUSE) {
		key = "ProxyStartPortInUse"
	}
	n.Popup("AiDog", strings.ReplaceAll(n.text(key), "{{port}}", strconv.Itoa(int(port))))
}
