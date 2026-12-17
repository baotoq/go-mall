package service

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"gomall/app/identity/internal/biz"
)

type supportClaims struct {
	jwt.RegisteredClaims
	Customer string `json:"commerce_support_subject"`
	Realm    struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
}

func registerSupport(mux *http.ServeMux, accounts biz.Accounts, key jwt.Keyfunc, issuer, audience string) {
	parser := jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithExpirationRequired(), jwt.WithIssuer(issuer), jwt.WithAllAudiences("gomall-admin", audience))
	mux.HandleFunc("POST /v1/admin/customers/lookup", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Type", "application/json")
		auth := r.Header.Values("Authorization")
		if len(auth) != 1 || len(auth[0]) > 8192 || key == nil || issuer == "" || audience == "" {
			unauthorized(w)
			return
		}
		raw, ok := strings.CutPrefix(auth[0], "Bearer ")
		if !ok || raw == "" {
			unauthorized(w)
			return
		}
		var c supportClaims
		token, err := parser.ParseWithClaims(raw, &c, key)
		if err != nil || !token.Valid || strings.TrimSpace(c.Subject) == "" || len(c.Subject) > 128 {
			unauthorized(w)
			return
		}
		roles := c.Realm.Roles
		if !slices.Contains(roles, "gomall-admin") || !slices.Contains(roles, "customer-support-admin") || !biz.ValidSupportSubject(c.Customer) {
			respond(w, 403, map[string]string{"error": "CASE_NOT_AUTHORIZED"}, nil)
			return
		}
		var body struct {
			Subject string `json:"subject"`
		}
		if r.URL.RawQuery != "" || r.URL.ForceQuery || !decode(w, r, &body) || !biz.ValidSupportSubject(body.Subject) {
			respond(w, 400, map[string]string{"error": "INVALID_CASE"}, nil)
			return
		}
		// Authentication of a support role alone cannot grant customer access.
		if body.Subject != c.Customer {
			respond(w, 403, map[string]string{"error": "CASE_NOT_AUTHORIZED"}, nil)
			return
		}
		store, ok := accounts.(biz.SupportAccounts)
		if !ok {
			respond(w, 503, map[string]string{"error": "SUPPORT_UNAVAILABLE"}, nil)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		summary, err := store.CustomerSummary(ctx, c.Customer)
		switch {
		case errors.Is(err, biz.ErrCustomerSummaryNotFound):
			respond(w, 404, map[string]string{"error": "SUMMARY_UNAVAILABLE"}, nil)
		case err != nil:
			respond(w, 503, map[string]string{"error": "SUPPORT_UNAVAILABLE"}, nil)
		default:
			respond(w, 200, summary, nil)
		}
	})
}
