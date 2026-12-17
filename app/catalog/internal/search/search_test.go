package search_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"gomall/app/catalog/internal/biz"
	"gomall/app/catalog/internal/data"
	"gomall/app/catalog/internal/search"
	"gomall/pkg/outbox"
	"log/slog"

	"github.com/dapr/go-sdk/service/common"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearch_InvalidFilter_returnsBadRequest(t *testing.T) {
	for _, q := range []string{"?category_id=bad", "?theme=unknown", "?min_price=200&max_price=50", "?page=0", "?page_size=500", "?sort=foo", "?max_price=-1"} {
		// Arrange
		engine := search.New(nil, nil)
		rec := httptest.NewRecorder()
		// Act
		engine.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/search"+q, nil))
		// Assert
		assert.Equal(t, 400, rec.Code, q)
	}
}

func TestSearch_OutboxIndexerAndFallback_converge(t *testing.T) {
	// Arrange
	dsn := os.Getenv("SEARCH_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable SEARCH_TEST_DSN")
	}
	ctx := context.Background()
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	cfg := data.ProvideOutboxConfig()
	cfg.EnableRelay = false
	ob, err := outbox.New(db, nil, cfg, slog.Default())
	require.NoError(t, err)
	d, err := data.NewData(db, ob)
	require.NoError(t, err)
	repo := data.NewProductRepo(d, slog.Default())
	p, err := repo.Save(ctx, &biz.Product{Name: "V60 Dripper", Slug: "v60", Description: "Coffee kit", PriceCents: 3200, Theme: "dark", Stock: 2})
	require.NoError(t, err)
	second, err := repo.Save(ctx, &biz.Product{Name: "Coffee filter", Slug: "paper", PriceCents: 1200, Stock: 4})
	require.NoError(t, err)
	engine := search.New(db, nil)
	get := func(path string) search.Result {
		t.Helper()
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		require.Equal(t, 200, rec.Code, rec.Body.String())
		var result search.Result
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
		return result
	}
	// Act & assert: DB fallback filters before pagination and returns facets over all matching rows.
	result := get("/v1/search?q=COFFEE&sort=price_asc&page_size=1&page=2")
	require.Len(t, result.Products, 1)
	assert.Equal(t, p.ID, result.Products[0].ID)
	assert.Equal(t, 2, result.Total)
	assert.Equal(t, 1, result.Facets["theme"]["dark"])
	assert.Equal(t, 1, get("/v1/search?q=coffee&theme=dark&min_price=2000&max_price=4000").Total)
	assert.Equal(t, 1, get("/v1/search/suggest?q=fil").Total)
	assert.Zero(t, get("/v1/search?q=%25").Total)
	// Arrange a Meilisearch-compatible fake, including task ACKs.
	var hits []search.Document
	var reqBody map[string]any
	var deleted []string
	failing := false
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failing {
			w.WriteHeader(503)
			return
		}
		switch {
		case r.URL.Path == "/tasks/7":
			fmt.Fprint(w, `{"status":"succeeded"}`)
		case strings.HasSuffix(r.URL.Path, "/search"):
			_ = json.NewDecoder(r.Body).Decode(&reqBody)
			_ = json.NewEncoder(w).Encode(map[string]any{"hits": []search.Document{{ID: p.ID}}, "totalHits": 1, "facetDistribution": map[string]any{"theme": map[string]int{"dark": 1}}})
		case strings.HasSuffix(r.URL.Path, "/documents"):
			_ = json.NewDecoder(r.Body).Decode(&hits)
			fmt.Fprint(w, `{"taskUid":7}`)
		case strings.HasSuffix(r.URL.Path, "/documents/delete-batch"):
			_ = json.NewDecoder(r.Body).Decode(&deleted)
			fmt.Fprint(w, `{"taskUid":7}`)
		case r.Method == "GET":
			fmt.Fprint(w, `{"uid":"gomall_products"}`)
		default:
			fmt.Fprint(w, `{"taskUid":7}`)
		}
	}))
	defer mock.Close()
	index, err := search.NewMeili(mock.URL, "")
	require.NoError(t, err)
	engine = search.New(db, index)
	require.NoError(t, engine.Prepare(ctx))
	require.NoError(t, engine.Sync(ctx))
	require.Len(t, hits, 2)
	res := get("/v1/search?q=drip&theme=dark&min_price=100&page_size=2")
	require.Len(t, res.Products, 1)
	assert.Equal(t, "V60 Dripper", res.Products[0].Name)
	assert.Contains(t, fmt.Sprint(reqBody["filter"]), "theme")
	assert.Contains(t, fmt.Sprint(reqBody["filter"]), "priceCents")
	// Out-of-order events always index current SQL state. Duplicate IDs are consumed once.
	p.Name = "Updated dripper"
	_, err = repo.Update(ctx, p)
	require.NoError(t, err)
	var eventID, payload string
	require.NoError(t, db.QueryRow("SELECT id,payload FROM outbox_messages WHERE topic='product.created' AND payload::jsonb->>'product_id'=$1", p.ID.String()).Scan(&eventID, &payload))
	handler := ob.SubscribeTx("product.created", search.Consume)
	evt := &common.TopicEvent{ID: eventID, Topic: "product.created", RawData: []byte(payload)}
	retry, err := handler(ctx, evt)
	require.NoError(t, err)
	assert.False(t, retry)
	require.NoError(t, engine.Sync(ctx))
	require.Len(t, hits, 1)
	assert.Equal(t, "Updated dripper", hits[0].Name)
	retry, err = handler(ctx, evt)
	require.NoError(t, err)
	assert.False(t, retry)
	var n int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM catalog_search_queue").Scan(&n))
	assert.Zero(t, n)
	// Index outage must retain work and provide accurate catalog search.
	failing = true
	assert.Equal(t, 1, get("/v1/search?q=updated").Total)
	require.NoError(t, repo.Delete(ctx, second.ID))
	require.Error(t, engine.Sync(ctx))
	assert.Equal(t, 0, get("/v1/search?q=filter").Total)
	failing = false
	require.NoError(t, engine.Sync(ctx))
	assert.Equal(t, []string{second.ID.String()}, deleted)
	require.NoError(t, db.QueryRow("SELECT count(*) FROM outbox_messages WHERE topic IN ('product.created','product.updated','product.deleted')").Scan(&n))
	assert.Equal(t, 4, n)
	// An outbox failure aborts the product write too.
	_, err = db.Exec("ALTER TABLE outbox_messages ADD CONSTRAINT reject_catalog_create CHECK (topic <> 'product.created') NOT VALID")
	require.NoError(t, err)
	defer db.Exec("ALTER TABLE outbox_messages DROP CONSTRAINT reject_catalog_create")
	_, err = repo.Save(ctx, &biz.Product{Name: "Rollback", Slug: uuid.NewString()})
	require.Error(t, err)
	assert.Zero(t, get("/v1/search?q=rollback&theme=light").Total)
}
