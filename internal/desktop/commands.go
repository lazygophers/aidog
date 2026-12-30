package desktop

// The commands only the desktop window has: they are not in the management API.

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"runtime"
	"time"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/proxy"
)

// drainTimeout is longer than the kernel's 30 seconds on purpose: chat requests run long.
var drainTimeout = 120 * time.Second

// adminVerify is the macOS administrator prompt in front of the database key; tests replace it,
// they must never open a system window.
var adminVerify = func() error {
	if runtime.GOOS != "darwin" {
		return errors.New("admin verification unsupported on this platform")
	}
	err := exec.Command("osascript", "-e", `do shell script "true" with administrator privileges`).Run()
	var failed *exec.ExitError
	if errors.As(err, &failed) {
		return errors.New("admin verification failed or cancelled")
	}
	return err
}

func (s *Service) own(cmd string) (Reply, bool) {
	var v any
	switch cmd {
	case "db_master_key_reveal":
		if err := adminVerify(); err != nil {
			b, _ := json.Marshal(err.Error())
			return Reply{false, string(b)}, true
		}
		v = s.db.MasterKeyHex()
	case "update_begin_drain":
		v = proxy.BeginDrain()
	case "update_abort_drain":
		v = proxy.AbortDrain()
	case "update_relaunch_when_drained":
		ui := s.UI
		go func() {
			defer applog.Keep()
			ctx, cancel := context.WithTimeout(context.Background(), drainTimeout)
			defer cancel()
			_ = proxy.WaitEmpty(ctx)
			if ui != nil {
				ui.Relaunch()
			}
		}()
	default:
		return Reply{}, false
	}
	b, _ := json.Marshal(v)
	return Reply{true, string(b)}, true
}
