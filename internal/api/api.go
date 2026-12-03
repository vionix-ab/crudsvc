// Package api exposes the store over HTTP/JSON using only net/http.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"demo/crudsvc/internal/store"
)

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type API struct {
	st   *store.Store
	log  *slog.Logger
	ping func(context.Context) error
}

func New(st *store.Store, log *slog.Logger, ping func(context.Context) error) http.Handler {
	a := &API{st: st, log: log, ping: ping}
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", a.health)
	m.HandleFunc("POST /v1/users", a.create)
	m.HandleFunc("GET /v1/users", a.list)
	m.HandleFunc("GET /v1/users/{id}", a.get)
	m.HandleFunc("PUT /v1/users/{id}", a.update)
	m.HandleFunc("DELETE /v1/users/{id}", a.del)
	m.HandleFunc("GET /v1/audit", a.audit)
	return a.wrap(m)
}

// wrap adds a per-request timeout, panic recovery and request logging.
func (a *API) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		defer func() {
			if p := recover(); p != nil {
				a.log.Error("panic", "err", p)
				writeErr(w, http.StatusInternalServerError, "internal error")
			}
		}()
		next.ServeHTTP(w, r.WithContext(ctx))
		a.log.Info("req", "method", r.Method, "path", r.URL.Path, "ms", time.Since(start).Milliseconds())
	})
}

// actor identifies who made the change. There is no authentication yet, so it
// is taken from the X-Actor header (default "anonymous"). Replace later.
func actor(r *http.Request) string {
	v := r.Header.Get("X-Actor")
	if v == "" || len(v) > 100 {
		return "anonymous"
	}
	return v
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (a *API) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrConflict):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		a.log.Error("db", "err", err) // details stay in the log, not the response
		writeErr(w, http.StatusInternalServerError, "internal error")
	}
}

func decode(w http.ResponseWriter, r *http.Request) (store.UserInput, error) {
	var in store.UserInput
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return in, errors.Join(store.ErrInvalid, errors.New("malformed JSON body"))
	}
	return in, in.Validate()
}

func validID(w http.ResponseWriter, id string) bool {
	if !uuidRe.MatchString(id) {
		writeErr(w, http.StatusBadRequest, "id must be a UUID")
		return false
	}
	return true
}

func page(r *http.Request, def, max int) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n < 1 {
		return def
	}
	return min(n, max)
}

func (a *API) health(w http.ResponseWriter, r *http.Request) {
	if err := a.ping(r.Context()); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "database unreachable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *API) create(w http.ResponseWriter, r *http.Request) {
	in, err := decode(w, r)
	if err != nil {
		a.fail(w, err)
		return
	}
	u, err := a.st.CreateUser(r.Context(), in, actor(r))
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Location", "/v1/users/"+u.ID)
	writeJSON(w, http.StatusCreated, u)
}

func (a *API) list(w http.ResponseWriter, r *http.Request) {
	off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	us, err := a.st.ListUsers(r.Context(), page(r, 50, 200), max(off, 0))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, us)
}

func (a *API) get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(w, id) {
		return
	}
	u, err := a.st.GetUser(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (a *API) update(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(w, id) {
		return
	}
	in, err := decode(w, r)
	if err != nil {
		a.fail(w, err)
		return
	}
	u, err := a.st.UpdateUser(r.Context(), id, in, actor(r))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (a *API) del(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(w, id) {
		return
	}
	if err := a.st.DeleteUser(r.Context(), id, actor(r)); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) audit(w http.ResponseWriter, r *http.Request) {
	row := r.URL.Query().Get("row_id")
	if row != "" && !validID(w, row) {
		return
	}
	ev, err := a.st.ListAudit(r.Context(), row, page(r, 50, 500))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ev)
}
