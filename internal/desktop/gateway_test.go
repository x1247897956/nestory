package desktop_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"noteapp/internal/app"
	"noteapp/internal/desktop"
	"noteapp/internal/platform/buildinfo"
	"noteapp/internal/platform/config"
	"noteapp/internal/platform/database"
)

func makeWebDist(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><html><body>NESTORY_SPA</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("console.log('ok');"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func startRemoteNestory(t *testing.T, accessToken string) (*httptest.Server, func()) {
	t.Helper()
	dir := t.TempDir()
	db, err := database.Open(context.Background(), filepath.Join(dir, "remote.db"))
	if err != nil {
		t.Fatal(err)
	}
	handler := app.New(db, config.Config{
		DataDir:      dir,
		Timezone:     "Asia/Shanghai",
		AccessToken:  accessToken,
		Desktop:      false,
		AllowedHosts: []string{"127.0.0.1", "localhost", "::1"},
	})
	srv := httptest.NewServer(handler)
	return srv, func() {
		srv.Close()
		_ = db.Close()
	}
}

func TestGatewayLocalStaticAndMissingDist(t *testing.T) {
	dataDir := t.TempDir()
	webDist := makeWebDist(t)
	gw, err := desktop.NewGateway(desktop.Options{
		DataDir:    dataDir,
		WebDistDir: webDist,
		Timezone:   "Asia/Shanghai",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()

	// Static asset served.
	{
		w := httptest.NewRecorder()
		gw.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:9999/assets/app.js", nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "console.log('ok')") {
			t.Fatalf("static asset got %d: %s", w.Code, w.Body.String())
		}
	}
	// Missing asset returns 404.
	{
		w := httptest.NewRecorder()
		gw.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:9999/assets/missing.js", nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("missing asset got %d, want 404", w.Code)
		}
	}
	// SPA deep link falls back to index.html.
	{
		w := httptest.NewRecorder()
		gw.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:9999/projects/abc/settings", nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "NESTORY_SPA") {
			t.Fatalf("SPA fallback got %d: %s", w.Code, w.Body.String())
		}
	}
	// Local /api/v1/config has desktop: true.
	{
		w := httptest.NewRecorder()
		gw.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:9999/api/v1/config", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("local config got %d: %s", w.Code, w.Body.String())
		}
		var cfg map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg["desktop"] != true {
			t.Fatalf("local config desktop = %v, want true", cfg["desktop"])
		}
	}

	// Missing web/dist returns graceful 503.
	gwMissing, err := desktop.NewGateway(desktop.Options{
		DataDir:    t.TempDir(),
		WebDistDir: filepath.Join(t.TempDir(), "does-not-exist"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gwMissing.Close()
	{
		w := httptest.NewRecorder()
		gwMissing.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:9999/", nil))
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("missing dist got %d, want 503", w.Code)
		}
	}
}

func TestGatewayDualModeSwitchProxyAndPersistence(t *testing.T) {
	origVer := buildinfo.Version
	buildinfo.Version = "v1.2.3-test"
	t.Cleanup(func() { buildinfo.Version = origVer })

	const secret = "remote-nestory-secret"
	remoteSrv, stopRemote := startRemoteNestory(t, secret)
	defer stopRemote()

	dataDir := t.TempDir()
	webDist := makeWebDist(t)
	gw, err := desktop.NewGateway(desktop.Options{
		DataDir:    dataDir,
		WebDistDir: webDist,
		Timezone:   "Asia/Shanghai",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()

	gwSrv := httptest.NewServer(gw)
	defer gwSrv.Close()

	doJSON := func(method, p string, body any, extraHeaders map[string]string) (*http.Response, []byte) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, gwSrv.URL+p, reader)
		if err != nil {
			t.Fatal(err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		return resp, raw
	}

	// 1. Initial connection state is local.
	resp, raw := doJSON("GET", "/api/v1/desktop/connection", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET connection got %d: %s", resp.StatusCode, raw)
	}
	var conn desktop.ConnectionView
	if err := json.Unmarshal(raw, &conn); err != nil {
		t.Fatal(err)
	}
	if conn.Mode != "local" || conn.DataDir != dataDir || conn.BackupsDir != filepath.Join(dataDir, "backups") || conn.HasToken {
		t.Fatalf("unexpected initial connection: %+v", conn)
	}

	// Create a project in local mode.
	resp, raw = doJSON("POST", "/api/v1/projects", map[string]string{"title": "Local Only Project"}, map[string]string{"Origin": gwSrv.URL})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("local create project got %d: %s", resp.StatusCode, raw)
	}

	// 2. Test connection endpoint: invalid URL -> 400, missing token -> 401, valid token -> 200.
	resp, _ = doJSON("POST", "/api/v1/desktop/connection/test", map[string]string{"remote_url": "ftp://invalid"}, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid url test got %d, want 400", resp.StatusCode)
	}
	resp, _ = doJSON("POST", "/api/v1/desktop/connection/test", map[string]string{"remote_url": remoteSrv.URL}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token test got %d, want 401", resp.StatusCode)
	}
	resp, raw = doJSON("POST", "/api/v1/desktop/connection/test", map[string]string{"remote_url": remoteSrv.URL, "token": secret}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid remote test got %d: %s", resp.StatusCode, raw)
	}
	var testOut struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &testOut); err != nil {
		t.Fatal(err)
	}
	if !testOut.OK || testOut.Version != "v1.2.3-test" {
		t.Fatalf("unexpected test output: %+v", testOut)
	}

	// 3. Switch to remote mode via PUT /api/v1/desktop/connection.
	resp, raw = doJSON("PUT", "/api/v1/desktop/connection", map[string]any{
		"mode":       "remote",
		"remote_url": remoteSrv.URL,
		"token":      secret,
	}, map[string]string{"Origin": gwSrv.URL})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT remote connection got %d: %s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("connection response leaked token: %s", raw)
	}
	if err := json.Unmarshal(raw, &conn); err != nil {
		t.Fatal(err)
	}
	if conn.Mode != "remote" || conn.RemoteURL != remoteSrv.URL || !conn.HasToken {
		t.Fatalf("unexpected remote connection view: %+v", conn)
	}

	// Verify desktop-config.json permissions (0600 on Unix).
	cfgPath := filepath.Join(dataDir, "desktop-config.json")
	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("desktop-config.json mode = %o, want 0600", info.Mode().Perm())
	}

	// Test connection with empty token falls back to saved token for same remote_url.
	resp, raw = doJSON("POST", "/api/v1/desktop/connection/test", map[string]string{"remote_url": remoteSrv.URL}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("saved-token fallback test got %d: %s", resp.StatusCode, raw)
	}

	// 4. Remote mode proxy rewrites /api/v1/config to include desktop: true (even though remote has desktop: false).
	resp, raw = doJSON("GET", "/api/v1/config", nil, map[string]string{"Accept-Encoding": "gzip"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("remote proxied config got %d: %s", resp.StatusCode, raw)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("failed to parse proxied config: %v (raw=%s)", err, raw)
	}
	if cfg["desktop"] != true {
		t.Fatalf("proxied config desktop = %v, want true", cfg["desktop"])
	}

	// 5. Remote mode proxy rewrites Origin & Host and injects Bearer token for mutating API calls.
	resp, raw = doJSON("POST", "/api/v1/projects", map[string]string{"title": "Remote Project"}, map[string]string{"Origin": gwSrv.URL})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("remote proxied create project got %d: %s", resp.StatusCode, raw)
	}
	resp, raw = doJSON("GET", "/api/v1/projects", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "Remote Project") || strings.Contains(string(raw), "Local Only Project") {
		t.Fatalf("expected only remote projects, got %d: %s", resp.StatusCode, raw)
	}

	// 6. Verify Set-Cookie Secure stripping over local HTTP proxy.
	cookieSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{
			Name:     "nestory_session",
			Value:    "abc123",
			Path:     "/api",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   true,
		})
		w.WriteHeader(http.StatusOK)
	}))
	defer cookieSrv.Close()

	resp, _ = doJSON("PUT", "/api/v1/desktop/connection", map[string]any{
		"mode":       "remote",
		"remote_url": cookieSrv.URL,
	}, map[string]string{"Origin": gwSrv.URL})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch to cookieSrv got %d", resp.StatusCode)
	}
	resp, _ = doJSON("POST", "/api/v1/auth/session", map[string]string{"token": "x"}, nil)
	cookies := resp.Cookies()
	if len(cookies) != 1 || cookies[0].Secure {
		t.Fatalf("expected Secure stripped from proxied Set-Cookie, got %+v", cookies)
	}

	// 7. Clear token and switch back to local mode; local data is still intact.
	resp, raw = doJSON("PUT", "/api/v1/desktop/connection", map[string]any{
		"mode":        "local",
		"clear_token": true,
	}, map[string]string{"Origin": gwSrv.URL})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch back to local got %d: %s", resp.StatusCode, raw)
	}
	if err := json.Unmarshal(raw, &conn); err != nil {
		t.Fatal(err)
	}
	if conn.Mode != "local" || conn.HasToken {
		t.Fatalf("expected local mode with cleared token, got %+v", conn)
	}
	resp, raw = doJSON("GET", "/api/v1/projects", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "Local Only Project") {
		t.Fatalf("local projects after switch back = %d: %s", resp.StatusCode, raw)
	}

	// 8. Re-open gateway on same dataDir preserves saved remote config across restarts.
	resp, _ = doJSON("PUT", "/api/v1/desktop/connection", map[string]any{
		"mode":       "remote",
		"remote_url": remoteSrv.URL,
		"token":      secret,
	}, map[string]string{"Origin": gwSrv.URL})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("re-save remote got %d", resp.StatusCode)
	}
	gwSrv.Close()
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}

	gw2, err := desktop.NewGateway(desktop.Options{
		DataDir:    dataDir,
		WebDistDir: webDist,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gw2.Close()

	w := httptest.NewRecorder()
	gw2.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:9999/api/v1/desktop/connection", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("reopened connection got %d", w.Code)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &conn); err != nil {
		t.Fatal(err)
	}
	if conn.Mode != "remote" || conn.RemoteURL != remoteSrv.URL || !conn.HasToken {
		t.Fatalf("persisted config not restored: %+v", conn)
	}
}

func TestGatewayTestConnectionClearToken(t *testing.T) {
	const secret = "remote-nestory-secret"
	remoteSrv, stopRemote := startRemoteNestory(t, secret)
	defer stopRemote()

	gw, err := desktop.NewGateway(desktop.Options{
		DataDir:    t.TempDir(),
		WebDistDir: makeWebDist(t),
		Timezone:   "Asia/Shanghai",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()

	gwSrv := httptest.NewServer(gw)
	defer gwSrv.Close()

	doJSON := func(method, p string, body any, extraHeaders map[string]string) (*http.Response, []byte) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, gwSrv.URL+p, reader)
		if err != nil {
			t.Fatal(err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		return resp, raw
	}

	// Save remote connection with token.
	resp, raw := doJSON("PUT", "/api/v1/desktop/connection", map[string]any{
		"mode":       "remote",
		"remote_url": remoteSrv.URL,
		"token":      secret,
	}, map[string]string{"Origin": gwSrv.URL})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT remote connection got %d: %s", resp.StatusCode, raw)
	}

	// 1. clear_token: true skips saved-token fallback -> 401 with expected error message.
	resp, raw = doJSON("POST", "/api/v1/desktop/connection/test", map[string]any{
		"remote_url":  remoteSrv.URL,
		"clear_token": true,
	}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("clear_token test got %d, want 401: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "远程服务器需要有效的访问密钥") {
		t.Fatalf("clear_token test body = %s, want message containing 远程服务器需要有效的访问密钥", raw)
	}

	// 2. clear_token: true takes precedence over explicit token -> 401.
	resp, raw = doJSON("POST", "/api/v1/desktop/connection/test", map[string]any{
		"remote_url":  remoteSrv.URL,
		"token":       secret,
		"clear_token": true,
	}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("clear_token + token test got %d, want 401: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "远程服务器需要有效的访问密钥") {
		t.Fatalf("clear_token + token test body = %s, want message containing 远程服务器需要有效的访问密钥", raw)
	}

	// 3. Test connection is read-only: subsequent request without clear_token still falls back to saved token -> 200.
	resp, raw = doJSON("POST", "/api/v1/desktop/connection/test", map[string]any{
		"remote_url": remoteSrv.URL,
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("post-clear_token fallback test got %d, want 200: %s", resp.StatusCode, raw)
	}
	resp, raw = doJSON("GET", "/api/v1/desktop/connection", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET connection got %d: %s", resp.StatusCode, raw)
	}
	var conn desktop.ConnectionView
	if err := json.Unmarshal(raw, &conn); err != nil {
		t.Fatal(err)
	}
	if !conn.HasToken {
		t.Fatalf("expected persisted token to remain intact after test connection, got %+v", conn)
	}

	// 4. Probing an unauthenticated remote with clear_token: true sends no Authorization header and returns 200.
	var (
		mu            sync.Mutex
		receivedPaths []string
		authHeaders   []string
	)
	noAuthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		receivedPaths = append(receivedPaths, r.URL.Path)
		authHeaders = append(authHeaders, r.Header.Values("Authorization")...)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/auth/status":
			_, _ = w.Write([]byte(`{"required":false,"authenticated":true}`))
		case "/api/v1/config":
			_, _ = w.Write([]byte(`{"version":"v1.2.3-noauth","timezone":"Asia/Shanghai"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer noAuthSrv.Close()

	// Save a token for noAuthSrv as well to prove clear_token suppresses fallback on unauthenticated probes.
	resp, raw = doJSON("PUT", "/api/v1/desktop/connection", map[string]any{
		"mode":       "remote",
		"remote_url": noAuthSrv.URL,
		"token":      secret,
	}, map[string]string{"Origin": gwSrv.URL})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT noAuthSrv connection got %d: %s", resp.StatusCode, raw)
	}

	resp, raw = doJSON("POST", "/api/v1/desktop/connection/test", map[string]any{
		"remote_url":  noAuthSrv.URL,
		"clear_token": true,
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("no-auth clear_token test got %d, want 200: %s", resp.StatusCode, raw)
	}
	var testOut struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &testOut); err != nil {
		t.Fatal(err)
	}
	if !testOut.OK || testOut.Version != "v1.2.3-noauth" {
		t.Fatalf("unexpected no-auth test output: %+v", testOut)
	}
	mu.Lock()
	gotPaths := append([]string(nil), receivedPaths...)
	gotAuth := append([]string(nil), authHeaders...)
	mu.Unlock()
	if len(gotPaths) != 2 || gotPaths[0] != "/api/v1/auth/status" || gotPaths[1] != "/api/v1/config" {
		t.Fatalf("unexpected probed paths: %v", gotPaths)
	}
	if len(gotAuth) != 0 {
		t.Fatalf("expected no Authorization header with clear_token: true, got %v", gotAuth)
	}
}
