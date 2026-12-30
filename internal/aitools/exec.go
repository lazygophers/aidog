package aitools

// External programs (uv, sh, git) behind one injectable runner, with the login shell's PATH.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// run executes name with the given PATH ("" = ours); stderr is returned for the error message.
var run = func(path, name string, args ...string) (stderr string, err error) {
	bin := name
	if path != "" {
		for _, dir := range filepath.SplitList(path) {
			p := filepath.Join(dir, name)
			if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
				bin = p
				break
			}
		}
	}
	cmd := exec.Command(bin, args...)
	if path != "" {
		cmd.Env = append(os.Environ(), "PATH="+path)
	}
	var out bytes.Buffer
	cmd.Stderr = &out
	err = cmd.Run()
	return out.String(), err
}

// RuntimePath is runtimePath for other packages.
func RuntimePath() string { return runtimePath() }

// runtimePath is the login shell's PATH merged before ours; "" when it adds nothing.
var runtimePath = sync.OnceValue(func() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	shell, ok := os.LookupEnv("SHELL")
	if !ok {
		shell = "/bin/sh"
	}
	out, err := exec.Command(shell, "-ilc", "echo $PATH").Output()
	login := strings.TrimSpace(string(out))
	if err != nil || login == "" {
		return ""
	}
	current := os.Getenv("PATH")
	var merged []string
	for _, s := range strings.Split(login+":"+current, ":") {
		if s != "" && !slices.Contains(merged, s) {
			merged = append(merged, s)
		}
	}
	if m := strings.Join(merged, ":"); m != current {
		return m
	}
	return ""
})
