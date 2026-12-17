package schema

// Keep deleted IDs as tombstones until the index confirms deletion. No FK.
const CatalogSearchQueue = `CREATE TABLE IF NOT EXISTS catalog_search_queue (
  product_id UUID PRIMARY KEY,
  revision BIGINT NOT NULL DEFAULT 1
)`
