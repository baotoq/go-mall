package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"gomall/app/wishlist/internal/biz"
	"gomall/pkg/server"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

func New(repo biz.Repository, key jwt.Keyfunc, issuer, audience string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", server.Healthz)
	parser := jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(issuer), jwt.WithAudience(audience), jwt.WithExpirationRequired())
	protect := func(route string, handle func(http.ResponseWriter, *http.Request, string)) {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			var claims jwt.RegisteredClaims
			if !ok || key == nil || issuer == "" || audience == "" {
				unauthorized(w)
				return
			}
			tok, err := parser.ParseWithClaims(raw, &claims, key)
			if err != nil || !tok.Valid || strings.TrimSpace(claims.Subject) == "" || len(claims.Subject) > 128 {
				unauthorized(w)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			handle(w, r.WithContext(ctx), claims.Subject)
		})
	}
	protect("GET /v1/wishlist", func(w http.ResponseWriter, r *http.Request, sub string) {
		var before int64
		if raw := r.URL.Query().Get("before"); raw != "" {
			value, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || value <= 0 {
				http.Error(w, "invalid cursor", http.StatusBadRequest)
				return
			}
			before = value
		}
		entries, err := repo.List(r.Context(), sub, before)
		if err != nil {
			unavailable(w)
			return
		}
		if entries == nil {
			entries = []biz.Entry{}
		}
		var cursor string
		if len(entries) > biz.PageSize {
			entries = entries[:biz.PageSize]
			cursor = strconv.FormatInt(entries[len(entries)-1].Seq, 10)
		}
		respond(w, struct {
			Items  []biz.Entry `json:"items"`
			Before string      `json:"next_before,omitempty"`
		}{entries, cursor})
	})
	withProduct := func(route string, handle func(http.ResponseWriter, *http.Request, string, uuid.UUID)) {
		protect(route, func(w http.ResponseWriter, r *http.Request, sub string) {
			id, err := uuid.Parse(r.PathValue("product"))
			if err != nil || id == uuid.Nil {
				http.Error(w, "invalid product id", http.StatusBadRequest)
				return
			}
			handle(w, r, sub, id)
		})
	}
	withProduct("GET /v1/wishlist/{product}", func(w http.ResponseWriter, r *http.Request, sub string, id uuid.UUID) {
		saved, err := repo.Contains(r.Context(), sub, id)
		if err != nil {
			unavailable(w)
			return
		}
		respond(w, map[string]bool{"saved": saved})
	})
	withProduct("PUT /v1/wishlist/{product}", func(w http.ResponseWriter, r *http.Request, sub string, id uuid.UUID) {
		if repo.Put(r.Context(), sub, id) != nil {
			unavailable(w)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	withProduct("DELETE /v1/wishlist/{product}", func(w http.ResponseWriter, r *http.Request, sub string, id uuid.UUID) {
		if repo.Remove(r.Context(), sub, id) != nil {
			unavailable(w)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(w, "sign in required", http.StatusUnauthorized)
}

func unavailable(w http.ResponseWriter) {
	http.Error(w, "wishlist unavailable", http.StatusServiceUnavailable)
}

func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
