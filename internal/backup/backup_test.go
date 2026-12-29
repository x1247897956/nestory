package backup

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"noteapp/internal/platform/database"
	"noteapp/internal/transfer"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func openTestService(t *testing.T, start time.Time) (*Service, *fakeClock, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := database.Open(context.Background(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`INSERT INTO projects(id, title, created_at, updated_at) VALUES('p1', 'Nestory Demo', 1000, 1000)`); err != nil {
		t.Fatal(err)
	}
	clk := &fakeClock{now: start}
	return New(db, dir, clk.Now), clk, dir
}

func TestSettingsDefaultsAndValidation(t *testing.T) {
	ctx := context.Background()
	svc, _, dir := openTestService(t, time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC))

	st, err := svc.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Enabled || st.KeepCount != DefaultKeepCount || st.BackupsDir != filepath.Join(dir, "backups") {
		t.Fatalf("unexpected default state: %+v", st)
	}
	if st.Items == nil || len(st.Items) != 0 {
		t.Fatalf("expected non-nil empty items, got %#v", st.Items)
	}

	for _, bad := range []int{-1, 0, 31, 100} {
		if _, err := svc.SaveSettings(ctx, SettingsInput{Enabled: true, KeepCount: bad}); err == nil {
			t.Fatalf("expected validation error for keep_count=%d", bad)
		}
	}

	st, err = svc.SaveSettings(ctx, SettingsInput{Enabled: true, KeepCount: 5})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Enabled || st.KeepCount != 5 {
		t.Fatalf("saved state = %+v", st)
	}
}

func TestRunSnapshotCollisionRotationAndImportability(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 12, 29, 10, 30, 45, 0, time.UTC)
	svc, clk, dir := openTestService(t, start)

	if _, err := svc.SaveSettings(ctx, SettingsInput{Enabled: true, KeepCount: 3}); err != nil {
		t.Fatal(err)
	}

	// Place an unrelated file in backups dir; rotation must ignore it.
	if err := os.MkdirAll(svc.BackupsDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	otherFile := filepath.Join(svc.BackupsDir(), "manual-keep.zip")
	if err := os.WriteFile(otherFile, []byte("keep-me"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Two runs in the exact same second must both succeed with distinct names.
	st1, err := svc.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(st1.Items) != 1 || st1.Items[0].Name != "nestory-auto-20261229-103045.zip" {
		t.Fatalf("first snapshot = %+v", st1.Items)
	}
	if st1.Items[0].CreatedAt != start.UnixMilli() {
		t.Fatalf("created_at = %d, want UnixMilli %d", st1.Items[0].CreatedAt, start.UnixMilli())
	}

	st2, err := svc.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(st2.Items) != 2 {
		t.Fatalf("expected 2 items after same-second run, got %+v", st2.Items)
	}
	if st2.Items[0].Name != "nestory-auto-20261229-103045-01.zip" || st2.Items[1].Name != "nestory-auto-20261229-103045.zip" {
		t.Fatalf("unexpected same-second ordering: %+v", st2.Items)
	}

	// Run 2 more times at later timestamps -> keep_count=3 prunes the oldest.
	clk.Advance(time.Minute)
	if _, err := svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Minute)
	st4, err := svc.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(st4.Items) != 3 {
		t.Fatalf("expected 3 items after rotation, got %d: %+v", len(st4.Items), st4.Items)
	}
	if st4.Items[0].Name != "nestory-auto-20261229-103245.zip" ||
		st4.Items[1].Name != "nestory-auto-20261229-103145.zip" ||
		st4.Items[2].Name != "nestory-auto-20261229-103045-01.zip" {
		t.Fatalf("unexpected rotated list: %+v", st4.Items)
	}
	if _, err := os.Stat(filepath.Join(dir, "backups", "nestory-auto-20261229-103045.zip")); !os.IsNotExist(err) {
		t.Fatalf("oldest snapshot should have been pruned")
	}
	if _, err := os.Stat(otherFile); err != nil {
		t.Fatalf("unrelated file should not be pruned: %v", err)
	}

	// Verify the newest snapshot is a valid Nestory transfer archive.
	newestPath := filepath.Join(svc.BackupsDir(), st4.Items[0].Name)
	raw, err := os.ReadFile(newestPath)
	if err != nil {
		t.Fatal(err)
	}
	restoreDir := t.TempDir()
	restoreDB, err := database.Open(ctx, filepath.Join(restoreDir, "restore.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer restoreDB.Close()
	if err := transfer.New(restoreDB, restoreDir).Import(ctx, bytes.NewReader(raw), int64(len(raw))); err != nil {
		t.Fatalf("failed to import auto snapshot: %v", err)
	}
	var title string
	if err := restoreDB.QueryRow(`SELECT title FROM projects WHERE id='p1'`).Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "Nestory Demo" {
		t.Fatalf("restored project title = %q, want %q", title, "Nestory Demo")
	}
}

func TestSchedulerCheckOnceAndLifecycle(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	svc, clk, _ := openTestService(t, start)
	sched := NewScheduler(svc, 10*time.Millisecond, 24*time.Hour)

	// Disabled -> no backup.
	ran, err := sched.CheckOnce(ctx)
	if err != nil || ran {
		t.Fatalf("disabled check: ran=%v err=%v", ran, err)
	}

	// Enable -> first check runs immediately because last_run_at == 0.
	if _, err := svc.SaveSettings(ctx, SettingsInput{Enabled: true, KeepCount: 7}); err != nil {
		t.Fatal(err)
	}
	ran, err = sched.CheckOnce(ctx)
	if err != nil || !ran {
		t.Fatalf("first enabled check: ran=%v err=%v", ran, err)
	}

	// After 23 hours -> skipped.
	clk.Advance(23 * time.Hour)
	ran, err = sched.CheckOnce(ctx)
	if err != nil || ran {
		t.Fatalf("23h check should skip: ran=%v err=%v", ran, err)
	}

	// After 24 hours total -> runs again via Run loop.
	clk.Advance(time.Hour)
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		sched.Run(runCtx)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		items, err := svc.List()
		if err == nil && len(items) >= 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler did not exit on cancel")
	}

	items, err := svc.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 scheduled backups, got %d: %+v", len(items), items)
	}
	for _, it := range items {
		if !strings.HasPrefix(it.Name, FilePrefix) || !strings.HasSuffix(it.Name, FileSuffix) {
			t.Fatalf("unexpected backup name: %q", it.Name)
		}
	}
}
