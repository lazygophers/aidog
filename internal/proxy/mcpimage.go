package proxy

// The MCP tool generate_image: the calling group's image chain, answered as markdown links.
// Port of Rust aux_model.rs::mcp_generate_image.

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/proxylog"
	"github.com/lazygophers/aidog/internal/router"
)

// capture collects the answer the image path would have sent to a client.
type capture struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *capture) Header() http.Header         { return c.header }
func (c *capture) WriteHeader(status int)      { c.status = status }
func (c *capture) Write(b []byte) (int, error) { return c.body.Write(b) }

func (s *Server) generateImage(g group, r *http.Request, args map[string]any) (string, error) {
	started := time.Now()
	prompt := str(args["prompt"])
	body := `{"model":"","prompt":` + jsonString(prompt) + `,"n":1`
	if size := strings.TrimSpace(str(args["size"])); size != "" {
		body += `,"size":` + jsonString(size)
	}
	body += "}"
	w := &capture{header: http.Header{}, status: http.StatusOK}
	inner := r.Clone(r.Context())
	inner.Header.Del("content-type")
	c := &call{s: s, w: w, r: inner, start: started, groupName: g.Name,
		log: proxylog.Log{ID: uuid4(), CreatedAt: started.UnixMilli(), UpdatedAt: started.UnixMilli(), Attempts: "[]", GroupKey: g.Key}}
	router.Setting(s.d, "proxy", "logging", &c.settings)
	c.aux(g, []byte(body), &imageSpec)
	var out string
	var err error
	if w.status < 200 || w.status > 299 {
		err = errors.New(strings.TrimSpace(w.body.String()))
	} else {
		out, err = imageLinks(w.body.Bytes())
	}
	s.writeToolLog(toolCtx{trigger: "mcp", group: g.Name}, "generate_image", prompt, 0, "", started, out, err)
	return out, err
}

func imageLinks(body []byte) (string, error) {
	v, ok := parseValue(body)
	if !ok {
		return "", errors.New("response json parse error: " + serdeError(body))
	}
	items, ok := object(v)["data"].([]any)
	if !ok {
		return "", errors.New("响应缺少 data 数组: " + strings.ToValidUTF8(string(body[:min(len(body), 200)]), "\uFFFD"))
	}
	var links []string
	for _, item := range items {
		if u := str(object(item)["url"]); u != "" {
			links = append(links, "![generated image]("+u+")")
		} else if b := str(object(item)["b64_json"]); b != "" {
			links = append(links, "![generated image](data:image/png;base64,"+b+")")
		}
	}
	if len(links) == 0 {
		return "", errors.New("响应条目缺少 url / b64_json 字段，无法生成图片链接")
	}
	return strings.Join(links, "\n\n"), nil
}
