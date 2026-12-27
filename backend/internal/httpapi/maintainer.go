package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/setrsoft/holds-dataset-hub/backend/internal/identify"
	"github.com/setrsoft/holds-dataset-hub/backend/internal/login"
	"github.com/setrsoft/holds-dataset-hub/backend/internal/vote"
)

type maintainerKey struct{}

// maintainerOnly refuses everyone who is not logged in as a maintainer. The handlers behind it find the account ID
// in the context, under maintainerKey.
func maintainerOnly(store *login.Store, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			accountID, ok, err := maintainer(r, store)
			if err != nil {
				log.ErrorContext(r.Context(), "cannot check for a maintainer", "error", err)
				writeError(w, http.StatusInternalServerError, "internal_error")
				return
			}
			if !ok {
				writeError(w, http.StatusForbidden, "maintainer_required")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), maintainerKey{}, accountID)))
		})
	}
}

func maintainer(r *http.Request, store *login.Store) (accountID int64, ok bool, err error) {
	hash, ok := login.ReadSessionToken(r)
	if !ok {
		return 0, false, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	accountID, _, found, err := store.AccountBySession(ctx, hash)
	if err != nil || !found {
		return 0, false, err
	}
	ok, err = store.IsMaintainer(ctx, accountID)
	return accountID, ok, err
}

func maintainerHolds(store *identify.Store, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		holds, err := store.Holds(ctx)
		if err != nil {
			writeMaintainerError(ctx, w, err, log)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"holds": holds})
	}
}

func confirmHold(store *identify.Store, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		holdID, ok := pathHoldID(r)
		if !ok {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		values, err := parseBody[vote.Values](r)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		hold, err := store.Confirm(ctx, holdID, r.Context().Value(maintainerKey{}).(int64), values)
		if err != nil {
			writeMaintainerError(ctx, w, err, log)
			return
		}
		writeJSON(w, http.StatusOK, hold)
	}
}

func hideAnswer(store *identify.Store, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		body, err := parseBody[struct {
			Field  string `json:"field"`
			Value  string `json:"value"`
			Hidden bool   `json:"hidden"`
		}](r)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		if err := store.SetHidden(ctx, body.Field, body.Value, body.Hidden); err != nil {
			writeMaintainerError(ctx, w, err, log)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func writeMaintainerError(ctx context.Context, w http.ResponseWriter, err error, log *slog.Logger) {
	switch {
	case errors.Is(err, identify.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, identify.ErrInvalid), errors.Is(err, vote.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_request")
	default:
		log.ErrorContext(ctx, "maintainer request failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error")
	}
}
