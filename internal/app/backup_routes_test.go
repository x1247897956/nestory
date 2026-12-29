package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"noteapp/internal/app"
	"noteapp/internal/platform/config"
	"noteapp/internal/platform/database"
)

func TestBackupRoutes(t *testing.T) {
	dir := t.TempDir()
	db, err := database.Open(context.Background(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	h := app.New(db, config.Config{
		DataDir:      dir,
		Timezone:     "Asia/Shanghai",
		AllowedHosts: []string{"example.com", "localhost", "127.0.0.1", "::1"},
	})

	// GET /api/v1/backups serializes empty items as [] (never null).
	{
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/backups", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/backups got %d: %s", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), `"items":[]`) {
			t.Fatalf("expected empty JSON array for items, got: %s", w.Body.String())
		}
		var out struct {
			Enabled    bool   `json:"enabled"`
			KeepCount  int    `json:"keep_count"`
			BackupsDir string `json:"backups_dir"`
			Items      []any  `json:"items"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.Enabled || out.KeepCount != 7 || out.BackupsDir != filepath.Join(dir, "backups") || len(out.Items) != 0 {
			t.Fatalf("unexpected default backups response: %+v", out)
		}
	}

	// PUT /api/v1/backups/settings validates keep_count 1..30.
	for _, body := range []string{`{"enabled":true,"keep_count":0}`, `{"enabled":true,"keep_count":31}`} {
		r := httptest.NewRequest("PUT", "/api/v1/backups/settings", bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("PUT %s got %d, want 400", body, w.Code)
		}
	}

	// Valid settings update.
	{
		r := httptest.NewRequest("PUT", "/api/v1/backups/settings", bytes.NewBufferString(`{"enabled":true,"keep_count":3}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT settings got %d: %s", w.Code, w.Body.String())
		}
		var out struct {
			Enabled   bool `json:"enabled"`
			KeepCount int  `json:"keep_count"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if !out.Enabled || out.KeepCount != 3 {
			t.Fatalf("unexpected updated settings: %+v", out)
		}
	}

	// POST /api/v1/backups/run returns 201 with snapshot item.
	{
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/backups/run", nil))
		if w.Code != http.StatusCreated {
			t.Fatalf("POST /api/v1/backups/run got %d: %s", w.Code, w.Body.String())
		}
		var out struct {
			Enabled    bool   `json:"enabled"`
			KeepCount  int    `json:"keep_count"`
			BackupsDir string `json:"backups_dir"`
			Items      []struct {
				Name      string `json:"name"`
				Size      int64  `json:"size"`
				CreatedAt int64  `json:"created_at"`
			} `json:"items"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if !out.Enabled || out.KeepCount != 3 || len(out.Items) != 1 {
			t.Fatalf("unexpected run response: %+v", out)
		}
		item := out.Items[0]
		if !strings.HasPrefix(item.Name, "nestory-auto-") || !strings.HasSuffix(item.Name, ".zip") || item.Size <= 0 || item.CreatedAt < 1_000_000_000_000 {
			t.Fatalf("unexpected snapshot item: %+v", item)
		}
	}
}
