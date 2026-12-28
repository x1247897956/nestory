package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"noteapp/internal/notify"
	"noteapp/internal/platform/config"
	"noteapp/internal/platform/database"
)

type appSender struct {
	mu       sync.Mutex
	messages []notify.Message
	err      error
}

func (s *appSender) Send(_ context.Context, m notify.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = append(s.messages, m)
	return s.err
}

func (s *appSender) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.messages)
}

func appTestHandler(t *testing.T, c config.Config, sender notify.Sender, now func() time.Time) http.Handler {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if c.Timezone == "" {
		c.Timezone = "Asia/Shanghai"
	}
	if len(c.AllowedHosts) == 0 {
		c.AllowedHosts = []string{"example.com", "localhost", "127.0.0.1", "::1"}
	}
	return newWithDeps(db, c, sender, now)
}

func appRequest(t *testing.T, h http.Handler, method, path string, body any, want int) map[string]any {
	t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: want %d got %d: %s", method, path, want, w.Code, w.Body.String())
	}
	var out map[string]any
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func smtpConfig() config.SMTP {
	return config.SMTP{Host: "smtp.qq.com", Port: 465, Username: "me@qq.com", Password: "secret-password", From: "Nestory <me@qq.com>", Security: "auto", To: []string{"me@qq.com"}}
}

func TestConfigNotificationsDisabled(t *testing.T) {
	sender := &appSender{}
	h := appTestHandler(t, config.Config{}, sender, nil)
	got := appRequest(t, h, "GET", "/config", nil, 200)
	n, ok := got["notifications"].(map[string]any)
	if !ok || n["enabled"] != false {
		t.Fatalf("notifications = %#v", got["notifications"])
	}
	list, ok := n["recipients"].([]any)
	if !ok || len(list) != 0 {
		t.Fatalf("recipients = %#v", n["recipients"])
	}
}

func TestConfigNotificationsMasked(t *testing.T) {
	sender := &appSender{}
	h := appTestHandler(t, config.Config{SMTP: smtpConfig()}, sender, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/config", nil))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	if strings.Contains(w.Body.String(), "secret-password") {
		t.Fatal("password leaked in config response")
	}
	var out struct {
		Notifications struct {
			Enabled    bool     `json:"enabled"`
			Recipients []string `json:"recipients"`
		} `json:"notifications"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Notifications.Enabled || len(out.Notifications.Recipients) != 1 || out.Notifications.Recipients[0] != "m***@qq.com" {
		t.Fatalf("notifications = %+v", out.Notifications)
	}
}

func TestNotificationTestNotConfigured(t *testing.T) {
	sender := &appSender{}
	h := appTestHandler(t, config.Config{}, sender, nil)
	got := appRequest(t, h, "POST", "/notifications/test", nil, 409)
	errObj := got["error"].(map[string]any)
	if errObj["code"] != "conflict" {
		t.Fatalf("error = %#v", errObj)
	}
	if sender.count() != 0 {
		t.Fatal("sender called when disabled")
	}
}

func TestNotificationTestSendsAndRateLimits(t *testing.T) {
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	sender := &appSender{}
	h := appTestHandler(t, config.Config{SMTP: smtpConfig()}, sender, func() time.Time { return now })
	got := appRequest(t, h, "POST", "/notifications/test", nil, 200)
	if got["status"] != "sent" {
		t.Fatalf("response = %#v", got)
	}
	if sender.count() != 1 {
		t.Fatal(sender.count())
	}
	m := sender.messages[0]
	if m.Subject != "[Nestory] 测试邮件" || !strings.Contains(m.Body, "Asia/Shanghai") || !strings.Contains(m.Body, "2026-12-28") {
		t.Fatalf("message = %+v", m)
	}
	got = appRequest(t, h, "POST", "/notifications/test", nil, 429)
	if got["error"].(map[string]any)["code"] != "rate_limited" {
		t.Fatalf("rate limit = %#v", got)
	}
	now = now.Add(30 * time.Second)
	appRequest(t, h, "POST", "/notifications/test", nil, 200)
	if sender.count() != 2 {
		t.Fatal(sender.count())
	}
}

func TestNotificationTestSMTPError(t *testing.T) {
	sender := &appSender{err: &notify.SendError{Kind: notify.KindAuth, Err: errors.New("535 bad password=secret-password")}}
	h := appTestHandler(t, config.Config{SMTP: smtpConfig()}, sender, nil)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/v1/notifications/test", nil)
	h.ServeHTTP(w, r)
	if w.Code != 502 {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "secret-password") {
		t.Fatal("password leaked")
	}
	var out struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Error.Code != "smtp_auth" || out.Error.Message != "SMTP 认证失败，请检查用户名和授权码" {
		t.Fatalf("error = %+v", out.Error)
	}
}

func TestNotificationTestSMTPErrorKindsNoPasswordLeak(t *testing.T) {
	cases := []struct {
		kind     string
		wantCode string
		wantHint string
	}{
		{notify.KindAuth, "smtp_auth", "认证失败"},
		{notify.KindTimeout, "smtp_timeout", "连接超时"},
		{notify.KindTLS, "smtp_tls", "TLS 错误"},
		{notify.KindConnect, "smtp_connect", "连接被拒"},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			sender := &appSender{err: &notify.SendError{Kind: tc.kind, Err: errors.New("boom secret-password")}}
			h := appTestHandler(t, config.Config{SMTP: smtpConfig()}, sender, nil)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/notifications/test", nil))
			if w.Code != 502 {
				t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "secret-password") {
				t.Fatal("password leaked in error response")
			}
			var out struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if out.Error.Code != tc.wantCode || !strings.Contains(out.Error.Message, tc.wantHint) {
				t.Fatalf("error = %+v want code=%s hint=%s", out.Error, tc.wantCode, tc.wantHint)
			}
		})
	}
}

func TestNotificationSettingsLifecycleAndHotReload(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	var lastCfg config.SMTP
	sender := &appSender{}
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := config.Config{Timezone: "Asia/Shanghai", AllowedHosts: []string{"example.com", "localhost", "127.0.0.1", "::1"}}
	h := newWithFactory(db, c, func(cfg config.SMTP) notify.Sender {
		lastCfg = cfg
		return sender
	}, func() time.Time { return now })

	// 1. Initially disabled; test returns 409.
	got := appRequest(t, h, "GET", "/notifications/settings", nil, 200)
	if got["enabled"] != false || got["password_set"] != false || got["smtp_password"] != "" || got["smtp_port"].(float64) != 465 {
		t.Fatalf("initial settings = %#v", got)
	}
	appRequest(t, h, "POST", "/notifications/test", nil, 409)

	// 2. Save SMTP config via PUT -> takes effect immediately without restart.
	putResp := appRequest(t, h, "PUT", "/notifications/settings", map[string]any{
		"enabled":       true,
		"smtp_host":     "smtp.qq.com",
		"smtp_port":     465,
		"smtp_security": "tls",
		"smtp_username": "me@qq.com",
		"smtp_password": "web-secret-password",
		"smtp_from":     "Nestory <me@qq.com>",
		"notify_to":     "me@qq.com",
		"public_url":    "https://note.example.com/",
	}, 200)
	if putResp["enabled"] != true || putResp["password_set"] != true || putResp["smtp_password"] != "" {
		t.Fatalf("put response = %#v", putResp)
	}

	// GET never returns plaintext password.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/notifications/settings", nil))
	if w.Code != 200 || strings.Contains(w.Body.String(), "web-secret-password") {
		t.Fatalf("GET leaked password or failed: %d %s", w.Code, w.Body.String())
	}

	// /config reflects live DB settings immediately.
	cfgResp := appRequest(t, h, "GET", "/config", nil, 200)
	notif := cfgResp["notifications"].(map[string]any)
	if notif["enabled"] != true {
		t.Fatalf("/config notifications = %#v", notif)
	}

	// POST /test immediately works with the newly saved password.
	appRequest(t, h, "POST", "/notifications/test", nil, 200)
	if lastCfg.Password != "web-secret-password" || lastCfg.Host != "smtp.qq.com" {
		t.Fatalf("tester did not pick up live DB config: %+v", lastCfg)
	}

	// 3. PUT with empty smtp_password preserves existing DB password.
	putResp2 := appRequest(t, h, "PUT", "/notifications/settings", map[string]any{
		"enabled":       true,
		"smtp_host":     "smtp.qq.com",
		"smtp_port":     465,
		"smtp_security": "tls",
		"smtp_username": "me@qq.com",
		"smtp_password": "",
		"smtp_from":     "Nestory <me@qq.com>",
		"notify_to":     "me@qq.com, second@qq.com",
	}, 200)
	if putResp2["password_set"] != true || putResp2["smtp_password"] != "" {
		t.Fatalf("password not preserved: %#v", putResp2)
	}
	now = now.Add(31 * time.Second)
	appRequest(t, h, "POST", "/notifications/test", nil, 200)
	if lastCfg.Password != "web-secret-password" || len(lastCfg.To) != 2 {
		t.Fatalf("preserved password not used: %+v", lastCfg)
	}

	// 4. PUT with clear_password=true clears password.
	putResp3 := appRequest(t, h, "PUT", "/notifications/settings", map[string]any{
		"enabled":        false,
		"smtp_host":      "smtp.qq.com",
		"smtp_port":      465,
		"smtp_security":  "tls",
		"smtp_username":  "",
		"clear_password": true,
		"smtp_from":      "Nestory <me@qq.com>",
		"notify_to":      "me@qq.com",
	}, 200)
	if putResp3["password_set"] != false || putResp3["smtp_password"] != "" || putResp3["enabled"] != false {
		t.Fatalf("password not cleared: %#v", putResp3)
	}
	appRequest(t, h, "POST", "/notifications/test", nil, 409)
}

func TestNotificationTestRejectsCrossOrigin(t *testing.T) {
	sender := &appSender{}
	h := appTestHandler(t, config.Config{SMTP: smtpConfig()}, sender, nil)
	r := httptest.NewRequest("POST", "/api/v1/notifications/test", nil)
	r.Header.Set("Origin", "https://evil.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("status = %d", w.Code)
	}
	if sender.count() != 0 {
		t.Fatal("sender called for forbidden origin")
	}
}

var _ *sql.DB
