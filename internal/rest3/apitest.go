package rest3

// The settings page test panel (kernel_settings.rs send_management_request).

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode"
)

// ApiTest is one real call of a management command through the proxy port.
func ApiTest(port uint16, token, command, params string) (status uint16, ms uint64, body string, err error) {
	bad := strings.ContainsFunc(command, func(r rune) bool {
		return r > unicode.MaxASCII || !(r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r))
	})
	if command == "" || bad {
		return 0, 0, "", errors.New("invalid_command")
	}
	if strings.TrimSpace(params) == "" {
		params = "{}"
	}
	req, err := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/api/rpc/%s", port, command), strings.NewReader(params))
	if err != nil {
		return 0, 0, "", err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-aidog-source", "settings-test")
	if t := strings.TrimSpace(token); t != "" {
		req.Header.Set("authorization", "Bearer "+t)
	}
	client := http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			return 0, 0, "", errors.New("proxy_unreachable")
		}
		return 0, 0, "", err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return 0, 0, "", err
	}
	// reqwest text() replaces invalid UTF-8.
	return uint16(res.StatusCode), uint64(time.Since(start).Milliseconds()), strings.ToValidUTF8(string(raw), "\uFFFD"), nil
}
