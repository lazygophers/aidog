package main

// Command line and single-instance lock, as Rust aidog_kernel/src/main.rs.

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

const help = `aidog-kernel — aidog 的无界面内核

用法:
  aidog-kernel              纯内核（代理转发 + 定时任务）
  aidog-kernel --ui         额外在 http://127.0.0.1:<代理端口>/ui/ 提供 Web 界面

管理接口 /api/rpc/<命令> 与 /api/events 挂在代理端口上（只接受本机连接），
由「设置 → API」里的开关统一启停；--ui 要求该开关为开。

选项:
  --ui              提供 Web 界面（/ui/）。管理接口开关关着时启动失败
  --ui-dir <PATH>   Web 界面静态资源目录（默认取环境变量 AIDOG_UI_DIR，再回落
                    <可执行文件目录>/ui，最后 ./dist）
  -h, --help        打印本帮助
  -V, --version     打印版本
`

type options struct {
	ui bool
	// uiDir is --ui-dir, nil when absent (an empty value counts).
	uiDir *string
}

// parseArgs reads the arguments in order; done means print-and-exit with code.
func parseArgs(args []string, stdout, stderr io.Writer) (o options, code int, done bool) {
	fail := func(message string) (options, int, bool) {
		fmt.Fprintf(stderr, "aidog-kernel: %s\n\n%s\n", message, help)
		return o, 2, true
	}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--ui":
			o.ui = true
		case "--port":
			return fail("--port was removed: the management API now shares the proxy port (set it in the app, 设置 → 代理)")
		case "--ui-dir":
			if i++; i == len(args) {
				return fail("--ui-dir needs a path")
			}
			o.uiDir = &args[i]
		case "-h", "--help":
			fmt.Fprintf(stdout, "%s\n", help)
			return o, 0, true
		case "-V", "--version":
			fmt.Fprintln(stdout, "aidog-kernel "+version)
			return o, 0, true
		default:
			return fail("unknown argument `" + args[i] + "`")
		}
	}
	return o, 0, false
}

// acquireLock takes dir/kernel.lock, held as long as the file stays open. When another instance holds
// it, the file is nil and existing is the listen line that instance wrote ("" without --ui).
func acquireLock(dir string) (f *os.File, existing string, err error) {
	path := filepath.Join(dir, "kernel.lock")
	f, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o666)
	if err != nil {
		return nil, "", fmt.Errorf("open %s: %w", path, err)
	}
	held, err := tryLock(f)
	if err == nil && !held {
		return f, "", nil
	}
	f.Close()
	if err != nil {
		return nil, "", fmt.Errorf("lock %s: %w", path, err)
	}
	b, _ := os.ReadFile(path)
	return nil, strings.TrimSpace(string(b)), nil
}

// recordListenAddr replaces the lock file's content; a failure only costs the next instance a line.
func recordListenAddr(f *os.File, line string) {
	err := f.Truncate(0)
	if err == nil {
		_, err = f.WriteAt([]byte(line), 0)
	}
	if err != nil {
		slog.Warn("kernel: cannot record listen address into lock file", "error", err)
	}
}
