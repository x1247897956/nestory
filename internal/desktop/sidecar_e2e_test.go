package desktop_test

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"noteapp/internal/app"
	"noteapp/internal/backup"
	"noteapp/internal/desktop"
	"noteapp/internal/platform/config"
	"noteapp/internal/platform/database"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestDesktopSidecarProcessE2E(t *testing.T) {
	// 1. Build ./cmd/noteapp-desktop into a temp directory.
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	binDir := t.TempDir()
	binPath := filepath.Join(binDir, "noteapp-desktop")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}
	buildCmd := exec.Command("go", "build", "-o", binPath, "./cmd/noteapp-desktop")
	buildCmd.Dir = repoRoot
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/noteapp-desktop failed: %v\n%s", err, out)
	}

	// 2. Prepare temp web-dist (index.html + static JS/CSS) and data-dir.
	webDist := t.TempDir()
	if err := os.MkdirAll(filepath.Join(webDist, "assets"), 0o750); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(webDist, "index.html"),
		[]byte("<!doctype html><html><head><link rel=\"stylesheet\" href=\"/assets/app.css\"></head><body>NESTORY_E2E_SPA</body></html>"),
		0o644,
	); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(webDist, "assets", "app.js"),
		[]byte("window.__E2E_ASSET__ = 'ok';"),
		0o644,
	); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(webDist, "assets", "app.css"),
		[]byte("body { color: #111; }"),
		0o644,
	); err != nil {
		t.Fatalf("write app.css: %v", err)
	}
	dataDir := t.TempDir()

	// 3. Spawn the compiled sidecar binary as a real child process.
	proc := exec.Command(binPath,
		"--addr", "127.0.0.1:0",
		"--data-dir", dataDir,
		"--web-dist", webDist,
	)
	stdout, err := proc.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	var stderrBuf lockedBuffer
	proc.Stderr = &stderrBuf

	if err := proc.Start(); err != nil {
		t.Fatalf("start sidecar: %v", err)
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- proc.Wait()
	}()
	exited := false
	t.Cleanup(func() {
		if !exited && proc.Process != nil {
			_ = proc.Process.Kill()
			<-waitCh
		}
	})

	// 4. Read stdout until the NESTORY_DESKTOP_READY handshake line (with timeout).
	readyCh := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		found := false
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !found && strings.HasPrefix(line, "NESTORY_DESKTOP_READY ") {
				found = true
				readyCh <- strings.TrimSpace(strings.TrimPrefix(line, "NESTORY_DESKTOP_READY "))
			}
		}
		if !found {
			close(readyCh)
		}
	}()

	var baseURL string
	select {
	case u, ok := <-readyCh:
		if !ok || !strings.HasPrefix(u, "http://127.0.0.1:") {
			t.Fatalf("invalid or missing ready handshake %q; stderr:\n%s", u, stderrBuf.String())
		}
		baseURL = u
	case err := <-waitCh:
		exited = true
		t.Fatalf("sidecar exited before ready: %v; stderr:\n%s", err, stderrBuf.String())
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for NESTORY_DESKTOP_READY; stderr:\n%s", stderrBuf.String())
	}

	client := &http.Client{Timeout: 10 * time.Second}
	doReq := func(method, reqPath string, body any, headers map[string]string) (*http.Response, []byte) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
			}
			reader = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, baseURL+reqPath, reader)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, reqPath, err)
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatalf("read response %s %s: %v", method, reqPath, err)
		}
		return resp, raw
	}

	// 5. Verify static asset serving and SPA deep-link fallback.
	{
		resp, raw := doReq(http.MethodGet, "/assets/app.js", nil, nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "__E2E_ASSET__") {
			t.Fatalf("GET /assets/app.js got %d: %s", resp.StatusCode, raw)
		}
		resp, raw = doReq(http.MethodGet, "/assets/app.css", nil, nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "color: #111") {
			t.Fatalf("GET /assets/app.css got %d: %s", resp.StatusCode, raw)
		}
		resp, raw = doReq(http.MethodGet, "/projects/123", nil, nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "NESTORY_E2E_SPA") {
			t.Fatalf("SPA fallback GET /projects/123 got %d: %s", resp.StatusCode, raw)
		}
	}

	// 6. Verify GET /api/v1/config returns desktop: true.
	{
		resp, raw := doReq(http.MethodGet, "/api/v1/config", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v1/config got %d: %s", resp.StatusCode, raw)
		}
		var cfg map[string]any
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatalf("unmarshal config: %v", err)
		}
		if cfg["desktop"] != true {
			t.Fatalf("local /api/v1/config desktop = %v, want true", cfg["desktop"])
		}
	}

	// 7. Verify GET /api/v1/desktop/connection returns local mode with expected dirs and has_token: false.
	var conn desktop.ConnectionView
	{
		resp, raw := doReq(http.MethodGet, "/api/v1/desktop/connection", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v1/desktop/connection got %d: %s", resp.StatusCode, raw)
		}
		if err := json.Unmarshal(raw, &conn); err != nil {
			t.Fatalf("unmarshal connection: %v", err)
		}
		if conn.Mode != desktop.ModeLocal {
			t.Fatalf("initial mode = %q, want %q", conn.Mode, desktop.ModeLocal)
		}
		if conn.DataDir != dataDir {
			t.Fatalf("data_dir = %q, want %q", conn.DataDir, dataDir)
		}
		wantBackupsDir := filepath.Join(dataDir, "backups")
		if conn.BackupsDir != wantBackupsDir {
			t.Fatalf("backups_dir = %q, want %q", conn.BackupsDir, wantBackupsDir)
		}
		if conn.HasToken {
			t.Fatalf("initial has_token = true, want false")
		}
	}

	// 8. Verify POST /api/v1/backups/run creates a real .zip snapshot and GET /api/v1/backups lists it.
	{
		resp, raw := doReq(http.MethodPost, "/api/v1/backups/run", nil, map[string]string{"Origin": baseURL})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("POST /api/v1/backups/run got %d: %s", resp.StatusCode, raw)
		}
		var runState backup.State
		if err := json.Unmarshal(raw, &runState); err != nil {
			t.Fatalf("unmarshal backup run state: %v", err)
		}
		if len(runState.Items) != 1 {
			t.Fatalf("expected 1 backup item after run, got %d: %+v", len(runState.Items), runState.Items)
		}
		snapName := runState.Items[0].Name
		if !strings.HasSuffix(snapName, ".zip") || runState.Items[0].Size <= 0 {
			t.Fatalf("unexpected backup item: %+v", runState.Items[0])
		}
		snapPath := filepath.Join(conn.BackupsDir, snapName)
		zr, err := zip.OpenReader(snapPath)
		if err != nil {
			t.Fatalf("open backup zip %s: %v", snapPath, err)
		}
		if len(zr.File) == 0 {
			zr.Close()
			t.Fatalf("backup zip %s is empty", snapPath)
		}
		zr.Close()

		resp, raw = doReq(http.MethodGet, "/api/v1/backups", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v1/backups got %d: %s", resp.StatusCode, raw)
		}
		var listState backup.State
		if err := json.Unmarshal(raw, &listState); err != nil {
			t.Fatalf("unmarshal backups list: %v", err)
		}
		if len(listState.Items) != 1 || listState.Items[0].Name != snapName {
			t.Fatalf("GET /api/v1/backups items = %+v, want [%s]", listState.Items, snapName)
		}
	}

	// 9. Start a real mock remote Nestory server mounting app.New with AccessToken and gzip enabled.
	const secretToken = "secret-token"
	remoteDataDir := t.TempDir()
	remoteDB, err := database.Open(context.Background(), filepath.Join(remoteDataDir, "remote.db"))
	if err != nil {
		t.Fatalf("open remote db: %v", err)
	}
	defer remoteDB.Close()

	remoteHandler := app.New(remoteDB, config.Config{
		DataDir:      remoteDataDir,
		Timezone:     "Asia/Shanghai",
		AccessToken:  secretToken,
		Desktop:      false,
		AllowedHosts: []string{"127.0.0.1", "localhost", "::1"},
	})
	remoteSrv := httptest.NewServer(remoteHandler)
	defer remoteSrv.Close()

	// 10. Test POST /api/v1/desktop/connection/test with wrong token -> 401, right token -> 200 { ok: true, version }.
	{
		resp, raw := doReq(http.MethodPost, "/api/v1/desktop/connection/test", map[string]string{
			"remote_url": remoteSrv.URL,
			"token":      "wrong-token",
		}, map[string]string{"Origin": baseURL})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("connection test with wrong token got %d, want 401: %s", resp.StatusCode, raw)
		}

		resp, raw = doReq(http.MethodPost, "/api/v1/desktop/connection/test", map[string]string{
			"remote_url": remoteSrv.URL,
			"token":      secretToken,
		}, map[string]string{"Origin": baseURL})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("connection test with valid token got %d, want 200: %s", resp.StatusCode, raw)
		}
		var out struct {
			OK      bool   `json:"ok"`
			Version string `json:"version"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal connection test: %v", err)
		}
		if !out.OK || strings.TrimSpace(out.Version) == "" {
			t.Fatalf("unexpected connection test payload: %+v", out)
		}
	}

	// 11. Switch to remote mode with token; verify has_token: true and token is never leaked.
	{
		resp, raw := doReq(http.MethodPut, "/api/v1/desktop/connection", map[string]any{
			"mode":       desktop.ModeRemote,
			"remote_url": remoteSrv.URL,
			"token":      secretToken,
		}, map[string]string{"Origin": baseURL})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT remote connection got %d: %s", resp.StatusCode, raw)
		}
		if strings.Contains(string(raw), secretToken) {
			t.Fatalf("PUT connection response leaked token: %s", raw)
		}

		resp, raw = doReq(http.MethodGet, "/api/v1/desktop/connection", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET remote connection got %d: %s", resp.StatusCode, raw)
		}
		if strings.Contains(string(raw), secretToken) {
			t.Fatalf("GET connection response leaked token: %s", raw)
		}
		var remoteConn desktop.ConnectionView
		if err := json.Unmarshal(raw, &remoteConn); err != nil {
			t.Fatalf("unmarshal remote connection: %v", err)
		}
		if remoteConn.Mode != desktop.ModeRemote || remoteConn.RemoteURL != remoteSrv.URL || !remoteConn.HasToken {
			t.Fatalf("unexpected remote connection state: %+v", remoteConn)
		}
	}

	// 12. Verify proxied GET /api/v1/config still has desktop: true (even with Accept-Encoding: gzip),
	// and authenticated remote API calls succeed without client Authorization header.
	{
		resp, raw := doReq(http.MethodGet, "/api/v1/config", nil, map[string]string{"Accept-Encoding": "gzip"})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("proxied GET /api/v1/config got %d: %s", resp.StatusCode, raw)
		}
		var cfg map[string]any
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatalf("unmarshal proxied config: %v (raw=%s)", err, raw)
		}
		if cfg["desktop"] != true {
			t.Fatalf("proxied /api/v1/config desktop = %v, want true", cfg["desktop"])
		}

		// Create and list a project on the authenticated remote server without sending Authorization.
		resp, raw = doReq(http.MethodPost, "/api/v1/projects", map[string]string{
			"title": "Remote E2E Project",
		}, map[string]string{"Origin": baseURL})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("proxied POST /api/v1/projects got %d: %s", resp.StatusCode, raw)
		}

		resp, raw = doReq(http.MethodGet, "/api/v1/projects", nil, nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "Remote E2E Project") {
			t.Fatalf("proxied GET /api/v1/projects got %d: %s", resp.StatusCode, raw)
		}
	}

	// 13. Switch back to local mode cleanly and verify local state is active again.
	{
		resp, raw := doReq(http.MethodPut, "/api/v1/desktop/connection", map[string]any{
			"mode": desktop.ModeLocal,
		}, map[string]string{"Origin": baseURL})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT local connection got %d: %s", resp.StatusCode, raw)
		}
		var backConn desktop.ConnectionView
		if err := json.Unmarshal(raw, &backConn); err != nil {
			t.Fatalf("unmarshal local connection: %v", err)
		}
		if backConn.Mode != desktop.ModeLocal {
			t.Fatalf("mode after switch back = %q, want %q", backConn.Mode, desktop.ModeLocal)
		}

		resp, raw = doReq(http.MethodGet, "/api/v1/projects", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("local GET /api/v1/projects got %d: %s", resp.StatusCode, raw)
		}
		if strings.Contains(string(raw), "Remote E2E Project") {
			t.Fatalf("local projects unexpectedly contains remote project: %s", raw)
		}
	}

	// 14. Send SIGTERM (Unix) and verify graceful exit within timeout.
	sig := os.Signal(syscall.SIGTERM)
	if runtime.GOOS == "windows" {
		sig = os.Interrupt
	}
	if err := proc.Process.Signal(sig); err != nil {
		t.Fatalf("signal sidecar: %v", err)
	}
	select {
	case err := <-waitCh:
		exited = true
		if err != nil {
			t.Fatalf("sidecar did not exit cleanly after %v: %v; stderr:\n%s", sig, err, stderrBuf.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("sidecar did not exit within 10s after %v; stderr:\n%s", sig, stderrBuf.String())
	}
}
