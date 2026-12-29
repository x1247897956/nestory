package app

import (
	"database/sql"
	"log/slog"
	"net/http"

	"noteapp/internal/notify"
	"noteapp/internal/platform/buildinfo"
	"noteapp/internal/platform/config"
	"noteapp/internal/platform/httpx"
	"noteapp/internal/taskmeta"
	"noteapp/internal/transfer"
)

func registerStatus(mux *http.ServeMux, db *sql.DB, c config.Config, store *notify.SettingsStore) {
	mux.HandleFunc("GET /api/v1/healthz", func(w http.ResponseWriter, r *http.Request) { httpx.JSON(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /api/v1/readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := db.PingContext(r.Context()); err != nil {
			httpx.JSON(w, 503, map[string]any{"error": map[string]string{"code": "unavailable", "message": "数据库不可用"}})
			return
		}
		httpx.JSON(w, 200, map[string]string{"status": "ready"})
	})
	mux.HandleFunc("GET /api/v1/config", func(w http.ResponseWriter, r *http.Request) {
		recipients := []string{}
		enabled := false
		if eff, err := store.Effective(r.Context()); err == nil && eff.Active() {
			enabled = true
			for _, to := range eff.SMTP.To {
				recipients = append(recipients, notify.MaskAddress(to))
			}
		}
		httpx.JSON(w, 200, map[string]any{"timezone": c.Timezone, "stages": taskmeta.Stages(), "priorities": taskmeta.Priorities(), "version": buildinfo.Version, "transfer_limit": transfer.MaxArchiveBytes, "desktop": c.Desktop,
			"notifications": map[string]any{"enabled": enabled, "recipients": recipients}})
	})
}

func registerAPIFallback(mux *http.ServeMux) {
	missing := func(w http.ResponseWriter, r *http.Request) { httpx.Fail(w, httpx.NotFound) }
	mux.HandleFunc("/api", missing)
	mux.HandleFunc("/api/", missing)
}

func protectRequests(next http.Handler, c config.Config) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				slog.Error("panic", "value", v)
				httpx.Fail(w, &httpx.Error{Status: 500, Code: "internal", Message: "服务器内部错误"})
			}
		}()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		if !allowedRequestHost(r.Host, c.AllowedHosts) {
			httpx.Fail(w, &httpx.Error{Status: 403, Code: "forbidden", Message: "不允许的请求主机"})
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" {
			origin := r.Header.Get("Origin")
			if origin != "" {
				if !allowedOrigin(origin, r, c.DevOrigin) {
					httpx.Fail(w, &httpx.Error{Status: 403, Code: "forbidden", Message: "不允许的请求来源"})
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}
