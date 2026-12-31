package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/bootstrap"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/config"
	platformdb "github.com/Moonrend/Zakura/apps/server/internal/platform/db"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/localpki"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/migrations"
	platformserver "github.com/Moonrend/Zakura/apps/server/internal/platform/server"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if len(os.Args) == 2 && os.Args[1] == "init-compose-tls" {
		installation, err := bootstrap.Initialize(context.Background(), "/node-bootstrap")
		if err == nil {
			err = localpki.Provision("/pki", installation.ID, os.Getenv("ZAKURA_TLS_RENEW") == "1")
		}
		if err != nil {
			log.Error("initialize Compose TLS", "error", err)
			os.Exit(1)
		}
		return
	}
	cfg, err := config.Load()
	if err != nil {
		log.Error("invalid configuration", "error", err)
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	listeners, err := cfg.Listeners()
	if err != nil {
		log.Error("server listen failed", "address", cfg.ListenAddr, "error", err)
		os.Exit(1)
	}
	for _, l := range listeners {
		defer l.Close()
	}
	conn, err := platformdb.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer conn.DB.Close()
	if cfg.AutoMigrate {
		if err := migrations.Apply(ctx, conn.DB, conn.Dialect, conn.Rebind); err != nil {
			log.Error("database migration failed", "error", err)
			os.Exit(1)
		}
	}
	gormDB, gormErr := conn.Gorm()
	if gormErr != nil {
		log.Error("gorm init failed", "error", gormErr)
		os.Exit(1)
	}
	deps := platformserver.NewDependencies(cfg, conn.DB, conn.Dialect, conn.Rebind, gormDB)
	if len(listeners) == 2 {
		deps.RunnerListener = listeners[1].Addr()
	}
	deps.Context = ctx
	if err := deps.Validate(); err != nil {
		log.Error("invalid dependencies", "error", err)
		os.Exit(2)
	}
	var hijacked sync.Map
	type connKey struct{}
	router := platformserver.Router(cfg, deps, log)
	srv := &http.Server{Addr: cfg.ListenAddr, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: cfg.ReadTimeout, WriteTimeout: cfg.WriteTimeout, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 1 << 20,
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, connKey{}, conn)
		},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// StateHijacked is terminal. The tunnel and Hub handlers own the
			// upgraded socket until return, including failed challenge attempts.
			if r.Header.Get("Upgrade") != "" {
				defer hijacked.Delete(r.Context().Value(connKey{}))
			}
			router.ServeHTTP(w, r)
		}),
		ConnState: func(conn net.Conn, state http.ConnState) {
			if state == http.StateHijacked {
				hijacked.Store(conn, struct{}{})
			} else if state == http.StateClosed {
				hijacked.Delete(conn)
			}
		},
	}
	serverResult := make(chan error, len(listeners))
	for _, listener := range listeners {
		go func() {
			log.Info("server listening", "address", listener.Addr().String(), "tls", !cfg.DevHTTP)
			serverResult <- srv.Serve(listener)
		}()
	}
	serveFailed := false
	select {
	case <-ctx.Done():
	case serveErr := <-serverResult:
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			log.Error("server failed", "error", serveErr)
			serveFailed = true
			cancel()
		}
	}
	// Remove this process's ACP containers while the runner sockets are still
	// open. The budget keeps restarts fast; the reconnect sweep handles the rest.
	if deps.BeforeShutdown != nil {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 3*time.Second)
		deps.BeforeShutdown(cleanupCtx)
		cleanupCancel()
	}
	hijacked.Range(func(key, _ any) bool {
		_ = key.(net.Conn).Close()
		hijacked.Delete(key)
		return true
	})
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful shutdown failed", "error", err)
		_ = srv.Close()
	}
	if serveFailed {
		os.Exit(1)
	}
}
