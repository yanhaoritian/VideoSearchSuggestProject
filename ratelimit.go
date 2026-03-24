package main

import (
	"net/http"
	"strings"
	"sync"
	"time"
)

// 简单令牌桶限流（按 IP）

type tokenBucket struct {
	capacity   float64
	tokens     float64
	refillRate float64 // tokens per second
	last       time.Time
	mu         sync.Mutex
}

func newTokenBucket(capacity, refillRate float64) *tokenBucket {
	return &tokenBucket{
		capacity:   capacity,
		tokens:     capacity,
		refillRate: refillRate,
		last:       time.Now(),
	}
}

func (b *tokenBucket) allow(n float64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := time.Now()
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens = minFloat(b.capacity, b.tokens+elapsed*b.refillRate)
		b.last = now
	}

	if b.tokens >= n {
		b.tokens -= n
		return true
	}
	return false
}

type rateLimiter struct {
	mu      sync.Mutex
	clients map[string]*tokenBucket
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{clients: make(map[string]*tokenBucket)}
}

func (rl *rateLimiter) getBucket(clientKey string) *tokenBucket {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	b := rl.clients[clientKey]
	if b == nil {
		// 容量 20，请求速率 10 req/s（示例参数，可在后面改成从配置读取）
		b = newTokenBucket(20, 10)
		rl.clients[clientKey] = b
	}
	return b
}

func getClientKey(r *http.Request) string {
	// RemoteAddr 形如：IP:port
	host := r.RemoteAddr
	if i := strings.LastIndex(host, ":"); i > -1 {
		host = host[:i]
	}
	if host == "" {
		return "unknown"
	}
	return host
}

var rlSearch = newRateLimiter()
