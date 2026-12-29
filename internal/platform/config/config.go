package config

import (
	"fmt"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

type Config struct {
	UploadLimit  int64
	Addr         string
	DataDir      string
	Timezone     string
	DevOrigin    string
	AccessToken  string
	Desktop      bool
	AllowedHosts []string
	SMTP         SMTP
}

// SMTP holds deployment-level mail settings. Credentials stay in .env and are
// never returned by status endpoints or written to exports.
type SMTP struct {
	Host      string
	Port      int
	Username  string
	Password  string
	From      string
	Security  string
	To        []string
	PublicURL string
}

func (s SMTP) Enabled() bool {
	return s.Host != "" && s.From != "" && len(s.To) > 0
}

func Load() (Config, error) {
	c := Config{
		Addr:        env("APP_ADDR", "127.0.0.1:8080"),
		DataDir:     env("APP_DATA_DIR", "./data"),
		Timezone:    env("APP_TIMEZONE", "Asia/Shanghai"),
		DevOrigin:   os.Getenv("APP_DEV_ORIGIN"),
		AccessToken: strings.TrimSpace(os.Getenv("APP_ACCESS_TOKEN")),
	}
	var err error
	c.AllowedHosts, err = ParseAllowedHosts(env("APP_ALLOWED_HOSTS", "localhost,127.0.0.1,::1"))
	if err != nil {
		return c, err
	}
	c.UploadLimit = 20 << 20
	if raw := os.Getenv("APP_UPLOAD_LIMIT"); raw != "" {
		n, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || n < 1 {
			return c, fmt.Errorf("APP_UPLOAD_LIMIT 必须为正整数字节数")
		}
		c.UploadLimit = n
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil {
		return c, fmt.Errorf("APP_TIMEZONE: %w", err)
	}
	c.SMTP, err = loadSMTP()
	if err != nil {
		return c, err
	}
	return c, nil
}

func loadSMTP() (SMTP, error) {
	s := SMTP{
		Host:      strings.TrimSpace(os.Getenv("APP_SMTP_HOST")),
		Username:  os.Getenv("APP_SMTP_USERNAME"),
		Password:  os.Getenv("APP_SMTP_PASSWORD"),
		From:      strings.TrimSpace(os.Getenv("APP_SMTP_FROM")),
		Security:  strings.ToLower(strings.TrimSpace(env("APP_SMTP_SECURITY", "auto"))),
		PublicURL: strings.TrimRight(strings.TrimSpace(os.Getenv("APP_PUBLIC_URL")), "/"),
		Port:      465,
	}
	switch s.Security {
	case "auto", "tls", "starttls":
	default:
		return s, fmt.Errorf("APP_SMTP_SECURITY 必须为 auto、tls 或 starttls")
	}
	if raw := strings.TrimSpace(os.Getenv("APP_SMTP_PORT")); raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil || port < 1 || port > 65535 {
			return s, fmt.Errorf("APP_SMTP_PORT 必须为 1-65535 的端口号")
		}
		s.Port = port
	}
	if s.From != "" {
		if _, err := mail.ParseAddress(s.From); err != nil {
			return s, fmt.Errorf("APP_SMTP_FROM 必须为有效邮箱地址，例如 Nestory <me@qq.com>")
		}
	}
	rawTo := strings.TrimSpace(os.Getenv("APP_NOTIFY_TO"))
	if rawTo != "" {
		for _, part := range strings.Split(rawTo, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			addr, err := mail.ParseAddress(part)
			if err != nil {
				return s, fmt.Errorf("APP_NOTIFY_TO 包含无效邮箱地址：%s", part)
			}
			s.To = append(s.To, addr.Address)
		}
		if len(s.To) == 0 {
			return s, fmt.Errorf("APP_NOTIFY_TO 必须包含至少一个有效邮箱地址")
		}
	}
	missing := []string{}
	if s.Host == "" {
		missing = append(missing, "APP_SMTP_HOST")
	}
	if s.From == "" {
		missing = append(missing, "APP_SMTP_FROM")
	}
	if len(s.To) == 0 {
		missing = append(missing, "APP_NOTIFY_TO")
	}
	configured := s.Host != "" || s.From != "" || rawTo != "" || s.Username != "" || s.Password != ""
	if len(missing) == 3 {
		if configured {
			return s, fmt.Errorf("邮件通知配置不完整，请设置 APP_SMTP_HOST、APP_SMTP_FROM 和 APP_NOTIFY_TO")
		}
		return s, nil
	}
	if len(missing) > 0 {
		return s, fmt.Errorf("邮件通知配置不完整，请设置 %s", strings.Join(missing, "、"))
	}
	if (s.Username == "") != (s.Password == "") {
		return s, fmt.Errorf("APP_SMTP_USERNAME 与 APP_SMTP_PASSWORD 需同时设置")
	}
	return s, nil
}
func env(k, d string) string {
	if s := os.Getenv(k); s != "" {
		return s
	}
	return d
}
