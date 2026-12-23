package search

import "time"

// engineCtx: test base overrides, the user's SearXNG instances and the per-engine timeout.
type engineCtx struct {
	bases   map[string]string
	searxng []string
	timeout time.Duration
}

// Engine is one keyless search engine.
type Engine struct {
	ID        string
	DefaultOn bool
	Run       func(c *engineCtx, query string, limit int) ([]Hit, error)
}

// Engines is the keyless engine registry; its order is the merge order.
var Engines = []Engine{
	{ID: "ddg", DefaultOn: true},
	{ID: "ddg_lite"},
	{ID: "bing", DefaultOn: true},
	{ID: "google", DefaultOn: true},
	{ID: "yandex"},
	{ID: "sogou"},
	{ID: "baidu"},
	{ID: "so360"},
	{ID: "arxiv", DefaultOn: true},
	{ID: "crossref"},
	{ID: "pubmed"},
	{ID: "searxng", DefaultOn: true},
	{ID: "wikipedia", DefaultOn: true},
	{ID: "github", DefaultOn: true},
}

func engineByID(id string) *Engine {
	for i := range Engines {
		if Engines[i].ID == id {
			return &Engines[i]
		}
	}
	return nil
}
