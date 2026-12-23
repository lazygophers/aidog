//go:build ignore

// verify <group_key>: 内核停掉后读 $HOME/.aidog/log.db（加密库），输出成功行数与最新一行。
package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"

	"github.com/lazygophers/aidog/internal/db"
)

func main() {
	d, err := db.OpenAll(filepath.Join(os.Getenv("HOME"), ".aidog"))
	if err != nil {
		log.Fatal(err)
	}
	defer d.Close()
	key := os.Args[1]
	var total, ok int
	if err := d.Log.Read.QueryRow("SELECT count(*), coalesce(sum(status_code = 200 AND done = 1), 0) FROM proxy_log WHERE group_key = ?", key).Scan(&total, &ok); err != nil {
		log.Fatal(err)
	}
	var src, dst, model, url string
	var status, in, out, reqLen, upLen int
	if err := d.Log.Read.QueryRow(`SELECT source_protocol, target_protocol, actual_model, upstream_request_url, status_code, input_tokens, output_tokens,
		length(request_body), length(upstream_request_body) FROM proxy_log WHERE group_key = ? ORDER BY created_at DESC LIMIT 1`, key).
		Scan(&src, &dst, &model, &url, &status, &in, &out, &reqLen, &upLen); err != nil {
		log.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"rows": total, "ok_rows": ok, "latest": map[string]any{
		"source_protocol": src, "target_protocol": dst, "actual_model": model, "upstream_request_url": url, "status_code": status,
		"input_tokens": in, "output_tokens": out, "request_body_len": reqLen, "upstream_request_body_len": upLen}}); err != nil {
		log.Fatal(err)
	}
}
