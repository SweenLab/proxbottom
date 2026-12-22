package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/SweenLab/proxbottom/internal/database"
	"github.com/SweenLab/proxbottom/internal/hosts"
	"github.com/SweenLab/proxbottom/internal/manager"
	"github.com/SweenLab/proxbottom/internal/server"
	"strings"
)

func main() {
	if err := run(); err != nil {
		slog.Error("ProxBottom stopped", "error", err)
		os.Exit(1)
	}
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	addr := env("PROXBOTTOM_ADDR", "127.0.0.1:8008")
	dataDir := env("PROXBOTTOM_DATA_DIR", "./data")
	if len(os.Args) > 1 {
		if os.Args[1] != "host" {
			return errors.New("unknown command; run 'proxbottom host --help'")
		}
		return runHosts(ctx, dataDir, os.Args[2:])
	}
	webDir := env("PROXBOTTOM_WEB_DIR", "./web/dist")
	if stat, err := os.Stat(filepath.Join(webDir, "index.html")); err != nil || stat.IsDir() {
		return fmt.Errorf("frontend build missing: build the React app first")
	}
	db, err := database.Open(ctx, filepath.Join(dataDir, "proxbottom.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	password := os.Getenv("PROXBOTTOM_ADMIN_PASSWORD")
	if filename := os.Getenv("PROXBOTTOM_ADMIN_PASSWORD_FILE"); filename != "" {
		if password != "" {
			return errors.New("set either admin password or password file, not both")
		}
		b, err := os.ReadFile(filename)
		if err != nil {
			return errors.New("cannot read admin password file")
		}
		password = strings.TrimRight(string(b), "\r\n")
	}
	allowShort := os.Getenv("PROXBOTTOM_ALLOW_SHORT_PASSWORD") == "true"
	if allowShort {
		slog.Warn("Short admin passwords enabled for testing only; disable before production use")
	}
	if minimum := server.MinAdminPasswordLength(allowShort); len(password) < minimum {
		slog.Warn("Management disabled: admin password is too short", "minimum_characters", minimum)
	}
	scheduleLocation, err := time.LoadLocation(env("TZ", "UTC"))
	if err != nil {
		return fmt.Errorf("invalid TZ for scheduling: %w", err)
	}
	m := manager.Manager{Store: hosts.Store{DB: db, DataDir: dataDir}, ScheduleLocation: scheduleLocation}
	if err := m.Recover(ctx); err != nil {
		return err
	}
	workerCtx, workerCancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Run(workerCtx, func(err error) { slog.Error("update worker", "error", err) })
	}()
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for workerCtx.Err() == nil {
			if err := m.Store.ReconcileLXCDeletions(workerCtx); err != nil && workerCtx.Err() == nil {
				slog.Error("LXC deletion cleanup", "error", err)
			}
			select {
			case <-workerCtx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	defer func() { workerCancel(); <-done; <-cleanupDone }()
	srv := &http.Server{
		Addr:              addr,
		Handler:           server.New(db, webDir, m, password, allowShort),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      65 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	errs := make(chan error, 1)
	go func() {
		slog.Info("ProxBottom listening", "address", addr)
		errs <- srv.ListenAndServe()
	}()
	select {
	case err := <-errs:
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
