package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"noteapp/internal/app"
	"noteapp/internal/platform/config"
	"noteapp/internal/platform/database"
)

func setupWithToken(t *testing.T, token string) (http.Handler, func()) {
	t.Helper()
	dir := t.TempDir()
	db, err := database.Open(context.Background(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	h := app.New(db, config.Config{
		DataDir:      dir,
		Timezone:     "Asia/Shanghai",
		AccessToken:  token,
		AllowedHosts: []string{"example.com", "localhost", "127.0.0.1", "::1"},
	})
	return h, func() { db.Close() }
}

func TestAuthDisabledByDefault(t *testing.T) {
	h, closeDB := setupWithToken(t, "")
	defer closeDB()

	status := req(t, h, "GET", "/auth/status", nil, 200)
	if status["required"] != false || status["authenticated"] != true {
		t.Fatalf("unexpected auth status when disabled: %v", status)
	}
	sess := req(t, h, "POST", "/auth/session", object{"token": "anything"}, 200)
	if sess["authenticated"] != true {
		t.Fatalf("unexpected session response when disabled: %v", sess)
	}
	req(t, h, "GET", "/config", nil, 200)
}

func TestAuthTokenFlow(t *testing.T) {
	const secret = "super-secret-nestory-token"
	h, closeDB := setupWithToken(t, secret)
	defer closeDB()

	// Public endpoints remain open without credentials.
	req(t, h, "GET", "/healthz", nil, 200)
	req(t, h, "GET", "/readyz", nil, 200)

	status := req(t, h, "GET", "/auth/status", nil, 200)
	if status["required"] != true || status["authenticated"] != false {
		t.Fatalf("auth status = %v", status)
	}

	// Protected endpoints reject unauthenticated requests.
	for _, p := range []string{"/api/v1/projects", "/api/v1/config", "/api/v1/auth/../projects"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s without auth: got %d, want 401", p, w.Code)
		}
		var body struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Error.Code != "unauthorized" || body.Error.Message != "需要访问密钥" {
			t.Fatalf("unexpected 401 payload for %s: %+v", p, body.Error)
		}
	}

	// Invalid Bearer token rejected.
	{
		r := httptest.NewRequest("GET", "/api/v1/projects", nil)
		r.Header.Set("Authorization", "Bearer wrong-token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("wrong bearer got %d, want 401", w.Code)
		}
	}

	// Valid Bearer token accepted on protected routes and auth/status.
	{
		r := httptest.NewRequest("GET", "/api/v1/projects", nil)
		r.Header.Set("Authorization", "Bearer "+secret)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("valid bearer got %d, want 200: %s", w.Code, w.Body.String())
		}

		r2 := httptest.NewRequest("GET", "/api/v1/auth/status", nil)
		r2.Header.Set("Authorization", "Bearer "+secret)
		w2 := httptest.NewRecorder()
		h.ServeHTTP(w2, r2)
		var out map[string]bool
		if err := json.Unmarshal(w2.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if !out["required"] || !out["authenticated"] {
			t.Fatalf("auth/status with bearer = %v", out)
		}
	}

	// Wrong token in POST /api/v1/auth/session -> 401 with specific message and no cookie.
	{
		r := httptest.NewRequest("POST", "/api/v1/auth/session", bytes.NewBufferString(`{"token":"nope"}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("wrong session login got %d, want 401", w.Code)
		}
		if len(w.Result().Cookies()) != 0 {
			t.Fatalf("unexpected cookies on failed login: %v", w.Result().Cookies())
		}
		var body struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Error.Code != "unauthorized" || body.Error.Message != "访问密钥无效" {
			t.Fatalf("unexpected invalid token error: %+v", body.Error)
		}
	}

	// Valid login over HTTP sets non-Secure HttpOnly SameSite=Lax Path=/api cookie.
	var sessionCookie *http.Cookie
	{
		r := httptest.NewRequest("POST", "/api/v1/auth/session", bytes.NewBufferString(`{"token":"`+secret+`"}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("valid session login got %d, want 200: %s", w.Code, w.Body.String())
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("expected 1 cookie, got %d", len(cookies))
		}
		sessionCookie = cookies[0]
		if sessionCookie.Name != "nestory_session" || !sessionCookie.HttpOnly || sessionCookie.SameSite != http.SameSiteLaxMode || sessionCookie.Path != "/api" || sessionCookie.Secure {
			t.Fatalf("unexpected cookie attributes: %+v", sessionCookie)
		}
		if sessionCookie.Value == "" || sessionCookie.Value == secret {
			t.Fatalf("cookie value must be HMAC digest, got %q", sessionCookie.Value)
		}
	}

	// Valid login behind HTTPS proxy sets Secure=true.
	{
		r := httptest.NewRequest("POST", "/api/v1/auth/session", bytes.NewBufferString(`{"token":"`+secret+`"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("https session login got %d", w.Code)
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 || !cookies[0].Secure {
			t.Fatalf("expected Secure cookie when X-Forwarded-Proto=https, got %+v", cookies)
		}
	}

	// Valid session cookie unlocks protected routes and auth/status.
	{
		r := httptest.NewRequest("GET", "/api/v1/projects", nil)
		r.AddCookie(sessionCookie)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("cookie auth got %d, want 200", w.Code)
		}

		r2 := httptest.NewRequest("GET", "/api/v1/auth/status", nil)
		r2.AddCookie(sessionCookie)
		w2 := httptest.NewRecorder()
		h.ServeHTTP(w2, r2)
		var out map[string]bool
		if err := json.Unmarshal(w2.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if !out["required"] || !out["authenticated"] {
			t.Fatalf("auth/status with cookie = %v", out)
		}
	}

	// Tampered cookie is rejected.
	{
		r := httptest.NewRequest("GET", "/api/v1/projects", nil)
		r.AddCookie(&http.Cookie{Name: "nestory_session", Value: "tampered"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("tampered cookie got %d, want 401", w.Code)
		}
	}

	// DELETE /api/v1/auth/session clears cookie.
	{
		r := httptest.NewRequest("DELETE", "/api/v1/auth/session", nil)
		r.AddCookie(sessionCookie)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("logout got %d, want 200", w.Code)
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != "nestory_session" || cookies[0].MaxAge != -1 || cookies[0].Path != "/api" || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode {
			t.Fatalf("unexpected logout cookie: %+v", cookies)
		}
		var out map[string]bool
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out["authenticated"] {
			t.Fatalf("expected authenticated=false on logout, got %v", out)
		}
	}
}
