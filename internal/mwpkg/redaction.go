package mwpkg

// The redaction records page and the manual mask / restore box.

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	rf "github.com/lazygophers/aidog/internal/db/ent/redactiondb/redactionfixed"
	rm "github.com/lazygophers/aidog/internal/db/ent/redactiondb/redactionmapping"
)

const (
	pageSize     = 25
	maxTransform = 2 << 20
	scanLimit    = 1_000_000
)

// DecodeList reads RedactionListInput.
func DecodeList(v any) (offset int64, err error) {
	if _, ok := v.(map[string]any); !ok {
		return 0, structErr(v, "struct RedactionListInput")
	}
	return offset, object(v, setters{"offset": into(&offset)}, "offset")
}

// DecodeTransform reads RedactionTransformInput.
func DecodeTransform(v any) (text, direction string, err error) {
	if _, ok := v.(map[string]any); !ok {
		return "", "", structErr(v, "struct RedactionTransformInput")
	}
	err = object(v, setters{"text": into(&text), "direction": enum(&direction, "mask", "restore")}, "text", "direction")
	return text, direction, err
}

func mappings(d *db.DB, offset, limit int64) ([]Mapping, error) {
	out := []Mapping{}
	rows, err := d.Masks.RedactionMapping.Query().Where(rm.ExpiresAtGT(time.Now().Unix())).
		Order(rm.ByLastUsedAt(sql.OrderDesc()), rm.ByID(sql.OrderDesc())).Limit(int(limit)).Offset(int(offset)).
		Select(rm.FieldOriginal, rm.FieldPlaceholder, rm.FieldLastUsedAt, rm.FieldExpiresAt).All(db.Bg)
	if err != nil {
		return nil, fmt.Errorf("redaction list: %w", err)
	}
	for _, r := range rows {
		out = append(out, Mapping{ID: r.ID, Original: r.Original, Placeholder: r.Placeholder, LastUsedAt: r.LastUsedAt, ExpiresAt: r.ExpiresAt})
	}
	return out, nil
}

// Redactions is one page of the live mappings and fixed mask events.
func Redactions(d *db.DB, offset int64) (p Page, err error) {
	if offset < 0 {
		return p, errors.New("Invalid redaction page offset")
	}
	if p.Mappings, err = mappings(d, offset, pageSize+1); err != nil {
		return p, err
	}
	p.FixedEvents = []FixedEvent{}
	events, err := d.Masks.RedactionFixed.Query().Where(rf.ExpiresAtGT(time.Now().Unix())).
		Order(rf.ByCreatedAt(sql.OrderDesc()), rf.ByID(sql.OrderDesc())).Limit(pageSize+1).Offset(int(offset)).
		Select(rf.FieldRuleName, rf.FieldCreatedAt).All(db.Bg)
	if err != nil {
		return p, fmt.Errorf("redaction fixed list: %w", err)
	}
	for _, e := range events {
		p.FixedEvents = append(p.FixedEvents, FixedEvent{RuleName: e.RuleName, MatchedAt: e.CreatedAt})
	}
	p.HasMore = len(p.Mappings) > pageSize || len(p.FixedEvents) > pageSize
	p.Mappings = p.Mappings[:min(len(p.Mappings), pageSize)]
	p.FixedEvents = p.FixedEvents[:min(len(p.FixedEvents), pageSize)]
	return p, nil
}

// Transform rewrites text with the one live mapping it mentions; none or several leave it as is.
func Transform(d *db.DB, input, direction string) (Transformed, error) {
	same := Transformed{Output: input}
	if len(input) > maxTransform {
		return same, errors.New("Redaction input is too large")
	}
	all, err := mappings(d, 0, scanLimit)
	if err != nil {
		return same, err
	}
	var id int64
	var from, to string
	for _, m := range all {
		pattern, replacement := m.Original, m.Placeholder
		if direction == "restore" {
			pattern, replacement = m.Placeholder, m.Original
		}
		if pattern == "" || !strings.Contains(input, pattern) {
			continue
		}
		if from != "" {
			return same, nil
		}
		id, from, to = m.ID, pattern, replacement
	}
	if from == "" {
		return same, nil
	}
	if len(input)+strings.Count(input, from)*max(len(to)-len(from), 0) > maxTransform {
		return same, errors.New("Redaction result is too large")
	}
	used, err := d.UseMappings([]int64{id})
	if err != nil {
		return same, errors.New("could not renew redaction mappings")
	}
	if !used[id] {
		return same, errors.New("Redaction mapping has expired or is unavailable")
	}
	return Transformed{strings.ReplaceAll(input, from, to), &id}, nil
}
