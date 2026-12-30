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
	{ID: "ddg", DefaultOn: true, Run: runDDG},
	{ID: "ddg_lite", Run: runDDGLite},
	{ID: "bing", DefaultOn: true, Run: runBing},
	{ID: "google", DefaultOn: true, Run: runGoogle},
	{ID: "yandex", Run: runYandex},
	{ID: "sogou", Run: runSogou},
	{ID: "baidu", Run: runBaidu},
	{ID: "so360", Run: runSo360},
	{ID: "arxiv", DefaultOn: true, Run: runArxiv},
	{ID: "crossref", Run: runCrossref},
	{ID: "pubmed", Run: runPubmed},
	{ID: "searxng", DefaultOn: true, Run: runSearxng},
	{ID: "wikipedia", DefaultOn: true, Run: runWikipedia},
	{ID: "github", DefaultOn: true, Run: runGithub},
}

func engineByID(id string) *Engine {
	for i := range Engines {
		if Engines[i].ID == id {
			return &Engines[i]
		}
	}
	return nil
}
