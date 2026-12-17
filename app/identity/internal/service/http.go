// Package service handles authenticated self-service endpoints.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"gomall/app/identity/internal/biz"
	"gomall/pkg/server"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type handler func(http.ResponseWriter, *http.Request, string)

func New(accounts biz.Accounts, key jwt.Keyfunc, issuer, audience string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", server.Healthz)
	registerSupport(mux, accounts, key, issuer, audience)
	parser := jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithExpirationRequired(), jwt.WithIssuer(issuer), jwt.WithAudience(audience))
	protect := func(pattern string, h handler) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("Content-Type", "application/json")
			raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			var claims jwt.RegisteredClaims
			if !ok || key == nil || issuer == "" || audience == "" || raw == "" {
				unauthorized(w)
				return
			}
			token, err := parser.ParseWithClaims(raw, &claims, key)
			if err != nil || !token.Valid || strings.TrimSpace(claims.Subject) == "" || len(claims.Subject) > 128 {
				unauthorized(w)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			h(w, r.WithContext(ctx), claims.Subject)
		})
	}
	protect("GET /v1/me", func(w http.ResponseWriter, r *http.Request, sub string) {
		p, err := accounts.GetProfile(r.Context(), sub)
		respond(w, http.StatusOK, p, err)
	})
	protect("PUT /v1/me", func(w http.ResponseWriter, r *http.Request, sub string) {
		var p biz.Profile
		if !decode(w, r, &p) || p.Normalize() != nil {
			respond(w, 0, nil, biz.ErrInvalid)
			return
		}
		respond(w, http.StatusOK, p, accounts.SaveProfile(r.Context(), sub, p))
	})
	protect("GET /v1/me/addresses", func(w http.ResponseWriter, r *http.Request, sub string) {
		items, err := accounts.ListAddresses(r.Context(), sub)
		respond(w, http.StatusOK, map[string]any{"addresses": items}, err)
	})
	protect("POST /v1/me/addresses", func(w http.ResponseWriter, r *http.Request, sub string) {
		var input biz.AddressInput
		if !decode(w, r, &input) || input.Normalize() != nil {
			respond(w, 0, nil, biz.ErrInvalid)
			return
		}
		saved, err := accounts.CreateAddress(r.Context(), sub, input)
		respond(w, http.StatusCreated, saved, err)
	})
	protect("PUT /v1/me/addresses/{id}", func(w http.ResponseWriter, r *http.Request, sub string) {
		var input biz.AddressInput
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil || !decode(w, r, &input) || input.Normalize() != nil {
			respond(w, 0, nil, biz.ErrInvalid)
			return
		}
		address := biz.Address{ID: id, AddressInput: input}
		respond(w, http.StatusOK, address, accounts.UpdateAddress(r.Context(), sub, address))
	})
	protect("DELETE /v1/me/addresses/{id}", func(w http.ResponseWriter, r *http.Request, sub string) {
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			respond(w, 0, nil, biz.ErrInvalid)
			return
		}
		respond(w, http.StatusNoContent, nil, accounts.DeleteAddress(r.Context(), sub, id))
	})
	return mux
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": "SIGN_IN_REQUIRED"})
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst) == nil && decoder.Decode(new(any)) == io.EOF
}

func respond(w http.ResponseWriter, status int, v any, err error) {
	switch {
	case errors.Is(err, biz.ErrInvalid):
		status, v = http.StatusBadRequest, map[string]string{"error": "INVALID_ACCOUNT_DETAILS"}
	case errors.Is(err, biz.ErrNotFound):
		status, v = http.StatusNotFound, map[string]string{"error": "ADDRESS_NOT_FOUND"}
	case err != nil:
		status, v = http.StatusInternalServerError, map[string]string{"error": "ACCOUNT_UNAVAILABLE"}
	}
	w.WriteHeader(status)
	if status != http.StatusNoContent {
		_ = json.NewEncoder(w).Encode(v)
	}
}
