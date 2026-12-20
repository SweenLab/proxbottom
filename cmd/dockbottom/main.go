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

	"github.com/SweenLab/dockbottom/internal/database"
	"github.com/SweenLab/dockbottom/internal/server"
)

func main() {
	if err := run(); err != nil {
		slog.Error("DockBottom stopped", "error", err)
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
	addr := env("DOCKBOTTOM_ADDR", "127.0.0.1:8080")
	dataDir := env("DOCKBOTTOM_DATA_DIR", "./data")
	if len(os.Args) > 1 {
		if os.Args[1] != "host" {
			return errors.New("unknown command; run 'dockbottom host --help'")
		}
		return runHosts(ctx, dataDir, os.Args[2:])
	}
	webDir := env("DOCKBOTTOM_WEB_DIR", "./web/dist")
	if stat, err := os.Stat(filepath.Join(webDir, "index.html")); err != nil || stat.IsDir() {
		return fmt.Errorf("frontend build missing: build the React app first")
	}
	db, err := database.Open(ctx, filepath.Join(dataDir, "dockbottom.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	srv := &http.Server{
		Addr:              addr,
		Handler:           server.New(db, webDir),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	errs := make(chan error, 1)
	go func() {
		slog.Info("DockBottom listening", "address", addr)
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
