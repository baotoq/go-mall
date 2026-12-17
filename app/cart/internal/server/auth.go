package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gomall/app/cart/internal/conf"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/cenkalti/backoff/v5"
	kratosJWT "github.com/go-kratos/kratos/contrib/middleware/jwt/v3"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/middleware/selector"
	jwtv5 "github.com/golang-jwt/jwt/v5"
)

func NewCartJWTKeyfunc(c *conf.Server) (jwtv5.Keyfunc, func(), error) {
	url := c.GetAuth().GetJwksUrl()
	if url == "" {
		return nil, nil, errors.New("cart requires CART_KEYCLOAK_JWKS_URL or KEYCLOAK_JWKS_URL in the Dapr secret store")
	}
	var stopRefresh context.CancelFunc
	allowInitialFetchFailure := false
	keys, err := backoff.Retry(context.Background(), func() (keyfunc.Keyfunc, error) {
		ctx, cancel := context.WithCancel(context.Background())
		keys, err := keyfunc.NewDefaultOverrideCtx(ctx, []string{url}, keyfunc.Override{
			HTTPTimeout:               5 * time.Second,
			NoErrorReturnFirstHTTPReq: &allowInitialFetchFailure,
		})
		if err != nil {
			cancel()
			return nil, err
		}
		stopRefresh = cancel
		return keys, nil
	},
		backoff.WithBackOff(backoff.NewConstantBackOff(5*time.Second)),
		backoff.WithMaxTries(12),
		backoff.WithMaxElapsedTime(0),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("load Cart Keycloak JWKS: %w", err)
	}
	return keys.Keyfunc, stopRefresh, nil
}

func cartJWT(key jwtv5.Keyfunc) middleware.Middleware {
	return selector.Server(kratosJWT.Server(key,
		kratosJWT.WithSigningMethod(jwtv5.SigningMethodRS256),
		kratosJWT.WithParserOptions(jwtv5.WithExpirationRequired()),
	)).Prefix("/cart.v1.CartService/").Build()
}
