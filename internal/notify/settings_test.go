package notify

import (
	"context"
	"strings"
	"testing"
	"time"

	"noteapp/internal/platform/config"
)

func TestSettingsStoreDefaultAndEnvFallback(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)

	// Empty DB, empty .env -> disabled defaults.
	store := NewSettingsStore(db, config.SMTP{}, nil)
	got, err := store.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled || got.SMTPPort != 465 || got.SMTPSecurity != "auto" || got.PasswordSet || got.SMTPPassword != "" {
		t.Fatalf("unexpected defaults: %+v", got)
	}

	// Empty DB, complete .env -> falls back to .env, password never returned.
	fb := config.SMTP{
		Host:      "smtp.qq.com",
		Port:      587,
		Username:  "me@qq.com",
		Password:  "env-secret-pw",
		From:      "Nestory <me@qq.com>",
		Security:  "starttls",
		To:        []string{"a@example.com", "b@example.com"},
		PublicURL: "https://nestory.example",
	}
	storeFB := NewSettingsStore(db, fb, nil)
	got, err = storeFB.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.SMTPHost != "smtp.qq.com" || got.SMTPPort != 587 || got.SMTPSecurity != "starttls" ||
		got.SMTPPassword != "" || !got.PasswordSet || got.NotifyTo != "a@example.com, b@example.com" || got.UpdatedAt != 0 {
		t.Fatalf("unexpected env fallback: %+v", got)
	}
	eff, err := storeFB.Effective(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !eff.Active() || eff.FromDB || eff.SMTP.Password != "env-secret-pw" {
		t.Fatalf("unexpected effective fallback: %+v", eff)
	}
}

func TestSettingsStoreSavePreserveClearAndOverrideEnv(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	fb := config.SMTP{
		Host: "env.smtp.example", Port: 465, Username: "env@example.com", Password: "env-password",
		From: "env@example.com", Security: "tls", To: []string{"env@example.com"},
	}
	store := NewSettingsStore(db, fb, func() time.Time { return now })

	// Save into DB with a new password.
	saved, err := store.Save(ctx, SettingsInput{
		Enabled:      true,
		SMTPHost:     "smtp.163.com",
		SMTPPort:     465,
		SMTPSecurity: "tls",
		SMTPUsername: "user@163.com",
		SMTPPassword: "db-password-1",
		SMTPFrom:     "Nestory <user@163.com>",
		NotifyTo:     "target@163.com",
		PublicURL:    "http://127.0.0.1:8080/",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Enabled || saved.SMTPPassword != "" || !saved.PasswordSet || saved.PublicURL != "http://127.0.0.1:8080" || saved.UpdatedAt == 0 {
		t.Fatalf("unexpected saved settings: %+v", saved)
	}

	// Update with empty smtp_password -> preserves existing DB password.
	saved2, err := store.Save(ctx, SettingsInput{
		Enabled:      true,
		SMTPHost:     "smtp.163.com",
		SMTPPort:     465,
		SMTPSecurity: "tls",
		SMTPUsername: "user@163.com",
		SMTPPassword: "",
		SMTPFrom:     "Nestory <user@163.com>",
		NotifyTo:     "target@163.com, other@163.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved2.SMTPPassword != "" || !saved2.PasswordSet {
		t.Fatalf("password should be preserved: %+v", saved2)
	}
	eff, err := store.Effective(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !eff.FromDB || eff.SMTP.Password != "db-password-1" || len(eff.SMTP.To) != 2 {
		t.Fatalf("effective after preserve: %+v", eff)
	}

	// Explicit clear_password with enabled=false overrides .env fallback and clears DB password.
	cleared, err := store.Save(ctx, SettingsInput{
		Enabled:       false,
		SMTPHost:      "smtp.163.com",
		SMTPPort:      465,
		SMTPSecurity:  "tls",
		SMTPUsername:  "",
		ClearPassword: true,
		SMTPFrom:      "Nestory <user@163.com>",
		NotifyTo:      "target@163.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Enabled || cleared.PasswordSet || cleared.SMTPPassword != "" {
		t.Fatalf("password should be cleared: %+v", cleared)
	}
	eff, err = store.Effective(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !eff.FromDB || eff.Active() || eff.SMTP.Password != "" {
		t.Fatalf("DB disabled should override env fallback: %+v", eff)
	}
}

func TestSettingsStoreValidation(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	store := NewSettingsStore(db, config.SMTP{}, nil)

	cases := []struct {
		name string
		in   SettingsInput
	}{
		{"missing host when enabled", SettingsInput{Enabled: true, SMTPFrom: "a@b.com", NotifyTo: "c@d.com"}},
		{"missing from when enabled", SettingsInput{Enabled: true, SMTPHost: "smtp.example.com", NotifyTo: "c@d.com"}},
		{"missing to when enabled", SettingsInput{Enabled: true, SMTPHost: "smtp.example.com", SMTPFrom: "a@b.com"}},
		{"bad port", SettingsInput{Enabled: false, SMTPPort: 70000}},
		{"bad security", SettingsInput{Enabled: false, SMTPSecurity: "plain"}},
		{"bad from", SettingsInput{Enabled: false, SMTPFrom: "not-an-email"}},
		{"bad to", SettingsInput{Enabled: false, NotifyTo: "ok@example.com, bad"}},
		{"bad public_url", SettingsInput{Enabled: false, PublicURL: "ftp://example.com"}},
		{"username without password when enabled", SettingsInput{Enabled: true, SMTPHost: "smtp.example.com", SMTPFrom: "a@b.com", NotifyTo: "c@d.com", SMTPUsername: "u"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := store.Save(ctx, tc.in); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestSanitizeErrorRedactsPassword(t *testing.T) {
	s := NewSMTPSender(config.SMTP{Password: "super-secret-123"})
	err := s.sendErr(KindAuth, &SendError{Kind: KindAuth, Err: context.DeadlineExceeded})
	if strings.Contains(err.Error(), "super-secret-123") {
		t.Fatal("password leaked")
	}
	err2 := sanitizeError(&SendError{Kind: KindAuth, Err: errWithMsg("535 failed for super-secret-123")}, "super-secret-123")
	if strings.Contains(err2.Error(), "super-secret-123") || !strings.Contains(err2.Error(), "[REDACTED]") {
		t.Fatalf("expected redaction, got %q", err2.Error())
	}
}

type errWithMsg string

func (e errWithMsg) Error() string { return string(e) }
