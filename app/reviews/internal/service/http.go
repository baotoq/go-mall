package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"gomall/app/reviews/internal/biz"
	"gomall/pkg/orderread"
	"gomall/pkg/server"
)

type claims struct {
	jwt.RegisteredClaims
	Realm struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
}
type protected func(http.ResponseWriter, *http.Request, string, string)

func New(reviews *biz.Reviews, key jwt.Keyfunc, issuer, audience string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", server.Healthz)
	parser := jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithExpirationRequired(), jwt.WithIssuer(issuer), jwt.WithAudience(audience))
	protect := func(pattern string, moderation bool, h protected) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || key == nil || issuer == "" || audience == "" || raw == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var c claims
			parsed, err := parser.ParseWithClaims(raw, &c, key)
			if err != nil || !parsed.Valid || strings.TrimSpace(c.Subject) == "" || len(c.Subject) > 128 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if moderation && !slices.Contains(c.Realm.Roles, "review-moderator") {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			h(w, r, c.Subject, raw)
		})
	}
	const product = "/v1/products/{id}/reviews"
	mux.HandleFunc("GET "+product, func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil || id == uuid.Nil {
			w.WriteHeader(400)
			return
		}
		summary, err := reviews.Public(r.Context(), id)
		respond(w, summary, err)
	})
	protect("POST "+product, false, func(w http.ResponseWriter, r *http.Request, owner, token string) {
		id, err := uuid.Parse(r.PathValue("id"))
		var input biz.Input
		if err != nil || !decode(w, r, &input) {
			w.WriteHeader(400)
			return
		}
		if err = reviews.Submit(r.Context(), id, owner, token, input); err != nil {
			respond(w, nil, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	protect("GET /v1/moderation/reviews", true, func(w http.ResponseWriter, r *http.Request, moderator, _ string) {
		items, err := reviews.Pending(r.Context(), moderator)
		respond(w, items, err)
	})
	protect("POST /v1/moderation/reviews/{id}", true, func(w http.ResponseWriter, r *http.Request, moderator, _ string) {
		id, err := uuid.Parse(r.PathValue("id"))
		var input struct {
			Decision string `json:"decision"`
		}
		if err != nil || !decode(w, r, &input) {
			w.WriteHeader(400)
			return
		}
		if err = reviews.Decide(r.Context(), id, moderator, input.Decision); err != nil {
			respond(w, nil, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		w.Header().Set("Cache-Control", "private, no-store")
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	d.DisallowUnknownFields()
	return d.Decode(target) == nil && d.Decode(new(any)) == io.EOF
}
func respond(w http.ResponseWriter, result any, err error) {
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	case errors.Is(err, biz.ErrInvalid):
		w.WriteHeader(http.StatusBadRequest)
	case errors.Is(err, biz.ErrIneligible):
		w.WriteHeader(http.StatusForbidden)
	case errors.Is(err, biz.ErrDuplicate):
		w.WriteHeader(http.StatusConflict)
	case errors.Is(err, biz.ErrNotFound):
		w.WriteHeader(http.StatusNotFound)
	case errors.Is(err, orderread.ErrUnauthorized):
		w.WriteHeader(http.StatusUnauthorized)
	default:
		w.WriteHeader(http.StatusServiceUnavailable)
	}
}
