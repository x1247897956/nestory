package app

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"path"
	"strings"

	"noteapp/internal/platform/config"
	"noteapp/internal/platform/httpx"
)

const (
	sessionCookieName = "nestory_session"
	sessionCookieData = "nestory-session-v1"
)

func sessionCookieValue(accessToken string) string {
	mac := hmac.New(sha256.New, []byte(accessToken))
	mac.Write([]byte(sessionCookieData))
	return hex.EncodeToString(mac.Sum(nil))
}

func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func requestIsHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func isAuthenticated(r *http.Request, accessToken string) bool {
	if accessToken == "" {
		return true
	}
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		parts := strings.SplitN(auth, " ", 2)
		if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
			if constantTimeEqual(strings.TrimSpace(parts[1]), accessToken) {
				return true
			}
		}
	}
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		if constantTimeEqual(cookie.Value, sessionCookieValue(accessToken)) {
			return true
		}
	}
	return false
}

func isAuthExemptPath(rawPath string) bool {
	clean := path.Clean(rawPath)
	switch clean {
	case "/api/v1/healthz", "/api/v1/readyz", "/api/v1/auth", "/api/v1/desktop":
		return true
	}
	return strings.HasPrefix(clean, "/api/v1/auth/") || strings.HasPrefix(clean, "/api/v1/desktop/")
}

func registerAuth(mux *http.ServeMux, c config.Config) {
	mux.HandleFunc("GET /api/v1/auth/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		required := c.AccessToken != ""
		authenticated := !required || isAuthenticated(r, c.AccessToken)
		httpx.JSON(w, http.StatusOK, map[string]bool{
			"required":      required,
			"authenticated": authenticated,
		})
	})

	mux.HandleFunc("POST /api/v1/auth/session", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if c.AccessToken == "" {
			httpx.JSON(w, http.StatusOK, map[string]bool{"authenticated": true})
			return
		}
		var in struct {
			Token string `json:"token"`
		}
		if err := httpx.Decode(w, r, &in); err != nil {
			httpx.Fail(w, err)
			return
		}
		if !constantTimeEqual(in.Token, c.AccessToken) {
			httpx.Fail(w, &httpx.Error{
				Status:  http.StatusUnauthorized,
				Code:    "unauthorized",
				Message: "访问密钥无效",
			})
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    sessionCookieValue(c.AccessToken),
			Path:     "/api",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   requestIsHTTPS(r),
		})
		httpx.JSON(w, http.StatusOK, map[string]bool{"authenticated": true})
	})

	mux.HandleFunc("DELETE /api/v1/auth/session", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    "",
			Path:     "/api",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   requestIsHTTPS(r),
		})
		httpx.JSON(w, http.StatusOK, map[string]bool{"authenticated": false})
	})
}

func requireAccessToken(next http.Handler, accessToken string) http.Handler {
	if accessToken == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := path.Clean(r.URL.Path)
		if (clean == "/api/v1" || strings.HasPrefix(clean, "/api/v1/")) && !isAuthExemptPath(clean) {
			if !isAuthenticated(r, accessToken) {
				httpx.Fail(w, &httpx.Error{
					Status:  http.StatusUnauthorized,
					Code:    "unauthorized",
					Message: "需要访问密钥",
				})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
