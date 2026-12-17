package search

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Meili talks only to a server-configured origin, never one from a search request.
type Meili struct {
	origin, key string
	client      *http.Client
}

const indexPath = "/indexes/gomall_products"

var errNotFound = errors.New("search index not found")

func NewMeili(origin, key string) (*Meili, error) {
	base, err := url.Parse(origin)
	if err != nil || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" || (base.Scheme != "http" && base.Scheme != "https") {
		return nil, errors.New("invalid MEILISEARCH_URL")
	}
	return &Meili{strings.TrimRight(origin, "/"), key, &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (m *Meili) call(ctx context.Context, method, path string, input, output any) error {
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, m.origin+path, body)
	if err != nil {
		return err
	}
	if m.key != "" {
		req.Header.Set("Authorization", "Bearer "+m.key)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return errNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("search index status %d", resp.StatusCode)
	}
	if output == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(output)
}

func (m *Meili) task(ctx context.Context, method, path string, input any) error {
	var task struct {
		UID *int64 `json:"taskUid"`
	}
	if err := m.call(ctx, method, path, input, &task); err != nil {
		return err
	}
	if task.UID == nil {
		return errors.New("missing search task id")
	}
	for {
		var outcome struct {
			Status string `json:"status"`
		}
		if err := m.call(ctx, "GET", fmt.Sprintf("/tasks/%d", *task.UID), nil, &outcome); err != nil {
			return err
		}
		switch outcome.Status {
		case "succeeded":
			return nil
		case "processing", "enqueued":
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		default:
			return errors.New("search task did not succeed")
		}
	}
}

func (m *Meili) prepare(ctx context.Context) error {
	err := m.call(ctx, "GET", indexPath, nil, nil)
	if errors.Is(err, errNotFound) {
		err = m.task(ctx, "POST", "/indexes", map[string]string{"uid": "gomall_products", "primaryKey": "id"})
	}
	if err != nil {
		return err
	}
	return m.task(ctx, "PATCH", indexPath+"/settings", map[string]any{
		"filterableAttributes": []string{"categoryId", "theme", "priceCents"},
		"sortableAttributes":   []string{"createdAt", "priceCents", "id"},
		"searchableAttributes": []string{"name", "description"},
	})
}

func (m *Meili) apply(ctx context.Context, docs []Document, removed []string) error {
	if len(docs) > 0 {
		if err := m.task(ctx, "POST", indexPath+"/documents", docs); err != nil {
			return err
		}
	}
	if len(removed) > 0 {
		return m.task(ctx, "POST", indexPath+"/documents/delete-batch", removed)
	}
	return nil
}

func (m *Meili) query(ctx context.Context, f filters) (Result, error) {
	predicates := []string{}
	if f.category != "" {
		predicates = append(predicates, "categoryId = "+strconv.Quote(f.category))
	}
	if f.theme != "" {
		predicates = append(predicates, "theme = "+strconv.Quote(f.theme))
	}
	if f.minPrice != nil {
		predicates = append(predicates, fmt.Sprintf("priceCents >= %d", *f.minPrice))
	}
	if f.maxPrice != nil {
		predicates = append(predicates, fmt.Sprintf("priceCents <= %d", *f.maxPrice))
	}
	body := map[string]any{"q": f.q, "page": f.page, "hitsPerPage": f.size, "filter": predicates,
		"facets": []string{"categoryId", "theme"}, "attributesToRetrieve": []string{"id"}}
	sort := map[string]string{"price_asc": "priceCents:asc", "price_desc": "priceCents:desc", "created_desc": "createdAt:desc"}[f.sort]
	if sort == "" && f.q == "" {
		sort = "createdAt:desc"
	}
	if sort != "" {
		body["sort"] = []string{sort, "id:asc"}
	}
	var result struct {
		Hits   []Document                `json:"hits"`
		Total  int                       `json:"totalHits"`
		Facets map[string]map[string]int `json:"facetDistribution"`
	}
	err := m.call(ctx, "POST", indexPath+"/search", body, &result)
	if result.Total < len(result.Hits) {
		return Result{}, errors.New("invalid search total")
	}
	return Result{Products: result.Hits, Total: result.Total, Facets: result.Facets}, err
}
