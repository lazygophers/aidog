package proxy

// Model discovery: GET /models and /v1/models answer the group's models (or the official
// default list) in the protocol of the path, without asking an upstream.

import (
	"cmp"
	"net/http"
	"slices"
	"strings"

	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/db"
	me "github.com/lazygophers/aidog/internal/db/ent/maindb/modelentry"
	"github.com/lazygophers/aidog/internal/router"
)

// defaultModelIDs are the registry models of the official channels, deduplicated in catalog order.
func (s *Server) defaultModelIDs() []string {
	var out []string
	for _, code := range []string{"anthropic", "openai", "typesafe"} {
		ids, err := s.d.Main.Reader.ModelEntry.Query().Where(me.DeletedAt(0), me.PlatformCode(code)).
			Order(me.ByPlatformCode(), me.ByModelID()).Select(me.FieldModelID).Strings(db.Bg)
		if err != nil {
			continue
		}
		for _, id := range ids {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

// groupModelIDs are the mapping sources, every slot value (time rules included) and the direct
// models of the group the request names; nil when there is no such group or it has no model.
func (s *Server) groupModelIDs(cands []keyCandidate, hint string) []string {
	g, _, ok := s.resolveGroup(cands, hint)
	if !ok {
		return nil
	}
	ps, err := router.GroupPlatforms(s.d, g.ID)
	if err != nil {
		return nil
	}
	var out []string
	add := func(m string) {
		if m = strings.TrimSpace(m); m != "" && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	for _, m := range g.Mappings {
		add(m.Source)
	}
	for _, p := range ps {
		for _, cfg := range router.ModelConfigs(p.Models, p.Extra) {
			for _, v := range cfg.ChatValues() {
				if v != "" && !slices.Contains(out, v) {
					out = append(out, v)
				}
			}
		}
	}
	for _, p := range ps {
		for _, m := range router.DirectModels(p.Extra) {
			add(m)
		}
	}
	return out
}

// contextMap is canonical model and model id -> largest context (max_input_tokens, else context_window).
func (s *Server) contextMap() map[string]int64 {
	out := map[string]int64{}
	rows, err := s.d.Main.Reader.ModelEntry.Query().Where(me.DeletedAt(0)).Order(me.ByPlatformCode(), me.ByModelID()).
		Select(me.FieldCanonicalModel, me.FieldModelID, me.FieldMaxInputTokens, me.FieldContextWindow).All(db.Bg)
	if err != nil {
		return out
	}
	for _, r := range rows {
		ctx := cmp.Or(r.MaxInputTokens, r.ContextWindow)
		if ctx == nil {
			continue
		}
		canonical, id := r.CanonicalModel, r.ModelID
		for _, k := range []string{canonical, id} {
			if v, ok := out[k]; !ok || *ctx > v {
				out[k] = *ctx
			}
		}
	}
	return out
}

// modelsJSON renders the list as the protocol of the path expects.
func modelsJSON(proto string, ids []string, ctx map[string]int64) string {
	var b strings.Builder
	item := func(i int, fields string, id string) {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(fields)
		if n, ok := ctx[id]; ok {
			b.WriteString(`,"max_input_tokens":` + jsonString(n))
		}
		b.WriteByte('}')
	}
	switch proto {
	case convert.Gemini:
		b.WriteString(`{"models":[`)
		for i, id := range ids {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`{"name":` + jsonString("models/"+id) + `,"version":"1","displayName":` + jsonString(id) +
				`,"supportedGenerationMethods":["generateContent","countTokens"]}`)
		}
		b.WriteString(`]}`)
	case convert.OpenAI:
		b.WriteString(`{"object":"list","data":[`)
		for i, id := range ids {
			item(i, `{"id":`+jsonString(id)+`,"object":"model","created":0,"owned_by":"aidog"`, id)
		}
		b.WriteString(`]}`)
	default:
		b.WriteString(`{"data":[`)
		for i, id := range ids {
			item(i, `{"type":"model","id":`+jsonString(id)+`,"display_name":`+jsonString(id)+`,"created_at":"2026-01-01T00:00:00Z"`, id)
		}
		first, last := "", ""
		if len(ids) > 0 {
			first, last = ids[0], ids[len(ids)-1]
		}
		b.WriteString(`],"has_more":false,"first_id":` + jsonString(first) + `,"last_id":` + jsonString(last) + `}`)
	}
	return b.String()
}

func (c *call) modelsList(path string, cands []keyCandidate, hint string) {
	proto := sourceProtocol(path)
	ids := c.s.groupModelIDs(cands, hint)
	if ids == nil {
		ids = c.s.defaultModelIDs()
	}
	body := modelsJSON(proto, ids, c.s.contextMap())
	c.log.SourceProtocol = proto
	c.log.ResponseBody, c.log.UserResponseBody = body, body
	c.log.UserResponseHeaders = `{"content-type":"application/json"}`
	c.finish(http.StatusOK)
	c.w.Header().Set("content-type", "application/json")
	chunked(c.w)
	_, _ = c.w.Write([]byte(body))
}
