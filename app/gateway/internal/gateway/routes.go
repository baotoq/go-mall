package gateway

import (
	"net/http"
	"strings"

	"github.com/google/uuid"
)

type route struct {
	method, path, upstream                        string
	auth, requiresBody, optionalBody, idempotency bool
	query                                         string
}

// v1 is explicit: neither HTTP method nor URI prefix alone grants access.
// IDs are checked by the matcher, including when an admin route shares a prefix.
var v1 = []route{
	{method: "GET", path: "/v1/products", upstream: "catalog", query: "q category_id categoryId min_price minPrice max_price maxPrice sort page page_size pageSize"},
	{method: "GET", path: "/v1/products/{uuid}", upstream: "catalog"},
	{method: "GET", path: "/v1/categories", upstream: "catalog", query: "page page_size pageSize"},
	{method: "GET", path: "/v1/categories/{uuid}", upstream: "catalog"},
	{method: "GET", path: "/v1/search", upstream: "catalog", query: "q category_id theme sort page page_size min_price max_price"},
	{method: "GET", path: "/v1/search/suggest", upstream: "catalog", query: "q category_id theme sort page page_size min_price max_price"},
	{method: "GET", path: "/v1/recommendations/{uuid}", upstream: "recommendation"},
	{method: "GET", path: "/v1/products/{uuid}/reviews", upstream: "reviews"},
	{method: "POST", path: "/v1/products/{uuid}/reviews", upstream: "reviews", auth: true, requiresBody: true},
	{method: "GET", path: "/v1/carts/{session}", upstream: "cart", auth: true},
	{method: "POST", path: "/v1/carts/{session}/items", upstream: "cart", auth: true, requiresBody: true},
	{method: "PUT", path: "/v1/carts/{session}/items/{uuid}", upstream: "cart", auth: true, requiresBody: true},
	{method: "DELETE", path: "/v1/carts/{session}/items/{uuid}", upstream: "cart", auth: true},
	{method: "DELETE", path: "/v1/carts/{session}", upstream: "cart", auth: true},
	{method: "GET", path: "/v1/orders", upstream: "orders", auth: true, query: "status page page_size pageSize"},
	{method: "GET", path: "/v1/orders/{uuid}", upstream: "orders", auth: true},
	{method: "POST", path: "/v1/orders/{uuid}/cancel", upstream: "orders", auth: true, optionalBody: true},
	{method: "POST", path: "/v1/orders/checkout", upstream: "orders", auth: true, requiresBody: true},
	{method: "GET", path: "/v1/orders/checkout/{uuid}", upstream: "orders", auth: true},
	{method: "GET", path: "/v1/shipments/by-order/{uuid}", upstream: "shipping", auth: true},
	{method: "GET", path: "/v1/returns/{uuid}", upstream: "returns", auth: true},
	{method: "POST", path: "/v1/returns", upstream: "returns", auth: true, requiresBody: true, idempotency: true},
	{method: "GET", path: "/v1/wishlist", upstream: "wishlist", auth: true, query: "before"},
	{method: "GET", path: "/v1/wishlist/{uuid}", upstream: "wishlist", auth: true},
	{method: "PUT", path: "/v1/wishlist/{uuid}", upstream: "wishlist", auth: true},
	{method: "DELETE", path: "/v1/wishlist/{uuid}", upstream: "wishlist", auth: true},
	{method: "GET", path: "/v1/me", upstream: "identity", auth: true},
	{method: "PUT", path: "/v1/me", upstream: "identity", auth: true, requiresBody: true},
	{method: "GET", path: "/v1/me/addresses", upstream: "identity", auth: true},
	{method: "POST", path: "/v1/me/addresses", upstream: "identity", auth: true, requiresBody: true},
	{method: "PUT", path: "/v1/me/addresses/{uuid}", upstream: "identity", auth: true, requiresBody: true},
	{method: "DELETE", path: "/v1/me/addresses/{uuid}", upstream: "identity", auth: true},
}

func match(r *http.Request) (route, bool) {
	if r.URL.IsAbs() || r.URL.Host != "" || r.URL.RawPath != "" || r.URL.Opaque != "" || len(r.URL.Path) > 512 || r.URL.Path != r.URL.EscapedPath() {
		return route{}, false
	}
	parts := strings.Split(r.URL.Path, "/")
next:
	for _, e := range v1 {
		if e.method != r.Method {
			continue
		}
		pat := strings.Split(e.path, "/")
		if len(parts) != len(pat) {
			continue
		}
		for j, p := range pat {
			switch p {
			case "{uuid}":
				if !validUUID(parts[j]) {
					continue next
				}
			case "{session}":
				if !validSession(parts[j]) {
					continue next
				}
			default:
				if p != parts[j] {
					continue next
				}
			}
		}
		return e, true
	}
	return route{}, false
}

func validUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	u, err := uuid.Parse(s)
	return err == nil && u != uuid.Nil && strings.EqualFold(u.String(), s)
}

func validSession(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for _, ch := range s {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
			return false
		}
	}
	return true
}
