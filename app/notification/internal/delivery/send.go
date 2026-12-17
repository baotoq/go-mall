// Package delivery contains opt-in channels. Neither event payloads nor
// storefront requests can set a destination or turn on external delivery.
package delivery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"

	"gomall/app/notification/internal/biz"
)

type Sender struct {
	host, addr, sender, user, password string
	addresses                          map[string]string
	endpoint, secret                   string
}

func New(email, webhook bool, secrets map[string]string) (*Sender, error) {
	s := &Sender{}
	if email {
		s.addr = secrets["NOTIFICATION_SMTP_ADDR"]
		host, port, err := net.SplitHostPort(s.addr)
		s.host = host
		s.user = secrets["NOTIFICATION_SMTP_USER"]
		s.password = secrets["NOTIFICATION_SMTP_PASSWORD"]
		s.sender = secrets["NOTIFICATION_SMTP_FROM"]
		if err != nil || host == "" || port == "" || s.user == "" || s.password == "" || !validAddress(s.sender) || json.Unmarshal([]byte(secrets["NOTIFICATION_RECIPIENTS_JSON"]), &s.addresses) != nil || len(s.addresses) == 0 {
			return nil, errors.New("invalid notification SMTP configuration")
		}
		for _, addr := range s.addresses {
			if !validAddress(addr) {
				return nil, errors.New("invalid notification recipient")
			}
		}
	}
	if webhook {
		s.endpoint = secrets["NOTIFICATION_WEBHOOK_URL"]
		s.secret = secrets["NOTIFICATION_WEBHOOK_SECRET"]
		u, err := url.Parse(s.endpoint)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(s.secret) < 32 {
			return nil, errors.New("HTTPS and a webhook signing secret are required")
		}
	}
	return s, nil
}

func validAddress(value string) bool {
	a, err := mail.ParseAddress(value)
	return err == nil && a.Address == value && !strings.ContainsAny(value, "\r\n")
}

func (s *Sender) Send(ctx context.Context, d biz.Delivery) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	switch d.Channel {
	case "webhook":
		if s.endpoint == "" {
			return errors.New("webhook disabled")
		}
		return s.post(ctx, d)
	case "email":
		addr, ok := s.addresses[d.UserID]
		if !ok {
			return errors.New("no configured recipient")
		}
		return s.email(ctx, addr, d)
	default:
		return errors.New("unsupported notification channel")
	}
}

func (s *Sender) post(ctx context.Context, d biz.Delivery) error {
	body, err := json.Marshal(d.Notice)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	sig := hmac.New(sha256.New, []byte(s.secret))
	sig.Write(body)
	req.Header.Set("X-GoMall-Signature", "sha256="+hex.EncodeToString(sig.Sum(nil)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", d.ID)
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return errors.New("notification webhook rejected request")
	}
	return nil
}

func (s *Sender) email(ctx context.Context, to string, d biz.Delivery) error {
	dialer := tls.Dialer{Config: &tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}}
	conn, err := dialer.DialContext(ctx, "tcp", s.addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	c, err := smtp.NewClient(conn, s.host)
	if err != nil {
		return err
	}
	defer c.Close()
	if err = c.Auth(smtp.PlainAuth("", s.user, s.password, s.host)); err != nil {
		return err
	}
	if err = c.Mail(s.sender); err != nil {
		return err
	}
	if err = c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMessage-ID: <%s@gomall.local>\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n", s.sender, to, mime.QEncoding.Encode("UTF-8", d.Notice.Title), d.ID, d.Notice.Body)
	if err != nil {
		return err
	}
	return w.Close()
}
