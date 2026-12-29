package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"noteapp/internal/app"
	"noteapp/internal/backup"
	"noteapp/internal/notify"
	"noteapp/internal/platform/config"
	"noteapp/internal/platform/database"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		slog.Error("shutdown", "error", err)
		os.Exit(1)
	}
}
func run() error {
	c, err := config.Load()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(c.DataDir, 0750); err != nil {
		return err
	}
	db, err := database.Open(context.Background(), filepath.Join(c.DataDir, "noteapp.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	srv := &http.Server{Addr: c.Addr, Handler: app.New(db, c), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	notifyCtx, stopNotify := context.WithCancel(ctx)
	var notifyWG sync.WaitGroup
	defer func() {
		stopNotify()
		notifyWG.Wait()
	}()
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		return err
	}
	settingsStore := notify.NewSettingsStore(db, c.SMTP, time.Now)
	scheduler := notify.NewDynamicScheduler(db, settingsStore, nil, loc, time.Now)
	notifyWG.Add(1)
	go func() {
		defer notifyWG.Done()
		scheduler.Run(notifyCtx)
	}()
	backupScheduler := backup.NewScheduler(backup.New(db, c.DataDir, time.Now), backup.DefaultTick, backup.DefaultInterval)
	notifyWG.Add(1)
	go func() {
		defer notifyWG.Done()
		backupScheduler.Run(notifyCtx)
	}()
	done := make(chan error, 1)
	go func() { slog.Info("listening", "addr", c.Addr); done <- srv.ListenAndServe() }()
	select {
	case err = <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}
