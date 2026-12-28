package notify

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"noteapp/internal/apperr"
	"noteapp/internal/platform/config"
)

// SenderFactory creates a Sender for the given SMTP configuration.
type SenderFactory func(config.SMTP) Sender

func defaultSenderFactory(c config.SMTP) Sender {
	return NewSMTPSender(c)
}

// Settings is the safe API representation of notification settings.
// SMTPPassword is always empty when returned by Get or Save.
type Settings struct {
	Enabled      bool   `json:"enabled"`
	SMTPHost     string `json:"smtp_host"`
	SMTPPort     int    `json:"smtp_port"`
	SMTPSecurity string `json:"smtp_security"`
	SMTPUsername string `json:"smtp_username"`
	SMTPPassword string `json:"smtp_password"`
	PasswordSet  bool   `json:"password_set"`
	SMTPFrom     string `json:"smtp_from"`
	NotifyTo     string `json:"notify_to"`
	PublicURL    string `json:"public_url"`
	UpdatedAt    int64  `json:"updated_at"`
}

// SettingsInput is the payload accepted by PUT /api/v1/notifications/settings.
type SettingsInput struct {
	Enabled       bool   `json:"enabled"`
	SMTPHost      string `json:"smtp_host"`
	SMTPPort      int    `json:"smtp_port"`
	SMTPSecurity  string `json:"smtp_security"`
	SMTPUsername  string `json:"smtp_username"`
	SMTPPassword  string `json:"smtp_password"`
	ClearPassword bool   `json:"clear_password"`
	SMTPFrom      string `json:"smtp_from"`
	NotifyTo      string `json:"notify_to"`
	PublicURL     string `json:"public_url"`
}

// EffectiveConfig is the live resolved SMTP configuration (DB first, .env fallback).
type EffectiveConfig struct {
	Enabled   bool
	SMTP      config.SMTP
	UpdatedAt int64
	FromDB    bool
}

// Active reports whether email notifications are enabled and minimally complete.
func (e EffectiveConfig) Active() bool {
	return e.Enabled && e.SMTP.Enabled()
}

type SettingsStore struct {
	db       *sql.DB
	fallback config.SMTP
	now      func() time.Time
}

func NewSettingsStore(db *sql.DB, fallback config.SMTP, now func() time.Time) *SettingsStore {
	if now == nil {
		now = time.Now
	}
	return &SettingsStore{db: db, fallback: fallback, now: now}
}

func parseRecipientList(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	var out []string
	for _, part := range strings.Split(trimmed, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		addr, err := mail.ParseAddress(part)
		if err != nil {
			return nil, apperr.Invalid("收件地址包含无效邮箱：" + part)
		}
		out = append(out, addr.Address)
	}
	if len(out) == 0 {
		return nil, apperr.Invalid("请填写至少一个有效收件邮箱")
	}
	return out, nil
}

func (s *SettingsStore) readDB(ctx context.Context) (EffectiveConfig, bool, error) {
	var enabled int
	var smtpCfg config.SMTP
	var rawTo string
	var updatedAt int64
	err := s.db.QueryRowContext(ctx, `SELECT enabled, smtp_host, smtp_port, smtp_security, smtp_username, smtp_password, smtp_from, notify_to, public_url, updated_at
		FROM notification_settings WHERE id = 1`).Scan(
		&enabled, &smtpCfg.Host, &smtpCfg.Port, &smtpCfg.Security,
		&smtpCfg.Username, &smtpCfg.Password, &smtpCfg.From, &rawTo, &smtpCfg.PublicURL, &updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return EffectiveConfig{}, false, nil
	}
	if err != nil {
		return EffectiveConfig{}, false, err
	}
	if to, err := parseRecipientList(rawTo); err == nil {
		smtpCfg.To = to
	}
	if smtpCfg.Port == 0 {
		smtpCfg.Port = 465
	}
	if smtpCfg.Security == "" {
		smtpCfg.Security = "auto"
	}
	return EffectiveConfig{
		Enabled:   enabled != 0,
		SMTP:      smtpCfg,
		UpdatedAt: updatedAt,
		FromDB:    true,
	}, true, nil
}

// Effective returns the live configuration: DB row if saved, otherwise .env fallback.
func (s *SettingsStore) Effective(ctx context.Context) (EffectiveConfig, error) {
	eff, ok, err := s.readDB(ctx)
	if err != nil {
		return EffectiveConfig{}, err
	}
	if ok {
		return eff, nil
	}
	if s.fallback.Enabled() {
		fb := s.fallback
		if fb.Port == 0 {
			fb.Port = 465
		}
		if fb.Security == "" {
			fb.Security = "auto"
		}
		return EffectiveConfig{
			Enabled:   true,
			SMTP:      fb,
			UpdatedAt: 0,
			FromDB:    false,
		}, nil
	}
	return EffectiveConfig{
		Enabled: false,
		SMTP:    config.SMTP{Port: 465, Security: "auto"},
		FromDB:  false,
	}, nil
}

func toSafeSettings(eff EffectiveConfig) Settings {
	return Settings{
		Enabled:      eff.Enabled,
		SMTPHost:     eff.SMTP.Host,
		SMTPPort:     eff.SMTP.Port,
		SMTPSecurity: eff.SMTP.Security,
		SMTPUsername: eff.SMTP.Username,
		SMTPPassword: "",
		PasswordSet:  eff.SMTP.Password != "",
		SMTPFrom:     eff.SMTP.From,
		NotifyTo:     strings.Join(eff.SMTP.To, ", "),
		PublicURL:    eff.SMTP.PublicURL,
		UpdatedAt:    eff.UpdatedAt,
	}
}

// Get returns the current effective settings without exposing the password.
func (s *SettingsStore) Get(ctx context.Context) (Settings, error) {
	eff, err := s.Effective(ctx)
	if err != nil {
		return Settings{}, err
	}
	return toSafeSettings(eff), nil
}

// Save validates and persists settings into notification_settings (id=1).
// Once saved, DB settings take precedence over .env fallback.
func (s *SettingsStore) Save(ctx context.Context, in SettingsInput) (Settings, error) {
	host := strings.TrimSpace(in.SMTPHost)
	port := in.SMTPPort
	if port == 0 {
		port = 465
	}
	if port < 1 || port > 65535 {
		return Settings{}, apperr.Invalid("SMTP 端口必须为 1-65535 之间的整数")
	}
	security := strings.ToLower(strings.TrimSpace(in.SMTPSecurity))
	if security == "" {
		security = "auto"
	}
	switch security {
	case "auto", "tls", "starttls":
	default:
		return Settings{}, apperr.Invalid("SMTP 加密方式必须为 auto、tls 或 starttls")
	}
	username := strings.TrimSpace(in.SMTPUsername)
	from := strings.TrimSpace(in.SMTPFrom)
	if from != "" {
		if _, err := mail.ParseAddress(from); err != nil {
			return Settings{}, apperr.Invalid("发件人地址格式无效，例如 Nestory <me@qq.com>")
		}
	}
	toList, err := parseRecipientList(in.NotifyTo)
	if err != nil {
		return Settings{}, err
	}
	notifyTo := strings.Join(toList, ", ")
	publicURL := strings.TrimRight(strings.TrimSpace(in.PublicURL), "/")
	if publicURL != "" {
		u, err := url.Parse(publicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return Settings{}, apperr.Invalid("访问地址必须为有效的 http:// 或 https:// URL")
		}
	}

	existingDB, hasDB, err := s.readDB(ctx)
	if err != nil {
		return Settings{}, err
	}
	var existingPassword string
	if hasDB {
		existingPassword = existingDB.SMTP.Password
	} else if s.fallback.Enabled() && s.fallback.Password != "" && username != "" && username == s.fallback.Username && host == s.fallback.Host {
		existingPassword = s.fallback.Password
	}

	var password string
	switch {
	case in.ClearPassword:
		password = ""
	case in.SMTPPassword != "":
		password = in.SMTPPassword
	default:
		password = existingPassword
	}

	if in.Enabled {
		if host == "" {
			return Settings{}, apperr.Invalid("启用邮件通知时必须填写 SMTP 服务器地址")
		}
		if from == "" {
			return Settings{}, apperr.Invalid("启用邮件通知时必须填写发件人地址")
		}
		if len(toList) == 0 {
			return Settings{}, apperr.Invalid("启用邮件通知时必须填写至少一个收件人邮箱")
		}
		if (username == "") != (password == "") {
			return Settings{}, apperr.Invalid("SMTP 用户名与密码/授权码需同时设置")
		}
	}

	enabledInt := 0
	if in.Enabled {
		enabledInt = 1
	}
	updatedAt := s.now().UTC().UnixMilli()
	_, err = s.db.ExecContext(ctx, `INSERT INTO notification_settings(
			id, enabled, smtp_host, smtp_port, smtp_security, smtp_username, smtp_password, smtp_from, notify_to, public_url, updated_at
		) VALUES(1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			enabled=excluded.enabled,
			smtp_host=excluded.smtp_host,
			smtp_port=excluded.smtp_port,
			smtp_security=excluded.smtp_security,
			smtp_username=excluded.smtp_username,
			smtp_password=excluded.smtp_password,
			smtp_from=excluded.smtp_from,
			notify_to=excluded.notify_to,
			public_url=excluded.public_url,
			updated_at=excluded.updated_at`,
		enabledInt, host, port, security, username, password, from, notifyTo, publicURL, updatedAt,
	)
	if err != nil {
		return Settings{}, err
	}
	return toSafeSettings(EffectiveConfig{
		Enabled: in.Enabled,
		SMTP: config.SMTP{
			Host:      host,
			Port:      port,
			Username:  username,
			Password:  password,
			From:      from,
			Security:  security,
			To:        toList,
			PublicURL: publicURL,
		},
		UpdatedAt: updatedAt,
		FromDB:    true,
	}), nil
}
