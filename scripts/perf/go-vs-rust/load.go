//go:build ignore

// load: 压测客户端（取自转发小样 main.go 的 load 子命令），由 driver.py 在导出的 Go 源码树里编译。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	target := flag.String("url", "", "请求地址")
	key := flag.String("key", "", "x-api-key")
	bodyFile := flag.String("body", "", "请求体文件")
	n := flag.Int("n", 1, "总请求数")
	c := flag.Int("c", 1, "同时请求数")
	ramp := flag.Duration("ramp", 0, "在这段时间内均匀放出各并发")
	flag.Parse()
	data, err := os.ReadFile(*bodyFile)
	if err != nil {
		log.Fatal(err)
	}
	d := &net.Dialer{Timeout: 10 * time.Second}
	client := &http.Client{Transport: &http.Transport{DialContext: d.DialContext, MaxIdleConnsPerHost: 1024, IdleConnTimeout: 90 * time.Second, DisableCompression: true}}
	first, total := make([]float64, *n), make([]float64, *n)
	var ok, next atomic.Int64
	var errMu sync.Mutex
	errs := map[string]int{}
	fail := func(s string) { errMu.Lock(); errs[s]++; errMu.Unlock() }
	var wg sync.WaitGroup
	t0 := time.Now()
	for w := range *c {
		wg.Go(func() {
			time.Sleep(*ramp * time.Duration(w) / time.Duration(*c))
			for i := int(next.Add(1)) - 1; i < *n; i = int(next.Add(1)) - 1 {
				first[i], total[i] = -1, -1
				ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
				req, _ := http.NewRequestWithContext(ctx, "POST", *target, bytes.NewReader(data))
				req.Header.Set("content-type", "application/json")
				req.Header.Set("x-api-key", *key)
				req.Header.Set("anthropic-version", "2023-06-01")
				start := time.Now()
				resp, err := client.Do(req)
				if err != nil {
					fail(err.Error())
					cancel()
					continue
				}
				one := make([]byte, 1)
				_, ferr := io.ReadFull(resp.Body, one)
				tf := time.Since(start)
				rest, rerr := io.ReadAll(resp.Body)
				resp.Body.Close()
				cancel()
				if ferr != nil || rerr != nil || resp.StatusCode != 200 || !bytes.Contains(rest, []byte("message_stop")) {
					fail(fmt.Sprintf("status %d incomplete %v %v", resp.StatusCode, ferr, rerr))
					continue
				}
				first[i], total[i] = float64(tf.Microseconds())/1000, float64(time.Since(start).Microseconds())/1000
				ok.Add(1)
			}
		})
	}
	wg.Wait()
	pct := func(v []float64) map[string]float64 {
		var g []float64
		for _, x := range v {
			if x >= 0 {
				g = append(g, x)
			}
		}
		if len(g) == 0 {
			return nil
		}
		sort.Float64s(g)
		at := func(p float64) float64 { return g[int(p*float64(len(g)-1))] }
		return map[string]float64{"p50": at(.5), "p95": at(.95), "p99": at(.99)}
	}
	if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"n": *n, "ok": ok.Load(), "wall_s": time.Since(t0).Seconds(), "first_ms": pct(first), "total_ms": pct(total), "errors": errs}); err != nil {
		log.Fatal(err)
	}
}
