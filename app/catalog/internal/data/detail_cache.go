package data

import (
	"errors"
	"os"
	"strconv"
	"time"

	"gomall/app/catalog/internal/biz"
)

func ProvideProductDetailCache() (*biz.ProductDetailCache, error) {
	raw := os.Getenv("CATALOG_DETAIL_CACHE_TTL")
	if raw == "" || raw == "0" || raw == "0s" {
		return nil, nil
	}
	ttl, err := time.ParseDuration(raw)
	if err != nil || ttl <= 0 || ttl > 30*time.Second {
		return nil, errors.New("CATALOG_DETAIL_CACHE_TTL must be 0 or a duration up to 30s")
	}
	capacity := 256
	if raw = os.Getenv("CATALOG_DETAIL_CACHE_CAPACITY"); raw != "" {
		capacity, err = strconv.Atoi(raw)
		if err != nil || capacity < 1 || capacity > 4096 {
			return nil, errors.New("CATALOG_DETAIL_CACHE_CAPACITY must be between 1 and 4096")
		}
	}
	return biz.NewProductDetailCache(ttl, capacity), nil
}
