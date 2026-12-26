package proxy

// Outbound proxy (issue #64): which calls go through the configured HTTP / SOCKS5 proxy, and the
// clients that do it. Port of Rust gateway/http_client.rs::{should_use_proxy, build_http_client}
// and aidog_db ProxyClientSettings.

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/router"
)

// defaultNoProxy is Rust DEFAULT_NO_PROXY, used while no_proxy is blank.
const defaultNoProxy = "localhost,127.0.0.1,::1,0.0.0.0,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,169.254.0.0/16,fe80::/10,.local,.internal,.cn,aliyuncs.com,deepseek.com,volces.com,bigmodel.cn,kimi.com,moonshot.cn,moonshot.ai,minimaxi.com,minimax.io,modelscope.cn,baidubce.com,sensenova.cn,sensenova.ai,siliconflow.cn,siliconflow.com,stepfun.com,stepfun.ai,xiaomimimo.com,z.ai,compshare.cn,modelverse.cn"

// proxyClient is setting proxy/proxy_client.
type proxyClient struct {
	OthersEnabled bool   `json:"others_enabled"`
	Type          string `json:"proxy_type"`
	Host          string `json:"host"`
	Port          uint16 `json:"port"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	DNSOverProxy  bool   `json:"dns_over_proxy"`
	NoProxy       string `json:"no_proxy"`
}

func defaultProxyClient() proxyClient {
	return proxyClient{Type: "socks5", Port: 7890, DNSOverProxy: true}
}

// loadProxyClient reads the setting; a value that does not decode as a whole is the default.
func loadProxyClient(d *db.DB) proxyClient {
	p := defaultProxyClient()
	raw, ok := router.RawSetting(d, "proxy", "proxy_client")
	if !ok {
		return p
	}
	if json.Unmarshal([]byte(raw), &p) != nil {
		return defaultProxyClient()
	}
	return p
}

func (p proxyClient) noProxy() string {
	if strings.TrimSpace(p.NoProxy) == "" {
		return defaultNoProxy
	}
	return p.NoProxy
}

// scheme is the proxy URL scheme: socks5h resolves names on the proxy.
func (p proxyClient) scheme() string {
	switch {
	case p.Type == "socks5" && p.DNSOverProxy:
		return "socks5h"
	case p.Type == "socks5", p.Type == "https":
		return p.Type
	}
	return "http"
}

// platformProxyEnabled is extra.proxy_enabled; nil when blank, absent or not JSON.
func platformProxyEnabled(extra string) *bool {
	if strings.TrimSpace(extra) == "" {
		return nil
	}
	var v map[string]any
	if json.Unmarshal([]byte(extra), &v) != nil {
		return nil
	}
	b, ok := v["proxy_enabled"].(bool)
	if !ok {
		return nil
	}
	return &b
}

// shouldUseProxy: no proxy host means direct. A platform call uses the proxy only when its
// extra.proxy_enabled is true; any other call follows others_enabled.
func shouldUseProxy(p proxyClient, platformExtra *string) bool {
	if strings.TrimSpace(p.Host) == "" {
		return false
	}
	if platformExtra != nil {
		on := platformProxyEnabled(*platformExtra)
		return on != nil && *on
	}
	return p.OthersEnabled
}

// noProxyList matches hosts as reqwest NoProxy::from_string does.
type noProxyList struct {
	nets    []netip.Prefix
	ips     []netip.Addr
	domains []string
}

func parseNoProxy(s string) noProxyList {
	var l noProxyList
	for _, e := range strings.Split(s, ",") {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if n, err := netip.ParsePrefix(e); err == nil {
			l.nets = append(l.nets, n)
		} else if a, err := netip.ParseAddr(e); err == nil {
			l.ips = append(l.ips, a)
		} else {
			l.domains = append(l.domains, e)
		}
	}
	return l
}

func (l noProxyList) contains(host string) bool {
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if a, err := netip.ParseAddr(host); err == nil {
		for _, n := range l.nets {
			if n.Contains(a) {
				return true
			}
		}
		for _, ip := range l.ips {
			if ip == a {
				return true
			}
		}
		return false
	}
	for _, d := range l.domains {
		switch {
		case d == host || strings.TrimPrefix(d, ".") == host && strings.HasPrefix(d, "."):
			return true
		case strings.HasSuffix(host, d):
			if strings.HasPrefix(d, ".") || host[len(host)-len(d)-1] == '.' {
				return true
			}
		case d == "*":
			return true
		}
	}
	return false
}

// clientKey is what a client is built from; any change needs a new client.
func (p proxyClient) clientKey(use bool) string {
	if !use {
		return ""
	}
	return fmt.Sprintf("%s://%s:%d#%s#%s#%v#%s", p.Type, p.Host, p.Port, p.Username, p.Password, p.DNSOverProxy, p.noProxy())
}

func newTransport() *http.Transport {
	return &http.Transport{
		// Compression is negotiated by hand so the client's Accept-Encoding passes through.
		DisableCompression:  true,
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: 10 * time.Second,
		MaxIdleConnsPerHost: 64,
		IdleConnTimeout:     90 * time.Second,
		DialContext:         dialDirect,
	}
}

func dialDirect(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := net.Dialer{KeepAlive: 30 * time.Second}
	dialer.Timeout, _ = ctx.Value(connectTimeout{}).(time.Duration)
	return dialer.DialContext(ctx, network, addr)
}

// proxyTransport sends through p, except to hosts on its no_proxy list.
func proxyTransport(p proxyClient) *http.Transport {
	t := newTransport()
	skip := parseNoProxy(p.noProxy())
	proxyAddr := net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port)))
	if strings.HasPrefix(p.scheme(), "socks5") {
		remoteDNS := p.scheme() == "socks5h"
		t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, _ := net.SplitHostPort(addr)
			if skip.contains(host) {
				return dialDirect(ctx, network, addr)
			}
			return socks5Dial(ctx, proxyAddr, p.Username, p.Password, remoteDNS, addr)
		}
		return t
	}
	u := &url.URL{Scheme: p.scheme(), Host: proxyAddr}
	if p.Username != "" {
		u.User = url.UserPassword(p.Username, p.Password)
	}
	t.Proxy = func(r *http.Request) (*url.URL, error) {
		if skip.contains(r.URL.Hostname()) {
			return nil, nil
		}
		return u, nil
	}
	return t
}

// clientFor is the client of one outbound call: platformExtra is the platform row's extra for a
// platform call, nil for any other call.
func (s *Server) clientFor(platformExtra *string) *http.Client {
	p := loadProxyClient(s.d)
	use := shouldUseProxy(p, platformExtra)
	key := p.clientKey(use)
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.clients[key]; ok {
		return c
	}
	t := newTransport()
	if use {
		t = proxyTransport(p)
	}
	c := &http.Client{Transport: t}
	if len(s.clients) >= 16 {
		clear(s.clients) // shortcut: Rust evicts the least recently used of 16; settings rarely change
	}
	s.clients[key] = c
	return c
}

func init() { plugin.HTTPClient, plugin.ModelHeaders = OutboundClient, ModelListHeaders }

// OutboundClient is the client of command-side calls (plugin downloads, model lists): 30 s, no redirects.
func OutboundClient(d *db.DB, platformExtra *string) *http.Client {
	c := (&Server{d: d, clients: map[string]*http.Client{}}).clientFor(platformExtra)
	return &http.Client{Transport: c.Transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// NonPlatformClient is the client of outbound calls that belong to no platform (webhooks).
func NonPlatformClient(d *db.DB) *http.Client {
	if p := loadProxyClient(d); shouldUseProxy(p, nil) {
		return &http.Client{Transport: proxyTransport(p)}
	}
	return directClient
}

// directClient ignores the proxy environment variables: "use proxy" off means direct, as Rust's no_proxy() client.
var directClient = func() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	return &http.Client{Transport: t}
}()

// socks5Dial opens a CONNECT tunnel through a SOCKS5 proxy (RFC 1928, user/password RFC 1929).
func socks5Dial(ctx context.Context, proxyAddr, user, pass string, remoteDNS bool, target string) (net.Conn, error) {
	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil, err
	}
	var addr []byte
	if ip, err := netip.ParseAddr(host); err == nil {
		addr = ipAddr(ip)
	} else if remoteDNS {
		addr = append([]byte{3, byte(len(host))}, host...)
	} else {
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(ips) == 0 {
			return nil, fmt.Errorf("resolve %s: %w", host, err)
		}
		addr = ipAddr(ips[0])
	}
	conn, err := dialDirect(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if err := socks5Handshake(conn, user, pass, addr, port); err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func ipAddr(ip netip.Addr) []byte {
	ip = ip.Unmap()
	if ip.Is4() {
		b := ip.As4()
		return append([]byte{1}, b[:]...)
	}
	b := ip.As16()
	return append([]byte{4}, b[:]...)
}

func socks5Handshake(c net.Conn, user, pass string, addr []byte, port int) error {
	methods := []byte{0}
	if user != "" {
		methods = []byte{0, 2}
	}
	if _, err := c.Write(append([]byte{5, byte(len(methods))}, methods...)); err != nil {
		return err
	}
	var reply [2]byte
	if _, err := io.ReadFull(c, reply[:]); err != nil {
		return err
	}
	switch {
	case reply[0] != 5:
		return errors.New("socks5: bad version")
	case reply[1] == 2:
		msg := append([]byte{1, byte(len(user))}, user...)
		msg = append(append(msg, byte(len(pass))), pass...)
		if _, err := c.Write(msg); err != nil {
			return err
		}
		if _, err := io.ReadFull(c, reply[:]); err != nil {
			return err
		}
		if reply[1] != 0 {
			return errors.New("socks5: authentication failed")
		}
	case reply[1] != 0:
		return errors.New("socks5: no acceptable authentication method")
	}
	req := append([]byte{5, 1, 0}, addr...)
	req = binary.BigEndian.AppendUint16(req, uint16(port))
	if _, err := c.Write(req); err != nil {
		return err
	}
	var head [4]byte
	if _, err := io.ReadFull(c, head[:]); err != nil {
		return err
	}
	if head[1] != 0 {
		return fmt.Errorf("socks5: connect failed (reply %d)", head[1])
	}
	skip := 0
	switch head[3] {
	case 1:
		skip = 4
	case 4:
		skip = 16
	case 3:
		var n [1]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			return err
		}
		skip = int(n[0])
	}
	_, err := io.ReadFull(c, make([]byte, skip+2))
	return err
}

// SystemClient is the client of a call that belongs to no platform (build_http_client_system).
func SystemClient(d *db.DB) *http.Client {
	s := &Server{d: d, clients: map[string]*http.Client{}}
	return s.clientFor(nil)
}
