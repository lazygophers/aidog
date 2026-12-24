// Per database caches of the request path, as Rust holds them in memory (aidog_db/src/cache.rs,
// proxy/settings_cache.rs, registry PRESET_CACHE and SUPPORTED_RT). What Rust reads on every
// request (health, success counts, quota usage, decision models, budgets) is not cached.
//
// Every write path must drop what it changed, as the Rust one does. A new one (management
// command, plugin install, seeding, import) has to call:
//   - setting written or deleted: InvalidateSettings
//   - "group" or group membership created or deleted: InvalidateGroups
//   - platform or group_platform row written: InvalidatePlatforms (not for last_error alone)
//   - model_entry written: InvalidateModelEntries
//   - plugin_package or plugin_entry written: InvalidateDisabledCodes, InvalidateModelEntries,
//     InvalidatePresets and middleware.InvalidateRules
//   - preset table refreshed (startup seeding, price sync, plugin): InvalidatePresets
//   - middleware rule created, updated, deleted or reset: middleware.InvalidateRules

package router

import (
	"sync"

	"github.com/lazygophers/aidog/internal/db"
)

// CacheKind is what one invalidation drops.
type CacheKind int

const (
	CacheSettings CacheKind = iota
	CacheGroups
	CachePlatforms
	CachePassthrough
	CacheDisabledCodes
	CacheModelEntries
	CachePresets
	CacheRules
	cacheKinds
)

// cacheMax bounds each kind: some keys carry a model name the client chose.
const cacheMax = 4096

type cache struct {
	mu     sync.Mutex
	gen    [cacheKinds]uint64
	values [cacheKinds]map[any]any
}

var caches sync.Map // *db.DB -> *cache

func cacheOf(d *db.DB) *cache {
	if c, ok := caches.Load(d); ok {
		return c.(*cache)
	}
	c, _ := caches.LoadOrStore(d, &cache{})
	return c.(*cache)
}

// Cached returns the value of key, loading it on a miss. A load reporting false is not kept.
// The value is shared between requests: callers must not write through it.
func Cached[V any](d *db.DB, k CacheKind, key any, load func() (V, bool)) V {
	c := cacheOf(d)
	c.mu.Lock()
	v, hit := c.values[k][key]
	gen := c.gen[k]
	c.mu.Unlock()
	if hit {
		return v.(V)
	}
	loaded, ok := load()
	c.mu.Lock()
	defer c.mu.Unlock()
	// An invalidation during the load means the value may be the old one.
	if ok && c.gen[k] == gen {
		if c.values[k] == nil || len(c.values[k]) >= cacheMax {
			c.values[k] = map[any]any{}
		}
		c.values[k][key] = loaded
	}
	return loaded
}

func invalidate(d *db.DB, kinds ...CacheKind) {
	c := cacheOf(d)
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range kinds {
		c.gen[k]++
		c.values[k] = nil
	}
}

func InvalidateSettings(d *db.DB) { invalidate(d, CacheSettings) }

// InvalidateGroups also drops what depends on group membership.
func InvalidateGroups(d *db.DB)        { invalidate(d, CacheGroups, CachePlatforms, CachePassthrough) }
func InvalidatePlatforms(d *db.DB)     { invalidate(d, CachePlatforms, CachePassthrough) }
func InvalidateModelEntries(d *db.DB)  { invalidate(d, CacheModelEntries) }
func InvalidateDisabledCodes(d *db.DB) { invalidate(d, CacheDisabledCodes) }
func InvalidatePresets(d *db.DB)       { invalidate(d, CachePresets) }

// InvalidateMiddlewareRules is behind middleware.InvalidateRules.
func InvalidateMiddlewareRules(d *db.DB) { invalidate(d, CacheRules) }
