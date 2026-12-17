// Package adminauth authenticates scoped operator routes at their backend.
package adminauth

import (
	"context"
	"os"
	"slices"
	"strings"

	kratosjwt "github.com/go-kratos/kratos/contrib/middleware/jwt/v3"
	"github.com/go-kratos/kratos/v3/errors"
	"github.com/go-kratos/kratos/v3/middleware"
	jwt "github.com/golang-jwt/jwt/v5"
)

const Audience = "gomall-admin"

func Issuer() string {
	if value := strings.TrimSpace(os.Getenv("ADMIN_KEYCLOAK_ISSUER")); value != "" {
		return value
	}
	base := strings.TrimSpace(os.Getenv("KEYCLOAK_INTERNAL_URL"))
	if base == "" {
		return ""
	}
	return strings.TrimRight(base, "/") + "/realms/gomall"
}

func Middleware(key jwt.Keyfunc, issuer, permission string) middleware.Middleware {
	return func(next middleware.Handler) middleware.Handler {
		if key == nil || issuer == "" || permission == "" {
			return func(context.Context, any) (any, error) { return nil, kratosjwt.ErrTokenInvalid }
		}
		verify := kratosjwt.Server(key, kratosjwt.WithSigningMethod(jwt.SigningMethodRS256),
			kratosjwt.WithParserOptions(jwt.WithValidMethods([]string{"RS256"}),
				jwt.WithExpirationRequired(), jwt.WithIssuer(issuer), jwt.WithAudience(Audience)))
		return verify(func(ctx context.Context, req any) (any, error) {
			raw, _ := kratosjwt.FromContext(ctx)
			claims, _ := raw.(jwt.MapClaims)
			sub, _ := claims.GetSubject()
			if strings.TrimSpace(sub) == "" {
				return nil, kratosjwt.ErrTokenInvalid
			}
			realm, _ := claims["realm_access"].(map[string]any)
			roles, _ := realm["roles"].([]any)
			if !slices.Contains(roles, any(Audience)) || !slices.Contains(roles, any(permission)) {
				return nil, errors.Forbidden("OPERATOR_REQUIRED", "operator permission required")
			}
			return next(ctx, req)
		})
	}
}
