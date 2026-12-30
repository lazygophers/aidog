package proxy

import (
	"net/http"
	"testing"

	"github.com/lazygophers/aidog/internal/router"
)

func TestGroupAndKeyChannelsAreCachedUntilInvalidated(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, func(http.ResponseWriter, *http.Request) {})
	name := func() string {
		g, ok := srv.loadGroup("g")
		if !ok {
			t.Fatal("group g not found")
		}
		return g.Name
	}
	check := func(step, group string, channels int) {
		t.Helper()
		if n, c := name(), len(srv.keyChannels()); n != group || c != channels {
			t.Errorf("%s: group=%s channels=%d, want %s %d", step, n, c, group, channels)
		}
	}
	check("first", "g", 0)
	dbExec(t, d, false, `UPDATE "group" SET name = 'renamed' WHERE id = 1`)
	dbExec(t, d, false, `INSERT INTO platform (id, name, platform_type, extra) VALUES (2, 'pt', 'passthrough', '{"auth_header":"x-k"}')`)
	check("not invalidated", "g", 0)
	router.InvalidateGroups(d)
	check("invalidated", "renamed", 1)
}
