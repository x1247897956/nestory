package notify

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"noteapp/internal/platform/config"
)

var (
	ErrNotConfigured = errors.New("email notifications are not configured")
	ErrRateLimited   = errors.New("test email rate limited")
)

const testRateLimit = 30 * time.Second

type Tester struct {
	store    *SettingsStore
	factory  SenderFactory
	sender   Sender
	config   config.SMTP
	loc      *time.Location
	now      func() time.Time
	mu       sync.Mutex
	lastSent time.Time
}

func NewTester(s Sender, c config.SMTP, loc *time.Location, now func() time.Time) *Tester {
	if loc == nil {
		loc = time.UTC
	}
	if now == nil {
		now = time.Now
	}
	return &Tester{sender: s, config: c, loc: loc, now: now}
}

func NewDynamicTester(store *SettingsStore, factory SenderFactory, loc *time.Location, now func() time.Time) *Tester {
	if loc == nil {
		loc = time.UTC
	}
	if now == nil {
		now = time.Now
	}
	if factory == nil {
		factory = defaultSenderFactory
	}
	return &Tester{store: store, factory: factory, loc: loc, now: now}
}

func (t *Tester) Send(ctx context.Context) error {
	var smtpCfg config.SMTP
	var sender Sender
	if t.store != nil {
		eff, err := t.store.Effective(ctx)
		if err != nil {
			return err
		}
		if !eff.Active() {
			return ErrNotConfigured
		}
		smtpCfg = eff.SMTP
		sender = t.factory(smtpCfg)
	} else {
		if !t.config.Enabled() {
			return ErrNotConfigured
		}
		smtpCfg = t.config
		sender = t.sender
	}

	t.mu.Lock()
	now := t.now()
	if !t.lastSent.IsZero() && now.Sub(t.lastSent) < testRateLimit {
		t.mu.Unlock()
		return ErrRateLimited
	}
	t.lastSent = now
	t.mu.Unlock()

	local := now.In(t.loc)
	body := fmt.Sprintf("这是一封来自 Nestory 的测试邮件。\n\n发送时间：%s\n时区：%s\n",
		local.Format("2006-01-02 15:04:05"), t.loc.String())
	return sender.Send(ctx, Message{
		To:      smtpCfg.To,
		Subject: "[Nestory] 测试邮件",
		Body:    body,
	})
}
