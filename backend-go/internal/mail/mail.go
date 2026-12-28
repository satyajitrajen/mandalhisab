// Package mail sends transactional email over an encrypted SMTP connection.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

type Message struct{ To, Subject, Text, HTML string }

type Sender interface {
	Send(context.Context, Message) error
}

type SMTP struct {
	Host, Port, Username, Password string
	From                           netmail.Address
}

func (s SMTP) Send(ctx context.Context, m Message) error {
	raw, err := s.render(m)
	if err != nil {
		return err
	}
	cfg := &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(s.Host, s.Port))
	if err != nil {
		return err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	if s.Port == "465" {
		conn = tls.Client(conn, cfg)
	}
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		return err
	}
	defer c.Close()
	if s.Port != "465" && !loopback(s.Host) {
		// Reset codes must never cross the network in plain text.
		if err = c.StartTLS(cfg); err != nil {
			return err
		}
	}
	if s.Username != "" {
		if err = c.Auth(smtp.PlainAuth("", s.Username, s.Password, s.Host)); err != nil {
			return errors.New("SMTP sign-in failed")
		}
	}
	if err = c.Mail(s.From.Address); err != nil {
		return err
	}
	if err = c.Rcpt(m.To); err != nil {
		return errors.New("SMTP server refused the recipient")
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err = w.Write(raw); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

func (s SMTP) render(m Message) ([]byte, error) {
	if strings.ContainsAny(m.To+m.Subject, "\r\n") {
		return nil, errors.New("invalid email header")
	}
	var b bytes.Buffer
	parts := multipart.NewWriter(&b)
	id := make([]byte, 16)
	rand.Read(id)
	_, domain, _ := strings.Cut(s.From.Address, "@")
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\nMIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=%s\r\n\r\n",
		s.From.String(), (&netmail.Address{Address: m.To}).String(), mime.BEncoding.Encode("utf-8", m.Subject),
		time.Now().Format(time.RFC1123Z), hex.EncodeToString(id), domain, parts.Boundary())
	for _, p := range []struct{ kind, body string }{{"text/plain", m.Text}, {"text/html", m.HTML}} {
		w, err := parts.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {p.kind + "; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, err
		}
		q := quotedprintable.NewWriter(w)
		if _, err = q.Write([]byte(p.body)); err != nil {
			return nil, err
		}
		if err = q.Close(); err != nil {
			return nil, err
		}
	}
	return b.Bytes(), parts.Close()
}
