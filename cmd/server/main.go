package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // the only third-party package

	"demo/crudsvc/internal/api"
	"demo/crudsvc/internal/store"
	"demo/crudsvc/internal/tlsconf"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Error("DATABASE_URL is required")
		os.Exit(1)
	}
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8443"
	}
	// HTTPS only: there is no plain-HTTP listener and no redirect.
	certFile, keyFile := os.Getenv("TLS_CERT_FILE"), os.Getenv("TLS_KEY_FILE")
	if certFile == "" || keyFile == "" {
		log.Error("TLS_CERT_FILE and TLS_KEY_FILE are required")
		os.Exit(1)
	}
	tlsr, err := tlsconf.New(certFile, keyFile)
	if err != nil {
		log.Error("load TLS certificate", "err", err)
		os.Exit(1)
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		log.Error("open db", "err", err)
		os.Exit(1)
	}
	defer db.Close()
	db.SetMaxOpenConns(10) // webapp_user has CONNECTION LIMIT 20; leave headroom
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(30 * time.Minute)

	srv := &http.Server{
		Addr:              addr,
		TLSConfig:         tlsr.Config(),
		Handler:           api.New(store.New(db), log, db.PingContext),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() { // SIGHUP reloads the certificate (renewal without downtime)
		hup := make(chan os.Signal, 1)
		signal.Notify(hup, syscall.SIGHUP)
		for range hup {
			if err := tlsr.Reload(); err != nil {
				log.Error("certificate reload failed; keeping old one", "err", err)
			} else {
				log.Info("certificate reloaded")
			}
		}
	}()
	go func() {
		log.Info("listening (https)", "addr", addr)
		if err := srv.ListenAndServeTLS("", ""); !errors.Is(err, http.ErrServerClosed) {
			log.Error("serve", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		log.Error("shutdown", "err", err)
	}
	log.Info("stopped")
}
