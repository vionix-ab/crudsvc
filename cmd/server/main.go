package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // the only third-party package

	"demo/crudsvc/internal/api"
	"demo/crudsvc/internal/store"
	"demo/crudsvc/internal/tlsconf"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := loadEnvFile(log); err != nil {
		log.Error("load env file", "err", err)
		os.Exit(1)
	}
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

// loadEnvFile reads KEY=VALUE lines from the file named by ENV_FILE (default ".env")
// and sets them in the process environment. Variables that are already set win, so a
// real environment (for example systemd's EnvironmentFile) overrides the file.
// A missing default ".env" is fine; a missing ENV_FILE that was set explicitly is an error.
func loadEnvFile(log *slog.Logger) error {
	path, explicit := os.LookupEnv("ENV_FILE")
	if !explicit || path == "" {
		path = ".env"
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) && !explicit {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Mode().Perm()&0o077 != 0 {
		log.Warn("env file is readable by others; run chmod 600", "path", path)
	}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		k, v, ok := strings.Cut(line, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" || strings.ContainsAny(k, " \t") {
			return fmt.Errorf("%s:%d: expected KEY=VALUE", path, n)
		}
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		if _, set := os.LookupEnv(k); !set {
			os.Setenv(k, v)
		}
	}
	return sc.Err()
}