package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"noteapp/internal/desktop"
	"noteapp/internal/platform/config"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		slog.Error("desktop gateway exited", "error", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("noteapp-desktop", flag.ContinueOnError)
	addrFlag := fs.String("addr", "", "listen address (default 127.0.0.1:0 or APP_ADDR)")
	dataDirFlag := fs.String("data-dir", "", "application data directory (default OS user config dir/Nestory or APP_DATA_DIR)")
	webDistFlag := fs.String("web-dist", "", "path to built web/dist directory (or APP_WEB_DIST)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	addr := firstNonEmpty(*addrFlag, os.Getenv("APP_ADDR"), "127.0.0.1:0")
	dataDir := firstNonEmpty(*dataDirFlag, os.Getenv("APP_DATA_DIR"))

	var smtpCfg config.SMTP
	tz := firstNonEmpty(os.Getenv("APP_TIMEZONE"), "Asia/Shanghai")
	var uploadLimit int64 = 20 << 20
	if loaded, err := config.Load(); err == nil {
		smtpCfg = loaded.SMTP
		if loaded.Timezone != "" {
			tz = loaded.Timezone
		}
		if loaded.UploadLimit > 0 {
			uploadLimit = loaded.UploadLimit
		}
	}

	gw, err := desktop.NewGateway(desktop.Options{
		DataDir:     dataDir,
		WebDistDir:  *webDistFlag,
		Timezone:    tz,
		UploadLimit: uploadLimit,
		DevOrigin:   os.Getenv("APP_DEV_ORIGIN"),
		SMTP:        smtpCfg,
	})
	if err != nil {
		return err
	}
	defer func() {
		_ = gw.Close()
	}()

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	defer ln.Close()

	// WriteTimeout MUST be 0 so 512 MiB ZIP transfer streams never time out.
	srv := &http.Server{
		Handler:           gw,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      0,
		IdleTimeout:       60 * time.Second,
	}

	readyURL := readyURLFromAddr(ln.Addr())
	if _, err := fmt.Fprintf(os.Stdout, "NESTORY_DESKTOP_READY %s\n", readyURL); err != nil {
		return err
	}
	_ = os.Stdout.Sync()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	done := make(chan error, 1)
	go func() {
		slog.Info("desktop gateway listening", "url", readyURL, "data_dir", gw.DataDir())
		done <- srv.Serve(ln)
	}()

	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := srv.Shutdown(shutdownCtx)
		_ = gw.Close()
		return err
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func readyURLFromAddr(addr net.Addr) string {
	tcpAddr, ok := addr.(*net.TCPAddr)
	if !ok {
		return "http://" + addr.String()
	}
	host := tcpAddr.IP.String()
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s", net.JoinHostPort(host, fmt.Sprintf("%d", tcpAddr.Port)))
}
