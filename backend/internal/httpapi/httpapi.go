// Package httpapi is the HTTP API under /api.
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

const (
	healthPath    = "/api/health"
	cataloguePath = "/api/catalogue"
	maxBodyBytes  = 1 << 20
)

// Database is what the API needs from the database.
type Database interface {
	Ping(ctx context.Context) error
}

// CatalogueReader reads the catalogue for GET /api/catalogue. It is a function value so tests
// can fake it without a database.
type CatalogueReader func(ctx context.Context) (holds []json.RawMessage, manufacturers, holdTypes []string, err error)

// New returns the handler for all API requests.
func New(db Database, readCatalogue CatalogueReader, log *slog.Logger) http.Handler {
	r := chi.NewRouter()
	r.Use(logRequests(log), recoverPanics(log), middleware.RequestSize(maxBodyBytes))
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
	})
	r.Get(healthPath, health(db, log))
	r.Get(cataloguePath, catalogue(readCatalogue, log))
	return r
}

func catalogue(read CatalogueReader, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		holds, manufacturers, holdTypes, err := read(ctx)
		if err != nil {
			log.ErrorContext(ctx, "cannot read the catalogue", "error", err)
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		if len(holds) == 0 {
			writeError(w, http.StatusServiceUnavailable, "catalogue_not_ready")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"holds":         holds,
			"manufacturers": manufacturers,
			"hold_types":    holdTypes,
		})
	}
}

func health(db Database, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := db.Ping(ctx); err != nil {
			log.ErrorContext(ctx, "database does not answer", "error", err)
			writeError(w, http.StatusServiceUnavailable, "database_unavailable")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

// logRequests writes one line per request. It leaves out the visitor's address and the query string:
// they are personal data or may hold secrets such as login codes.
func logRequests(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)

			status := ww.Status()
			if status == 0 {
				status = http.StatusOK
			}
			level := slog.LevelInfo
			if r.URL.Path == healthPath && status == http.StatusOK {
				level = slog.LevelDebug // Docker asks every few seconds
			}
			log.Log(r.Context(), level, "request",
				"method", r.Method, "path", r.URL.Path, "status", status, "duration", time.Since(start))
		})
	}
}

func recoverPanics(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				switch v := recover(); v {
				case nil:
				case http.ErrAbortHandler:
					panic(v) // the documented way to drop a connection
				default:
					log.ErrorContext(r.Context(), "panic", "value", v, "path", r.URL.Path)
					writeError(w, http.StatusInternalServerError, "internal_error")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body) // fails only when the visitor is gone
}
