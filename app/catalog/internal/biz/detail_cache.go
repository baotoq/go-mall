package biz

import (
	"container/list"
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
)

type ProductDetailCache struct {
	mu         sync.Mutex
	ttl        time.Duration
	capacity   int
	generation uint64
	items      map[uuid.UUID]*list.Element
	recency    list.List
}

type detailEntry struct {
	id      uuid.UUID
	product Product
	expires time.Time
}

func NewProductDetailCache(ttl time.Duration, capacity int) *ProductDetailCache {
	if ttl <= 0 || capacity <= 0 {
		return nil
	}
	return &ProductDetailCache{ttl: ttl, capacity: capacity, items: make(map[uuid.UUID]*list.Element)}
}

func NewCachedProductUsecase(repo ProductRepo, cache *ProductDetailCache) *ProductUsecase {
	return &ProductUsecase{repo: repo, detailCache: cache}
}

// ReadDetail is display-only. Authoritative catalog and inventory callers use
// Get or the stock transaction directly and never consult this cache.
func (uc *ProductUsecase) ReadDetail(ctx context.Context, id uuid.UUID) (*Product, error) {
	if uc.detailCache == nil {
		return uc.Get(ctx, id)
	}
	return uc.detailCache.get(ctx, id, uc.Get)
}

func cloneProduct(p Product) *Product {
	if p.CategoryID != nil {
		id := *p.CategoryID
		p.CategoryID = &id
	}
	return &p
}

func (c *ProductDetailCache) get(ctx context.Context, id uuid.UUID, load func(context.Context, uuid.UUID) (*Product, error)) (*Product, error) {
	now := time.Now()
	c.mu.Lock()
	if cached, exists := c.items[id]; exists {
		p := cached.Value.(detailEntry)
		if now.Before(p.expires) {
			c.recency.MoveToFront(cached)
			c.mu.Unlock()
			return cloneProduct(p.product), nil
		}
		c.remove(cached)
	}
	generation := c.generation
	c.mu.Unlock()

	product, err := load(ctx, id)
	if err != nil || product == nil || len(product.Description)+len(product.ImageURL)+len(product.Name)+len(product.Slug) > 32<<10 {
		return product, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	// An update/delete/stock commit may have happened while the read was
	// in flight. It must not repopulate the cache with an older snapshot.
	expires := now.Add(c.ttl)
	if c.generation != generation || !time.Now().Before(expires) || ctx.Err() != nil {
		return product, nil
	}
	if entry, exists := c.items[id]; exists {
		c.recency.MoveToFront(entry)
		return cloneProduct(entry.Value.(detailEntry).product), nil
	}
	if len(c.items) == c.capacity {
		c.remove(c.recency.Back())
	}
	c.items[id] = c.recency.PushFront(detailEntry{id: id, product: *cloneProduct(*product), expires: expires})
	return product, nil
}

func (c *ProductDetailCache) remove(entry *list.Element) {
	delete(c.items, entry.Value.(detailEntry).id)
	c.recency.Remove(entry)
}

func (c *ProductDetailCache) Invalidate(id uuid.UUID) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	if entry := c.items[id]; entry != nil {
		c.remove(entry)
	}
}

func (c *ProductDetailCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	clear(c.items)
	c.recency.Init()
}
