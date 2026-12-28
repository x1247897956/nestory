package notify

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"mime"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"noteapp/internal/platform/config"
)

func testCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

type fakeSMTPServer struct {
	t           *testing.T
	ln          net.Listener
	cert        tls.Certificate
	implicitTLS bool
	authFail    bool
	rcptFail    bool

	mu            sync.Mutex
	captured      []byte
	authSeen      bool
	startTLSSeen  bool
	connectedOnce chan struct{}
}

func startFakeSMTP(t *testing.T, implicitTLS, authFail, rcptFail bool) *fakeSMTPServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSMTPServer{t: t, ln: ln, cert: testCertificate(t), implicitTLS: implicitTLS, authFail: authFail, rcptFail: rcptFail}
	t.Cleanup(func() { ln.Close() })
	go s.serve()
	return s
}

func (s *fakeSMTPServer) port() int { return s.ln.Addr().(*net.TCPAddr).Port }

func (s *fakeSMTPServer) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *fakeSMTPServer) handle(conn net.Conn) {
	defer conn.Close()
	if s.implicitTLS {
		tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{s.cert}})
		if err := tlsConn.Handshake(); err != nil {
			return
		}
		conn = tlsConn
	}
	r := bufio.NewReader(conn)
	write := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	write("220 localhost ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"):
			write("250-localhost")
			write("250-STARTTLS")
			write("250 AUTH PLAIN")
		case strings.HasPrefix(upper, "HELO"):
			write("250 localhost")
		case upper == "STARTTLS":
			write("220 2.0.0 Ready to start TLS")
			tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{s.cert}})
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			s.mu.Lock()
			s.startTLSSeen = true
			s.mu.Unlock()
			conn = tlsConn
			r = bufio.NewReader(conn)
		case strings.HasPrefix(upper, "AUTH"):
			parts := strings.Fields(line)
			var resp string
			if len(parts) >= 3 {
				resp = parts[2]
			} else {
				write("334 ")
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				resp = strings.TrimSpace(l)
			}
			decoded, _ := base64.StdEncoding.DecodeString(resp)
			if s.authFail {
				write("535 5.7.8 authentication failed")
				continue
			}
			if !strings.Contains(string(decoded), "user") || !strings.Contains(string(decoded), "secret") {
				write("535 5.7.8 bad credentials")
				continue
			}
			s.mu.Lock()
			s.authSeen = true
			s.mu.Unlock()
			write("235 2.7.0 Authentication successful")
		case strings.HasPrefix(upper, "MAIL FROM"):
			write("250 OK")
		case strings.HasPrefix(upper, "RCPT TO"):
			if s.rcptFail {
				write("550 5.1.1 mailbox unavailable")
			} else {
				write("250 OK")
			}
		case upper == "DATA":
			write("354 End data with <CR><LF>.<CR><LF>")
			var buf bytes.Buffer
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" || l == ".\n" {
					break
				}
				if strings.HasPrefix(l, "..") {
					l = l[1:]
				}
				buf.WriteString(l)
			}
			s.mu.Lock()
			s.captured = buf.Bytes()
			s.mu.Unlock()
			write("250 OK queued")
		case upper == "QUIT":
			write("221 Bye")
			return
		case upper == "RSET" || upper == "NOOP":
			write("250 OK")
		default:
			write("500 unknown command")
		}
	}
}

func (s *fakeSMTPServer) snapshot() (captured []byte, authSeen, startTLSSeen bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.captured...), s.authSeen, s.startTLSSeen
}

func decodeMessage(t *testing.T, raw []byte) (headers map[string]string, body string) {
	t.Helper()
	text := string(raw)
	idx := strings.Index(text, "\r\n\r\n")
	if idx < 0 {
		t.Fatalf("missing header separator: %q", text)
	}
	headers = map[string]string{}
	for _, line := range strings.Split(text[:idx], "\r\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) == 2 {
			headers[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
		}
	}
	var b strings.Builder
	for _, line := range strings.Split(text[idx+4:], "\r\n") {
		if line == "" {
			continue
		}
		chunk, err := base64.StdEncoding.DecodeString(line)
		if err != nil {
			t.Fatalf("body not base64: %v (%q)", err, line)
		}
		b.Write(chunk)
	}
	return headers, b.String()
}

func newTestSender(port int, security string) *SMTPSender {
	sender := NewSMTPSender(config.SMTP{
		Host:     "127.0.0.1",
		Port:     port,
		Username: "user",
		Password: "secret",
		From:     "Nestory <me@qq.com>",
		Security: security,
		To:       []string{"me@qq.com"},
	})
	sender.tlsConfig = &tls.Config{InsecureSkipVerify: true}
	return sender
}

func TestSMTPSendPlainSTARTTLS(t *testing.T) {
	server := startFakeSMTP(t, false, false, false)
	sender := newTestSender(server.port(), "starttls")
	err := sender.Send(context.Background(), Message{To: []string{"me@qq.com"}, Subject: "测试主题", Body: "你好，世界"})
	if err != nil {
		t.Fatal(err)
	}
	raw, authSeen, startTLSSeen := server.snapshot()
	if !authSeen || !startTLSSeen {
		t.Fatalf("auth=%v starttls=%v", authSeen, startTLSSeen)
	}
	headers, body := decodeMessage(t, raw)
	if headers["Content-Type"] != "text/plain; charset=utf-8" {
		t.Fatalf("content type = %q", headers["Content-Type"])
	}
	subject := headers["Subject"]
	if !strings.HasPrefix(subject, "=?utf-8?b?") {
		t.Fatalf("subject encoding = %q", subject)
	}
	decodedSubject, err := new(mime.WordDecoder).DecodeHeader(subject)
	if err != nil || decodedSubject != "测试主题" {
		t.Fatalf("decoded subject = %q err %v", decodedSubject, err)
	}
	if body != "你好，世界" {
		t.Fatalf("body = %q", body)
	}
}

func TestSMTPImplicitTLS(t *testing.T) {
	server := startFakeSMTP(t, true, false, false)
	sender := newTestSender(server.port(), "tls")
	err := sender.Send(context.Background(), Message{To: []string{"me@qq.com"}, Subject: "加密邮件", Body: "正文"})
	if err != nil {
		t.Fatal(err)
	}
	raw, authSeen, _ := server.snapshot()
	if !authSeen {
		t.Fatal("auth not observed")
	}
	headers, body := decodeMessage(t, raw)
	if decoded, _ := new(mime.WordDecoder).DecodeHeader(headers["Subject"]); decoded != "加密邮件" || body != "正文" {
		t.Fatalf("subject=%q body=%q", headers["Subject"], body)
	}
}

func TestSMTPAuthFailureKind(t *testing.T) {
	server := startFakeSMTP(t, false, true, false)
	sender := newTestSender(server.port(), "starttls")
	err := sender.Send(context.Background(), Message{To: []string{"me@qq.com"}, Subject: "x", Body: "y"})
	var se *SendError
	if !errors.As(err, &se) || se.Kind != KindAuth {
		t.Fatalf("err = %v (%T)", err, err)
	}
	if strings.Contains(err.Error(), "secret") {
		t.Fatalf("password leaked in error: %v", err)
	}
}

func TestSMTPRecipientFailureKind(t *testing.T) {
	server := startFakeSMTP(t, false, false, true)
	sender := newTestSender(server.port(), "starttls")
	err := sender.Send(context.Background(), Message{To: []string{"me@qq.com"}, Subject: "x", Body: "y"})
	var se *SendError
	if !errors.As(err, &se) || se.Kind != KindRecipient {
		t.Fatalf("err = %v", err)
	}
}

func TestSMTPConnectFailureKind(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	sender := newTestSender(port, "starttls")
	err = sender.Send(context.Background(), Message{To: []string{"me@qq.com"}, Subject: "x", Body: "y"})
	var se *SendError
	if !errors.As(err, &se) || se.Kind != KindConnect {
		t.Fatalf("err = %v", err)
	}
}

func TestSMTPTLSFailureKind(t *testing.T) {
	server := startFakeSMTP(t, false, false, false)
	sender := newTestSender(server.port(), "tls")
	err := sender.Send(context.Background(), Message{To: []string{"me@qq.com"}, Subject: "x", Body: "y"})
	var se *SendError
	if !errors.As(err, &se) || se.Kind != KindTLS {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildMessageLineLengths(t *testing.T) {
	raw := string(buildMessage("me@qq.com", Message{To: []string{"me@qq.com"}, Subject: "长主题", Body: strings.Repeat("长文本", 200)}))
	idx := strings.Index(raw, "\r\n\r\n")
	if idx < 0 {
		t.Fatal("no separator")
	}
	for _, line := range strings.Split(raw[idx+4:], "\r\n") {
		if len(line) > 76 {
			t.Fatalf("line too long: %d", len(line))
		}
	}
	if !strings.Contains(raw, fmt.Sprintf("%s\r\n", "From: me@qq.com")) {
		t.Fatalf("missing From header: %q", raw[:100])
	}
}
