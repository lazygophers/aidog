// Package harness starts isolated aidog kernels and the fake upstream for parity tooling.
// It never touches the real ~/.aidog or the user's 9890 instance: HOME is a temp dir, the key
// comes from AIDOG_DB_MASTER_KEY_FILE, proxy variables are stripped, and processes are only
// stopped after their pid, command line and HOME are verified.
package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// loopbackOnly is the sandbox-exec profile that lets the kernel reach only loopback and unix sockets.
const loopbackOnly = `(version 1)(allow default)(deny network-outbound)(allow network-outbound (remote ip "localhost:*"))(allow network-outbound (remote unix-socket))`

var proxyVars = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"}

// cleanEnv returns the parent env without proxy variables, plus extras (KEY=VALUE).
func cleanEnv(extra ...string) []string {
	drop := map[string]bool{}
	for _, v := range proxyVars {
		drop[v] = true
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if drop[k] || k == "HOME" || k == "AIDOG_DB_MASTER_KEY_FILE" {
			continue
		}
		env = append(env, kv)
	}
	return append(env, extra...)
}

// Proc is a child process started by the harness.
type Proc struct {
	Cmd     *exec.Cmd
	Bin     string // expected command-line prefix
	Home    string // expected HOME env value ("" = not checked)
	PidFile string
	done    chan struct{}
}

// verify checks the live process still is the one we started (guards pid reuse).
func (p *Proc) verify() error {
	pid := p.Cmd.Process.Pid
	out, err := exec.Command("ps", "eww", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return fmt.Errorf("ps pid %d: %w", pid, err)
	}
	s := string(out)
	if !strings.Contains(s, p.Bin) {
		return fmt.Errorf("pid %d command line does not contain %q", pid, p.Bin)
	}
	if p.Home != "" && !strings.Contains(s, "HOME="+p.Home+" ") && !strings.HasSuffix(strings.TrimSpace(s), "HOME="+p.Home) {
		return fmt.Errorf("pid %d environment does not contain HOME=%s", pid, p.Home)
	}
	return nil
}

// Stop terminates the process after verification; refuses on mismatch.
func (p *Proc) Stop() error {
	if p == nil || p.Cmd == nil || p.Cmd.Process == nil {
		return nil
	}
	select {
	case <-p.done:
		return nil
	default:
	}
	if err := p.verify(); err != nil {
		return fmt.Errorf("refuse to stop: %w", err)
	}
	_ = p.Cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		_ = p.Cmd.Process.Kill()
		<-p.done
	}
	if p.PidFile != "" {
		_ = os.Remove(p.PidFile)
	}
	return nil
}

func start(cmd *exec.Cmd, bin, home, pidFile string) (*Proc, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &Proc{Cmd: cmd, Bin: bin, Home: home, PidFile: pidFile, done: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(p.done) }()
	if pidFile != "" {
		_ = os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o644)
	}
	return p, nil
}

func waitPort(port int, d time.Duration) error {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 300*time.Millisecond)
		if err == nil {
			c.Close()
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("port %d not up after %s", port, d)
}

// Mock is the fake upstream (scripts/perf/mock_upstream.mjs).
type Mock struct {
	Port int
	proc *Proc
}

// StartMock runs node <script> on port. dir holds the log and pid file.
func StartMock(script string, port int, dir string) (*Mock, error) {
	if port == 9890 {
		return nil, fmt.Errorf("refuse port 9890")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	lg, err := os.Create(filepath.Join(dir, "mock.log"))
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("node", script)
	cmd.Env = cleanEnv("MOCK_PORT="+strconv.Itoa(port), "CHUNKS=4", "DELAY_MS=0")
	cmd.Stdout, cmd.Stderr = lg, lg
	p, err := start(cmd, "mock_upstream.mjs", "", filepath.Join(dir, "mock.pid"))
	if err != nil {
		return nil, err
	}
	if err := waitPort(port, 10*time.Second); err != nil {
		_ = p.Stop()
		return nil, err
	}
	return &Mock{Port: port, proc: p}, nil
}

func (m *Mock) Stop() error { return m.proc.Stop() }

// Kernel is an isolated aidog kernel instance.
type Kernel struct {
	Bin  string
	Home string
	Port int
	proc *Proc
}

// StartKernel starts bin with HOME=home on proxy port port (management API on the same port).
func StartKernel(bin, home string, port int) (*Kernel, error) {
	if port == 9890 {
		return nil, fmt.Errorf("refuse port 9890")
	}
	if !strings.HasPrefix(home, "/tmp/aidog-") && !strings.HasPrefix(home, os.TempDir()) {
		return nil, fmt.Errorf("HOME %s must be an isolated temp dir", home)
	}
	ad := filepath.Join(home, ".aidog")
	if err := os.MkdirAll(ad, 0o755); err != nil {
		return nil, err
	}
	ps := filepath.Join(ad, "proxy_settings.json")
	if _, err := os.Stat(filepath.Join(ad, "aidog.db")); err != nil {
		_ = os.WriteFile(ps, []byte(fmt.Sprintf(`{"port":%d,"autostart":true,"bind_lan":false}`, port)), 0o644)
	}
	lg, err := os.OpenFile(filepath.Join(home, "kernel.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	// The kernel runs in a loopback-only sandbox by default: preset endpoints point at real vendors,
	// and a parity run must never reach them. sandbox-exec replaces itself with the kernel, so the
	// pid and command line checked on Stop stay the kernel's. AIDOG_PARITY_SANDBOX=off disables it;
	// any other non-empty value is a profile file path.
	var cmd *exec.Cmd
	switch profile := os.Getenv("AIDOG_PARITY_SANDBOX"); profile {
	case "off":
		cmd = exec.Command(bin, "--ui")
	case "":
		cmd = exec.Command("/usr/bin/sandbox-exec", "-p", loopbackOnly, bin, "--ui")
	default:
		cmd = exec.Command("/usr/bin/sandbox-exec", "-f", profile, bin, "--ui")
	}
	cmd.Dir = home
	cmd.Env = cleanEnv("HOME="+home, "AIDOG_DB_MASTER_KEY_FILE="+filepath.Join(ad, "master.key"))
	cmd.Stdout, cmd.Stderr = lg, lg
	p, err := start(cmd, bin, home, filepath.Join(home, "kernel.pid"))
	if err != nil {
		return nil, err
	}
	if err := waitPort(port, 60*time.Second); err != nil {
		_ = p.Stop()
		return nil, fmt.Errorf("%w (see %s/kernel.log)", err, home)
	}
	return &Kernel{Bin: bin, Home: home, Port: port, proc: p}, nil
}

func (k *Kernel) Stop() error { return k.proc.Stop() }

func (k *Kernel) Base() string { return fmt.Sprintf("http://127.0.0.1:%d", k.Port) }

// Redirects are compared, not followed.
var client = &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{Proxy: nil, DisableCompression: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Client is the proxy-less HTTP client used for all local calls.
func Client() *http.Client { return client }

// RPC posts args to base/api/rpc/<cmd>; returns status and raw body.
func RPC(base, cmd string, args any) (int, []byte, error) {
	if args == nil {
		args = map[string]any{}
	}
	b, err := json.Marshal(args)
	if err != nil {
		return 0, nil, err
	}
	resp, err := client.Post(base+"/api/rpc/"+cmd, "application/json", bytes.NewReader(b))
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, body, err
}

// MustRPC is RPC that fails on non-200 and decodes the JSON body into any.
func MustRPC(base, cmd string, args any) (any, error) {
	st, body, err := RPC(base, cmd, args)
	if err != nil {
		return nil, err
	}
	if st != 200 {
		return nil, fmt.Errorf("rpc %s: %d %s", cmd, st, body)
	}
	var v any
	if len(body) > 0 {
		if err := json.Unmarshal(body, &v); err != nil {
			return nil, fmt.Errorf("rpc %s: %w", cmd, err)
		}
	}
	return v, nil
}
