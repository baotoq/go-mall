package service_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gomall/app/identity/internal/biz"
	"gomall/app/identity/internal/data"
	"gomall/app/identity/internal/service"
	"gomall/pkg/outbox"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const caseSubject = "11111111-1111-4111-8111-111111111111"
const otherSubject = "22222222-2222-4222-8222-222222222222"

type supportAccounts struct {
	biz.Accounts
	lookedUp  []string
	resultErr error
}

func (a *supportAccounts) CustomerSummary(_ context.Context, subject string) (biz.CustomerSummary, error) {
	a.lookedUp = append(a.lookedUp, subject)
	return biz.CustomerSummary{Locale: "vi", HasAddresses: true}, a.resultErr
}

func TestSupport_Lookup_requiresExactSignedCaseScope(t *testing.T) {
	// Arrange
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	store := &supportAccounts{}
	h := service.New(store, func(*jwt.Token) (any, error) { return &privateKey.PublicKey, nil }, issuer, audience)
	sign := func(iss, claim string, aud, roles []string, expiry time.Time) string {
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"sub": "support-user", "iss": iss, "aud": aud, "exp": expiry.Unix(),
			"realm_access": map[string]any{"roles": roles}, "commerce_support_subject": claim,
		})
		raw, err := token.SignedString(privateKey)
		require.NoError(t, err)
		return raw
	}
	future := time.Now().Add(time.Hour)
	allAud := []string{audience, "gomall-admin"}
	allRoles := []string{"gomall-admin", "customer-support-admin"}
	valid := sign(issuer, caseSubject, allAud, allRoles, future)
	const path = "/v1/admin/customers/lookup"
	body := `{"subject":"` + caseSubject + `"}`
	for _, tc := range []struct {
		name, token, path, body string
		code                    int
	}{
		{"unsigned", "", path, body, 401},
		{"expired", sign(issuer, caseSubject, allAud, allRoles, future.Add(-2*time.Hour)), path, body, 401},
		{"wrongIssuer", sign("https://other.test", caseSubject, allAud, allRoles, future), path, body, 401},
		{"missingIdentityAud", sign(issuer, caseSubject, []string{"gomall-admin"}, allRoles, future), path, body, 401},
		{"missingAdminAud", sign(issuer, caseSubject, []string{audience}, allRoles, future), path, body, 401},
		{"missingSupportRole", sign(issuer, caseSubject, allAud, []string{"gomall-admin"}, future), path, body, 403},
		{"missingAdminRole", sign(issuer, caseSubject, allAud, []string{"customer-support-admin"}, future), path, body, 403},
		{"noScope", sign(issuer, "", allAud, allRoles, future), path, body, 403},
		{"wrongScope", sign(issuer, otherSubject, allAud, allRoles, future), path, body, 403},
		{"wildcard", sign(issuer, "*", allAud, allRoles, future), path, body, 403},
		{"nonExact", valid, path, `{"subject":"11111111-1111"}`, 400},
		{"queryOverride", valid, path + "?subject=" + otherSubject, body, 400},
		{"leaksInURL", valid, path + "/" + caseSubject, body, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Act and assert
			assert.Equal(t, tc.code, request(h, tc.token, http.MethodPost, tc.path, tc.body).Code)
		})
	}
	require.Empty(t, store.lookedUp)
	// Act
	response := request(h, valid, http.MethodPost, path, body)
	// Assert
	require.Equal(t, 200, response.Code)
	assert.JSONEq(t, `{"locale":"vi","hasAddresses":true}`, response.Body.String())
	assert.NotContains(t, response.Body.String(), caseSubject)
	assert.Contains(t, response.Header().Get("Cache-Control"), "no-store")
	assert.Equal(t, []string{caseSubject}, store.lookedUp)
}

func TestSupport_OpaqueSubjectRejectsAliases_doesNotLeak(t *testing.T) {
	// Arrange
	id := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	// Act and assert
	assert.True(t, biz.ValidSupportSubject(id))
	for _, s := range []string{" " + id, strings.ToUpper(id), "{" + id + "}", "00000000-0000-0000-0000-000000000000", "someone@example.test", "*"} {
		assert.False(t, biz.ValidSupportSubject(s), s)
	}
}

func TestSupport_Postgres_readsOnlyCaseSummary(t *testing.T) {
	// Arrange: only synthetic rows in the same disposable PG fixture as the identity suite.
	dsn := os.Getenv("IDENTITY_TEST_DSN")
	if dsn == "" {
		t.Skip("requires IDENTITY_TEST_DSN pointing to a disposable PostgreSQL database")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	cfg := outbox.DefaultConfig()
	cfg.EnableRelay = false
	events, err := outbox.New(db, nil, cfg, slog.Default())
	require.NoError(t, err)
	store, err := data.New(t.Context(), db, events)
	require.NoError(t, err)
	subject := uuid.NewString()
	require.NoError(t, store.SaveProfile(t.Context(), subject, biz.Profile{Locale: "vi-VN", DisplayName: "Private Name"}))
	_, err = store.CreateAddress(t.Context(), subject, biz.AddressInput{Recipient: "Private Name", Line1: "Private Address", City: "Private City", Country: "VN"})
	require.NoError(t, err)
	// Act
	confirmed, err := store.CustomerSummary(t.Context(), subject)
	// Assert
	require.NoError(t, err)
	assert.Equal(t, biz.CustomerSummary{Locale: "vi-VN", HasAddresses: true}, confirmed)
	_, err = store.CustomerSummary(t.Context(), uuid.NewString())
	assert.ErrorIs(t, err, biz.ErrCustomerSummaryNotFound)
}
