package notify

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"noteapp/internal/eventmeta"
	"noteapp/internal/taskmeta"
)

const (
	tickInterval   = 30 * time.Second
	tickTimeout    = 60 * time.Second
	maxAttempts    = 6
	atStartCatchUp = 15 * time.Minute
)

var retryBackoff = []time.Duration{
	1 * time.Minute,
	5 * time.Minute,
	15 * time.Minute,
	60 * time.Minute,
	60 * time.Minute,
}

type Scheduler struct {
	db            *sql.DB
	loc           *time.Location
	store         *SettingsStore
	senderFactory SenderFactory
	sender        Sender
	to            []string
	publicURL     string
	now           func() time.Time
	mu            sync.Mutex
}

func NewScheduler(db *sql.DB, loc *time.Location, s Sender, to []string, publicURL string, now func() time.Time) *Scheduler {
	if loc == nil {
		loc = time.UTC
	}
	if now == nil {
		now = time.Now
	}
	return &Scheduler{db: db, loc: loc, sender: s, to: to, publicURL: publicURL, now: now}
}

// NewDynamicScheduler reads live SMTP settings from store on every tick.
func NewDynamicScheduler(db *sql.DB, store *SettingsStore, factory SenderFactory, loc *time.Location, now func() time.Time) *Scheduler {
	if loc == nil {
		loc = time.UTC
	}
	if now == nil {
		now = time.Now
	}
	if factory == nil {
		factory = defaultSenderFactory
	}
	return &Scheduler{db: db, loc: loc, store: store, senderFactory: factory, now: now}
}

// Run ticks once immediately and then every 30 seconds until ctx is cancelled.
func (s *Scheduler) Run(ctx context.Context) {
	if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
		slog.Error("notification tick failed", "error", err)
	}
	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
				slog.Error("notification tick failed", "error", err)
			}
		}
	}
}

type pendingRecord struct {
	key      string
	kind     string
	attempts int
	fireAt   int64
}

type taskCandidate struct {
	id      string
	dueDate string
}

type taskReminderCandidate struct {
	id       string
	dueDate  string
	reminder string
}

type eventCandidate struct {
	id       string
	startMs  int64
	endMs    int64
	reminder string
}

func taskReminderOffset(value string) (time.Duration, bool) {
	switch value {
	case "at_time":
		return 0, true
	case "5m":
		return 5 * time.Minute, true
	case "15m":
		return 15 * time.Minute, true
	case "30m":
		return 30 * time.Minute, true
	case "1h":
		return time.Hour, true
	case "1d":
		return 24 * time.Hour, true
	default:
		return 0, false
	}
}

func isTerminalStage(stage string) bool {
	for _, st := range taskmeta.Stages() {
		if st.ID == stage {
			return st.Terminal
		}
	}
	return false
}

func (s *Scheduler) insertDelivery(ctx context.Context, key, kind string, fireAt, nowMs int64) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO notification_deliveries(key,kind,fire_at,next_attempt_at) VALUES(?,?,?,?) ON CONFLICT(key) DO NOTHING`,
		key, kind, fireAt, nowMs)
	return err
}

func (s *Scheduler) Tick(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, tickTimeout)
	defer cancel()

	sender := s.sender
	to := s.to
	publicURL := s.publicURL
	if s.store != nil {
		eff, err := s.store.Effective(ctx)
		if err != nil {
			return err
		}
		if !eff.Active() {
			return nil
		}
		sender = s.senderFactory(eff.SMTP)
		to = eff.SMTP.To
		publicURL = eff.SMTP.PublicURL
	}

	nowLocal := s.now().In(s.loc)
	nowMs := nowLocal.UnixMilli()
	today := nowLocal.Format("2006-01-02")
	dayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, s.loc)
	nine := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 9, 0, 0, 0, s.loc)
	dayEnd := dayStart.AddDate(0, 0, 1)
	nineMs := nine.UnixMilli()
	dayEndMs := dayEnd.UnixMilli()

	// 1. Discover candidates and record them with a deduplication key.
	// 1a. Pure-date tasks (or timed tasks without a precise reminder) -> 09:00 digest.
	if !nowLocal.Before(nine) {
		var candidates []taskCandidate
		rows, err := s.db.QueryContext(ctx, `SELECT t.id,t.due_date FROM tasks t JOIN projects p ON p.id=t.project_id
			WHERE t.deleted_at IS NULL AND p.archived_at IS NULL AND t.stage NOT IN ('done','cancelled')
			AND t.due_date IS NOT NULL AND substr(t.due_date,1,10)=?
			AND (length(t.due_date)=10 OR t.reminder IS NULL OR t.reminder='')`, today)
		if err != nil {
			return err
		}
		for rows.Next() {
			var c taskCandidate
			if err = rows.Scan(&c.id, &c.dueDate); err != nil {
				rows.Close()
				return err
			}
			candidates = append(candidates, c)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, c := range candidates {
			if err = s.insertDelivery(ctx, "task:"+c.id+":"+c.dueDate, "task_due", nineMs, nowMs); err != nil {
				return err
			}
		}
	}

	// 1b. Timed tasks (YYYY-MM-DDTHH:MM) with tasks.reminder -> precise reminder.
	var taskRemCandidates []taskReminderCandidate
	rows, err := s.db.QueryContext(ctx, `SELECT t.id,t.due_date,t.reminder FROM tasks t JOIN projects p ON p.id=t.project_id
		WHERE t.deleted_at IS NULL AND p.archived_at IS NULL AND t.stage NOT IN ('done','cancelled')
		AND t.due_date IS NOT NULL AND length(t.due_date)=16 AND t.reminder IS NOT NULL AND t.reminder<>''`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var c taskReminderCandidate
		if err = rows.Scan(&c.id, &c.dueDate, &c.reminder); err != nil {
			rows.Close()
			return err
		}
		taskRemCandidates = append(taskRemCandidates, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, c := range taskRemCandidates {
		offset, ok := taskReminderOffset(c.reminder)
		if !ok {
			continue
		}
		dueTime, err := time.ParseInLocation("2006-01-02T15:04", c.dueDate, s.loc)
		if err != nil {
			continue
		}
		dueMs := dueTime.UnixMilli()
		fireAt := dueMs - offset.Milliseconds()
		if fireAt > nowMs {
			continue
		}
		if !withinTaskReminderWindow(nowMs, dueMs, c.reminder) {
			continue
		}
		key := fmt.Sprintf("taskrem:%s:%d:%s", c.id, dueMs, c.reminder)
		if err = s.insertDelivery(ctx, key, "task_reminder", fireAt, nowMs); err != nil {
			return err
		}
	}

	var eventCandidates []eventCandidate
	rows, err = s.db.QueryContext(ctx, `SELECT e.id,e.start_at,e.end_at,e.reminder FROM events e JOIN projects p ON p.id=e.project_id
		WHERE e.deleted_at IS NULL AND p.archived_at IS NULL AND e.reminder <> 'none'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var c eventCandidate
		if err = rows.Scan(&c.id, &c.startMs, &c.endMs, &c.reminder); err != nil {
			rows.Close()
			return err
		}
		eventCandidates = append(eventCandidates, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, c := range eventCandidates {
		offset, ok := eventmeta.ReminderOffset(c.reminder)
		if !ok {
			continue
		}
		fireAt := c.startMs - offset.Milliseconds()
		if fireAt > nowMs {
			continue
		}
		if !withinEventWindow(nowMs, c.startMs, c.reminder) {
			continue
		}
		key := fmt.Sprintf("event:%s:%d:%s", c.id, c.startMs, c.reminder)
		if err = s.insertDelivery(ctx, key, "event_reminder", fireAt, nowMs); err != nil {
			return err
		}
	}

	// 2. Read due deliveries; revalidate each one before sending.
	var due []pendingRecord
	rows, err = s.db.QueryContext(ctx, `SELECT key,kind,attempts FROM notification_deliveries
		WHERE sent_at IS NULL AND gave_up_at IS NULL AND next_attempt_at <= ? ORDER BY fire_at,key`, nowMs)
	if err != nil {
		return err
	}
	for rows.Next() {
		var rec pendingRecord
		if err = rows.Scan(&rec.key, &rec.kind, &rec.attempts); err != nil {
			rows.Close()
			return err
		}
		due = append(due, rec)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}

	var taskRecs []pendingRecord
	var taskItems []taskDigestItem
	type taskReminderDelivery struct {
		rec  pendingRecord
		item taskReminderItem
	}
	var taskRemDeliveries []taskReminderDelivery
	type eventDelivery struct {
		rec  pendingRecord
		item eventReminderItem
	}
	var eventDeliveries []eventDelivery

	for _, rec := range due {
		switch rec.kind {
		case "task_due":
			item, status, err := s.checkTaskRecord(ctx, rec.key, today, nowMs, nineMs, dayEndMs)
			if err != nil {
				return err
			}
			switch status {
			case recordDelete:
				if err = s.deleteRecord(ctx, rec.key); err != nil {
					return err
				}
			case recordGiveUp:
				if err = s.giveUp(ctx, rec.key, nowMs); err != nil {
					return err
				}
			case recordWait:
				if err = s.deferTo(ctx, rec.key, nineMs); err != nil {
					return err
				}
			case recordKeep:
				taskRecs = append(taskRecs, rec)
				taskItems = append(taskItems, item)
			}
		case "task_reminder":
			item, status, fireAt, err := s.checkTaskReminderRecord(ctx, rec.key, nowMs)
			if err != nil {
				return err
			}
			switch status {
			case recordDelete:
				if err = s.deleteRecord(ctx, rec.key); err != nil {
					return err
				}
			case recordGiveUp:
				if err = s.giveUp(ctx, rec.key, nowMs); err != nil {
					return err
				}
			case recordWait:
				if err = s.deferTo(ctx, rec.key, fireAt); err != nil {
					return err
				}
			case recordKeep:
				taskRemDeliveries = append(taskRemDeliveries, taskReminderDelivery{rec, item})
			}
		case "event_reminder":
			item, status, fireAt, err := s.checkEventRecord(ctx, rec.key, nowMs)
			if err != nil {
				return err
			}
			switch status {
			case recordDelete:
				if err = s.deleteRecord(ctx, rec.key); err != nil {
					return err
				}
			case recordGiveUp:
				if err = s.giveUp(ctx, rec.key, nowMs); err != nil {
					return err
				}
			case recordWait:
				if err = s.deferTo(ctx, rec.key, fireAt); err != nil {
					return err
				}
			case recordKeep:
				eventDeliveries = append(eventDeliveries, eventDelivery{rec, item})
			}
		default:
			if err = s.deleteRecord(ctx, rec.key); err != nil {
				return err
			}
		}
	}

	// 3. Send outside transactions. A task digest combines all due task records.
	if len(taskRecs) > 0 {
		subject, body := composeTaskDigest(taskItems, publicURL)
		err := sender.Send(ctx, Message{To: to, Subject: subject, Body: body})
		for _, rec := range taskRecs {
			if err != nil {
				if e := s.recordFailure(ctx, rec, nowMs, err); e != nil {
					return e
				}
			} else if e := s.markSent(ctx, rec.key, nowMs); e != nil {
				return e
			}
		}
	}
	for _, d := range taskRemDeliveries {
		subject, body := composeTaskReminder(d.item, s.loc, publicURL)
		err := sender.Send(ctx, Message{To: to, Subject: subject, Body: body})
		if err != nil {
			if e := s.recordFailure(ctx, d.rec, nowMs, err); e != nil {
				return e
			}
		} else if e := s.markSent(ctx, d.rec.key, nowMs); e != nil {
			return e
		}
	}
	for _, d := range eventDeliveries {
		subject, body := composeEventReminder(d.item, s.loc, publicURL)
		err := sender.Send(ctx, Message{To: to, Subject: subject, Body: body})
		if err != nil {
			if e := s.recordFailure(ctx, d.rec, nowMs, err); e != nil {
				return e
			}
		} else if e := s.markSent(ctx, d.rec.key, nowMs); e != nil {
			return e
		}
	}
	return nil
}

type recordStatus int

const (
	recordKeep recordStatus = iota
	recordDelete
	recordGiveUp
	recordWait
)

func withinEventWindow(nowMs, startMs int64, reminder string) bool {
	if reminder == "at_start" {
		return nowMs >= startMs && nowMs < startMs+atStartCatchUp.Milliseconds()
	}
	return nowMs < startMs
}

func withinTaskReminderWindow(nowMs, dueMs int64, reminder string) bool {
	if reminder == "at_time" {
		return nowMs >= dueMs && nowMs < dueMs+atStartCatchUp.Milliseconds()
	}
	return nowMs < dueMs
}

func (s *Scheduler) checkTaskRecord(ctx context.Context, key, today string, nowMs, nineMs, dayEndMs int64) (taskDigestItem, recordStatus, error) {
	var item taskDigestItem
	parts := strings.SplitN(key, ":", 3)
	if len(parts) != 3 {
		return item, recordDelete, nil
	}
	id, due := parts[1], parts[2]
	var title, priority, stage, projectID, projectTitle, parentTitle string
	var dueDate, reminder *string
	var deletedAt, archivedAt *int64
	err := s.db.QueryRowContext(ctx, `SELECT t.title,t.priority,t.due_date,t.reminder,t.stage,t.deleted_at,t.project_id,p.title,p.archived_at,COALESCE(a.title,'')
		FROM tasks t JOIN projects p ON p.id=t.project_id
		LEFT JOIN tasks a ON a.id=t.parent_id AND a.deleted_at IS NULL WHERE t.id=?`, id).
		Scan(&title, &priority, &dueDate, &reminder, &stage, &deletedAt, &projectID, &projectTitle, &archivedAt, &parentTitle)
	if errors.Is(err, sql.ErrNoRows) {
		return item, recordDelete, nil
	}
	if err != nil {
		return item, recordDelete, err
	}
	hasPreciseReminder := dueDate != nil && len(*dueDate) == 16 && reminder != nil && *reminder != ""
	if deletedAt != nil || archivedAt != nil || dueDate == nil || *dueDate != due ||
		len(*dueDate) < 10 || (*dueDate)[:10] != today || isTerminalStage(stage) || hasPreciseReminder {
		return item, recordDelete, nil
	}
	if nowMs < nineMs {
		return item, recordWait, nil
	}
	if nowMs >= dayEndMs {
		return item, recordGiveUp, nil
	}
	item = taskDigestItem{Title: title, ProjectID: projectID, ProjectTitle: projectTitle, ParentTitle: parentTitle, Priority: priority}
	return item, recordKeep, nil
}

func (s *Scheduler) checkTaskReminderRecord(ctx context.Context, key string, nowMs int64) (taskReminderItem, recordStatus, int64, error) {
	var item taskReminderItem
	parts := strings.SplitN(key, ":", 4)
	if len(parts) != 4 {
		return item, recordDelete, 0, nil
	}
	id := parts[1]
	keyDueMs, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return item, recordDelete, 0, nil
	}
	keyReminder := parts[3]
	var title, priority, stage, projectID, projectTitle, parentTitle string
	var dueDate, reminder *string
	var deletedAt, archivedAt *int64
	err = s.db.QueryRowContext(ctx, `SELECT t.title,t.priority,t.due_date,t.reminder,t.stage,t.deleted_at,t.project_id,p.title,p.archived_at,COALESCE(a.title,'')
		FROM tasks t JOIN projects p ON p.id=t.project_id
		LEFT JOIN tasks a ON a.id=t.parent_id AND a.deleted_at IS NULL WHERE t.id=?`, id).
		Scan(&title, &priority, &dueDate, &reminder, &stage, &deletedAt, &projectID, &projectTitle, &archivedAt, &parentTitle)
	if errors.Is(err, sql.ErrNoRows) {
		return item, recordDelete, 0, nil
	}
	if err != nil {
		return item, recordDelete, 0, err
	}
	if deletedAt != nil || archivedAt != nil || isTerminalStage(stage) || dueDate == nil || len(*dueDate) != 16 || reminder == nil || *reminder != keyReminder {
		return item, recordDelete, 0, nil
	}
	dueTime, err := time.ParseInLocation("2006-01-02T15:04", *dueDate, s.loc)
	if err != nil || dueTime.UnixMilli() != keyDueMs {
		return item, recordDelete, 0, nil
	}
	offset, ok := taskReminderOffset(*reminder)
	if !ok {
		return item, recordDelete, 0, nil
	}
	fireAt := keyDueMs - offset.Milliseconds()
	if nowMs < fireAt {
		return item, recordWait, fireAt, nil
	}
	if !withinTaskReminderWindow(nowMs, keyDueMs, *reminder) {
		return item, recordGiveUp, fireAt, nil
	}
	item = taskReminderItem{
		ID:           id,
		Title:        title,
		ProjectID:    projectID,
		ProjectTitle: projectTitle,
		ParentTitle:  parentTitle,
		Priority:     priority,
		DueMs:        keyDueMs,
		Reminder:     *reminder,
	}
	return item, recordKeep, fireAt, nil
}

func (s *Scheduler) checkEventRecord(ctx context.Context, key string, nowMs int64) (eventReminderItem, recordStatus, int64, error) {
	var item eventReminderItem
	parts := strings.SplitN(key, ":", 4)
	if len(parts) != 4 {
		return item, recordDelete, 0, nil
	}
	id := parts[1]
	keyStart, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return item, recordDelete, 0, nil
	}
	keyReminder := parts[3]
	var title, reminder, projectID, projectTitle string
	var startMs, endMs int64
	var deletedAt, archivedAt *int64
	err = s.db.QueryRowContext(ctx, `SELECT e.title,e.start_at,e.end_at,e.reminder,e.deleted_at,e.project_id,p.title,p.archived_at
		FROM events e JOIN projects p ON p.id=e.project_id WHERE e.id=?`, id).
		Scan(&title, &startMs, &endMs, &reminder, &deletedAt, &projectID, &projectTitle, &archivedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return item, recordDelete, 0, nil
	}
	if err != nil {
		return item, recordDelete, 0, err
	}
	if deletedAt != nil || archivedAt != nil || startMs != keyStart || reminder != keyReminder || reminder == eventmeta.DefaultReminder {
		return item, recordDelete, 0, nil
	}
	offset, ok := eventmeta.ReminderOffset(reminder)
	if !ok {
		return item, recordDelete, 0, nil
	}
	fireAt := startMs - offset.Milliseconds()
	if nowMs < fireAt {
		return item, recordWait, fireAt, nil
	}
	if !withinEventWindow(nowMs, startMs, reminder) {
		return item, recordGiveUp, fireAt, nil
	}
	item = eventReminderItem{ID: id, Title: title, ProjectID: projectID, ProjectTitle: projectTitle, StartMs: startMs, EndMs: endMs, Reminder: reminder}
	return item, recordKeep, fireAt, nil
}

func (s *Scheduler) deleteRecord(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM notification_deliveries WHERE key=?`, key)
	return err
}

func (s *Scheduler) giveUp(ctx context.Context, key string, nowMs int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE notification_deliveries SET gave_up_at=? WHERE key=?`, nowMs, key)
	return err
}

func (s *Scheduler) deferTo(ctx context.Context, key string, at int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE notification_deliveries SET next_attempt_at=? WHERE key=?`, at, key)
	return err
}

func (s *Scheduler) markSent(ctx context.Context, key string, nowMs int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE notification_deliveries SET sent_at=? WHERE key=?`, nowMs, key)
	return err
}

func errorKind(err error) string {
	var sendErr *SendError
	if errors.As(err, &sendErr) && sendErr.Kind != "" {
		return sendErr.Kind
	}
	if isTimeout(err) {
		return KindTimeout
	}
	return KindOther
}

func (s *Scheduler) recordFailure(ctx context.Context, rec pendingRecord, nowMs int64, sendErr error) error {
	attempts := rec.attempts + 1
	kind := errorKind(sendErr)
	if attempts >= maxAttempts {
		_, err := s.db.ExecContext(ctx, `UPDATE notification_deliveries SET attempts=?,last_error=?,gave_up_at=? WHERE key=?`, attempts, kind, nowMs, rec.key)
		if err == nil {
			slog.Error("notification delivery gave up", "key", rec.key, "kind", kind)
		}
		return err
	}
	delay := retryBackoff[attempts-1]
	_, err := s.db.ExecContext(ctx, `UPDATE notification_deliveries SET attempts=?,last_error=?,next_attempt_at=? WHERE key=?`,
		attempts, kind, nowMs+delay.Milliseconds(), rec.key)
	return err
}
