package event

import (
	"context"
	"noteapp/internal/platform/database"
	"noteapp/internal/project"
	"path/filepath"
	"testing"
	"time"
)

func TestIntervals(t *testing.T) {
	ctx := context.Background()
	db, e := database.Open(ctx, filepath.Join(t.TempDir(), "db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	title := "讨论方案"
	p, _ := project.New(db).Create(ctx, project.Input{Title: &title})
	s := New(db)
	start := "2026-10-24T23:00:00+08:00"
	end := "2026-10-25T01:00:00+08:00"
	for _, bad := range []string{start, "2026-10-24T22:00:00+08:00", "2026-10-25T01:00:00"} {
		if _, e = s.Create(ctx, p.ID, Input{Title: &title, StartAt: &start, EndAt: &bad}); e == nil {
			t.Fatal("invalid interval accepted", bad)
		}
	}
	a, e := s.Create(ctx, p.ID, Input{Title: &title, StartAt: &start, EndAt: &end})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Create(ctx, p.ID, Input{Title: &title, StartAt: &start, EndAt: &end}); e != nil {
		t.Fatal("overlap rejected", e)
	}
	for _, q := range []struct {
		from, to string
		n        int
	}{{"2026-10-25T00:00:00+08:00", end, 2}, {end, "2026-10-26T00:00:00+08:00", 0}, {"2026-10-24T00:00:00+08:00", start, 0}} {
		v, e := s.List(ctx, p.ID, q.from, q.to)
		if e != nil || len(v) != q.n {
			t.Fatal(v, e, q)
		}
	}
	from, _ := time.Parse(time.RFC3339, start)
	limit := from.Add(366 * 24 * time.Hour).Format(time.RFC3339)
	if _, e = s.List(ctx, p.ID, start, limit); e != nil {
		t.Fatal(e)
	}
	if _, e = s.List(ctx, p.ID, start, from.Add(366*24*time.Hour+time.Second).Format(time.RFC3339)); e == nil {
		t.Fatal("range unbounded")
	}
	if _, e = s.Update(ctx, a.ID, Input{Version: 2, Title: &title}); e == nil {
		t.Fatal("stale accepted")
	}
	if _, e = db.Exec("INSERT INTO events(id,project_id,title,start_at,end_at,created_at,updated_at) VALUES('bad',?,'bad',2,1,0,0)", p.ID); e == nil {
		t.Fatal("database interval constraint missing")
	}
}

func TestEventReminderDefaultAndUpdate(t *testing.T) {
	ctx := context.Background()
	db, e := database.Open(ctx, filepath.Join(t.TempDir(), "db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	svc := New(db)
	title, start, end := "会议", "2026-10-24T09:00:00+08:00", "2026-10-24T10:00:00+08:00"
	p, _ := project.New(db).Create(ctx, project.Input{Title: &title})
	v, e := svc.Create(ctx, p.ID, Input{Title: &title, StartAt: &start, EndAt: &end})
	if e != nil || v.Reminder != "none" {
		t.Fatalf("default reminder = %q err %v", v.Reminder, e)
	}
	rem := "1h"
	v, e = svc.Update(ctx, v.ID, Input{Version: v.Version, Reminder: &rem})
	if e != nil || v.Reminder != "1h" {
		t.Fatalf("updated reminder = %q err %v", v.Reminder, e)
	}
	newTitle := "改标题"
	v, e = svc.Update(ctx, v.ID, Input{Version: v.Version, Title: &newTitle})
	if e != nil || v.Reminder != "1h" {
		t.Fatalf("omitted reminder changed to %q err %v", v.Reminder, e)
	}
	bad := "2h"
	if _, e = svc.Update(ctx, v.ID, Input{Version: v.Version, Reminder: &bad}); e == nil {
		t.Fatal("invalid reminder accepted")
	}
	got, e := svc.Get(ctx, v.ID)
	if e != nil || got.Reminder != "1h" {
		t.Fatalf("invalid update changed reminder: %q %v", got.Reminder, e)
	}
}
