package notify

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"noteapp/internal/platform/config"
)

const smtpSendTimeout = 20 * time.Second

const (
	KindConnect   = "connect"
	KindTLS       = "tls"
	KindAuth      = "auth"
	KindRecipient = "recipient"
	KindTimeout   = "timeout"
	KindOther     = "other"
)

// SendError classifies an SMTP failure without exposing credentials.
type SendError struct {
	Kind string
	Err  error
}

func (e *SendError) Error() string {
	return fmt.Sprintf("smtp %s: %v", e.Kind, e.Err)
}

func (e *SendError) Unwrap() error { return e.Err }

type SMTPSender struct {
	config    config.SMTP
	tlsConfig *tls.Config
}

func NewSMTPSender(c config.SMTP) *SMTPSender { return &SMTPSender{config: c} }

func classify(err error, fallback string) error {
	if err == nil {
		return nil
	}
	var sendErr *SendError
	if errors.As(err, &sendErr) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &SendError{Kind: KindTimeout, Err: err}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &SendError{Kind: KindTimeout, Err: err}
	}
	return &SendError{Kind: fallback, Err: err}
}

func smtpCodeKind(err error, fallback string) string {
	var tErr *textproto.Error
	if errors.As(err, &tErr) && tErr.Code >= 500 && tErr.Code < 600 {
		return fallback
	}
	return fallback
}

func sanitizeError(err error, password string) error {
	if err == nil || password == "" {
		return err
	}
	msg := err.Error()
	if !strings.Contains(msg, password) {
		return err
	}
	return errors.New(strings.ReplaceAll(msg, password, "[REDACTED]"))
}

func (s *SMTPSender) sendErr(kind string, err error) error {
	return &SendError{Kind: kind, Err: sanitizeError(err, s.config.Password)}
}

func (s *SMTPSender) Send(ctx context.Context, m Message) error {
	c := s.config
	if c.Host == "" {
		return s.sendErr(KindConnect, errors.New("SMTP host is not configured"))
	}
	ctx, cancel := context.WithTimeout(ctx, smtpSendTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	host := c.Host
	port := c.Port
	if port == 0 {
		port = 465
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	security := c.Security
	if security == "" {
		security = "auto"
	}
	implicitTLS := security == "tls" || (security == "auto" && port == 465)

	tlsCfg := &tls.Config{ServerName: host}
	if s.tlsConfig != nil {
		tlsCfg = s.tlsConfig.Clone()
		if tlsCfg.ServerName == "" {
			tlsCfg.ServerName = host
		}
	}

	var conn net.Conn
	var err error
	if implicitTLS {
		dialer := &tls.Dialer{NetDialer: &net.Dialer{Timeout: time.Until(deadline)}, Config: tlsCfg}
		conn, err = dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			if isTimeout(err) {
				return s.sendErr(KindTimeout, err)
			}
			if isTLSError(err) {
				return s.sendErr(KindTLS, err)
			}
			return s.sendErr(KindConnect, err)
		}
	} else {
		dialer := &net.Dialer{Timeout: time.Until(deadline)}
		conn, err = dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			if isTimeout(err) {
				return s.sendErr(KindTimeout, err)
			}
			return s.sendErr(KindConnect, err)
		}
	}
	defer conn.Close()
	if err = conn.SetDeadline(deadline); err != nil {
		return s.sendErr(KindConnect, err)
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		if isTimeout(err) {
			return s.sendErr(KindTimeout, err)
		}
		if isTLSError(err) {
			return s.sendErr(KindTLS, err)
		}
		return s.sendErr(KindConnect, err)
	}
	defer client.Close()
	if !implicitTLS && security != "auto" && security != "starttls" {
		return s.sendErr(KindOther, fmt.Errorf("unsupported SMTP security %q", security))
	}
	if !implicitTLS {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err = client.StartTLS(tlsCfg); err != nil {
				if isTimeout(err) {
					return s.sendErr(KindTimeout, err)
				}
				return s.sendErr(KindTLS, err)
			}
		} else if security == "starttls" {
			return s.sendErr(KindTLS, errors.New("SMTP server does not support STARTTLS"))
		}
	}
	if c.Username != "" {
		auth := smtp.PlainAuth("", c.Username, c.Password, host)
		if err = client.Auth(auth); err != nil {
			if isTimeout(err) {
				return s.sendErr(KindTimeout, err)
			}
			return s.sendErr(KindAuth, err)
		}
	}
	from := fromAddress(c.From)
	if err = client.Mail(from); err != nil {
		if isTimeout(err) {
			return s.sendErr(KindTimeout, err)
		}
		return s.sendErr(smtpCodeKind(err, KindOther), err)
	}
	rcpts := m.To
	if len(rcpts) == 0 {
		rcpts = c.To
	}
	for _, to := range rcpts {
		if err = client.Rcpt(to); err != nil {
			if isTimeout(err) {
				return s.sendErr(KindTimeout, err)
			}
			return s.sendErr(KindRecipient, err)
		}
	}
	w, err := client.Data()
	if err != nil {
		if isTimeout(err) {
			return s.sendErr(KindTimeout, err)
		}
		return s.sendErr(KindOther, err)
	}
	if _, err = w.Write(buildMessage(c.From, m)); err != nil {
		return classify(sanitizeError(err, c.Password), KindOther)
	}
	if err = w.Close(); err != nil {
		if isTimeout(err) {
			return s.sendErr(KindTimeout, err)
		}
		return s.sendErr(KindOther, err)
	}
	if err = client.Quit(); err != nil {
		// Some servers close the connection right after accepting DATA.
		if isTimeout(err) {
			return s.sendErr(KindTimeout, err)
		}
	}
	return nil
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func isTLSError(err error) bool {
	if err == nil {
		return false
	}
	var recordErr tls.RecordHeaderError
	if errors.As(err, &recordErr) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "tls:") || strings.Contains(msg, "certificate")
}

func fromAddress(raw string) string {
	if addr, err := mail.ParseAddress(raw); err == nil {
		return addr.Address
	}
	return raw
}

func buildMessage(from string, m Message) []byte {
	if from == "" {
		from = "Nestory"
	}
	subject := mime.BEncoding.Encode("utf-8", m.Subject)
	body := base64.StdEncoding.EncodeToString([]byte(m.Body))
	var wrapped strings.Builder
	for len(body) > 76 {
		wrapped.WriteString(body[:76])
		wrapped.WriteString("\r\n")
		body = body[76:]
	}
	wrapped.WriteString(body)
	var b strings.Builder
	b.WriteString("From: " + from + "\r\n")
	b.WriteString("To: " + strings.Join(m.To, ", ") + "\r\n")
	b.WriteString("Subject: " + subject + "\r\n")
	b.WriteString("Date: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n")
	b.WriteString("\r\n")
	b.WriteString(wrapped.String())
	b.WriteString("\r\n")
	return []byte(b.String())
}

// MaskAddress hides most of a recipient's local part, e.g. me@qq.com -> m***@qq.com.
func MaskAddress(address string) string {
	a := strings.TrimSpace(address)
	if a == "" {
		return ""
	}
	if parsed, err := mail.ParseAddress(a); err == nil {
		a = parsed.Address
	}
	at := strings.LastIndex(a, "@")
	if at <= 0 {
		runes := []rune(a)
		if len(runes) == 0 {
			return ""
		}
		return string(runes[0]) + "***"
	}
	local := []rune(a[:at])
	if len(local) == 0 {
		return "***" + a[at:]
	}
	return string(local[0]) + "***" + a[at:]
}
