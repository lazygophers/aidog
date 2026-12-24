// extconf compares the files two kernels write into HOME (ticket 30). The frozen Rust kernel seeds a
// HOME, then both kernels replay the same steps on a copy of it at the same path, so ids, keys and
// absolute paths match and every file is compared byte for byte.
//
// {"snapshot":true} compares the files at that point too.
// Steps file: [{"cmd":"sync_group_settings","args":{}}, {"write":".codex/config.toml","content":"..."},
// {"remove":".claude.json"}, {"seed":true,"cmd":"settings_set","args":{...}}]
// Seed steps run once, on the Rust kernel, before the copy. Without -go the Rust files are printed.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

const settle = 2 * time.Second

type step struct {
	Snapshot bool            `json:"snapshot"`
	Seed     bool            `json:"seed"`
	Cmd      string          `json:"cmd"`
	Args     json.RawMessage `json:"args"`
	Write    string          `json:"write"`
	Remove   string          `json:"remove"`
	Content  string          `json:"content"`
}

// The databases, logs and process files are not external configuration.
var skip = regexp.MustCompile(`^(\.aidog/.*\.(db|db-wal|db-shm|key|lock)$|\.aidog/(logs|backups|plugins|db-cipher\.json|proxy_settings\.json)|kernel\.|mock\.|Library/)`)

func main() {
	rust := flag.String("rust", "", "frozen Rust kernel")
	goBin := flag.String("go", "", "Go kernel")
	stepsFile := flag.String("steps", "", "steps file")
	port := flag.Int("port", 19960, "kernel port")
	flag.Parse()
	if err := run(*rust, *goBin, *stepsFile, *port); err != nil {
		fmt.Fprintln(os.Stderr, "extconf:", err)
		os.Exit(1)
	}
}

func run(rust, goBin, stepsFile string, port int) error {
	b, err := os.ReadFile(stepsFile)
	if err != nil {
		return err
	}
	var steps []step
	if err := json.Unmarshal(b, &steps); err != nil {
		return err
	}
	root, err := os.MkdirTemp("/tmp", "aidog-go30-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	home, seed := filepath.Join(root, "home"), filepath.Join(root, "seed")
	_ = os.Unsetenv("CODEX_HOME")
	_ = os.Unsetenv("PI_CODING_AGENT_DIR")

	k, err := harness.StartKernel(rust, home, port)
	if err != nil {
		return err
	}
	for _, s := range steps {
		if s.Seed {
			if _, _, err := apply(k.Base(), home, s); err != nil {
				k.Stop()
				return err
			}
		}
	}
	if err := k.Stop(); err != nil {
		return err
	}
	if err := os.Rename(home, seed); err != nil {
		return err
	}

	replay := func(bin string) (map[string]string, []string, error) {
		if err := os.RemoveAll(home); err != nil {
			return nil, nil, err
		}
		if err := os.CopyFS(home, os.DirFS(seed)); err != nil {
			return nil, nil, err
		}
		k, err := harness.StartKernel(bin, home, port)
		if err != nil {
			return nil, nil, err
		}
		defer k.Stop()
		time.Sleep(settle) // the startup sync runs in the background and rewrites the same files
		var replies []string
		for i, s := range steps {
			if s.Seed {
				continue
			}
			if s.Snapshot {
				files, err := snapshot(home)
				if err != nil {
					return nil, nil, err
				}
				for _, p := range sorted(files) {
					replies = append(replies, fmt.Sprintf("#%d file %s\n%s", i, p, files[p]))
				}
				continue
			}
			st, body, err := apply(k.Base(), home, s)
			if err != nil {
				return nil, nil, err
			}
			if s.Cmd != "" {
				replies = append(replies, fmt.Sprintf("#%d %s %d %s", i, s.Cmd, st, normalize(body)))
			}
		}
		files, err := snapshot(home)
		return files, replies, err
	}

	want, wantReplies, err := replay(rust)
	if err != nil {
		return err
	}
	if goBin == "" {
		for _, r := range wantReplies {
			fmt.Println(r)
		}
		for _, p := range sorted(want) {
			fmt.Printf("=== %s\n%s\n", p, want[p])
		}
		return nil
	}
	got, gotReplies, err := replay(goBin)
	if err != nil {
		return err
	}
	diffs := 0
	for i := range wantReplies {
		if stable(wantReplies[i]) != stable(gotReplies[i]) {
			diffs++
			fmt.Printf("REPLY rust: %s\nREPLY go:   %s\n", wantReplies[i], gotReplies[i])
		}
	}
	all := map[string]string{}
	for p := range want {
		all[p] = ""
	}
	for p := range got {
		all[p] = ""
	}
	for _, p := range sorted(all) {
		w, inW := want[p]
		g, inG := got[p]
		if inW != inG || w != g {
			diffs++
			fmt.Printf("FILE %s (rust %v, go %v)\n--- rust\n%s\n--- go\n%s\n", p, inW, inG, w, g)
		}
	}
	fmt.Printf("extconf: %d files, %d replies, %d differences\n", len(all), len(wantReplies), diffs)
	if diffs > 0 {
		return fmt.Errorf("kernels differ")
	}
	return nil
}

var clock = regexp.MustCompile(`"(created_at|updated_at)":\d+`)

// stable masks the write times. The group commands (not this ticket's) answer with sorted keys in
// Go, so their replies are compared as values.
func stable(reply string) string {
	reply = clock.ReplaceAllString(reply, `"$1":0`)
	head, body, _ := strings.Cut(reply, " {")
	var v any
	if strings.Contains(head, " group_") && json.Unmarshal([]byte("{"+body), &v) == nil {
		out, _ := json.Marshal(v)
		return head + string(out)
	}
	return reply
}

func sorted(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// normalize keeps key order and number literals: Rust preserves both.
func normalize(body []byte) string {
	var out bytes.Buffer
	if json.Compact(&out, body) != nil {
		return string(body)
	}
	return out.String()
}

func apply(base, home string, s step) (int, []byte, error) {
	switch {
	case s.Write != "":
		p := filepath.Join(home, s.Write)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return 0, nil, err
		}
		return 0, nil, os.WriteFile(p, []byte(s.Content), 0o600)
	case s.Remove != "":
		return 0, nil, os.RemoveAll(filepath.Join(home, s.Remove))
	}
	// Raw JSON keeps the key order of the steps file.
	var args any
	if len(s.Args) > 0 {
		args = s.Args
	}
	st, body, err := harness.RPC(base, s.Cmd, args)
	if err == nil && s.Seed && st != 200 {
		err = fmt.Errorf("seed %s: %d %s", s.Cmd, st, body)
	}
	return st, body, err
}

func snapshot(home string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(home, p)
		if skip.MatchString(filepath.ToSlash(rel)) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[rel] = fmt.Sprintf("[%s]\n%s", info.Mode().Perm(), strings.ReplaceAll(string(b), home, "$HOME"))
		return nil
	})
	return out, err
}
