package main

// Port of Rust aidog_kernel/src/test_kernel.rs: argument parsing and the single-instance lock.

import (
	"os"
	"strings"
	"testing"
)

func TestArguments(t *testing.T) {
	version = "0.1.22"
	for line, want := range map[string]struct {
		code     int
		out, err string
	}{
		"--version":         {0, "aidog-kernel 0.1.22\n", ""},
		"-V --bogus":        {0, "aidog-kernel 0.1.22\n", ""},
		"--help":            {0, help + "\n", ""},
		"-h":                {0, help + "\n", ""},
		"--bogus --version": {2, "", "aidog-kernel: unknown argument `--bogus`\n\n" + help + "\n"},
		"-ui":               {2, "", "aidog-kernel: unknown argument `-ui`\n\n" + help + "\n"},
		"--ui-dir=x":        {2, "", "aidog-kernel: unknown argument `--ui-dir=x`\n\n" + help + "\n"},
		"--ui-dir":          {2, "", "aidog-kernel: --ui-dir needs a path\n\n" + help + "\n"},
		"--port 1":          {2, "", "aidog-kernel: --port was removed: the management API now shares the proxy port (set it in the app, 设置 → 代理)\n\n" + help + "\n"},
	} {
		var out, errOut strings.Builder
		_, code, done := parseArgs(strings.Fields(line), &out, &errOut)
		if !done || code != want.code || out.String() != want.out || errOut.String() != want.err {
			t.Errorf("%q = %v %d %q %q", line, done, code, out.String(), errOut.String())
		}
	}
	if !strings.HasPrefix(help, "aidog-kernel — aidog 的无界面内核\n\n用法:\n") || !strings.HasSuffix(help, "打印版本\n") {
		t.Errorf("help %q", help)
	}
	opts, _, done := parseArgs(nil, nil, nil)
	if done || opts.ui || opts.uiDir != nil {
		t.Errorf("no arguments: %+v", opts)
	}
	opts, _, done = parseArgs([]string{"--ui", "--ui-dir", "/x"}, nil, nil)
	if done || !opts.ui || opts.uiDir == nil || *opts.uiDir != "/x" {
		t.Errorf("--ui: %+v", opts)
	}
}

func TestSecondInstanceReadsTheListenAddress(t *testing.T) {
	dir := t.TempDir()
	first, existing, err := acquireLock(dir)
	if err != nil || first == nil || existing != "" {
		t.Fatal(first, existing, err)
	}
	if second, existing, err := acquireLock(dir); err != nil || second != nil || existing != "" {
		t.Fatalf("pure mode: %v %q %v", second, existing, err)
	}
	if err := os.WriteFile(dir+"/kernel.lock", []byte("a much longer stale line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	recordListenAddr(first, "AIDOG_KERNEL_LISTEN=x")
	if second, existing, err := acquireLock(dir); err != nil || second != nil || existing != "AIDOG_KERNEL_LISTEN=x" {
		t.Fatalf("with address: %v %q %v", second, existing, err)
	}
	first.Close()
	again, _, err := acquireLock(dir)
	if err != nil || again == nil {
		t.Fatal("lock not released", err)
	}
	again.Close()
}
