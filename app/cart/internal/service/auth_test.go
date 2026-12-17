package service_test

import (
	"context"
	"testing"

	v1 "gomall/api/cart/v1"
	"gomall/app/cart/internal/biz"
	"gomall/app/cart/internal/service"

	kratosJWT "github.com/go-kratos/kratos/contrib/middleware/jwt/v3"
	"github.com/go-kratos/kratos/v3/errors"
	jwtv5 "github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func withSubject(subject string) context.Context {
	return kratosJWT.NewContext(context.Background(), jwtv5.MapClaims{"sub": subject})
}

type cartSessions struct{ items map[string]*biz.CartItem }

func (r *cartSessions) FindOrCreateBySession(_ context.Context, key string) (*biz.Cart, error) {
	c := &biz.Cart{SessionID: key}
	if item := r.items[key]; item != nil {
		c.Items = []*biz.CartItem{item}
	}
	return c, nil
}
func (r *cartSessions) AddItem(ctx context.Context, key string, item *biz.CartItem) (*biz.Cart, error) {
	r.items[key] = item
	return r.FindOrCreateBySession(ctx, key)
}
func (r *cartSessions) UpdateItem(ctx context.Context, key string, _ uuid.UUID, quantity int) (*biz.Cart, error) {
	if r.items[key] == nil {
		return nil, biz.ErrCartNotFound
	}
	r.items[key].Quantity = quantity
	return r.FindOrCreateBySession(ctx, key)
}
func (r *cartSessions) RemoveItem(ctx context.Context, key string, _ uuid.UUID) (*biz.Cart, error) {
	delete(r.items, key)
	return r.FindOrCreateBySession(ctx, key)
}
func (r *cartSessions) Clear(_ context.Context, key string) error {
	delete(r.items, key)
	return nil
}

func TestCartService_SameBrowserSession_isolatesShoppers(t *testing.T) {
	t.Parallel()
	// Arrange
	svc := service.NewCartService(biz.NewCartUsecase(&cartSessions{items: make(map[string]*biz.CartItem)}))
	alice, bob := withSubject("alice"), withSubject("bob")
	sid, product := uuid.NewString(), uuid.NewString()
	read := &v1.GetCartRequest{SessionId: sid}
	add := &v1.AddItemRequest{SessionId: sid, ProductId: product, Quantity: 2}
	created, err := svc.AddItem(alice, add)
	require.NoError(t, err)
	require.Equal(t, sid, created.SessionId)
	// Act
	other, err := svc.GetCart(bob, read)
	require.NoError(t, err)
	assert.Empty(t, other.Items)
	_, err = svc.AddItem(bob, add)
	require.NoError(t, err)
	updated, err := svc.UpdateItem(bob, &v1.UpdateItemRequest{SessionId: sid, ProductId: product, Quantity: 5})
	require.NoError(t, err)
	require.Len(t, updated.Items, 1)
	assert.EqualValues(t, 5, updated.Items[0].Quantity)
	_, err = svc.RemoveItem(bob, &v1.RemoveItemRequest{SessionId: sid, ProductId: product})
	require.NoError(t, err)
	_, err = svc.ClearCart(bob, &v1.ClearCartRequest{SessionId: sid})
	require.NoError(t, err)
	mine, err := svc.GetCart(alice, read)
	// Assert
	require.NoError(t, err)
	assert.Equal(t, sid, mine.SessionId)
	require.Len(t, mine.Items, 1)
	assert.EqualValues(t, 2, mine.Items[0].Quantity)
}

func TestCartService_MissingSubject_rejectsEveryOperation(t *testing.T) {
	t.Parallel()
	// Arrange
	svc := newCartSvc()
	id := uuid.NewString()
	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{
		{"no claims", context.Background()}, {"empty sub", withSubject("")}, {"blank sub", withSubject("  ")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ctx := tc.ctx
			// Act
			_, get := svc.GetCart(ctx, &v1.GetCartRequest{SessionId: id})
			_, add := svc.AddItem(ctx, &v1.AddItemRequest{SessionId: id, ProductId: id, Quantity: 1})
			_, update := svc.UpdateItem(ctx, &v1.UpdateItemRequest{SessionId: id, ProductId: id, Quantity: 1})
			_, remove := svc.RemoveItem(ctx, &v1.RemoveItemRequest{SessionId: id, ProductId: id})
			_, clear := svc.ClearCart(ctx, &v1.ClearCartRequest{SessionId: id})
			// Assert
			for _, err := range []error{get, add, update, remove, clear} {
				assert.True(t, errors.IsUnauthorized(err))
			}
		})
	}
}
