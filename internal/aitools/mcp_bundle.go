package aitools

// Which MCP entries a plugin bundle wrote (aidog_mcp bundle.rs, setting global/mcp_bundle_own_write).

import "github.com/lazygophers/aidog/internal/db"

type bundleWrite struct {
	Bundle string  `json:"bundle"`
	After  *string `json:"after"`
}

const ledgerKey = "mcp_bundle_own_write"

func ledger(d *db.DB) map[string]bundleWrite {
	m := map[string]bundleWrite{}
	if !getSetting(d, "global", ledgerKey, &m) || m == nil {
		return map[string]bundleWrite{}
	}
	return m
}

func owned(d *db.DB, a agent, name string) bool {
	_, ok := ledger(d)[a.slug+":"+name]
	return ok
}

// unchanged reports whether an owned entry is still what the bundle wrote.
func unchanged(d *db.DB, a agent, name string) (bool, error) {
	current, err := a.fingerprint(name)
	if err != nil {
		return false, err
	}
	rec, ok := ledger(d)[a.slug+":"+name]
	if !ok {
		return false, nil
	}
	if current == nil || rec.After == nil {
		return current == rec.After, nil
	}
	return *current == *rec.After, nil
}

func recordAfter(d *db.DB, a agent, name string) error {
	current, err := a.fingerprint(name)
	if err != nil {
		return err
	}
	l := ledger(d)
	rec, ok := l[a.slug+":"+name]
	if !ok {
		return nil
	}
	rec.After = current
	l[a.slug+":"+name] = rec
	return setSetting(d, "global", ledgerKey, l)
}

func clearOwned(d *db.DB, a agent, name string) error {
	l := ledger(d)
	delete(l, a.slug+":"+name)
	return setSetting(d, "global", ledgerKey, l)
}

// MarkBundleEntry records that a bundle wrote the entry (mark_bundle_entry).
func MarkBundleEntry(d *db.DB, name, agentSlug, bundle string) error {
	a, ok := agentBySlug(agentSlug)
	if !ok {
		return errText("unknown agent slug: " + agentSlug)
	}
	current, err := a.fingerprint(name)
	if err != nil {
		return err
	}
	l := ledger(d)
	l[a.slug+":"+name] = bundleWrite{bundle, current}
	return setSetting(d, "global", ledgerKey, l)
}
