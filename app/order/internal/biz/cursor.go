package biz

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"time"

	v1 "gomall/api/order/v1"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
)

type OrderPosition struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

type OrderCursorRepo interface {
	ListByUserCursor(context.Context, string, string, *OrderPosition, int) ([]*Order, error)
}

const cursorSize = 1 + 8 + 16 + sha256.Size

func encodeOrderCursor(user, status string, p OrderPosition) string {
	var raw [cursorSize]byte
	raw[0] = 1
	binary.BigEndian.PutUint64(raw[1:], uint64(p.CreatedAt.UnixMicro()))
	copy(raw[9:], p.ID[:])
	scope := sha256.Sum256([]byte(user + "\x00" + status))
	copy(raw[25:], scope[:])
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

func decodeOrderCursor(user, status, token string) (*OrderPosition, error) {
	invalid := kerrors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "invalid order cursor")
	if len(token) != base64.RawURLEncoding.EncodedLen(cursorSize) {
		return nil, invalid
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != cursorSize || raw[0] != 1 {
		return nil, invalid
	}
	scope := sha256.Sum256([]byte(user + "\x00" + status))
	if scope != [sha256.Size]byte(raw[25:]) {
		return nil, invalid
	}
	p := &OrderPosition{CreatedAt: time.UnixMicro(int64(binary.BigEndian.Uint64(raw[1:]))).UTC(), ID: uuid.UUID(raw[9:25])}
	if p.ID == uuid.Nil || p.CreatedAt.Year() < 1 || p.CreatedAt.Year() > 9999 {
		return nil, invalid
	}
	return p, nil
}

func (uc *OrderUsecase) ListCursor(ctx context.Context, user, status, cursor string, size int) ([]*Order, string, error) {
	if user == "" || size < 0 || size > 100 {
		return nil, "", kerrors.BadRequest(v1.ErrorReason_INVALID_ARGUMENT.String(), "page_size must be between 0 and 100")
	}
	if size == 0 {
		size = 20
	}
	var position *OrderPosition
	if cursor != "" {
		var err error
		position, err = decodeOrderCursor(user, status, cursor)
		if err != nil {
			return nil, "", err
		}
	}
	repo, ok := uc.repo.(OrderCursorRepo)
	if !ok {
		return nil, "", errors.New("order repository does not support cursor pagination")
	}
	orders, err := repo.ListByUserCursor(ctx, user, status, position, size+1)
	if err != nil {
		return nil, "", err
	}
	if len(orders) <= size {
		return orders, "", nil
	}
	last := orders[size-1]
	return orders[:size], encodeOrderCursor(user, status, OrderPosition{last.CreatedAt, last.ID}), nil
}
