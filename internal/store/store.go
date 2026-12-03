// Package store holds all database access. It uses only database/sql;
// the driver is registered in cmd/server.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/mail"
	"strings"
	"time"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("email already exists")
	ErrInvalid  = errors.New("invalid input")
)

type User struct {
	ID         string    `json:"user_id"`
	Email      string    `json:"email"`
	FullName   string    `json:"full_name"`
	Status     string    `json:"status"`
	CreatedBy  string    `json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
	ModifiedBy string    `json:"modified_by"`
	ModifiedAt time.Time `json:"modified_at"`
}

// UserInput is what a client may set. Everything else is server-controlled.
type UserInput struct {
	Email    string `json:"email"`
	FullName string `json:"full_name"`
	Status   string `json:"status"`
}

type AuditEvent struct {
	ID        int64           `json:"event_id"`
	Action    string          `json:"action"`
	Table     string          `json:"table_name"`
	RowID     string          `json:"row_id"`
	Actor     string          `json:"actor"`
	OldData   json.RawMessage `json:"old_data,omitempty"`
	NewData   json.RawMessage `json:"new_data,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

type Store struct{ db *sql.DB }

func New(db *sql.DB) *Store { return &Store{db: db} }

// Validate normalises and checks client input.
func (in *UserInput) Validate() error {
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	in.FullName = strings.TrimSpace(in.FullName)
	if in.Status == "" {
		in.Status = "active"
	}
	if a, err := mail.ParseAddress(in.Email); err != nil || a.Address != in.Email || len(in.Email) > 254 {
		return errors.Join(ErrInvalid, errors.New("email is not valid"))
	}
	if n := len([]rune(in.FullName)); n < 1 || n > 200 {
		return errors.Join(ErrInvalid, errors.New("full_name must be 1-200 characters"))
	}
	if in.Status != "active" && in.Status != "suspended" {
		return errors.Join(ErrInvalid, errors.New("status must be active or suspended"))
	}
	return nil
}

const cols = `user_id, email, full_name, status, created_by, created_at, modified_by, modified_at`

type scanner interface{ Scan(...any) error }

func scanUser(s scanner) (*User, error) {
	var u User
	err := s.Scan(&u.ID, &u.Email, &u.FullName, &u.Status, &u.CreatedBy, &u.CreatedAt, &u.ModifiedBy, &u.ModifiedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &u, err
}

// mapErr turns a unique-violation (SQLSTATE 23505) into ErrConflict and
// invalid-uuid text (22P02) into ErrNotFound, without importing the driver.
func mapErr(err error) error {
	var st interface{ SQLState() string }
	if errors.As(err, &st) {
		switch st.SQLState() {
		case "23505":
			return ErrConflict
		case "22P02":
			return ErrNotFound
		}
	}
	return err
}

// audit writes the audit row inside the same transaction as the change,
// so a change can never be committed without its audit record.
func audit(ctx context.Context, tx *sql.Tx, action, id, actor string, oldU, newU *User) error {
	var o, n any
	if oldU != nil {
		b, _ := json.Marshal(oldU)
		o = string(b)
	}
	if newU != nil {
		b, _ := json.Marshal(newU)
		n = string(b)
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO audit.events (action, table_name, row_id, actor, old_data, new_data, created_by)
		VALUES ($1, 'app.users', $2, $3, $4::jsonb, $5::jsonb, $3)`,
		action, id, actor, o, n)
	return err
}

func (s *Store) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CreateUser(ctx context.Context, in UserInput, actor string) (*User, error) {
	var u *User
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		u, err = scanUser(tx.QueryRowContext(ctx, `
			INSERT INTO app.users (email, full_name, status, created_by, modified_by)
			VALUES ($1,$2,$3,$4,$4) RETURNING `+cols, in.Email, in.FullName, in.Status, actor))
		if err != nil {
			return mapErr(err)
		}
		return audit(ctx, tx, "create", u.ID, actor, nil, u)
	})
	return u, err
}

func (s *Store) GetUser(ctx context.Context, id string) (*User, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+cols+` FROM app.users WHERE user_id=$1`, id))
	return u, mapErr(err)
}

func (s *Store) ListUsers(ctx context.Context, limit, offset int) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+cols+` FROM app.users ORDER BY created_at, user_id LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

func (s *Store) UpdateUser(ctx context.Context, id string, in UserInput, actor string) (*User, error) {
	var u *User
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		old, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+cols+` FROM app.users WHERE user_id=$1 FOR UPDATE`, id))
		if err != nil {
			return mapErr(err)
		}
		u, err = scanUser(tx.QueryRowContext(ctx, `
			UPDATE app.users SET email=$2, full_name=$3, status=$4, modified_by=$5
			WHERE user_id=$1 RETURNING `+cols, id, in.Email, in.FullName, in.Status, actor))
		if err != nil {
			return mapErr(err)
		}
		return audit(ctx, tx, "update", id, actor, old, u)
	})
	return u, err
}

func (s *Store) DeleteUser(ctx context.Context, id, actor string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		old, err := scanUser(tx.QueryRowContext(ctx, `DELETE FROM app.users WHERE user_id=$1 RETURNING `+cols, id))
		if err != nil {
			return mapErr(err)
		}
		return audit(ctx, tx, "delete", id, actor, old, nil)
	})
}

func (s *Store) ListAudit(ctx context.Context, rowID string, limit int) ([]AuditEvent, error) {
	q := `SELECT event_id, action, table_name, row_id, actor, old_data, new_data, created_at FROM audit.events`
	args := []any{}
	if rowID != "" {
		q += ` WHERE row_id=$1`
		args = append(args, rowID)
	}
	q += ` ORDER BY event_id DESC LIMIT $` + string(rune('1'+len(args)))
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []AuditEvent{}
	for rows.Next() {
		var e AuditEvent
		var o, n []byte
		if err := rows.Scan(&e.ID, &e.Action, &e.Table, &e.RowID, &e.Actor, &o, &n, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.OldData, e.NewData = o, n
		out = append(out, e)
	}
	return out, rows.Err()
}
