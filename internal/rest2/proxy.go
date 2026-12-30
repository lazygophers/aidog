package rest2

import (
	"errors"
	"net"
	"net/http"
	"strconv"
	"sync"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/logquery"
)

// Listener is the gateway's listening socket, which proxy_stop and proxy_set_bind_lan replace.
// Closing it keeps the open connections, so the command that asked still gets its answer.
type Listener struct {
	Server *http.Server
	// Failed receives the error of a Serve that ended although nobody closed the socket.
	Failed chan error

	mu  sync.Mutex
	lis net.Listener
}

// Gateway is the running kernel's listener, nil outside the kernel.
var Gateway *Listener

// NewListener wraps server.
func NewListener(server *http.Server) *Listener {
	return &Listener{Server: server, Failed: make(chan error, 1)}
}

// Start listens on port, on every interface when lan is set.
func (l *Listener) Start(port uint16, lan bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lis != nil {
		return errors.New("proxy already running")
	}
	host := "127.0.0.1"
	if lan {
		host = "0.0.0.0"
	}
	lis, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))))
	if err != nil {
		return err
	}
	l.lis = lis
	logquery.MarkStarted(int(port))
	go func() {
		defer applog.Task()()
		if err := l.Server.Serve(lis); !errors.Is(err, net.ErrClosed) && !errors.Is(err, http.ErrServerClosed) {
			l.Failed <- err
		}
	}()
	return nil
}

// Stop closes the listening socket; stopping a stopped proxy does nothing.
func (l *Listener) Stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lis != nil {
		_ = l.lis.Close()
		l.lis = nil
		logquery.MarkStarted(0)
	}
}

// Running reports whether the socket is open.
func (l *Listener) Running() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lis != nil
}

// Addr is the listening address, "" while stopped.
func (l *Listener) Addr() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lis == nil {
		return ""
	}
	return l.lis.Addr().String()
}

// ProxyRunning is proxy_status. Without a listener (tests) the proxy serving the call is running.
func ProxyRunning() bool { return Gateway == nil || Gateway.Running() }
