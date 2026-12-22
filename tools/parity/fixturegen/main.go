// fixturegen builds the frozen-v0.1.22 encrypted-DB samples: it starts the frozen Rust kernel
// in an isolated HOME, seeds data over /api/rpc, plays real forwarding requests through the
// fake upstream, stops the kernel and copies the DB files, the (fake) master key and
// db-cipher.json into <out>/<variant>/.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

// checkpoint folds the -wal files (the kernel exits on SIGTERM without closing) into the main files
// so each sample is a single self-contained file. Page layout and encryption stay Rust-written.
func checkpoint(ad, variant string) error {
	key, err := os.ReadFile(filepath.Join(ad, "master.key"))
	if err != nil {
		return err
	}
	page, hmacOff := 16384, true
	if variant == "page4096-hmac" {
		page, hmacOff = 4096, false
	}
	for _, f := range []string{"aidog.db", "platform.db", "log.db", "client_usage.db", "redaction.db"} {
		pg, ho := page, hmacOff
		if f == "redaction.db" { // Rust opens it with PRAGMA key only: SQLCipher defaults (4096, HMAC on)
			pg, ho = 4096, false
		}
		d, err := db.Open(filepath.Join(ad, f), key, pg, ho)
		if err != nil {
			return fmt.Errorf("checkpoint open %s: %w", f, err)
		}
		_, err = d.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
		d.Close()
		if err != nil {
			return fmt.Errorf("checkpoint %s: %w", f, err)
		}
	}
	return nil
}

func main() {
	bin := flag.String("bin", "", "frozen Rust kernel binary")
	mock := flag.String("mock", "", "path of scripts/perf/mock_upstream.mjs")
	reqDir := flag.String("requests", "", "testdata/blackbox/requests")
	out := flag.String("out", "", "testdata/frozen-v0.1.22")
	variant := flag.String("variant", "default", "default | page4096-hmac")
	port := flag.Int("port", 19961, "kernel proxy port")
	mockPort := flag.Int("mock-port", 18961, "fake upstream port")
	flag.Parse()
	if err := run(*bin, *mock, *reqDir, *out, *variant, *port, *mockPort); err != nil {
		fmt.Fprintln(os.Stderr, "fixturegen:", err)
		os.Exit(1)
	}
}

func run(bin, mock, reqDir, out, variant string, port, mockPort int) (err error) {
	home := fmt.Sprintf("/tmp/aidog-fixture-%d", time.Now().UnixNano())
	defer os.RemoveAll(home)
	ad := filepath.Join(home, ".aidog")
	if err = os.MkdirAll(ad, 0o755); err != nil {
		return err
	}
	switch variant {
	case "default":
	case "page4096-hmac":
		if err = os.WriteFile(filepath.Join(ad, "db-cipher.json"), []byte("{\n  \"page_size\": 4096,\n  \"hmac_off\": false\n}\n"), 0o600); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown variant %q", variant)
	}
	m, err := harness.StartMock(mock, mockPort, home)
	if err != nil {
		return err
	}
	defer func() {
		if e := m.Stop(); e != nil && err == nil {
			err = e
		}
	}()
	k, err := harness.StartKernel(bin, home, port)
	if err != nil {
		return err
	}
	stopped := false
	defer func() {
		if !stopped {
			_ = k.Stop()
		}
	}()
	if err = harness.Seed(k.Base(), mockPort); err != nil {
		return err
	}
	reqs, err := harness.LoadRequests(reqDir)
	if err != nil {
		return err
	}
	for _, r := range reqs {
		resp, e := harness.Send(k.Base(), r)
		if e != nil {
			return fmt.Errorf("%s: %w", r.Name, e)
		}
		fmt.Printf("%-28s %d %d bytes\n", r.Name, resp.Status, len(resp.Body))
	}
	time.Sleep(4 * time.Second) // log queue flush
	stopped = true
	if err = k.Stop(); err != nil {
		return err
	}
	if err = checkpoint(ad, variant); err != nil {
		return err
	}
	dst := filepath.Join(out, variant)
	if err = os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	// master.key is stored as master-key.bin: the repo .gitignore ignores *.key
	for _, f := range []string{"aidog.db", "platform.db", "log.db", "client_usage.db", "redaction.db", "master.key", "db-cipher.json"} {
		to := f
		if f == "master.key" {
			to = "master-key.bin"
		}
		if err = copyFile(filepath.Join(ad, f), filepath.Join(dst, to)); err != nil {
			return err
		}
	}
	for _, f := range []string{"aidog.db", "platform.db", "log.db", "client_usage.db", "redaction.db"} {
		for _, s := range []string{"-wal", "-shm"} {
			if st, e := os.Stat(filepath.Join(ad, f+s)); e == nil && st.Size() > 0 {
				return fmt.Errorf("%s%s left non-empty after clean stop (%d bytes)", f, s, st.Size())
			}
		}
	}
	fmt.Println("wrote", dst)
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	o, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err = io.Copy(o, in); err != nil {
		o.Close()
		return err
	}
	return o.Close()
}
