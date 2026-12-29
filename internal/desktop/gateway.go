package desktop

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"noteapp/internal/app"
	"noteapp/internal/backup"
	"noteapp/internal/notify"
	"noteapp/internal/platform/config"
	"noteapp/internal/platform/database"
	"noteapp/internal/platform/httpx"
)

const (
	ModeLocal  = "local"
	ModeRemote = "remote"

	configFileName = "desktop-config.json"
)

// StoredConfig is persisted to <AppDataDir>/desktop-config.json (0600).
type StoredConfig struct {
	Mode      string `json:"mode"`
	RemoteURL string `json:"remote_url"`
	Token     string `json:"token"`
}

// ConnectionView is returned by GET/PUT /api/v1/desktop/connection (never echoes token).
type ConnectionView struct {
	Mode       string `json:"mode"`
	DataDir    string `json:"data_dir"`
	BackupsDir string `json:"backups_dir"`
	RemoteURL  string `json:"remote_url"`
	HasToken   bool   `json:"has_token"`
}

// ConnectionTestInput is accepted by POST /api/v1/desktop/connection/test.
type ConnectionTestInput struct {
	RemoteURL  string `json:"remote_url"`
	Token      string `json:"token"`
	ClearToken bool   `json:"clear_token"`
}

// ConnectionUpdateInput is accepted by PUT /api/v1/desktop/connection.
type ConnectionUpdateInput struct {
	Mode       string `json:"mode"`
	RemoteURL  string `json:"remote_url"`
	Token      string `json:"token"`
	ClearToken bool   `json:"clear_token"`
}

// Options configures a Desktop Gateway instance.
type Options struct {
	DataDir     string
	WebDistDir  string
	Timezone    string
	UploadLimit int64
	DevOrigin   string
	SMTP        config.SMTP
	HTTPClient  *http.Client
}

// DefaultDataDir returns the OS-appropriate Nestory application data directory.
func DefaultDataDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "Nestory"), nil
}

// ResolveWebDist locates the built frontend directory on disk without go:embed.
// Order: explicit flag -> APP_WEB_DIST -> <exe-dir>/web-dist -> <exe-dir>/../Resources/web-dist -> <cwd>/web/dist.
func ResolveWebDist(explicit string) string {
	if v := strings.TrimSpace(explicit); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
		return v
	}
	candidates := []string{}
	if v := strings.TrimSpace(os.Getenv("APP_WEB_DIST")); v != "" {
		candidates = append(candidates, v)
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "web-dist"),
			filepath.Join(exeDir, "..", "Resources", "web-dist"),
		)
	}
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(cwd, "web", "dist"))
	}
	for _, dir := range candidates {
		if hasIndexHTML(dir) {
			if abs, err := filepath.Abs(dir); err == nil {
				return abs
			}
			return dir
		}
	}
	return ""
}

func hasIndexHTML(dir string) bool {
	if dir == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(dir, "index.html"))
	return err == nil && !info.IsDir()
}

type localRuntime struct {
	db      *sql.DB
	handler http.Handler
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func (rt *localRuntime) stop() {
	if rt == nil {
		return
	}
	if rt.cancel != nil {
		rt.cancel()
	}
	rt.wg.Wait()
	if rt.db != nil {
		_ = rt.db.Close()
	}
}

// Gateway serves static frontend files, /api/v1/desktop/* control routes,
// and either an in-process Nestory app (local mode) or a streaming reverse proxy (remote mode).
type Gateway struct {
	opts       Options
	dataDir    string
	webDistDir string
	client     *http.Client

	mu       sync.RWMutex
	cfg      StoredConfig
	local    *localRuntime
	apiProxy http.Handler
	closed   bool
}

// NewGateway loads desktop-config.json and initializes the active local or remote runtime.
func NewGateway(opts Options) (*Gateway, error) {
	dataDir := strings.TrimSpace(opts.DataDir)
	if dataDir == "" {
		var err error
		dataDir, err = DefaultDataDir()
		if err != nil {
			return nil, fmt.Errorf("resolve data dir: %w", err)
		}
	}
	if abs, err := filepath.Abs(dataDir); err == nil {
		dataDir = abs
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}

	tz := strings.TrimSpace(opts.Timezone)
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		tz = "Asia/Shanghai"
	}
	opts.Timezone = tz
	if opts.UploadLimit <= 0 {
		opts.UploadLimit = 20 << 20
	}

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout: 10 * time.Second,
			Transport: &http.Transport{
				Proxy: http.ProxyFromEnvironment,
				DialContext: (&net.Dialer{
					Timeout:   5 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				MaxIdleConns:          10,
				IdleConnTimeout:       60 * time.Second,
				TLSHandshakeTimeout:   5 * time.Second,
				ExpectContinueTimeout: 1 * time.Second,
			},
		}
	}

	g := &Gateway{
		opts:       opts,
		dataDir:    dataDir,
		webDistDir: ResolveWebDist(opts.WebDistDir),
		client:     client,
	}

	cfg, err := g.loadConfig()
	if err != nil {
		return nil, err
	}
	if err := g.activateLocked(cfg); err != nil {
		return nil, err
	}
	return g, nil
}

// DataDir returns the resolved desktop application data directory.
func (g *Gateway) DataDir() string {
	return g.dataDir
}

// BackupsDir returns the resolved local auto-backups directory.
func (g *Gateway) BackupsDir() string {
	return filepath.Join(g.dataDir, "backups")
}

// Close shuts down local schedulers and closes the local SQLite database.
func (g *Gateway) Close() error {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return nil
	}
	g.closed = true
	rt := g.local
	g.local = nil
	g.apiProxy = nil
	g.mu.Unlock()

	rt.stop()
	return nil
}

func (g *Gateway) configPath() string {
	return filepath.Join(g.dataDir, configFileName)
}

func (g *Gateway) loadConfig() (StoredConfig, error) {
	def := StoredConfig{Mode: ModeLocal}
	raw, err := os.ReadFile(g.configPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return def, nil
		}
		return def, err
	}
	var cfg StoredConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		slog.Warn("desktop-config.json corrupted, falling back to local mode", "error", err)
		return def, nil
	}
	cfg.Mode = strings.ToLower(strings.TrimSpace(cfg.Mode))
	cfg.RemoteURL = strings.TrimRight(strings.TrimSpace(cfg.RemoteURL), "/")
	cfg.Token = strings.TrimSpace(cfg.Token)
	if cfg.Mode != ModeRemote {
		cfg.Mode = ModeLocal
	} else if _, err := validateRemoteURL(cfg.RemoteURL); err != nil {
		slog.Warn("desktop-config.json has invalid remote_url, falling back to local mode", "error", err)
		cfg.Mode = ModeLocal
	}
	return cfg, nil
}

func (g *Gateway) saveConfig(cfg StoredConfig) error {
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(g.dataDir, ".desktop-config-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, g.configPath()); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (g *Gateway) startLocalRuntime() (*localRuntime, error) {
	if err := os.MkdirAll(g.dataDir, 0o750); err != nil {
		return nil, err
	}
	db, err := database.Open(context.Background(), filepath.Join(g.dataDir, "noteapp.db"))
	if err != nil {
		return nil, err
	}
	localCfg := config.Config{
		DataDir:      g.dataDir,
		Timezone:     g.opts.Timezone,
		UploadLimit:  g.opts.UploadLimit,
		DevOrigin:    g.opts.DevOrigin,
		Desktop:      true,
		AllowedHosts: []string{"localhost", "127.0.0.1", "::1"},
		SMTP:         g.opts.SMTP,
	}
	handler := app.New(db, localCfg)

	loc, err := time.LoadLocation(localCfg.Timezone)
	if err != nil {
		loc = time.UTC
	}
	bgCtx, cancel := context.WithCancel(context.Background())
	rt := &localRuntime{
		db:      db,
		handler: handler,
		cancel:  cancel,
	}

	settingsStore := notify.NewSettingsStore(db, localCfg.SMTP, time.Now)
	notifyScheduler := notify.NewDynamicScheduler(db, settingsStore, nil, loc, time.Now)
	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		notifyScheduler.Run(bgCtx)
	}()

	backupScheduler := backup.NewScheduler(backup.New(db, g.dataDir, time.Now), backup.DefaultTick, backup.DefaultInterval)
	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		backupScheduler.Run(bgCtx)
	}()

	return rt, nil
}

func (g *Gateway) activateLocked(cfg StoredConfig) error {
	if cfg.Mode == ModeRemote {
		target, err := validateRemoteURL(cfg.RemoteURL)
		if err != nil {
			return err
		}
		proxy := newRemoteProxy(target, cfg.Token)
		oldLocal := g.local
		g.local = nil
		g.apiProxy = proxy
		g.cfg = cfg
		if oldLocal != nil {
			oldLocal.stop()
		}
		return nil
	}

	// Local mode: reuse running local runtime if already active.
	if g.local == nil {
		rt, err := g.startLocalRuntime()
		if err != nil {
			return err
		}
		g.local = rt
	}
	g.apiProxy = nil
	g.cfg = cfg
	return nil
}

func (g *Gateway) connectionViewLocked() ConnectionView {
	return ConnectionView{
		Mode:       g.cfg.Mode,
		DataDir:    g.dataDir,
		BackupsDir: g.BackupsDir(),
		RemoteURL:  g.cfg.RemoteURL,
		HasToken:   g.cfg.Token != "",
	}
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")

	clean := path.Clean(r.URL.Path)
	if clean == "/api/v1/desktop" || strings.HasPrefix(clean, "/api/v1/desktop/") {
		g.serveDesktopControl(w, r, clean)
		return
	}
	if clean == "/api" || strings.HasPrefix(clean, "/api/") {
		g.serveAPI(w, r)
		return
	}
	g.serveStatic(w, r, clean)
}

func (g *Gateway) serveAPI(w http.ResponseWriter, r *http.Request) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.closed {
		httpx.Fail(w, &httpx.Error{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: "桌面网关已关闭"})
		return
	}
	var handler http.Handler
	if g.cfg.Mode == ModeRemote {
		handler = g.apiProxy
	} else if g.local != nil {
		handler = g.local.handler
	}
	if handler == nil {
		httpx.Fail(w, &httpx.Error{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: "后端服务未就绪"})
		return
	}
	handler.ServeHTTP(w, r)
}

func (g *Gateway) serveDesktopControl(w http.ResponseWriter, r *http.Request, clean string) {
	host, _, err := config.NormalizeAuthority(r.Host)
	if err != nil || (host != "localhost" && host != "127.0.0.1" && host != "::1") {
		httpx.Fail(w, &httpx.Error{Status: http.StatusForbidden, Code: "forbidden", Message: "不允许的请求主机"})
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
		if origin := r.Header.Get("Origin"); origin != "" && !allowedDesktopOrigin(origin, r, g.opts.DevOrigin) {
			httpx.Fail(w, &httpx.Error{Status: http.StatusForbidden, Code: "forbidden", Message: "不允许的请求来源"})
			return
		}
	}

	switch {
	case clean == "/api/v1/desktop/connection" && r.Method == http.MethodGet:
		g.handleGetConnection(w, r)
	case clean == "/api/v1/desktop/connection" && r.Method == http.MethodPut:
		g.handlePutConnection(w, r)
	case clean == "/api/v1/desktop/connection/test" && r.Method == http.MethodPost:
		g.handleTestConnection(w, r)
	default:
		httpx.Fail(w, httpx.NotFound)
	}
}

func allowedDesktopOrigin(origin string, r *http.Request, devOrigin string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	if devOrigin != "" {
		if du, err := url.Parse(devOrigin); err == nil && strings.EqualFold(du.Scheme, u.Scheme) && strings.EqualFold(du.Host, u.Host) {
			return true
		}
	}
	reqScheme := "http"
	if r.TLS != nil {
		reqScheme = "https"
	}
	return strings.EqualFold(u.Scheme, reqScheme) && strings.EqualFold(u.Host, r.Host)
}

func (g *Gateway) handleGetConnection(w http.ResponseWriter, _ *http.Request) {
	g.mu.RLock()
	view := g.connectionViewLocked()
	g.mu.RUnlock()
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, view)
}

func (g *Gateway) handlePutConnection(w http.ResponseWriter, r *http.Request) {
	var in ConnectionUpdateInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Fail(w, err)
		return
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode != ModeLocal && mode != ModeRemote {
		httpx.Fail(w, httpx.Invalid("连接模式必须为 local 或 remote"))
		return
	}

	remoteURL := strings.TrimRight(strings.TrimSpace(in.RemoteURL), "/")
	if mode == ModeRemote {
		if _, err := validateRemoteURL(remoteURL); err != nil {
			httpx.Fail(w, err)
			return
		}
	} else if remoteURL != "" {
		if _, err := validateRemoteURL(remoteURL); err != nil {
			httpx.Fail(w, err)
			return
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		httpx.Fail(w, &httpx.Error{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: "桌面网关已关闭"})
		return
	}

	nextCfg := g.cfg
	nextCfg.Mode = mode
	if mode == ModeRemote || remoteURL != "" {
		nextCfg.RemoteURL = remoteURL
	}
	switch {
	case in.ClearToken:
		nextCfg.Token = ""
	case strings.TrimSpace(in.Token) != "":
		nextCfg.Token = strings.TrimSpace(in.Token)
	}

	if err := g.saveConfig(nextCfg); err != nil {
		httpx.Fail(w, err)
		return
	}
	if err := g.activateLocked(nextCfg); err != nil {
		_ = g.saveConfig(g.cfg)
		httpx.Fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, g.connectionViewLocked())
}

func (g *Gateway) handleTestConnection(w http.ResponseWriter, r *http.Request) {
	var in ConnectionTestInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Fail(w, err)
		return
	}
	remoteURL := strings.TrimRight(strings.TrimSpace(in.RemoteURL), "/")
	target, err := validateRemoteURL(remoteURL)
	if err != nil {
		httpx.Fail(w, err)
		return
	}

	token := ""
	if !in.ClearToken {
		token = strings.TrimSpace(in.Token)
		if token == "" {
			g.mu.RLock()
			if g.cfg.RemoteURL == remoteURL && g.cfg.Token != "" {
				token = g.cfg.Token
			}
			g.mu.RUnlock()
		}
	}

	version, probeErr := g.probeRemote(r.Context(), target, token)
	if probeErr != nil {
		httpx.Fail(w, probeErr)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"version": version,
	})
}

func (g *Gateway) probeRemote(ctx context.Context, target *url.URL, token string) (string, error) {
	origin := target.Scheme + "://" + target.Host
	base := strings.TrimRight(target.String(), "/")

	doReq := func(endpoint string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Host = target.Host
		req.Header.Set("Origin", origin)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Accept-Encoding", "identity")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		return g.client.Do(req)
	}

	// 1. Check /api/v1/auth/status (if supported by target).
	authResp, err := doReq("/api/v1/auth/status")
	if err != nil {
		return "", &httpx.Error{
			Status:  http.StatusBadGateway,
			Code:    "upstream_error",
			Message: "无法连接到远程 Nestory 服务器，请检查地址与网络",
		}
	}
	authBody, _ := io.ReadAll(io.LimitReader(authResp.Body, 1<<20))
	authResp.Body.Close()

	switch authResp.StatusCode {
	case http.StatusOK:
		var st struct {
			Required      bool `json:"required"`
			Authenticated bool `json:"authenticated"`
		}
		if err := json.Unmarshal(authBody, &st); err != nil {
			return "", &httpx.Error{
				Status:  http.StatusBadGateway,
				Code:    "upstream_error",
				Message: "远程服务器返回的鉴权状态无效",
			}
		}
		if st.Required && !st.Authenticated {
			return "", &httpx.Error{
				Status:  http.StatusUnauthorized,
				Code:    "unauthorized",
				Message: "远程服务器需要有效的访问密钥",
			}
		}
	case http.StatusUnauthorized:
		return "", &httpx.Error{
			Status:  http.StatusUnauthorized,
			Code:    "unauthorized",
			Message: "访问密钥无效",
		}
	case http.StatusNotFound:
		// Older server without /api/v1/auth/status; continue to /api/v1/config.
	default:
		return "", &httpx.Error{
			Status:  http.StatusBadGateway,
			Code:    "upstream_error",
			Message: fmt.Sprintf("远程服务器返回异常状态码 %d", authResp.StatusCode),
		}
	}

	// 2. Check /api/v1/config.
	cfgResp, err := doReq("/api/v1/config")
	if err != nil {
		return "", &httpx.Error{
			Status:  http.StatusBadGateway,
			Code:    "upstream_error",
			Message: "无法读取远程 Nestory 配置",
		}
	}
	cfgBody, _ := io.ReadAll(io.LimitReader(cfgResp.Body, 1<<20))
	cfgResp.Body.Close()

	if cfgResp.StatusCode == http.StatusUnauthorized {
		return "", &httpx.Error{
			Status:  http.StatusUnauthorized,
			Code:    "unauthorized",
			Message: "访问密钥无效或已过期",
		}
	}
	if cfgResp.StatusCode != http.StatusOK {
		return "", &httpx.Error{
			Status:  http.StatusBadGateway,
			Code:    "upstream_error",
			Message: fmt.Sprintf("远程服务器配置接口返回异常状态码 %d", cfgResp.StatusCode),
		}
	}
	var cfgPayload struct {
		Version  string `json:"version"`
		Timezone string `json:"timezone"`
	}
	if err := json.Unmarshal(cfgBody, &cfgPayload); err != nil || (cfgPayload.Version == "" && cfgPayload.Timezone == "") {
		return "", &httpx.Error{
			Status:  http.StatusBadGateway,
			Code:    "upstream_error",
			Message: "目标地址不是有效的 Nestory 服务器",
		}
	}
	return cfgPayload.Version, nil
}

func validateRemoteURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return nil, httpx.Invalid("请填写远程服务器地址")
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, httpx.Invalid("远程服务器地址必须为有效的 http:// 或 https:// URL")
	}
	if _, _, err := config.NormalizeAuthority(u.Host); err != nil {
		return nil, httpx.Invalid("远程服务器主机名无效")
	}
	return u, nil
}

func newRemoteProxy(target *url.URL, token string) http.Handler {
	origin := target.Scheme + "://" + target.Host
	proxy := &httputil.ReverseProxy{
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = target.Host
			if pr.In.Header.Get("Origin") != "" {
				pr.Out.Header.Set("Origin", origin)
			}
			if token != "" {
				pr.Out.Header.Set("Authorization", "Bearer "+token)
			}
			if pr.In.Method == http.MethodGet && path.Clean(pr.In.URL.Path) == "/api/v1/config" {
				pr.Out.Header.Set("Accept-Encoding", "identity")
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			stripSecureCookies(resp.Header)
			if resp.Request != nil && resp.Request.Method == http.MethodGet &&
				path.Clean(resp.Request.URL.Path) == "/api/v1/config" &&
				resp.StatusCode == http.StatusOK {
				return injectDesktopConfigFlag(resp)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			slog.Warn("remote proxy error", "path", r.URL.Path, "error", err)
			httpx.Fail(w, &httpx.Error{
				Status:  http.StatusBadGateway,
				Code:    "upstream_error",
				Message: "无法连接到远程 Nestory 服务器",
			})
		},
	}
	return proxy
}

func stripSecureCookies(h http.Header) {
	cookies := h.Values("Set-Cookie")
	if len(cookies) == 0 {
		return
	}
	rewritten := make([]string, 0, len(cookies))
	for _, raw := range cookies {
		parts := strings.Split(raw, ";")
		kept := make([]string, 0, len(parts))
		for i, part := range parts {
			if i > 0 && strings.EqualFold(strings.TrimSpace(part), "secure") {
				continue
			}
			kept = append(kept, part)
		}
		rewritten = append(rewritten, strings.Join(kept, ";"))
	}
	h["Set-Cookie"] = rewritten
}

func injectDesktopConfigFlag(resp *http.Response) error {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	resp.Body.Close()
	if err != nil {
		return err
	}
	if strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "gzip") {
		gz, err := gzip.NewReader(bytes.NewReader(raw))
		if err == nil {
			decoded, decErr := io.ReadAll(io.LimitReader(gz, 2<<20))
			_ = gz.Close()
			if decErr == nil {
				raw = decoded
			}
		}
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil || payload == nil {
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		resp.ContentLength = int64(len(raw))
		resp.Header.Del("Content-Encoding")
		resp.Header.Set("Content-Length", strconv.Itoa(len(raw)))
		return nil
	}
	payload["desktop"] = true
	rewritten, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	resp.Body = io.NopCloser(bytes.NewReader(rewritten))
	resp.ContentLength = int64(len(rewritten))
	resp.Header.Del("Content-Encoding")
	resp.Header.Del("Transfer-Encoding")
	resp.Header.Set("Content-Length", strconv.Itoa(len(rewritten)))
	return nil
}

func (g *Gateway) serveStatic(w http.ResponseWriter, r *http.Request, clean string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !hasIndexHTML(g.webDistDir) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("Nestory frontend bundle (web/dist) not found."))
		return
	}
	rel := strings.TrimPrefix(clean, "/")
	if rel != "" {
		candidate := filepath.Join(g.webDistDir, filepath.FromSlash(rel))
		if withinDir(g.webDistDir, candidate) {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				http.ServeFile(w, r, candidate)
				return
			}
		}
		if strings.HasPrefix(clean, "/assets/") {
			http.NotFound(w, r)
			return
		}
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, filepath.Join(g.webDistDir, "index.html"))
}

func withinDir(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
