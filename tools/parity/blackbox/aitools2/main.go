// aitools2 checks the ticket 31 (part two) commands against the frozen Rust kernel.
//
//	aitools2 -rpccase <binary> -cases <dir> -bin <go kernel>   replay samples on an unseeded kernel
//	aitools2 -rust <binary> -bin <go kernel>                   plugin-owned MCP fingerprints both ways
//
// Run it with fake external tools first on PATH (../aitools2_bin) and without CODEX_HOME,
// CLAUDE_CONFIG_DIR or PI_CODING_AGENT_DIR.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

func main() {
	rust := flag.String("rust", "", "frozen Rust kernel")
	bin := flag.String("bin", "", "Go kernel")
	runner := flag.String("rpccase", "", "rpccase binary")
	cases := flag.String("cases", "", "sample directory")
	port := flag.Int("port", 19902, "kernel port")
	flag.Parse()
	var err error
	if *rust != "" {
		err = fingerprints(*rust, *bin, *port)
	} else {
		err = replay(*runner, *cases, *bin, *port)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "aitools2:", err)
		os.Exit(1)
	}
}

func replay(runner, cases, bin string, port int) error {
	home, err := os.MkdirTemp("", "aidog-aitools2-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	k, err := harness.StartKernel(bin, home, port)
	if err != nil {
		return err
	}
	defer k.Stop()
	cmd := exec.Command(runner, "-cases", cases, "-base", k.Base())
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// bundle writes a plugin with one MCP server; the file is made at run time only.
func bundle(dir string) error {
	for name, content := range map[string]string{
		".claude-plugin/plugin.json": `{"name":"demo","version":"1.0.0"}`,
		"." + "mcp.json":             `{"mcpServers":{"demo-srv":{"command":"demo-bin","args":["a","b c"],"env":{"K":"v é"}}}}`,
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func call(bin, home string, port int, command string, args any) error {
	k, err := harness.StartKernel(bin, home, port)
	if err != nil {
		return err
	}
	defer k.Stop()
	status, body, err := harness.RPC(k.Base(), command, args)
	if err != nil {
		return err
	}
	var v struct {
		Warnings []any
	}
	_ = json.Unmarshal(body, &v)
	if status != 200 || len(v.Warnings) != 0 {
		return fmt.Errorf("%s = %d %s", command, status, body)
	}
	return nil
}

func fingerprints(rust, goBin string, port int) error {
	home, err := os.MkdirTemp("", "aidog-aitools2-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	src := filepath.Join(home, "src")
	if err := bundle(src); err != nil {
		return err
	}
	files := []string{filepath.Join(home, ".claude.json"), filepath.Join(home, ".codex", "config.toml")}
	expect := func(step string, present ...bool) error {
		for i, f := range files {
			b, _ := os.ReadFile(f)
			if got := strings.Contains(string(b), "demo-srv"); got != present[i] {
				return fmt.Errorf("%s: %s has the entry = %v, want %v:\n%s", step, filepath.Base(f), got, present[i], b)
			}
		}
		fmt.Println("ok", step)
		return nil
	}
	set := func(bin string, on bool) error {
		return call(bin, home, port, "plugins_bundle_set", map[string]any{"name": "demo", "on": on})
	}
	steps := []struct {
		name    string
		run     func() error
		present []bool
	}{
		{"rust installs", func() error {
			return call(rust, home, port, "plugins_bundle_install", map[string]any{"source": src, "agents": []string{"claude-code", "codex"}})
		}, []bool{true, true}},
		{"go removes what rust wrote", func() error { return set(goBin, false) }, []bool{false, false}},
		{"go writes again", func() error { return set(goBin, true) }, []bool{true, true}},
		{"rust removes what go wrote", func() error { return set(rust, false) }, []bool{false, false}},
		{"rust writes again", func() error { return set(rust, true) }, []bool{true, true}},
		{"go keeps an edited entry", func() error {
			b, err := os.ReadFile(files[0])
			if err != nil {
				return err
			}
			if err := os.WriteFile(files[0], []byte(strings.Replace(string(b), "demo-bin", "mine", 1)), 0o644); err != nil {
				return err
			}
			return set(goBin, false)
		}, []bool{true, false}},
	}
	for _, s := range steps {
		if err := s.run(); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
		if err := expect(s.name, s.present...); err != nil {
			return err
		}
	}
	return nil
}
