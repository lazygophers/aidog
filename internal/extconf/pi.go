package extconf

// pi: ~/.pi/agent/{models,settings}.json (gateway/pi.rs).

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const providerPrefix = "aidog-"

func piDir() (string, error) {
	if c := os.Getenv("PI_CODING_AGENT_DIR"); strings.TrimSpace(c) != "" {
		return c, nil
	}
	h, err := home()
	return filepath.Join(h, ".pi", "agent"), err
}

// PiModelsPath and PiSettingsPath are the two files pi reads.
func PiModelsPath() (string, error) {
	dir, err := piDir()
	return filepath.Join(dir, "models.json"), err
}

func PiSettingsPath() (string, error) {
	dir, err := piDir()
	return filepath.Join(dir, "settings.json"), err
}

// piAPI is the wire protocol stored in group.extra and the version suffix of its base URL.
func piAPI(extra string) (wire, suffix string) {
	v, _ := Parse([]byte(extra))
	switch s := str(get(v, "pi_api")); s {
	case "openai-completions", "openai-responses":
		return s, "/v1"
	case "google-generative-ai":
		return s, "/v1beta"
	}
	return "anthropic-messages", ""
}

// escapePiLiteral stops pi from running "!" commands or expanding "$VAR" inside the key.
func escapePiLiteral(s string) string {
	s = strings.ReplaceAll(s, "$", "$$")
	if rest, ok := strings.CutPrefix(s, "!"); ok {
		return "$!" + rest
	}
	return s
}

func piUserAgent() string {
	os, arch := runtime.GOOS, runtime.GOARCH
	if os == "windows" {
		os = "win32"
	}
	if arch == "amd64" {
		arch = "x64"
	}
	return "pi (" + os + "; " + arch + ")"
}

type piGroup struct {
	key, extra string
	models     []string
}

type piSettings struct{ defaultGroup, proxy *string }

func piProvider(g piGroup, port int) *Object {
	wire, suffix := piAPI(g.extra)
	models := []any{}
	for _, id := range g.models {
		models = append(models, NewObject("id", id))
	}
	return NewObject(
		"baseUrl", "http://127.0.0.1:"+strconv.Itoa(port)+"/proxy"+suffix,
		"api", wire,
		"apiKey", escapePiLiteral(g.key),
		"authHeader", true,
		"headers", NewObject("User-Agent", piUserAgent()),
		"compat", NewObject("supportsEagerToolInputStreaming", false, "supportsLongCacheRetention", false, "sendSessionAffinityHeaders", false),
		"models", models)
}

// buildPiConfig touches only the aidog- providers and the two settings keys aidog owns.
func buildPiConfig(models, settings any, groups []piGroup, port int, s piSettings) (*Object, *Object) {
	root := NewObject()
	if o := obj(models); o != nil {
		root = obj(clone(o))
	}
	providers := NewObject()
	if o := obj(root.Get("providers")); o != nil {
		for _, k := range o.keys {
			if !strings.HasPrefix(k, providerPrefix) {
				providers.Set(k, o.m[k])
			}
		}
	}
	for _, g := range groups {
		providers.Set(providerPrefix+g.key, piProvider(g, port))
	}
	if providers.Len() == 0 {
		root.Del("providers")
	} else {
		root.Set("providers", providers)
	}

	out := NewObject()
	if o := obj(settings); o != nil {
		out = obj(clone(o))
	}
	if s.defaultGroup != nil {
		out.Set("defaultProvider", providerPrefix+*s.defaultGroup)
	} else if strings.HasPrefix(str(out.Get("defaultProvider")), providerPrefix) {
		out.Del("defaultProvider")
	}
	if s.proxy != nil {
		out.Set("httpProxy", *s.proxy)
	}
	return root, out
}

func readJSONObject(path string) (any, error) {
	if !exists(path) {
		return NewObject(), nil
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if strings.TrimSpace(string(content)) == "" {
		return NewObject(), nil
	}
	v, err := Parse(content)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return v, nil
}

// writeIfChanged returns the path when it wrote.
func writeIfChanged(path string, v any) (string, error) {
	content := Pretty(v)
	if readOr(path) == content {
		return "", nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return "", fmt.Errorf("create_dir_all %s: %w", filepath.Dir(path), err)
	}
	if err := writeFile(path, content); err != nil {
		return "", fmt.Errorf("write %s: %w", path, err)
	}
	return path, nil
}

// syncPi writes every group into the one pi configuration and returns the files written.
func syncPi(groups []piGroup, port int, s piSettings) ([]string, error) {
	mp, err := PiModelsPath()
	if err != nil {
		return nil, err
	}
	sp, _ := PiSettingsPath()
	models, err := readJSONObject(mp)
	if err != nil {
		return nil, err
	}
	settings, err := readJSONObject(sp)
	if err != nil {
		return nil, err
	}
	m, st := buildPiConfig(models, settings, groups, port, s)
	var written []string
	for _, f := range []struct {
		path string
		v    *Object
	}{{mp, m}, {sp, st}} {
		p, err := writeIfChanged(f.path, f.v)
		if err != nil {
			return nil, err
		}
		if p != "" {
			written = append(written, p)
		}
	}
	return written, nil
}

// PiSettingsRead is ~/.pi/agent/settings.json, an empty object without a file.
func PiSettingsRead() (any, error) {
	p, err := PiSettingsPath()
	if err != nil {
		return nil, err
	}
	return readJSONObject(p)
}

// PiSettingsWrite writes the whole file back.
func PiSettingsWrite(v any) error {
	p, err := PiSettingsPath()
	if err != nil {
		return err
	}
	_, err = writeIfChanged(p, v)
	return err
}

// ClearPi removes every aidog provider and default from pi's files.
func ClearPi() error { _, err := syncPi(nil, 0, piSettings{}); return err }
