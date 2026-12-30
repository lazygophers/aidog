// Package wire connects the notification and backup modules to the gateway. It is apart from
// notify because the gateway packages it imports depend on mgmt, which depends on notify.
package wire

import (
	"context"
	"net/http"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/backup"
	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/clientusage"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/notify"
	"github.com/lazygophers/aidog/internal/proxy"
	"github.com/lazygophers/aidog/internal/quota"
	"github.com/lazygophers/aidog/internal/router"
)

// Start installs the hooks and runs the backup scheduler until ctx ends.
func Start(ctx context.Context, d *db.DB, version string) {
	notify.HTTPClient = func() *http.Client { return proxy.NonPlatformClient(d) }
	proxy.Notify = func(event *string, typ string, content *string, vars map[string]string) error {
		return notify.FromHook(d, event, typ, content, vars)
	}
	router.BreakerEvent, billing.AfterPlan = notify.BreakerEvent, notify.Forecast
	quota.Install()
	backup.Version = version
	applog.Go(func() { backup.Run(ctx, d) })
	clientusage.Start(ctx, d)
}
