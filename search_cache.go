package main

import (
	"math/rand"
	"sync"
	"time"
)

// 搜索响应结构（为后面接 ES 预留字段）
type SearchResponse struct {
	Keyword        string  `json:"keyword"`
	Page           int     `json:"page"`
	PageSize       int     `json:"page_size"`
	Total          int     `json:"total"`
	Results        []Video `json:"results"`
	CacheHit       bool    `json:"cache_hit"`
	BloomFiltered  bool    `json:"bloom_filtered"`
	ServedFallback bool    `json:"served_fallback"`
	CBState        string  `json:"cb_state"`
}

// /search 缓存（L1：内存 + Redis L2 见 redis_lite.go）
type searchCacheEntry struct {
	expiresAt time.Time
	total     int
	results   []Video
	bloom     bool
	fallback  bool
	cbState   string
}

type searchCache struct {
	mu       sync.Mutex
	entries  map[string]*searchCacheEntry
	inFlight map[string]chan struct{} // 单飞：同 key 同时只允许一个请求重建缓存
}

func newSearchCache() *searchCache {
	return &searchCache{
		entries:  make(map[string]*searchCacheEntry),
		inFlight: make(map[string]chan struct{}),
	}
}

func (c *searchCache) get(key string) (*searchCacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry := c.entries[key]
	if entry == nil {
		return nil, false
	}
	if time.Now().After(entry.expiresAt) {
		delete(c.entries, key)
		return nil, false
	}
	return entry, true
}

func (c *searchCache) set(key string, entry *searchCacheEntry) {
	c.mu.Lock()
	c.entries[key] = entry
	c.mu.Unlock()
}

var l1SearchCache = newSearchCache()

// TTL + 抖动：避免大量热 key 同时过期
func computeTTLWithJitter(base time.Duration) time.Duration {
	// [0.75x, 1.25x]
	jitter := 0.75 + rand.Float64()*0.5
	return time.Duration(float64(base) * jitter)
}
