package notify

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"noteapp/internal/event"
	"noteapp/internal/platform/config"
	"noteapp/internal/platform/database"
	"noteapp/internal/project"
	"noteapp/internal/task"
)

type fakeSender struct {
	mu       sync.Mutex
	messages []Message
	err      error
}

func (f *fakeSender) Send(_ context.Context, m Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = append(f.messages, m)
	return f.err
}

func (f *fakeSender) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.messages)
}

func (f *fakeSender) last() Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.messages[len(f.messages)-1]
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func testLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func mustProject(t *testing.T, db *sql.DB, title string) project.Project {
	t.Helper()
	p, err := project.New(db).Create(context.Background(), project.Input{Title: &title})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func mustTask(t *testing.T, db *sql.DB, pid, title, due string) task.Task {
	t.Helper()
	v, err := task.New(db).Create(context.Background(), pid, task.Input{Title: &title, DueDate: &due})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func setTaskStage(t *testing.T, db *sql.DB, id, stage string) {
	t.Helper()
	svc := task.New(db)
	cur, err := svc.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Update(context.Background(), id, task.Input{Version: cur.Version, Stage: &stage}); err != nil {
		t.Fatal(err)
	}
}

func mustEvent(t *testing.T, db *sql.DB, pid, title string, start, end time.Time, reminder string) event.Event {
	t.Helper()
	s := start.Format(time.RFC3339)
	e := end.Format(time.RFC3339)
	v, err := event.New(db).Create(context.Background(), pid, event.Input{Title: &title, StartAt: &s, EndAt: &e, Reminder: &reminder})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func archiveProject(t *testing.T, db *sql.DB, pid string) {
	t.Helper()
	svc := project.New(db)
	p, err := svc.Get(context.Background(), pid)
	if err != nil {
		t.Fatal(err)
	}
	archived := true
	if _, err = svc.Update(context.Background(), pid, project.Input{Version: p.Version, Archived: &archived}); err != nil {
		t.Fatal(err)
	}
}

func atLocal(t *testing.T, loc *time.Location, y int, m time.Month, d, hh, mm, ss int) time.Time {
	t.Helper()
	return time.Date(y, m, d, hh, mm, ss, 0, loc)
}

func TestTaskDigestAtNine(t *testing.T) {
	loc := testLocation(t, "Asia/Shanghai")
	db := testDB(t)
	p := mustProject(t, db, "项目")
	mustTask(t, db, p.ID, "任务A", "2026-12-28")
	mustTask(t, db, p.ID, "任务B", "2026-12-28")
	mustTask(t, db, p.ID, "任务C", "2026-12-29")
	done := mustTask(t, db, p.ID, "任务D", "2026-12-28")
	setTaskStage(t, db, done.ID, "done")

	now := atLocal(t, loc, 2026, 12, 28, 8, 59, 0)
	sender := &fakeSender{}
	s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 0 {
		t.Fatal("sent before 9:00")
	}
	now = atLocal(t, loc, 2026, 12, 28, 9, 0, 0)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 {
		t.Fatalf("messages = %d", sender.count())
	}
	m := sender.last()
	if m.Subject != "[Nestory] 今日到期任务（2 项）" {
		t.Fatalf("subject = %q", m.Subject)
	}
	if !strings.Contains(m.Body, "任务A") || !strings.Contains(m.Body, "任务B") || strings.Contains(m.Body, "任务C") || strings.Contains(m.Body, "任务D") {
		t.Fatalf("body = %q", m.Body)
	}
	now = atLocal(t, loc, 2026, 12, 28, 9, 0, 30)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 {
		t.Fatal("duplicate digest sent")
	}
}

func TestTaskDueChangedAfterNine(t *testing.T) {
	loc := testLocation(t, "Asia/Shanghai")
	db := testDB(t)
	p := mustProject(t, db, "项目")
	mustTask(t, db, p.ID, "任务A", "2026-12-28")
	now := atLocal(t, loc, 2026, 12, 28, 9, 0, 0)
	sender := &fakeSender{}
	s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 {
		t.Fatal(sender.count())
	}
	mustTask(t, db, p.ID, "任务B", "2026-12-28")
	now = atLocal(t, loc, 2026, 12, 28, 9, 1, 0)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 2 {
		t.Fatal(sender.count())
	}
	m := sender.last()
	if m.Subject != "[Nestory] 今日到期任务（1 项）" || !strings.Contains(m.Body, "任务B") || strings.Contains(m.Body, "任务A") {
		t.Fatalf("second digest = %q / %q", m.Subject, m.Body)
	}
}

func TestTaskNoCatchUpNextDay(t *testing.T) {
	loc := testLocation(t, "Asia/Shanghai")
	db := testDB(t)
	p := mustProject(t, db, "项目")
	mustTask(t, db, p.ID, "昨天任务", "2026-12-27")
	now := atLocal(t, loc, 2026, 12, 28, 9, 5, 0)
	sender := &fakeSender{}
	s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 0 {
		t.Fatal("yesterday's task sent today")
	}
}

func TestArchivedAndDeletedExcluded(t *testing.T) {
	loc := testLocation(t, "Asia/Shanghai")
	db := testDB(t)
	p := mustProject(t, db, "活跃项目")
	mustTask(t, db, p.ID, "活跃任务", "2026-12-28")
	mustEvent(t, db, p.ID, "活跃日程", atLocal(t, loc, 2026, 12, 28, 10, 0, 0), atLocal(t, loc, 2026, 12, 28, 11, 0, 0), "1h")

	archived := mustProject(t, db, "归档项目")
	mustTask(t, db, archived.ID, "归档任务", "2026-12-28")
	mustEvent(t, db, archived.ID, "归档日程", atLocal(t, loc, 2026, 12, 28, 10, 0, 0), atLocal(t, loc, 2026, 12, 28, 11, 0, 0), "1h")
	archiveProject(t, db, archived.ID)

	deletedTask := mustTask(t, db, p.ID, "删除任务", "2026-12-28")
	deletedEvent := mustEvent(t, db, p.ID, "删除日程", atLocal(t, loc, 2026, 12, 28, 10, 0, 0), atLocal(t, loc, 2026, 12, 28, 11, 0, 0), "1h")
	if _, err := db.Exec("UPDATE tasks SET deleted_at=1 WHERE id=?", deletedTask.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE events SET deleted_at=1 WHERE id=?", deletedEvent.ID); err != nil {
		t.Fatal(err)
	}

	now := atLocal(t, loc, 2026, 12, 28, 9, 0, 0)
	sender := &fakeSender{}
	s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 2 {
		t.Fatalf("messages = %d", sender.count())
	}
	for _, m := range sender.messages {
		if strings.Contains(m.Body, "归档") || strings.Contains(m.Body, "删除") {
			t.Fatalf("unexpected content: %q", m.Body)
		}
	}
}

func TestEventOffsets(t *testing.T) {
	loc := testLocation(t, "Asia/Shanghai")
	start := atLocal(t, loc, 2026, 12, 28, 15, 0, 0)
	for _, tc := range []struct {
		reminder string
		offset   time.Duration
	}{
		{"at_start", 0},
		{"15m", 15 * time.Minute},
		{"30m", 30 * time.Minute},
		{"1h", time.Hour},
		{"6h", 6 * time.Hour},
		{"1d", 24 * time.Hour},
		{"3d", 72 * time.Hour},
	} {
		t.Run(tc.reminder, func(t *testing.T) {
			db := testDB(t)
			p := mustProject(t, db, "项目")
			mustEvent(t, db, p.ID, "会议", start, start.Add(time.Hour), tc.reminder)
			sender := &fakeSender{}
			now := start.Add(-tc.offset - time.Second)
			s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
			if err := s.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			if sender.count() != 0 {
				t.Fatal("sent too early")
			}
			now = start.Add(-tc.offset)
			if err := s.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			if sender.count() != 1 {
				t.Fatal("not sent at offset")
			}
		})
	}
}

func TestEventChangeReschedules(t *testing.T) {
	loc := testLocation(t, "Asia/Shanghai")
	db := testDB(t)
	p := mustProject(t, db, "项目")
	ev := mustEvent(t, db, p.ID, "会议", atLocal(t, loc, 2026, 12, 28, 10, 0, 0), atLocal(t, loc, 2026, 12, 28, 11, 0, 0), "1h")
	now := atLocal(t, loc, 2026, 12, 28, 9, 0, 0)
	sender := &fakeSender{}
	s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 {
		t.Fatal(sender.count())
	}
	svc := event.New(db)
	cur, err := svc.Get(context.Background(), ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	newStart := atLocal(t, loc, 2026, 12, 28, 11, 0, 0).Format(time.RFC3339)
	newEnd := atLocal(t, loc, 2026, 12, 28, 12, 0, 0).Format(time.RFC3339)
	if _, err = svc.Update(context.Background(), ev.ID, event.Input{Version: cur.Version, StartAt: &newStart, EndAt: &newEnd}); err != nil {
		t.Fatal(err)
	}
	now = atLocal(t, loc, 2026, 12, 28, 9, 30, 0)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 {
		t.Fatal("sent early after reschedule")
	}
	now = atLocal(t, loc, 2026, 12, 28, 10, 0, 0)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 2 {
		t.Fatal("not sent after reschedule")
	}
	cur, err = svc.Get(context.Background(), ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	rem := "15m"
	if _, err = svc.Update(context.Background(), ev.ID, event.Input{Version: cur.Version, Reminder: &rem}); err != nil {
		t.Fatal(err)
	}
	now = atLocal(t, loc, 2026, 12, 28, 10, 45, 0)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 3 {
		t.Fatalf("reminder change did not send: %d", sender.count())
	}
}

func TestEventCatchUpWindow(t *testing.T) {
	loc := testLocation(t, "Asia/Shanghai")
	start := atLocal(t, loc, 2026, 12, 28, 10, 0, 0)

	t.Run("before start still sends", func(t *testing.T) {
		db := testDB(t)
		p := mustProject(t, db, "项目")
		mustEvent(t, db, p.ID, "会议", start, start.Add(time.Hour), "1h")
		now := start.Add(-10 * time.Minute)
		sender := &fakeSender{}
		s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
		if err := s.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		if sender.count() != 1 {
			t.Fatal("catch up before start not sent")
		}
	})
	t.Run("after start not sent", func(t *testing.T) {
		db := testDB(t)
		p := mustProject(t, db, "项目")
		mustEvent(t, db, p.ID, "会议", start, start.Add(time.Hour), "1h")
		now := start.Add(time.Minute)
		sender := &fakeSender{}
		s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
		if err := s.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		if sender.count() != 0 {
			t.Fatal("late reminder sent")
		}
	})
	t.Run("at_start catch up 14 minutes", func(t *testing.T) {
		db := testDB(t)
		p := mustProject(t, db, "项目")
		mustEvent(t, db, p.ID, "会议", start, start.Add(time.Hour), "at_start")
		now := start.Add(14 * time.Minute)
		sender := &fakeSender{}
		s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
		if err := s.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		if sender.count() != 1 {
			t.Fatal("at_start catch up not sent")
		}
	})
	t.Run("at_start catch up 16 minutes rejected", func(t *testing.T) {
		db := testDB(t)
		p := mustProject(t, db, "项目")
		mustEvent(t, db, p.ID, "会议", start, start.Add(time.Hour), "at_start")
		now := start.Add(16 * time.Minute)
		sender := &fakeSender{}
		s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
		if err := s.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		if sender.count() != 0 {
			t.Fatal("at_start late reminder sent")
		}
	})
}

func TestRevalidateBeforeSend(t *testing.T) {
	loc := testLocation(t, "Asia/Shanghai")
	db := testDB(t)
	p := mustProject(t, db, "项目")
	tk := mustTask(t, db, p.ID, "任务", "2026-12-28")
	ev := mustEvent(t, db, p.ID, "会议", atLocal(t, loc, 2026, 12, 28, 10, 0, 0), atLocal(t, loc, 2026, 12, 28, 11, 0, 0), "1h")
	now := atLocal(t, loc, 2026, 12, 28, 9, 0, 0)
	nowMs := now.UnixMilli()
	if _, err := db.Exec(`INSERT INTO notification_deliveries(key,kind,fire_at,next_attempt_at) VALUES(?,?,?,?)`, "task:"+tk.ID+":2026-12-28", "task_due", nowMs, nowMs); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO notification_deliveries(key,kind,fire_at,next_attempt_at) VALUES(?,?,?,?)`, "event:"+ev.ID+":"+strconv.FormatInt(now.Add(time.Hour).UnixMilli(), 10)+":1h", "event_reminder", nowMs, nowMs); err != nil {
		t.Fatal(err)
	}
	setTaskStage(t, db, tk.ID, "done")
	if _, err := db.Exec("UPDATE events SET deleted_at=1 WHERE id=?", ev.ID); err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{}
	s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 0 {
		t.Fatal("invalid record sent")
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM notification_deliveries").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("invalid records remain: %d", n)
	}
}

func TestRetryBackoffAndGiveUp(t *testing.T) {
	loc := testLocation(t, "Asia/Shanghai")
	db := testDB(t)
	p := mustProject(t, db, "项目")
	mustTask(t, db, p.ID, "任务", "2026-12-28")
	now := atLocal(t, loc, 2026, 12, 28, 9, 0, 0)
	sender := &fakeSender{err: &SendError{Kind: KindConnect, Err: errors.New("boom password=topsecret")}}
	s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
	wantNext := []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 60 * time.Minute, 60 * time.Minute}
	for i := 0; i < 5; i++ {
		if err := s.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		var attempts int
		var next int64
		var sentAt, gaveUp sql.NullInt64
		var lastErr string
		if err := db.QueryRow("SELECT attempts,next_attempt_at,sent_at,gave_up_at,last_error FROM notification_deliveries").Scan(&attempts, &next, &sentAt, &gaveUp, &lastErr); err != nil {
			t.Fatal(err)
		}
		if attempts != i+1 || sentAt.Valid || gaveUp.Valid || next != now.Add(wantNext[i]).UnixMilli() {
			t.Fatalf("after failure %d: attempts=%d next=%d sent=%v gaveUp=%v", i+1, attempts, next, sentAt, gaveUp)
		}
		if strings.Contains(lastErr, "topsecret") || lastErr != KindConnect {
			t.Fatalf("last_error leaked or wrong: %q", lastErr)
		}
		now = time.UnixMilli(next).In(loc)
	}
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	var attempts int
	var gaveUp sql.NullInt64
	var lastErr string
	if err := db.QueryRow("SELECT attempts,gave_up_at,last_error FROM notification_deliveries").Scan(&attempts, &gaveUp, &lastErr); err != nil {
		t.Fatal(err)
	}
	if attempts != 6 || !gaveUp.Valid {
		t.Fatalf("attempts=%d gaveUp=%v", attempts, gaveUp)
	}
	calls := sender.count()
	if calls != 6 {
		t.Fatalf("calls=%d", calls)
	}
	now = now.Add(time.Hour)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != calls {
		t.Fatal("sender called after give up")
	}
}

func TestRetryStopsAtWindow(t *testing.T) {
	loc := testLocation(t, "Asia/Shanghai")
	db := testDB(t)
	p := mustProject(t, db, "项目")
	start := atLocal(t, loc, 2026, 12, 28, 10, 0, 0)
	mustEvent(t, db, p.ID, "会议", start, start.Add(time.Hour), "1h")
	now := atLocal(t, loc, 2026, 12, 28, 9, 0, 0)
	sender := &fakeSender{err: &SendError{Kind: KindTimeout, Err: context.DeadlineExceeded}}
	s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 {
		t.Fatal(sender.count())
	}
	now = atLocal(t, loc, 2026, 12, 28, 10, 5, 0)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 {
		t.Fatal("sent after window")
	}
	var gaveUp sql.NullInt64
	var attempts int
	if err := db.QueryRow("SELECT attempts,gave_up_at FROM notification_deliveries").Scan(&attempts, &gaveUp); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 || !gaveUp.Valid {
		t.Fatalf("attempts=%d gaveUp=%v", attempts, gaveUp)
	}
}

func TestNineAMAcrossDST(t *testing.T) {
	loc := testLocation(t, "Europe/Berlin")
	db := testDB(t)
	p := mustProject(t, db, "项目")
	mustTask(t, db, p.ID, "夏令时任务", "2026-03-29")
	now := time.Date(2026, 3, 29, 6, 59, 59, 0, time.UTC)
	sender := &fakeSender{}
	s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 0 {
		t.Fatal("sent before local 9:00")
	}
	now = time.Date(2026, 3, 29, 7, 0, 0, 0, time.UTC)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 {
		t.Fatal("not sent at local 9:00 across DST")
	}
}

func TestSubjectsAndBody(t *testing.T) {
	subject, body := composeTaskDigest([]taskDigestItem{
		{Title: "低优先", ProjectID: "p1", ProjectTitle: "项目A", Priority: "low"},
		{Title: "高优先", ProjectID: "p2", ProjectTitle: "项目B", ParentTitle: "父任务", Priority: "high"},
	}, "http://example.com")
	if subject != "[Nestory] 今日到期任务（2 项）" {
		t.Fatalf("subject = %q", subject)
	}
	if strings.Index(body, "高优先") > strings.Index(body, "低优先") {
		t.Fatalf("priority order wrong: %q", body)
	}
	if !strings.Contains(body, "高优先（项目B / 父任务）· 高") || !strings.Contains(body, "低优先（项目A）· 低") {
		t.Fatalf("body = %q", body)
	}
	if !strings.Contains(body, "http://example.com/projects/p1") || !strings.Contains(body, "http://example.com/projects/p2") {
		t.Fatalf("missing links: %q", body)
	}
	if _, noLink := composeTaskDigest([]taskDigestItem{{Title: "A", ProjectID: "p1", ProjectTitle: "P", Priority: "none"}}, ""); strings.Contains(noLink, "http") {
		t.Fatalf("unexpected link: %q", noLink)
	}

	loc := testLocation(t, "Asia/Shanghai")
	start := atLocal(t, loc, 2026, 12, 28, 10, 0, 0)
	it := eventReminderItem{ID: "e1", Title: "周会", ProjectID: "p1", ProjectTitle: "项目A", StartMs: start.UnixMilli(), EndMs: start.Add(time.Hour).UnixMilli(), Reminder: "1h"}
	sub, text := composeEventReminder(it, loc, "http://example.com")
	if sub != "[Nestory] 日程提醒：周会 · 1 小时后开始" {
		t.Fatalf("subject = %q", sub)
	}
	if !strings.Contains(text, "项目：项目A") || !strings.Contains(text, "2026-12-28 10:00–11:00（Asia/Shanghai）") || !strings.Contains(text, "http://example.com/projects/p1/events/e1") {
		t.Fatalf("body = %q", text)
	}
	cross := it
	cross.StartMs = atLocal(t, loc, 2026, 12, 28, 23, 30, 0).UnixMilli()
	cross.EndMs = atLocal(t, loc, 2026, 12, 29, 0, 30, 0).UnixMilli()
	if _, text = composeEventReminder(cross, loc, ""); !strings.Contains(text, "2026-12-28 23:30–2026-12-29 00:30（Asia/Shanghai）") || strings.Contains(text, "http") {
		t.Fatalf("cross-day body = %q", text)
	}
	it.Reminder = "at_start"
	if sub, _ = composeEventReminder(it, loc, ""); sub != "[Nestory] 日程提醒：周会 · 现在开始" {
		t.Fatalf("at_start subject = %q", sub)
	}
}

func TestTesterSendAndRateLimit(t *testing.T) {
	loc := testLocation(t, "Asia/Shanghai")
	now := atLocal(t, loc, 2026, 12, 28, 9, 0, 0)
	sender := &fakeSender{}
	cfg := config.SMTP{Host: "smtp.example.com", Port: 465, From: "me@example.com", To: []string{"me@example.com"}, Security: "auto"}
	tester := NewTester(sender, cfg, loc, func() time.Time { return now })
	if err := tester.Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 {
		t.Fatal(sender.count())
	}
	m := sender.last()
	if m.Subject != "[Nestory] 测试邮件" || !strings.Contains(m.Body, "2026-12-28 09:00:00") || !strings.Contains(m.Body, "Asia/Shanghai") {
		t.Fatalf("message = %+v", m)
	}
	if err := tester.Send(context.Background()); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("second send = %v", err)
	}
	now = now.Add(30 * time.Second)
	if err := tester.Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 2 {
		t.Fatal(sender.count())
	}
	disabled := NewTester(sender, config.SMTP{}, loc, func() time.Time { return now })
	if err := disabled.Send(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("disabled = %v", err)
	}
}

func TestTesterReturnsSendError(t *testing.T) {
	loc := time.UTC
	sender := &fakeSender{err: &SendError{Kind: KindAuth, Err: errors.New("535")}}
	cfg := config.SMTP{Host: "h", From: "a@b.com", To: []string{"a@b.com"}}
	tester := NewTester(sender, cfg, loc, func() time.Time { return time.Unix(0, 0) })
	var se *SendError
	if err := tester.Send(context.Background()); !errors.As(err, &se) || se.Kind != KindAuth {
		t.Fatalf("err = %v", err)
	}
}

func TestMaskAddress(t *testing.T) {
	for _, tc := range [][2]string{{"me@qq.com", "m***@qq.com"}, {"a@b.com", "a***@b.com"}, {"", ""}} {
		if got := MaskAddress(tc[0]); got != tc[1] {
			t.Fatalf("MaskAddress(%q)=%q want %q", tc[0], got, tc[1])
		}
	}
}

func mustTaskWithReminder(t *testing.T, db *sql.DB, pid, title, due, reminder string) task.Task {
	t.Helper()
	var rem *string
	if reminder != "" {
		rem = &reminder
	}
	v, err := task.New(db).Create(context.Background(), pid, task.Input{Title: &title, DueDate: &due, Reminder: rem})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestTaskDueModesPureDateDigestAndPreciseReminder(t *testing.T) {
	db := testDB(t)
	loc := testLocation(t, "Asia/Shanghai")
	p := mustProject(t, db, "工作")

	// 1) Pure date -> 09:00 digest
	mustTask(t, db, p.ID, "纯日期任务", "2026-12-28")
	// 2) Timed without reminder -> 09:00 digest
	mustTaskWithReminder(t, db, p.ID, "无提醒定时任务", "2026-12-28T16:00", "")
	// 3) Timed with reminder="15m" -> precise reminder at 14:15, NOT in 09:00 digest
	mustTaskWithReminder(t, db, p.ID, "精准提醒任务", "2026-12-28T14:30", "15m")

	sender := &fakeSender{}
	now := atLocal(t, loc, 2026, 12, 28, 9, 0, 0)
	s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "https://note.example", func() time.Time { return now })

	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 {
		t.Fatalf("at 09:00 sent = %d, want 1", sender.count())
	}
	digest := sender.last()
	if !strings.Contains(digest.Subject, "今日到期任务（2 项）") ||
		!strings.Contains(digest.Body, "纯日期任务") ||
		!strings.Contains(digest.Body, "无提醒定时任务") ||
		strings.Contains(digest.Body, "精准提醒任务") {
		t.Fatalf("unexpected 09:00 digest: %+v", digest)
	}

	// 14:14:59 -> precise reminder not due yet.
	now = atLocal(t, loc, 2026, 12, 28, 14, 14, 59)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 {
		t.Fatalf("at 14:14:59 sent = %d, want 1", sender.count())
	}

	// 14:15:00 -> precise reminder fires once!
	now = atLocal(t, loc, 2026, 12, 28, 14, 15, 0)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 2 {
		t.Fatalf("at 14:15:00 sent = %d, want 2", sender.count())
	}
	rem := sender.last()
	if !strings.Contains(rem.Subject, "任务提醒：精准提醒任务 · 15 分钟后到期") ||
		!strings.Contains(rem.Body, "2026-12-28 14:30") ||
		!strings.Contains(rem.Body, "Asia/Shanghai") ||
		!strings.Contains(rem.Body, "https://note.example/projects/"+p.ID+"/tasks/") {
		t.Fatalf("unexpected task reminder email: %+v", rem)
	}

	// 14:15:30 -> deduplicated, no second send.
	now = atLocal(t, loc, 2026, 12, 28, 14, 15, 30)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 2 {
		t.Fatalf("duplicate send: %d", sender.count())
	}
}

func TestTaskPreciseReminderOffsetsAndRevalidation(t *testing.T) {
	offsets := []struct {
		reminder string
		offset   time.Duration
	}{
		{"at_time", 0},
		{"5m", 5 * time.Minute},
		{"15m", 15 * time.Minute},
		{"30m", 30 * time.Minute},
		{"1h", time.Hour},
		{"1d", 24 * time.Hour},
	}
	loc := testLocation(t, "Asia/Shanghai")
	due := atLocal(t, loc, 2026, 12, 29, 15, 0, 0)
	dueStr := "2026-12-29T15:00"

	for _, tc := range offsets {
		t.Run(tc.reminder, func(t *testing.T) {
			db := testDB(t)
			p := mustProject(t, db, "P")
			mustTaskWithReminder(t, db, p.ID, "任务-"+tc.reminder, dueStr, tc.reminder)
			sender := &fakeSender{}
			now := due.Add(-tc.offset - time.Second)
			s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
			if err := s.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			if sender.count() != 0 {
				t.Fatalf("fired 1s early for %s", tc.reminder)
			}
			now = due.Add(-tc.offset)
			if err := s.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			if sender.count() != 1 {
				t.Fatalf("did not fire at exact time for %s", tc.reminder)
			}
		})
	}

	// Completed or past catch-up window should not send.
	db := testDB(t)
	p := mustProject(t, db, "P")
	doneTask := mustTaskWithReminder(t, db, p.ID, "已完成", dueStr, "at_time")
	setTaskStage(t, db, doneTask.ID, "done")
	missedTask := mustTaskWithReminder(t, db, p.ID, "已过窗口", dueStr, "at_time")
	_ = missedTask
	sender := &fakeSender{}
	now := due.Add(16 * time.Minute)
	s := NewScheduler(db, loc, sender, []string{"me@example.com"}, "", func() time.Time { return now })
	if err := s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 0 {
		t.Fatalf("expected 0 sends for done/past-window tasks, got %d", sender.count())
	}
}

func TestDynamicSchedulerHotReloadsDBSettings(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	loc := testLocation(t, "Asia/Shanghai")
	p := mustProject(t, db, "P")
	mustTask(t, db, p.ID, "热更新任务", "2026-12-28")

	now := atLocal(t, loc, 2026, 12, 28, 9, 0, 0)
	store := NewSettingsStore(db, config.SMTP{}, func() time.Time { return now })
	sender := &fakeSender{}
	s := NewDynamicScheduler(db, store, func(config.SMTP) Sender { return sender }, loc, func() time.Time { return now })

	// 1. Disabled in DB -> Tick does nothing and does not send.
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 0 {
		t.Fatalf("sent while disabled: %d", sender.count())
	}

	// 2. Enable in DB -> next Tick sends immediately without recreating Scheduler.
	if _, err := store.Save(ctx, SettingsInput{
		Enabled:      true,
		SMTPHost:     "smtp.example.com",
		SMTPPort:     465,
		SMTPSecurity: "tls",
		SMTPFrom:     "me@example.com",
		NotifyTo:     "me@example.com",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 {
		t.Fatalf("expected 1 send after enabling in DB, got %d", sender.count())
	}

	// 3. Disable in DB -> new task does not send.
	mustTask(t, db, p.ID, "禁用后任务", "2026-12-28")
	if _, err := store.Save(ctx, SettingsInput{
		Enabled:      false,
		SMTPHost:     "smtp.example.com",
		SMTPPort:     465,
		SMTPSecurity: "tls",
		SMTPFrom:     "me@example.com",
		NotifyTo:     "me@example.com",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 {
		t.Fatalf("sent after disabling in DB: %d", sender.count())
	}
}
