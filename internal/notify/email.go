package notify

import (
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	// Port 587 is submission: clear text first, then STARTTLS (the frozen version used implicit
	// TLS there and could not send). Every other port is TLS from the first byte.
	startTLSPort = func(port int) bool { return port == 587 }
	tlsConfig    = func(host string) *tls.Config { return &tls.Config{ServerName: host} }
)

// loginAuth is AUTH LOGIN, for servers without PLAIN.
type loginAuth struct{ user, pass string }

func (a loginAuth) Start(*smtp.ServerInfo) (string, []byte, error) { return "LOGIN", nil, nil }

func (a loginAuth) Next(prompt []byte, more bool) ([]byte, error) {
	switch {
	case !more:
		return nil, nil
	case bytes.HasPrefix(bytes.ToLower(prompt), []byte("user")):
		return []byte(a.user), nil
	}
	return []byte(a.pass), nil
}

func message(from, to *mail.Address, title, body string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\n"+
		"Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n",
		from, to, mime.QEncoding.Encode("utf-8", title), time.Now().Format(time.RFC1123Z))
	w := quotedprintable.NewWriter(&b)
	_, _ = w.Write([]byte(body))
	_ = w.Close()
	return b.Bytes()
}

func sendEmail(c EmailCfg, title, body string) error {
	from, err := mail.ParseAddress(c.From)
	if err != nil {
		return fmt.Errorf("email from 非法: %w", err)
	}
	to, err := mail.ParseAddress(c.To)
	if err != nil {
		return fmt.Errorf("email to 非法: %w", err)
	}
	port := int(c.SMTPPort)
	if port == 0 {
		port = 587
	}
	if err := submitMail(c, port, from, to, message(from, to, title, body)); err != nil {
		return fmt.Errorf("email send: %w", err)
	}
	return nil
}

func submitMail(c EmailCfg, port int, from, to *mail.Address, data []byte) error {
	dialer := &net.Dialer{Timeout: 60 * time.Second}
	conn, err := dialer.Dial("tcp", net.JoinHostPort(c.SMTPHost, strconv.Itoa(port)))
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(60 * time.Second))
	clear := startTLSPort(port)
	if !clear {
		conn = tls.Client(conn, tlsConfig(c.SMTPHost))
	}
	s, err := smtp.NewClient(conn, c.SMTPHost)
	if err != nil {
		return err
	}
	if clear {
		// Required: credentials and mail never go out in clear text.
		if ok, _ := s.Extension("STARTTLS"); !ok {
			return errors.New("server does not offer STARTTLS")
		}
		if err := s.StartTLS(tlsConfig(c.SMTPHost)); err != nil {
			return err
		}
	}
	if c.Username != "" {
		var auth smtp.Auth = loginAuth{c.Username, c.Password}
		if _, offered := s.Extension("AUTH"); slices.Contains(strings.Fields(offered), "PLAIN") {
			auth = smtp.PlainAuth("", c.Username, c.Password, c.SMTPHost)
		}
		// net/smtp only sees TLS it started itself; the implicit TLS client needs no check.
		if !clear {
			auth = overTLS{auth}
		}
		if err := s.Auth(auth); err != nil {
			return err
		}
	}
	if err := s.Mail(from.Address); err != nil {
		return err
	}
	if err := s.Rcpt(to.Address); err != nil {
		return err
	}
	w, err := s.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	_ = s.Quit()
	return nil
}

// overTLS tells the wrapped mechanism that the connection is encrypted.
type overTLS struct{ smtp.Auth }

func (a overTLS) Start(info *smtp.ServerInfo) (string, []byte, error) {
	secure := *info
	secure.TLS = true
	return a.Auth.Start(&secure)
}
