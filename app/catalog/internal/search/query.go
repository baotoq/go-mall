package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type Document struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Slug        string    `json:"slug"`
	Description string    `json:"description"`
	PriceCents  int64     `json:"priceCents"`
	Currency    string    `json:"currency"`
	CategoryID  string    `json:"categoryId"`
	Theme       string    `json:"theme"`
	Stock       int       `json:"stock"`
	ImageURL    string    `json:"imageUrl"`
	CreatedAt   int64     `json:"createdAt"`
}
type Result struct {
	Products []Document                `json:"products"`
	Total    int                       `json:"total"`
	Facets   map[string]map[string]int `json:"facets"`
}
type filters struct {
	q, category, theme, sort string
	minPrice, maxPrice       *int64
	page, size               int
}

func parse(params url.Values) (filters, error) {
	invalid := errors.New("invalid catalog filter")
	f := filters{q: strings.TrimSpace(params.Get("q")), category: params.Get("category_id"), theme: params.Get("theme"), sort: params.Get("sort"), page: 1, size: 20}
	if utf8.RuneCountInString(f.q) > 200 || (f.theme != "" && f.theme != "light" && f.theme != "dark") {
		return f, invalid
	}
	if f.category != "" {
		id, err := uuid.Parse(f.category)
		if err != nil {
			return f, invalid
		}
		f.category = id.String()
	}
	switch f.sort {
	case "", "price_asc", "price_desc", "created_desc":
	default:
		return f, invalid
	}
	for name, target := range map[string]*int{"page": &f.page, "page_size": &f.size} {
		if v := params.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 1000000 {
				return f, invalid
			}
			*target = n
		}
	}
	if f.size > 100 {
		return f, invalid
	}
	for name, target := range map[string]**int64{"min_price": &f.minPrice, "max_price": &f.maxPrice} {
		if v := params.Get(name); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				return f, invalid
			}
			*target = &n
		}
	}
	if f.minPrice != nil && f.maxPrice != nil && *f.minPrice > *f.maxPrice {
		return f, invalid
	}
	return f, nil
}

func (e *Engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET required", 405)
		return
	}
	f, err := parse(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	suggest := r.URL.Path == "/v1/search/suggest"
	if suggest {
		f.page = 1
		f.size = 5
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	result, err := e.find(ctx, f)
	if err != nil {
		http.Error(w, "catalog unavailable", 503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if suggest {
		names := make([]string, 0, len(result.Products))
		for _, doc := range result.Products {
			names = append(names, doc.Name)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"suggestions": names, "total": result.Total})
		return
	}
	_ = json.NewEncoder(w).Encode(result)
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func load(ctx context.Context, db queryer, suffix string, args ...any) ([]Document, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,name,slug,COALESCE(description,''),price_cents,currency,
        COALESCE(category_id::text,''),theme,stock,COALESCE(image_url,''),EXTRACT(EPOCH FROM created_at)::bigint
        FROM products `+suffix, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	docs := []Document{}
	for rows.Next() {
		var p Document
		if err = rows.Scan(&p.ID, &p.Name, &p.Slug, &p.Description, &p.PriceCents, &p.Currency, &p.CategoryID, &p.Theme, &p.Stock, &p.ImageURL, &p.CreatedAt); err != nil {
			return nil, err
		}
		docs = append(docs, p)
	}
	return docs, rows.Err()
}

func (e *Engine) find(ctx context.Context, f filters) (Result, error) {
	if e.index != nil && e.ready.Load() {
		var clean bool
		if err := e.db.QueryRowContext(ctx, "SELECT NOT EXISTS(SELECT 1 FROM catalog_search_queue)").Scan(&clean); err == nil && clean {
			deadline, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
			hits, err := e.index.query(deadline, f)
			cancel()
			if err == nil && len(hits.Products) > 0 {
				ids := make([]string, 0, len(hits.Products))
				for _, hit := range hits.Products {
					ids = append(ids, hit.ID.String())
				}
				// Never serve stock or prices straight from an eventually consistent index.
				fresh, err := load(ctx, e.db, "WHERE id=ANY($1::uuid[]) ORDER BY array_position($1::uuid[],id)", pq.Array(ids))
				if err == nil && len(fresh) == len(ids) && matching(fresh, f) {
					hits.Products = fresh
					return hits, nil
				}
			}
		}
	}
	return e.fallback(ctx, f)
}

func matching(docs []Document, f filters) bool {
	for _, d := range docs {
		if (f.category != "" && f.category != d.CategoryID) || (f.theme != "" && f.theme != d.Theme) ||
			(f.minPrice != nil && d.PriceCents < *f.minPrice) || (f.maxPrice != nil && d.PriceCents > *f.maxPrice) {
			return false
		}
	}
	return true
}

func (e *Engine) fallback(ctx context.Context, f filters) (Result, error) {
	const where = `WHERE ($1::text='' OR strpos(lower(name),lower($1))>0 OR strpos(lower(description),lower($1))>0)
    AND ($2::text='' OR category_id::text=$2) AND ($3::text='' OR theme=$3)
    AND ($4::bigint IS NULL OR price_cents>=$4) AND ($5::bigint IS NULL OR price_cents<=$5)`
	args := []any{f.q, f.category, f.theme, f.minPrice, f.maxPrice}
	result := Result{Facets: map[string]map[string]int{"categoryId": {}, "theme": {}}}
	rows, err := e.db.QueryContext(ctx, `SELECT COALESCE(category_id::text,''),theme,COUNT(*) FROM products `+where+" GROUP BY category_id,theme", args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var category, theme string
		var n int
		if err = rows.Scan(&category, &theme, &n); err != nil {
			return result, err
		}
		if category != "" {
			result.Facets["categoryId"][category] += n
		}
		result.Facets["theme"][theme] += n
		result.Total += n
	}
	if err = rows.Err(); err != nil {
		return result, err
	}
	order := "created_at DESC"
	switch f.sort {
	case "price_asc":
		order = "price_cents ASC"
	case "price_desc":
		order = "price_cents DESC"
	}
	result.Products, err = load(ctx, e.db, where+" ORDER BY "+order+",id LIMIT $6 OFFSET $7", append(args, f.size, (f.page-1)*f.size)...)
	return result, err
}
