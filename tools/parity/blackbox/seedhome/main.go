// seedhome seeds the parity fixtures with the frozen Rust kernel, restarts the kernel under test on
// that data and replays the command samples against it (rpccase -base). It lets a Go kernel that
// cannot run the whole seed script yet be checked on the same data. Run from the repository root:
//
//	go run ./tools/parity/blackbox/seedhome <rust-kernel> <kernel-under-test> [port mock-port [rpccase flags]]
package main

import (
	"log"
	"os"
	"os/exec"
	"strconv"

	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if len(os.Args) < 3 {
		log.Fatal("usage: seedhome <rust-kernel> <kernel-under-test> [port mock-port]")
	}
	port, mockPort := 19960, 18971
	if len(os.Args) >= 5 {
		port, _ = strconv.Atoi(os.Args[3])
		mockPort, _ = strconv.Atoi(os.Args[4])
	}
	home, err := os.MkdirTemp("", "aidog-seedhome-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	m, err := harness.StartMock("scripts/perf/mock_upstream.mjs", mockPort, home)
	if err != nil {
		return err
	}
	defer m.Stop()
	k, err := harness.StartKernel(os.Args[1], home, port)
	if err != nil {
		return err
	}
	err = harness.Seed(k.Base(), mockPort)
	if stop := k.Stop(); err == nil {
		err = stop
	}
	if err != nil {
		return err
	}
	if k, err = harness.StartKernel(os.Args[2], home, port); err != nil {
		return err
	}
	defer k.Stop()
	cmd := exec.Command("go", "run", "./tools/parity/rpccase", "-cases", "testdata/rpc-cases", "-base", k.Base())
	cmd.Args = append(cmd.Args, os.Args[min(len(os.Args), 5):]...) // later flags win, e.g. -record -cases dir
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
