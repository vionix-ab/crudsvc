# CRUD demo (Go + PostgreSQL)

Layout: `sql/` schema and grants, `internal/store` (all SQL), `internal/api` (HTTP), `cmd/server` (main), `deploy/` (systemd).
HTTPS only (no plain-HTTP listener, no redirect). Only third-party package: `github.com/jackc/pgx/v5` (PostgreSQL driver).

## Database
Prerequisite: the PostgreSQL setup from the macOS guide (database `webapp`, roles `webapp_owner` and `webapp_user`, schema `app`). Then:

    psql -h localhost -U webapp_owner -d webapp -v ON_ERROR_STOP=1 -f sql/01_owner_schema.sql   # tables, as owner
    psql -h localhost -U webapp_user  -d webapp -v ON_ERROR_STOP=1 -f sql/02_user_seed.sql      # sample rows, as app user
    psql -h localhost -U webapp_user  -d webapp -f sql/03_verify_user.sql                       # expect all PASS

The service connects as `webapp_user` only: `DATABASE_URL=postgresql://webapp_user:PASSWORD@localhost:5432/webapp?sslmode=disable` (percent-encode special characters in the password).

## Configuration (.env)

The server reads `KEY=VALUE` lines from `.env` in the working directory (or the file named by `ENV_FILE`) at startup. Variables already set in the real environment win. Copy `deploy/env.example` to `.env`, edit it, and `chmod 600 .env`; never commit it.

## Build (Go 1.24+; develop on your machine, copy the binary)
    go mod tidy
    GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o crudsvc ./cmd/server

or, for a Mac mini M4, which is Apple silicon (arm64) running macOS (darwin), the equivalent is

    go mod tidy
    GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -o ./bin/crudsvc ./cmd/server

## TLS certificate
The service refuses to start without `TLS_CERT_FILE` and `TLS_KEY_FILE`. Use a certificate from your CA or Let's Encrypt. For a demo, a self-signed one:

    sudo install -d -m 750 -g crudsvc /etc/crudsvc/tls
    sudo openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 365 \
      -subj "/CN=your.host.name" -addext "subjectAltName=DNS:your.host.name" \
      -keyout /etc/crudsvc/tls/privkey.pem -out /etc/crudsvc/tls/fullchain.pem
    sudo chgrp crudsvc /etc/crudsvc/tls/*.pem && sudo chmod 640 /etc/crudsvc/tls/privkey.pem

I used:

    mkdir -p ./TLS
    sudo openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 90 \
      -subj "/CN=localhost" -addext "subjectAltName=DNS:localhost" \
      -keyout ./TLS/privkey.pem -out ./TLS/fullchain.pem
    sudo chmod 600 ./TLS/privkey.pem

## To run, may be run the following on Mac
    sudo chown $USER TLS/*.pem
    chmod 600 TLS/privkey.pem
    chmod 644 TLS/fullchain.pem
    chmod 600 .env

After renewing the files run `sudo systemctl reload crudsvc` (SIGHUP; no downtime).

## Install as a service
    sudo useradd --system --no-create-home crudsvc
    sudo install -d /opt/crudsvc /etc/crudsvc
    sudo install -m 755 crudsvc /opt/crudsvc/crudsvc
    sudo install -m 640 -g crudsvc deploy/env.example /etc/crudsvc/env   # then edit it
    sudo cp deploy/crudsvc.service /etc/systemd/system/
    sudo systemctl daemon-reload && sudo systemctl enable --now crudsvc

## Try it
    curl -sk -XPOST https://localhost:8443/v1/users -H 'X-Actor: alice' -d '{"email":"a@x.com","full_name":"Ann"}'
    curl -sk https://localhost:8443/v1/users
    curl -sk -XPUT https://localhost:8443/v1/users/<id> -H 'X-Actor: bob' -d '{"email":"a@x.com","full_name":"Ann B","status":"suspended"}'
    curl -sk -XDELETE https://localhost:8443/v1/users/<id>
    curl -sk 'https://localhost:8443/v1/audit?row_id=<id>'

(`-k` accepts a self-signed certificate; drop it with a trusted one.)

No authentication yet: the actor is the `X-Actor` header (default `anonymous`).
