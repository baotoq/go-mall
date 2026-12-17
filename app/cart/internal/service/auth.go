package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	kratosJWT "github.com/go-kratos/kratos/contrib/middleware/jwt/v3"
	"github.com/go-kratos/kratos/v3/errors"
	v1 "gomall/api/cart/v1"
)

// Keep the public browser session ID opaque. All storage operations use a
// distinct key per verified subject AND browser session. Length framing avoids
// ambiguous concatenation even when subjects contain separators. Never fall
// back to a legacy unscoped key: there is no trustworthy owner for that row.
func cartKey(ctx context.Context, sessionID string) (string, error) {
	claims, ok := kratosJWT.FromContext(ctx)
	if !ok || claims == nil {
		return "", kratosJWT.ErrTokenInvalid
	}
	subject, err := claims.GetSubject()
	if err != nil || strings.TrimSpace(subject) == "" {
		return "", kratosJWT.ErrTokenInvalid
	}
	if strings.TrimSpace(sessionID) == "" || len(sessionID) > 128 {
		return "", errors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "session_id must contain 1 to 128 bytes")
	}
	key := sha256.Sum256([]byte(fmt.Sprintf("%d:%s%s", len(subject), subject, sessionID)))
	return fmt.Sprintf("account:v1:%x", key), nil
}
