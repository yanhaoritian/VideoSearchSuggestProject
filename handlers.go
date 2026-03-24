package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"
	"unicode/utf8"
)

// maxSearchKeywordRunes 防止超长 query 拖慢检索与放大缓存 key；可按业务调大。
const maxSearchKeywordRunes = 128

// 把一些热门搜索词加载进 Trie
func loadHotWords() {
	words := []string{
		"周杰伦演唱会",
		"周杰伦新歌",
		"周杰伦现场",
		"周杰伦嘉年华",
		"周杰伦歌曲合集",
		"周深演唱会",
		"周深新歌",
		"张学友演唱会",
		"张学友经典歌曲",
		"五月天演唱会",
		"五月天现场",
	}
	for _, w := range words {
		hotWordsTrie.insert(w)
	}
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Write([]byte("OK"))
}

// demoHandler 提供一个最小化页面，方便本地验证“搜索 -> 展示 -> 播放 video_url”闭环。
func demoHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(demoHTML))
}

const demoHTML = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>视频搜索 Demo</title>
  <style>
    body { font-family: Arial, sans-serif; margin: 20px; background: #f7f7f9; color: #222; }
    .row { display: flex; gap: 8px; margin-bottom: 14px; }
    .row button[disabled] { opacity: 0.5; cursor: not-allowed; }
    input, button { padding: 8px 10px; font-size: 14px; }
    input { width: 360px; }
    .tips { color: #666; margin-bottom: 14px; }
    .grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(320px, 1fr)); gap: 12px; }
    .card { background: #fff; border: 1px solid #e6e6e6; border-radius: 10px; padding: 10px; }
    .title { font-weight: 700; margin-bottom: 6px; }
    .meta { font-size: 12px; color: #666; margin-bottom: 6px; }
    .links { font-size: 12px; margin-bottom: 8px; word-break: break-all; }
    video { width: 100%; border-radius: 6px; background: #000; }
    .empty { color: #777; }
  </style>
</head>
<body>
  <h2>视频搜索 Demo</h2>
  <div class="tips">输入关键词后调用 <code>/search</code>，结果里有 <code>video_url</code> 就可直接播放。</div>
  <div class="row">
    <input id="kw" placeholder="例如：周杰伦 / 夜景 / 航拍" />
    <button id="btn">搜索</button>
  </div>
  <div class="row">
    <button id="prev">上一页</button>
    <button id="next">下一页</button>
    <span id="pageInfo" class="tips">page=1</span>
  </div>
  <div id="stat" class="tips"></div>
  <div id="list" class="grid"></div>

  <script>
    const kwEl = document.getElementById('kw');
    const btnEl = document.getElementById('btn');
    const prevEl = document.getElementById('prev');
    const nextEl = document.getElementById('next');
    const pageInfoEl = document.getElementById('pageInfo');
    const listEl = document.getElementById('list');
    const statEl = document.getElementById('stat');
    const pageSize = 10;
    let currentPage = 1;

    async function doSearch() {
      const kw = kwEl.value.trim();
      if (!kw) {
        statEl.textContent = '请输入关键词';
        listEl.innerHTML = '';
        pageInfoEl.textContent = 'page=1';
        currentPage = 1;
        return;
      }
      statEl.textContent = '搜索中...';
      listEl.innerHTML = '';
      try {
        const u = '/search?keyword=' + encodeURIComponent(kw) + '&page=' + currentPage + '&page_size=' + pageSize;
        const resp = await fetch(u);
        if (!resp.ok) {
          statEl.textContent = '请求失败：' + resp.status;
          return;
        }
        const data = await resp.json();
        const results = Array.isArray(data.results) ? data.results : [];
        const total = Number(data.total || 0);
        const totalPages = Math.max(1, Math.ceil(total / pageSize));
        if (currentPage > totalPages) {
          currentPage = totalPages;
        }
        pageInfoEl.textContent = 'page=' + currentPage + ' / ' + totalPages;
        statEl.textContent = 'total=' + total + ', 当前返回=' + results.length;
        prevEl.disabled = currentPage <= 1;
        nextEl.disabled = currentPage >= totalPages;
        if (results.length === 0) {
          listEl.innerHTML = '<div class="empty">没有命中结果</div>';
          return;
        }
        listEl.innerHTML = results.map(v => {
          const title = v.highlight || v.title || '';
          const videoURL = v.video_url || '';
          const coverURL = v.cover_url || '';
          const source = v.source || '';
          const sourceVideoID = v.source_video_id || '';
          const poster = coverURL ? 'poster="' + coverURL + '"' : '';
          const videoTag = videoURL
            ? '<video controls preload="metadata" ' + poster + '><source src="' + videoURL + '" />浏览器不支持 video 标签</video>'
            : '<div class="empty">该结果暂无 video_url，无法直接播放</div>';
          return (
            '<div class="card">' +
              '<div class="title">' + title + '</div>' +
              '<div class="meta">' +
                '作者：' + (v.author || '') +
                ' | 点赞：' + (v.likes || 0) +
                ' | 评论：' + (v.comments || 0) +
                ' | 转发：' + (v.shares || 0) +
                ' | 来源：' + source + ' (' + sourceVideoID + ')' +
              '</div>' +
              '<div class="links">video_url: ' + (videoURL ? '<a href="' + videoURL + '" target="_blank">' + videoURL + '</a>' : '(空)') + '</div>' +
              videoTag +
            '</div>'
          );
        }).join('');
      } catch (e) {
        statEl.textContent = '请求异常：' + e;
      }
    }

    btnEl.addEventListener('click', doSearch);
    kwEl.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') {
        currentPage = 1;
        doSearch();
      }
    });
    prevEl.addEventListener('click', () => {
      if (currentPage <= 1) return;
      currentPage--;
      doSearch();
    });
    nextEl.addEventListener('click', () => {
      currentPage++;
      doSearch();
    });
  </script>
</body>
</html>`

// 依赖探测（面试/运维可挂监控）
func healthzHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":                  true,
		"version":             appVersion,
		"videos_count":        len(videos),
		"elasticsearch":       esEnabled,
		"redis_l2_configured": redisConfigured(),
	})
}

func suggestHandler(w http.ResponseWriter, r *http.Request) {
	prefix := r.URL.Query().Get("prefix")
	if prefix == "" {
		http.Error(w, "missing prefix", http.StatusBadRequest)
		return
	}

	// 从 Trie 中查找前缀匹配的热词，最多返回 10 个
	const limit = 10
	suggestions := hotWordsTrie.suggest(prefix, limit)

	w.Header().Set("Content-Type", "application/json")
	if suggestions == nil {
		suggestions = []string{} // 返回空数组而不是 null，方便前端处理
	}
	if err := json.NewEncoder(w).Encode(suggestions); err != nil {
		http.Error(w, "encode error", http.StatusInternalServerError)
	}
}

// 异步事件入口（投递不阻塞）

func startEventConsumer() {
	go func() {
		for ev := range eventCh {
			if ev.Type == "search_click" {
				clickCountMu.Lock()
				clickCountMap[ev.VideoID]++
				clickCountMu.Unlock()
			}
		}
	}()
}

func eventHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var ev SearchEvent
	if err := json.NewDecoder(r.Body).Decode(&ev); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if ev.Type == "" {
		http.Error(w, "missing type", http.StatusBadRequest)
		return
	}

	accepted := true
	select {
	case eventCh <- ev:
	default:
		// 队列满了就丢弃（演示用）：接口不被写队列拖慢
		accepted = false
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"accepted": accepted,
	})
}

type clickStat struct {
	VideoID int    `json:"video_id"`
	Clicks  uint64 `json:"clicks"`
}

func topClicksHandler(w http.ResponseWriter, r *http.Request) {
	limit := 5
	if s := r.URL.Query().Get("limit"); s != "" {
		if v, err := strconv.Atoi(s); err == nil && v > 0 {
			limit = v
		}
	}

	clickCountMu.Lock()
	stats := make([]clickStat, 0, len(clickCountMap))
	for id, c := range clickCountMap {
		stats = append(stats, clickStat{VideoID: id, Clicks: c})
	}
	clickCountMu.Unlock()

	sort.Slice(stats, func(i, j int) bool { return stats[i].Clicks > stats[j].Clicks })
	if len(stats) > limit {
		stats = stats[:limit]
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(stats)
}

// /search?keyword=周杰伦&page=1&page_size=10
func searchHandler(w http.ResponseWriter, r *http.Request) {
	start := time.Now()

	keyword := r.URL.Query().Get("keyword")
	if keyword == "" {
		http.Error(w, "missing keyword", http.StatusBadRequest)
		return
	}
	if utf8.RuneCountInString(keyword) > maxSearchKeywordRunes {
		http.Error(w, "keyword too long", http.StatusBadRequest)
		return
	}

	outcome := "error"
	rateLimited := false
	var cacheLayerForMetrics string
	defer func() {
		metrics.observeLatency(time.Since(start).Seconds())
		if rateLimited {
			metrics.incRateLimited()
			metrics.incOutcome("rate_limited")
			return
		}
		if cacheLayerForMetrics != "" {
			metrics.incCacheLayer(cacheLayerForMetrics)
		}
		metrics.incOutcome(outcome)
	}()

	// 令牌桶限流：只演示 /search
	clientKey := getClientKey(r)
	if !rlSearch.getBucket(clientKey).allow(1) {
		rateLimited = true
		http.Error(w, "rate limited", http.StatusTooManyRequests)
		return
	}

	page := 1
	if ps := r.URL.Query().Get("page"); ps != "" {
		if v, err := strconv.Atoi(ps); err == nil && v > 0 {
			page = v
		}
	}
	pageSize := 10
	if ps := r.URL.Query().Get("page_size"); ps != "" {
		if v, err := strconv.Atoi(ps); err == nil && v > 0 {
			pageSize = v
		}
	}
	// 防止一次拉太多
	pageSize = minInt(pageSize, 20)

	offset := (page - 1) * pageSize

	// 为了尽量保证“每次 MySQL 更新都能在搜索前落到 ES”，
	// 在 /search 请求进入后按需追平 MySQL -> ES（最多等待 MYSQL_SEARCH_SYNC_MAX_WAIT_SEC 秒）。
	ensureMySQLSyncedForSearch(r.Context())

	rankSig := fmt.Sprintf("ms=%.4f|w=%.4f,%.4f,%.4f,%.4f", esMinScore, esWRel, esWLike, esWComment, esWShare)
	engineTag := "mem|" + rankSig
	if esEnabled {
		engineTag = "es|" + rankSig
	}
	dv := currentDataVersion()
	cacheKey := "kw=" + keyword + "|page=" + strconv.Itoa(page) + "|size=" + strconv.Itoa(pageSize) + "|" + engineTag + "|dv=" + strconv.FormatUint(dv, 10)
	if entry, layer := trySearchCacheHit(cacheKey); entry != nil {
		cacheLayerForMetrics = layer
		outcome = "cache_hit"
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Cache", "HIT")
		w.Header().Set("X-Cache-Layer", layer)
		if entry.bloom {
			w.Header().Set("X-Bloom", "FILTERED")
		}
		if entry.cbState != "" {
			w.Header().Set("X-CB", entry.cbState)
		}
		resp := SearchResponse{
			Keyword:        keyword,
			Page:           page,
			PageSize:       pageSize,
			Total:          entry.total,
			Results:        entry.results,
			CacheHit:       true,
			BloomFiltered:  entry.bloom,
			ServedFallback: entry.fallback,
			CBState:        entry.cbState,
		}
		_ = start // 预留：如果后面要返回耗时可以用到
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			http.Error(w, "encode error", http.StatusInternalServerError)
		}
		return
	}

	// 同 key 单飞：避免缓存击穿导致大量请求同时打爆后端
	l1SearchCache.mu.Lock()
	if ch, exists := l1SearchCache.inFlight[cacheKey]; exists {
		l1SearchCache.mu.Unlock()
		// 等待重建完成：加超时，避免 inFlight chan 因异常未关闭时永久卡死
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
		}
		// 重建完成后再读一次缓存（内存 + Redis）
		if entry, layer := trySearchCacheHit(cacheKey); entry != nil {
			cacheLayerForMetrics = layer
			outcome = "cache_hit"
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Cache", "HIT")
			w.Header().Set("X-Cache-Layer", layer)
			if entry.bloom {
				w.Header().Set("X-Bloom", "FILTERED")
			}
			if entry.cbState != "" {
				w.Header().Set("X-CB", entry.cbState)
			}
			resp := SearchResponse{
				Keyword:        keyword,
				Page:           page,
				PageSize:       pageSize,
				Total:          entry.total,
				Results:        entry.results,
				CacheHit:       true,
				BloomFiltered:  entry.bloom,
				ServedFallback: entry.fallback,
				CBState:        entry.cbState,
			}
			if err := json.NewEncoder(w).Encode(resp); err != nil {
				http.Error(w, "encode error", http.StatusInternalServerError)
			}
			return
		}
		// 极端情况：等待后缓存仍未命中，继续往下重建
	} else {
		// Bloom Filter：缓存穿透短路（明显不存在的关键词直接返回空结果并负缓存）
		if bloomFiltersKeyword(keyword) {
			outcome = "bloom_filtered"
			total := 0
			results := []Video{}
			ttl := computeTTLWithJitter(2 * time.Second)

			// 注意：此处代码位于 l1SearchCache.mu 已持有的分支里（单飞 inFlight 判断）。
			// 不能再调用 l1SearchCache.set()（set 内部会二次加锁导致死锁）。
			ent := &searchCacheEntry{
				expiresAt: time.Now().Add(ttl),
				total:     total,
				results:   results,
				bloom:     true,
				fallback:  false,
				cbState:   "N/A",
			}
			l1SearchCache.entries[cacheKey] = ent
			// Bloom 分支直接返回，记得释放外层锁
			l1SearchCache.mu.Unlock()
			redisPushSearchCache(cacheKey, ent)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Cache", "MISS")
			w.Header().Set("X-Bloom", "FILTERED")
			w.Header().Set("X-CB", "N/A")
			resp := SearchResponse{
				Keyword:        keyword,
				Page:           page,
				PageSize:       pageSize,
				Total:          total,
				Results:        results,
				CacheHit:       false,
				BloomFiltered:  true,
				ServedFallback: false,
				CBState:        "N/A",
			}
			if err := json.NewEncoder(w).Encode(resp); err != nil {
				http.Error(w, "encode error", http.StatusInternalServerError)
			}
			return
		}

		ch := make(chan struct{})
		l1SearchCache.inFlight[cacheKey] = ch
		l1SearchCache.mu.Unlock()
		// 确保即使发生异常/提前 return，也会清理 inFlight，避免后续请求永久等待
		cleanedUp := false
		defer func() {
			if cleanedUp {
				return
			}
			l1SearchCache.mu.Lock()
			delete(l1SearchCache.inFlight, cacheKey)
			close(ch)
			l1SearchCache.mu.Unlock()
		}()

		var (
			total          int
			results        []Video
			servedFallback bool
			cbState        string
		)
		if cbSearch == nil {
			total, results = simpleSearch(keyword, offset, pageSize)
			servedFallback = false
			cbState = "N/A"
		} else {
			total, results, servedFallback, cbState = cbSearch.execute(
				func() (int, []Video, error) {
					return engineSearch(keyword, offset, pageSize)
				},
				func() (int, []Video) {
					return getFallback(keyword, offset, pageSize)
				},
			)
		}

		// 热词命中和冷词空结果都缓存一下（负缓存），并让 TTL 略短一些更合理
		baseTTL := 5 * time.Second
		if len(results) == 0 {
			baseTTL = 2 * time.Second
		}
		ttl := computeTTLWithJitter(baseTTL)

		cacheSearchSetLocalAndRemote(cacheKey, &searchCacheEntry{
			expiresAt: time.Now().Add(ttl),
			total:     total,
			results:   results,
			bloom:     false,
			fallback:  servedFallback,
			cbState:   cbState,
		})

		// 关闭通道通知其他等待者
		l1SearchCache.mu.Lock()
		delete(l1SearchCache.inFlight, cacheKey)
		close(ch)
		l1SearchCache.mu.Unlock()
		cleanedUp = true

		if servedFallback {
			outcome = "fallback"
		} else {
			outcome = "ok"
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Cache", "MISS")
		if servedFallback {
			w.Header().Set("X-CB", cbState)
		} else {
			w.Header().Set("X-CB", cbState)
		}
		resp := SearchResponse{
			Keyword:        keyword,
			Page:           page,
			PageSize:       pageSize,
			Total:          total,
			Results:        results,
			CacheHit:       false,
			BloomFiltered:  false,
			ServedFallback: servedFallback,
			CBState:        cbState,
		}
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			http.Error(w, "encode error", http.StatusInternalServerError)
		}
		return
	}

	// 如果走到这里，表示等待重建后仍未命中，兜底重建一次
	var (
		total          int
		results        []Video
		servedFallback bool
		cbState        string
	)
	if cbSearch == nil {
		total, results = simpleSearch(keyword, offset, pageSize)
		servedFallback = false
		cbState = "N/A"
	} else {
		total, results, servedFallback, cbState = cbSearch.execute(
			func() (int, []Video, error) {
				return engineSearch(keyword, offset, pageSize)
			},
			func() (int, []Video) {
				return getFallback(keyword, offset, pageSize)
			},
		)
	}
	cacheSearchSetLocalAndRemote(cacheKey, &searchCacheEntry{
		expiresAt: time.Now().Add(3 * time.Second),
		total:     total,
		results:   results,
		bloom:     false,
		fallback:  servedFallback,
		cbState:   cbState,
	})

	if servedFallback {
		outcome = "fallback"
	} else {
		outcome = "ok"
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Cache", "MISS")
	w.Header().Set("X-CB", cbState)
	resp := SearchResponse{
		Keyword:        keyword,
		Page:           page,
		PageSize:       pageSize,
		Total:          total,
		Results:        results,
		CacheHit:       false,
		BloomFiltered:  false,
		ServedFallback: servedFallback,
		CBState:        cbState,
	}
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		http.Error(w, "encode error", http.StatusInternalServerError)
	}
}
