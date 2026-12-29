package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"noteapp/internal/apperr"
	"noteapp/internal/transfer"
)

const (
	DefaultKeepCount = 7
	MinKeepCount     = 1
	MaxKeepCount     = 30

	FilePrefix = "nestory-auto-"
	FileSuffix = ".zip"

	DefaultTick     = time.Hour
	DefaultInterval = 24 * time.Hour
)

// Settings stores persisted auto-backup preferences.
type Settings struct {
	Enabled   bool  `json:"enabled"`
	KeepCount int   `json:"keep_count"`
	LastRunAt int64 `json:"last_run_at"`
	UpdatedAt int64 `json:"updated_at"`
}

// SettingsInput is accepted by PUT /api/v1/backups/settings.
type SettingsInput struct {
	Enabled   bool `json:"enabled"`
	KeepCount int  `json:"keep_count"`
}

// Item describes a single auto-backup ZIP snapshot on disk.
type Item struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	CreatedAt int64  `json:"created_at"`
}

// State is the unified JSON payload returned by all /api/v1/backups* endpoints.
type State struct {
	Enabled    bool   `json:"enabled"`
	KeepCount  int    `json:"keep_count"`
	BackupsDir string `json:"backups_dir"`
	Items      []Item `json:"items"`
}

// Service manages auto-backup settings, snapshot creation, listing, and rotation.
type Service struct {
	db       *sql.DB
	dataDir  string
	transfer *transfer.Service
	now      func() time.Time
	mu       sync.Mutex
}

func New(db *sql.DB, dataDir string, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{
		db:       db,
		dataDir:  dataDir,
		transfer: transfer.New(db, dataDir),
		now:      now,
	}
}

func (s *Service) BackupsDir() string {
	return filepath.Join(s.dataDir, "backups")
}

func (s *Service) GetSettings(ctx context.Context) (Settings, error) {
	var enabled int
	var keepCount int
	var lastRunAt int64
	var updatedAt int64
	err := s.db.QueryRowContext(ctx,
		`SELECT enabled, keep_count, last_run_at, updated_at FROM auto_backup_settings WHERE id = 1`,
	).Scan(&enabled, &keepCount, &lastRunAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Settings{
			Enabled:   false,
			KeepCount: DefaultKeepCount,
			LastRunAt: 0,
			UpdatedAt: 0,
		}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	if keepCount < MinKeepCount || keepCount > MaxKeepCount {
		keepCount = DefaultKeepCount
	}
	return Settings{
		Enabled:   enabled != 0,
		KeepCount: keepCount,
		LastRunAt: lastRunAt,
		UpdatedAt: updatedAt,
	}, nil
}

func (s *Service) SaveSettings(ctx context.Context, in SettingsInput) (State, error) {
	if in.KeepCount < MinKeepCount || in.KeepCount > MaxKeepCount {
		return State{}, apperr.Invalid("保留份数必须在 1 到 30 之间")
	}
	enabledInt := 0
	if in.Enabled {
		enabledInt = 1
	}
	nowMs := s.now().UTC().UnixMilli()
	_, err := s.db.ExecContext(ctx, `INSERT INTO auto_backup_settings(id, enabled, keep_count, last_run_at, updated_at)
		VALUES(1, ?, ?, 0, ?)
		ON CONFLICT(id) DO UPDATE SET
			enabled = excluded.enabled,
			keep_count = excluded.keep_count,
			updated_at = excluded.updated_at`,
		enabledInt, in.KeepCount, nowMs,
	)
	if err != nil {
		return State{}, err
	}
	return s.State(ctx)
}

func (s *Service) State(ctx context.Context) (State, error) {
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return State{}, err
	}
	items, err := s.List()
	if err != nil {
		return State{}, err
	}
	return State{
		Enabled:    settings.Enabled,
		KeepCount:  settings.KeepCount,
		BackupsDir: s.BackupsDir(),
		Items:      items,
	}, nil
}

func isAutoBackupFile(name string) bool {
	return strings.HasPrefix(name, FilePrefix) && strings.HasSuffix(name, FileSuffix)
}

func splitBackupName(name string) (base string, seq int) {
	trimmed := strings.TrimSuffix(name, FileSuffix)
	// Base format: nestory-auto-YYYYMMDD-HHMMSS (len = 28)
	// Collision format: nestory-auto-YYYYMMDD-HHMMSS-NN
	if len(trimmed) > len(FilePrefix)+15 && trimmed[len(FilePrefix)+15] == '-' {
		if n, err := strconv.Atoi(trimmed[len(FilePrefix)+16:]); err == nil {
			return trimmed[:len(FilePrefix)+15], n
		}
	}
	return trimmed, 0
}

func compareBackupNamesDesc(a, b string) bool {
	ba, sa := splitBackupName(a)
	bb, sb := splitBackupName(b)
	if ba != bb {
		return ba > bb
	}
	if sa != sb {
		return sa > sb
	}
	return a > b
}

func (s *Service) List() ([]Item, error) {
	items := []Item{}
	entries, err := os.ReadDir(s.BackupsDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return items, nil
		}
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !isAutoBackupFile(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		items = append(items, Item{
			Name:      entry.Name(),
			Size:      info.Size(),
			CreatedAt: info.ModTime().UTC().UnixMilli(),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAt != items[j].CreatedAt {
			return items[i].CreatedAt > items[j].CreatedAt
		}
		return compareBackupNamesDesc(items[i].Name, items[j].Name)
	})
	return items, nil
}

// Run creates a new auto-backup ZIP snapshot, prunes old snapshots beyond keep_count,
// updates last_run_at, and returns the updated state.
func (s *Service) Run(ctx context.Context) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	settings, err := s.GetSettings(ctx)
	if err != nil {
		return State{}, err
	}
	dir := s.BackupsDir()
	if err = os.MkdirAll(dir, 0o750); err != nil {
		return State{}, err
	}

	ts := s.now().UTC()
	exportPath, err := s.transfer.Export(ctx)
	if err != nil {
		return State{}, err
	}
	defer os.Remove(exportPath)

	destPath, err := s.nextSnapshotPath(dir, ts)
	if err != nil {
		return State{}, err
	}
	if err = copyAtomically(exportPath, destPath, dir, ts); err != nil {
		return State{}, err
	}

	nowMs := ts.UnixMilli()
	enabledInt := 0
	if settings.Enabled {
		enabledInt = 1
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO auto_backup_settings(id, enabled, keep_count, last_run_at, updated_at)
		VALUES(1, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			last_run_at = excluded.last_run_at,
			updated_at = excluded.updated_at`,
		enabledInt, settings.KeepCount, nowMs, nowMs,
	)
	if err != nil {
		return State{}, err
	}

	if err = s.pruneLocked(settings.KeepCount); err != nil {
		return State{}, err
	}

	return s.State(ctx)
}

func (s *Service) nextSnapshotPath(dir string, ts time.Time) (string, error) {
	stamp := ts.Format("20060102-150405")
	base := FilePrefix + stamp + FileSuffix
	candidate := filepath.Join(dir, base)
	if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
		return candidate, nil
	}
	for i := 1; i <= 999; i++ {
		name := fmt.Sprintf("%s%s-%02d%s", FilePrefix, stamp, i, FileSuffix)
		candidate = filepath.Join(dir, name)
		if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("too many auto backups created in the same second")
}

func copyAtomically(srcPath, destPath, destDir string, mtime time.Time) (err error) {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	tmp, err := os.CreateTemp(destDir, ".nestory-auto-tmp-*.zip")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		if err != nil {
			os.Remove(tmpPath)
		}
	}()

	if _, err = io.Copy(tmp, src); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Chmod(0o640); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	_ = os.Chtimes(tmpPath, mtime, mtime)
	if err = os.Rename(tmpPath, destPath); err != nil {
		return err
	}
	return nil
}

func (s *Service) pruneLocked(keepCount int) error {
	if keepCount < MinKeepCount {
		keepCount = DefaultKeepCount
	}
	items, err := s.List()
	if err != nil {
		return err
	}
	if len(items) <= keepCount {
		return nil
	}
	dir := s.BackupsDir()
	for _, old := range items[keepCount:] {
		if err := os.Remove(filepath.Join(dir, old.Name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Scheduler periodically checks whether a daily auto backup is due.
type Scheduler struct {
	svc      *Service
	tick     time.Duration
	interval time.Duration
}

func NewScheduler(svc *Service, tick, interval time.Duration) *Scheduler {
	if tick <= 0 {
		tick = DefaultTick
	}
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Scheduler{
		svc:      svc,
		tick:     tick,
		interval: interval,
	}
}

// CheckOnce runs a snapshot if enabled and at least interval has elapsed since last_run_at.
func (sc *Scheduler) CheckOnce(ctx context.Context) (bool, error) {
	settings, err := sc.svc.GetSettings(ctx)
	if err != nil {
		return false, err
	}
	if !settings.Enabled {
		return false, nil
	}
	nowMs := sc.svc.now().UTC().UnixMilli()
	if settings.LastRunAt > 0 && nowMs-settings.LastRunAt < sc.interval.Milliseconds() {
		return false, nil
	}
	if _, err := sc.svc.Run(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// Run blocks until ctx is cancelled, checking immediately and on each tick.
func (sc *Scheduler) Run(ctx context.Context) {
	if _, err := sc.CheckOnce(ctx); err != nil && ctx.Err() == nil {
		slog.Error("auto backup check failed", "error", err)
	}
	ticker := time.NewTicker(sc.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := sc.CheckOnce(ctx); err != nil && ctx.Err() == nil {
				slog.Error("auto backup check failed", "error", err)
			}
		}
	}
}
