package config

import (
	"strings"
	"testing"
)

func clearSMTPEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"APP_SMTP_HOST", "APP_SMTP_PORT", "APP_SMTP_USERNAME", "APP_SMTP_PASSWORD", "APP_SMTP_FROM", "APP_SMTP_SECURITY", "APP_NOTIFY_TO", "APP_PUBLIC_URL"} {
		t.Setenv(key, "")
	}
}

func TestLoadSMTPDisabledByDefault(t *testing.T) {
	clearSMTPEnv(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.SMTP.Enabled() {
		t.Fatal("smtp unexpectedly enabled")
	}
	if c.SMTP.Port != 465 || c.SMTP.Security != "auto" {
		t.Fatalf("defaults: %+v", c.SMTP)
	}
}

func TestLoadSMTPPartial(t *testing.T) {
	clearSMTPEnv(t)
	t.Setenv("APP_SMTP_HOST", "smtp.qq.com")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "APP_NOTIFY_TO") || !strings.Contains(err.Error(), "APP_SMTP_FROM") {
		t.Fatalf("expected missing field error, got %v", err)
	}
	clearSMTPEnv(t)
	t.Setenv("APP_SMTP_HOST", "smtp.qq.com")
	t.Setenv("APP_SMTP_FROM", "Nestory <me@qq.com>")
	t.Setenv("APP_NOTIFY_TO", "me@qq.com")
	t.Setenv("APP_SMTP_SECURITY", "foo")
	if _, err = Load(); err == nil || !strings.Contains(err.Error(), "APP_SMTP_SECURITY") {
		t.Fatalf("invalid security accepted: %v", err)
	}
	clearSMTPEnv(t)
	t.Setenv("APP_SMTP_HOST", "smtp.qq.com")
	t.Setenv("APP_SMTP_FROM", "me@qq.com")
	t.Setenv("APP_NOTIFY_TO", "not-an-email")
	if _, err = Load(); err == nil || !strings.Contains(err.Error(), "APP_NOTIFY_TO") {
		t.Fatalf("invalid recipient accepted: %v", err)
	}
}

func TestLoadSMTPComplete(t *testing.T) {
	clearSMTPEnv(t)
	t.Setenv("APP_SMTP_HOST", "smtp.qq.com")
	t.Setenv("APP_SMTP_PORT", "587")
	t.Setenv("APP_SMTP_USERNAME", "me@qq.com")
	t.Setenv("APP_SMTP_PASSWORD", "secret")
	t.Setenv("APP_SMTP_FROM", "Nestory <me@qq.com>")
	t.Setenv("APP_SMTP_SECURITY", "starttls")
	t.Setenv("APP_NOTIFY_TO", "a@example.com, b@example.com")
	t.Setenv("APP_PUBLIC_URL", "http://127.0.0.1:8080/")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.SMTP.Enabled() || c.SMTP.Port != 587 || c.SMTP.From != "Nestory <me@qq.com>" || len(c.SMTP.To) != 2 || c.SMTP.PublicURL != "http://127.0.0.1:8080" {
		t.Fatalf("unexpected smtp config: %+v", c.SMTP)
	}
}
