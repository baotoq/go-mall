package server

import (
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-kratos/kratos/v3/transport/http"
	"github.com/stretchr/testify/require"

	cartv1 "gomall/api/cart/v1"
)

func TestHTTPProtobufJSON(t *testing.T) {
	req := httptest.NewRequest(nethttp.MethodPost, "/", strings.NewReader(
		`{"session_id":"session","total_cents":"1200","futureField":true}`,
	))
	req.Header.Set("Content-Type", "application/protojson")
	req.Header.Set("Accept", "application/protojson")

	var cart cartv1.Cart
	require.NoError(t, http.DefaultRequestDecoder(req, &cart))
	require.Equal(t, "session", cart.GetSessionId())
	require.EqualValues(t, 1200, cart.GetTotalCents())

	response := httptest.NewRecorder()
	require.NoError(t, http.DefaultResponseEncoder(response, req, &cart))
	require.Equal(t, "application/protojson", response.Header().Get("Content-Type"))
	require.JSONEq(t,
		`{"id":"","sessionId":"session","items":[],"totalCents":"1200","createdAt":"","updatedAt":""}`,
		response.Body.String(),
	)
}
