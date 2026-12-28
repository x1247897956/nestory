package app

import (
	"context"
	"errors"
	"net/http"
	"time"

	"noteapp/internal/notify"
	"noteapp/internal/platform/config"
	"noteapp/internal/platform/httpx"
)

func smtpErrorMessage(kind string) string {
	switch kind {
	case notify.KindConnect:
		return "无法连接 SMTP 服务器（连接被拒或主机不可达），请检查主机和端口"
	case notify.KindTLS:
		return "SMTP TLS 错误，请检查加密方式和端口"
	case notify.KindAuth:
		return "SMTP 认证失败，请检查用户名和授权码"
	case notify.KindRecipient:
		return "收件人被 SMTP 服务器拒绝，请检查收件地址"
	case notify.KindTimeout:
		return "SMTP 连接超时，请稍后重试"
	default:
		return "SMTP 发送失败，请检查配置后重试"
	}
}

func registerNotifications(mux *http.ServeMux, c config.Config, store *notify.SettingsStore, factory notify.SenderFactory, now func() time.Time) {
	loc := time.UTC
	if c.Timezone != "" {
		if loaded, err := time.LoadLocation(c.Timezone); err == nil {
			loc = loaded
		}
	}
	tester := notify.NewDynamicTester(store, factory, loc, now)

	mux.HandleFunc("GET /api/v1/notifications/settings", func(w http.ResponseWriter, r *http.Request) {
		v, err := store.Get(r.Context())
		respond(w, 200, v, err)
	})

	mux.HandleFunc("PUT /api/v1/notifications/settings", func(w http.ResponseWriter, r *http.Request) {
		var in notify.SettingsInput
		if err := httpx.Decode(w, r, &in); err != nil {
			httpx.Fail(w, err)
			return
		}
		v, err := store.Save(r.Context(), in)
		respond(w, 200, v, err)
	})

	mux.HandleFunc("POST /api/v1/notifications/test", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		err := tester.Send(ctx)
		switch {
		case err == nil:
			httpx.JSON(w, 200, map[string]string{"status": "sent"})
		case errors.Is(err, notify.ErrNotConfigured):
			httpx.Fail(w, &httpx.Error{Status: 409, Code: "conflict", Message: "邮件通知未配置或未启用，请先在设置中配置并启用 SMTP 参数"})
		case errors.Is(err, notify.ErrRateLimited):
			httpx.Fail(w, &httpx.Error{Status: 429, Code: "rate_limited", Message: "请稍后再试（30 秒内只能发送一次）"})
		default:
			var sendErr *notify.SendError
			if errors.As(err, &sendErr) {
				httpx.Fail(w, &httpx.Error{Status: 502, Code: "smtp_" + sendErr.Kind, Message: smtpErrorMessage(sendErr.Kind)})
				return
			}
			httpx.Fail(w, err)
		}
	})
}
