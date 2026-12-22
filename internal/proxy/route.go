package proxy

import (
	"strings"

	"github.com/lazygophers/aidog/internal/router"
)

type group struct {
	router.Group
	Name string
}

// joinUpstream appends apiPath to base, keeping a version segment they share only once.
func joinUpstream(base, apiPath string) string {
	base = strings.TrimRight(base, "/")
	first, _, _ := strings.Cut(strings.TrimLeft(apiPath, "/"), "/")
	if first != "" && base[strings.LastIndex(base, "/")+1:] == first {
		if rest, ok := strings.CutPrefix(apiPath, "/"+first); ok {
			return base + rest
		}
	}
	return base + apiPath
}
