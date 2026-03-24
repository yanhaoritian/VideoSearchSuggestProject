package main

import (
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Prometheus 指标（手写输出，避免外部依赖）

type searchMetrics struct {
	mu sync.Mutex

	// latency histogram: 视频搜索耗时（秒）
	latencyBounds  []float64
	latencyBuckets []uint64 // cumulative buckets for le=bounds[i]
	latencySum     float64
	latencyCount   uint64

	// outcome counters（按字符串输出为 Prometheus labeled counter）
	outcomeCounts map[string]uint64

	rateLimitedTotal uint64

	// 缓存命中分层：memory / redis（仅 cache_hit 时递增）
	cacheLayerCounts map[string]uint64

	// MySQL 增量同步指标
	mysqlSyncSuccessTotal uint64
	mysqlSyncFailureTotal uint64
	mysqlSyncLastUnix     int64
	mysqlSyncLastBatch    int
}

func newSearchMetrics() *searchMetrics {
	// 参照 Prometheus 常用默认 buckets（秒）
	bounds := []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}
	return &searchMetrics{
		latencyBounds:    bounds,
		latencyBuckets:   make([]uint64, len(bounds)),
		outcomeCounts:    make(map[string]uint64),
		rateLimitedTotal: 0,
		cacheLayerCounts: make(map[string]uint64),
		mysqlSyncLastUnix: 0,
		mysqlSyncLastBatch: 0,
	}
}

var metrics = newSearchMetrics()

func (m *searchMetrics) observeLatency(seconds float64) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.latencyCount++
	m.latencySum += seconds

	// 找到第一个 bound >= seconds 的桶，并对所有更大的桶累加（cumulative）
	idx := len(m.latencyBounds) - 1
	for i, b := range m.latencyBounds {
		if seconds <= b {
			idx = i
			break
		}
	}
	for j := idx; j < len(m.latencyBuckets); j++ {
		m.latencyBuckets[j]++
	}
}

func (m *searchMetrics) incOutcome(outcome string) {
	m.mu.Lock()
	m.outcomeCounts[outcome]++
	m.mu.Unlock()
}

func (m *searchMetrics) incRateLimited() {
	m.mu.Lock()
	m.rateLimitedTotal++
	m.mu.Unlock()
}

func (m *searchMetrics) incCacheLayer(layer string) {
	if layer == "" {
		return
	}
	m.mu.Lock()
	m.cacheLayerCounts[layer]++
	m.mu.Unlock()
}

func (m *searchMetrics) noteMySQLSyncSuccess(batch int) {
	m.mu.Lock()
	m.mysqlSyncSuccessTotal++
	m.mysqlSyncLastUnix = timeNowUnix()
	m.mysqlSyncLastBatch = batch
	m.mu.Unlock()
}

func (m *searchMetrics) noteMySQLSyncFailure() {
	m.mu.Lock()
	m.mysqlSyncFailureTotal++
	m.mu.Unlock()
}

func metricsHandler(w http.ResponseWriter, r *http.Request) {
	// 以 Prometheus exposition format 输出
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")

	metrics.mu.Lock()
	bounds := metrics.latencyBounds
	buckets := make([]uint64, len(metrics.latencyBuckets))
	copy(buckets, metrics.latencyBuckets)
	sum := metrics.latencySum
	count := metrics.latencyCount
	outcomes := make(map[string]uint64, len(metrics.outcomeCounts))
	for k, v := range metrics.outcomeCounts {
		outcomes[k] = v
	}
	rateLimited := metrics.rateLimitedTotal
	cacheLayers := make(map[string]uint64, len(metrics.cacheLayerCounts))
	for k, v := range metrics.cacheLayerCounts {
		cacheLayers[k] = v
	}
	mysqlSyncSuccessTotal := metrics.mysqlSyncSuccessTotal
	mysqlSyncFailureTotal := metrics.mysqlSyncFailureTotal
	mysqlSyncLastUnix := metrics.mysqlSyncLastUnix
	mysqlSyncLastBatch := metrics.mysqlSyncLastBatch
	metrics.mu.Unlock()

	for i, b := range bounds {
		le := strconv.FormatFloat(b, 'f', -1, 64)
		fmt.Fprintf(w, "video_search_latency_seconds_bucket{endpoint=\"search\",le=\"%s\"} %d\n", le, buckets[i])
	}
	fmt.Fprintf(w, "video_search_latency_seconds_count{endpoint=\"search\"} %d\n", count)
	fmt.Fprintf(w, "video_search_latency_seconds_sum{endpoint=\"search\"} %f\n", sum)

	// outcome counter：video_search_outcome_total{outcome="cache_hit"} 123
	for k, v := range outcomes {
		fmt.Fprintf(w, "video_search_outcome_total{outcome=%q} %d\n", k, v)
	}

	fmt.Fprintf(w, "video_search_rate_limited_total{endpoint=\"search\"} %d\n", rateLimited)

	for k, v := range cacheLayers {
		fmt.Fprintf(w, "video_search_cache_layer_total{layer=%q} %d\n", k, v)
	}
	fmt.Fprintf(w, "video_search_mysql_sync_success_total %d\n", mysqlSyncSuccessTotal)
	fmt.Fprintf(w, "video_search_mysql_sync_failure_total %d\n", mysqlSyncFailureTotal)
	fmt.Fprintf(w, "video_search_mysql_sync_last_success_unixtime %d\n", mysqlSyncLastUnix)
	fmt.Fprintf(w, "video_search_mysql_sync_last_batch_size %d\n", mysqlSyncLastBatch)
}

// 提供可替换时间源，便于将来做单测。
var timeNowUnix = func() int64 { return time.Now().Unix() }
