// 入口与路由注册；业务在同包多文件中拆分。
//
// 文件一览：config_env、trie、models、elasticsearch、events、bloom、circuitbreaker、
// metrics、fallback、search_cache、ratelimit、util、search_engine、handlers、redis_lite。
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

func main() {
	// 初始化 Trie 并加载一些示例热词
	hotWordsTrie = newTrie()
	loadHotWords()

	// 搜索综合分权重 + min_score（先于 ES / mock 数据）
	loadSearchWeights()

	// 可选：Redis L2（REDIS_ADDR，纯标准库 RESP）
	initRedisOptional()

	// 启动顺序：
	// - 若配置了 MySQL：先连 ES，再完成 MYSQL 初次同步（含 Bloom/fallback），最后再开 HTTP 服务。
	// - 否则：使用 mock 数据，保持原逻辑（mock->Bloom/fallback->ES bulk->HTTP）。
	mysqlOn := mysqlConfigured()
	if !mysqlOn {
		// 初始化模拟视频数据（同步到内存；若 ES 可用会 bulk 写入）
		mockN := 5000
		if v := getenv("MOCK_VIDEO_COUNT", ""); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				mockN = n
			}
		}
		initMockVideos(mockN)
	}

	// 连接本机 Elasticsearch（环境变量 ES_URL / ES_INDEX / ES_MIN_SCORE）
	initElasticsearch()
	if mysqlOn {
		// MySQL 初次同步必须阻塞完成，确保 Bloom/兜底与 ES 数据一致。
		if err := initMySQLSync(context.Background()); err != nil {
			log.Fatal("MySQL sync failed:", err)
		}
	}

	// 初始化熔断器：当底层“引擎”错误率过高时，切换兜底推荐保证可用
	cbSearch = newCircuitBreaker(
		10*time.Second, // 统计窗口
		0.5,            // failureRate 阈值
		5,              // 最小请求数
		8*time.Second,  // open 持续时间
		1,              // half-open 最大并发试探数
	)

	// 初始化异步事件队列（模拟 Kafka/RabbitMQ）
	eventCh = make(chan SearchEvent, 10000)
	startEventConsumer()

	http.HandleFunc("/health", healthHandler)
	http.HandleFunc("/healthz", healthzHandler)
	http.HandleFunc("/demo", demoHandler)
	http.HandleFunc("/suggest", suggestHandler)
	http.HandleFunc("/search", searchHandler)
	http.HandleFunc("/metrics", metricsHandler)
	http.HandleFunc("/event", eventHandler)
	http.HandleFunc("/debug/top_clicks", topClicksHandler)

	addr := getenv("HTTP_ADDR", ":8080")

	srv := &http.Server{
		Addr:         addr,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	go func() {
		fmt.Println("Server listening on", addr, "version", appVersion)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal("server error:", err)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	log.Println("shutting down gracefully...")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Println("shutdown:", err)
	}
}
