package proxy

import (
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/router"
)

func TestResolveTimeouts(t *testing.T) {
	grp := func(req, conn int64, m ...router.Mapping) router.Group {
		return router.Group{RequestTimeout: req, ConnectTimeout: conn, Mappings: m}
	}
	mp := func(src string, req, conn int64) router.Mapping {
		return router.Mapping{Source: src, Target: src, PlatformID: 1, RequestTimeout: req, ConnectTimeout: conn}
	}
	cases := []struct {
		name              string
		g                 router.Group
		sysReq, sysConn   int64
		stream            bool
		wantReq, wantConn int64
	}{
		{"all zero uses defaults", grp(0, 0), 0, 0, false, 300, 10},
		{"group overrides system", grp(60, 5), 0, 0, false, 60, 5},
		{"mapping overrides group", grp(60, 5, mp("m", 120, 15)), 0, 0, false, 120, 15},
		{"mapping zero falls back to group", grp(90, 8, mp("m", 0, 0)), 300, 10, false, 90, 8},
		{"system used when group zero", grp(0, 0), 120, 20, false, 120, 20},
		{"other model's mapping ignored", grp(60, 5, mp("x", 120, 15)), 0, 0, false, 60, 5},
		{"stream has no request timeout", grp(60, 5, mp("m", 120, 15)), 0, 0, true, 0, 15},
	}
	for _, c := range cases {
		got := resolveTimeouts(c.g, "m", c.sysReq, c.sysConn, c.stream)
		want := timeouts{request: time.Duration(c.wantReq) * time.Second, connect: time.Duration(c.wantConn) * time.Second}
		if got != want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, want)
		}
	}
}
