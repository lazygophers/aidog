package aitools

// External CLIs (npx, codex, claude, rtk, sqz, brew, git) behind one injectable runner.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type cmdSpec struct {
	name, dir string
	args, env []string // env entries override ours
	path      string   // PATH for lookup and child; "" = ours
	timeout   time.Duration
}

type cmdOut struct {
	stdout, stderr string
	ok, timedOut   bool
	err            error // the program did not start
}

var spawn = func(c cmdSpec) cmdOut {
	ctx := context.Background()
	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	bin := c.name
	for _, dir := range filepath.SplitList(c.path) {
		p := filepath.Join(dir, c.name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			bin = p
			break
		}
	}
	cmd := exec.CommandContext(ctx, bin, c.args...)
	cmd.Dir = c.dir
	cmd.Env = append(os.Environ(), c.env...)
	if c.path != "" {
		cmd.Env = append(cmd.Env, "PATH="+c.path)
	}
	cmd.WaitDelay = time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	r := cmdOut{stdout: lossy(out.Bytes()), stderr: lossy(errOut.Bytes()), ok: err == nil, timedOut: ctx.Err() != nil}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		r.err = err
	}
	return r
}

// lossy is String::from_utf8_lossy.
func lossy(b []byte) string { return strings.ToValidUTF8(string(b), "�") }

// osErr words a file or spawn error in the "<message> (os error N)" form of 0.1.22.
func osErr(err error) string {
	if errors.Is(err, exec.ErrNotFound) {
		return "No such file or directory (os error 2)"
	}
	var no syscall.Errno
	if errors.As(err, &no) {
		s := no.Error()
		return strings.ToUpper(s[:1]) + s[1:] + " (os error " + strconv.Itoa(int(no)) + ")"
	}
	return err.Error()
}
