package rest2

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/extconf"
)

// Sub2APIAccount is one account of a sub2api export; the protocol is mapped by the frontend.
type Sub2APIAccount struct {
	Name     string  `json:"name"`
	Platform string  `json:"platform"`
	APIKey   *string `json:"apiKey"`
	BaseURL  *string `json:"baseUrl"`
}

// Sub2APIReadResult is sub2api_parse.
type Sub2APIReadResult struct {
	Accounts []Sub2APIAccount `json:"accounts"`
}

const notSub2api = "非 sub2api 导出文件"

// ParseSub2API reads a sub2api-data document.
func ParseSub2API(text string) (*Sub2APIReadResult, error) {
	bad := func(why string) error { return fmt.Errorf("%s（JSON 解析失败）：%s", notSub2api, why) }
	v, err := extconf.Parse([]byte(text))
	if err != nil {
		return nil, bad(err.Error())
	}
	doc, ok := v.(*extconf.Object)
	if !ok {
		return nil, bad("invalid type: expected struct RawSub2ApiPayload")
	}
	// A missing member takes its default; a present one must have the declared type.
	str := func(o *extconf.Object, key string) (string, error) {
		if o == nil || !o.Has(key) {
			return "", nil
		}
		s, ok := o.Get(key).(string)
		if !ok {
			return "", bad("invalid type: expected a string")
		}
		return s, nil
	}
	kind, err := str(doc, "type")
	if err != nil {
		return nil, err
	}
	var list []any
	if doc.Has("accounts") {
		if list, ok = doc.Get("accounts").([]any); !ok {
			return nil, bad("invalid type: expected a sequence")
		}
	}
	out := &Sub2APIReadResult{Accounts: []Sub2APIAccount{}}
	for _, item := range list {
		account, ok := item.(*extconf.Object)
		if !ok {
			return nil, bad("invalid type: expected struct RawAccount")
		}
		var a Sub2APIAccount
		if a.Name, err = str(account, "name"); err != nil {
			return nil, err
		}
		if a.Platform, err = str(account, "platform"); err != nil {
			return nil, err
		}
		a.Platform = strings.ToLower(strings.TrimFunc(a.Platform, unicode.IsSpace))
		var cred *extconf.Object
		if account.Has("credentials") {
			if cred, ok = account.Get("credentials").(*extconf.Object); !ok {
				return nil, bad("invalid type: expected struct RawCredentials")
			}
		}
		for key, field := range map[string]**string{"api_key": &a.APIKey, "base_url": &a.BaseURL} {
			if cred == nil || cred.Get(key) == nil {
				continue
			}
			s, ok := cred.Get(key).(string)
			if !ok {
				return nil, bad("invalid type: expected a string")
			}
			if strings.TrimSpace(s) != "" {
				*field = &s
			}
		}
		out.Accounts = append(out.Accounts, a)
	}
	if kind != "sub2api-data" {
		return nil, fmt.Errorf("%s（type != sub2api-data，实际：「%s」）", notSub2api, kind)
	}
	return out, nil
}

// ReadSub2APIFile is sub2api_read_file.
func ReadSub2APIFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		var errno syscall.Errno
		if errors.As(err, &errno) {
			s := errno.Error()
			err = fmt.Errorf("%s%s (os error %d)", strings.ToUpper(s[:1]), s[1:], int(errno))
		}
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	if !utf8.Valid(b) {
		return "", fmt.Errorf("read %s: stream did not contain valid UTF-8", path)
	}
	return string(b), nil
}
