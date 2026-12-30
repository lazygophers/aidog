package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/lazygophers/aidog/internal/aitools"
	"github.com/lazygophers/aidog/internal/rustutf8"
)

// output of a program that did start.
type output struct {
	stdout, stderr string
	code           int // -1: killed by a signal
}

// The injectable seams: every external program goes through run, with the PATH from runtimePath.
var (
	run         = execRun
	runtimePath = aitools.RuntimePath
)

// execRun runs argv; a non-empty path is the child's PATH and also where argv[0] is looked up.
// The error means the program could not be started.
func execRun(path string, argv []string) (output, error) {
	bin := argv[0]
	if path != "" && !strings.ContainsRune(bin, os.PathSeparator) {
		for _, dir := range filepath.SplitList(path) {
			p := filepath.Join(dir, bin)
			if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
				bin = p
				break
			}
		}
	}
	cmd := exec.Command(bin, argv[1:]...)
	cmd.Args[0] = argv[0]
	if path != "" {
		cmd.Env = append(os.Environ(), "PATH="+path)
	}
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if cmd.ProcessState == nil {
		return output{}, ioError(err)
	}
	return output{rustutf8.Lossy([]byte(out.String())), rustutf8.Lossy([]byte(errOut.String())), cmd.ProcessState.ExitCode()}, nil
}

// ioError words an error in the "<message> (os error N)" form of 0.1.22.
func ioError(err error) error {
	var n syscall.Errno
	if errors.Is(err, exec.ErrNotFound) {
		n = syscall.ENOENT
	} else if !errors.As(err, &n) {
		return err
	}
	msg := n.Error()
	return errors.New(strings.ToUpper(msg[:1]) + msg[1:] + " (os error " + strconv.Itoa(int(n)) + ")")
}
