package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Elasticsearch 7.x（HTTP REST，无第三方 SDK）

var (
	esHTTPClient *http.Client
	esBaseURL    string // 例 http://127.0.0.1:9200
	esIndex      string
	esMinScore   float64 // min_score：过滤相关度过低的文档
	esEnabled    bool
	// 综合分权重（ES script_score 与内存回退 simpleSearch 共用一套公式）
	esWRel     float64 // 相关度乘子
	esWLike    float64
	esWComment float64
	esWShare   float64
)

// loadSearchWeights 从环境变量加载「相关度 + 互动 log1p」权重（不依赖 ES 是否可用）
func loadSearchWeights() {
	esWRel = parseFloatEnv("ES_W_REL", "1.0")
	esWLike = parseFloatEnv("ES_W_LIKE", "1.0")
	esWComment = parseFloatEnv("ES_W_COMMENT", "1.5")
	esWShare = parseFloatEnv("ES_W_SHARE", "2.0")
	esMinScore = parseFloatEnv("ES_MIN_SCORE", "0.5")
}

func initElasticsearch() {
	esHTTPClient = &http.Client{Timeout: 15 * time.Second}
	esBaseURL = strings.TrimRight(getenv("ES_URL", "http://127.0.0.1:9200"), "/")
	esIndex = getenv("ES_INDEX", "videos")
	// 中文 + standard 分词时分数尺度可能偏低，默认从宽；生产可调高过滤「弱相关」
	if pingElasticsearch() {
		if err := ensureESIndex(); err != nil {
			log.Println("ES ensure index:", err)
			esEnabled = false
			return
		}
		if err := maybeBulkIndexVideos(); err != nil {
			log.Println("ES bulk index:", err)
			esEnabled = false
			return
		}
		esEnabled = true
		log.Printf("Elasticsearch OK: index=%s min_score=%.4f formula: final=wRel*_score+wLike*log1p(likes)+wComment*log1p(comments)+wShare*log1p(shares) weights rel=%.3f like=%.3f cmt=%.3f share=%.3f\n",
			esIndex, esMinScore, esWRel, esWLike, esWComment, esWShare)
		return
	}
	log.Println("Elasticsearch unreachable at", esBaseURL, "— using in-memory search only")
}

func pingElasticsearch() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, esBaseURL+"/", nil)
	if err != nil {
		return false
	}
	resp, err := esHTTPClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func ensureESIndex() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	mapping := map[string]any{
		"mappings": map[string]any{
			"properties": map[string]any{
				"id":       map[string]any{"type": "integer"},
				"title":    map[string]any{"type": "text", "analyzer": "standard"},
				"author":   map[string]any{"type": "text", "analyzer": "standard"},
				"tags":     map[string]any{"type": "text", "analyzer": "standard"},
				"likes":    map[string]any{"type": "integer"},
				"comments": map[string]any{"type": "integer"},
				"shares":   map[string]any{"type": "integer"},
				"video_url": map[string]any{"type": "keyword"},
				"cover_url": map[string]any{"type": "keyword"},
				"source": map[string]any{"type": "keyword"},
				"source_video_id": map[string]any{"type": "keyword"},
			},
		},
	}
	body, _ := json.Marshal(mapping)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, esBaseURL+"/"+esIndex, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := esHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// 已存在时 400 resource_already_exists_exception — 视为成功
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
		return nil
	}
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusBadRequest && strings.Contains(string(b), "resource_already_exists_exception") {
		return nil
	}
	return fmt.Errorf("ensure index: status %d body %s", resp.StatusCode, string(b))
}

func esDocCount() (int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, esBaseURL+"/"+esIndex+"/_count", nil)
	if err != nil {
		return 0, err
	}
	resp, err := esHTTPClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("_count: %d %s", resp.StatusCode, string(b))
	}
	var out struct {
		Count int64 `json:"count"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, err
	}
	return out.Count, nil
}

func maybeBulkIndexVideos() error {
	n, err := esDocCount()
	if err != nil {
		n = 0
	}
	if len(videos) > 0 && n >= int64(len(videos)) {
		return nil
	}
	return bulkUpsertVideos(videos)
}

// bulkUpsertVideos 对任意传入批次进行 ES bulk upsert（通过固定 _id 覆盖更新）。
func bulkUpsertVideos(vs []Video) error {
	if len(vs) == 0 {
		return nil
	}

	const batchDocs = 400
	var buf bytes.Buffer
	countInBatch := 0
	writePair := func(v Video) error {
		meta := map[string]any{
			"index": map[string]any{
				"_index": esIndex,
				"_id":    strconv.Itoa(v.ID),
			},
		}
		// 使用 `index` 操作类型即可完成覆盖更新（相当于 upsert 语义）。
		doc := map[string]any{
			"id":       v.ID,
			"title":    v.Title,
			"author":   v.Author,
			"tags":     v.Tags,
			"likes":    v.Likes,
			"comments": v.Comments,
			"shares":   v.Shares,
			"video_url": v.VideoURL,
			"cover_url": v.CoverURL,
			"source": v.Source,
			"source_video_id": v.SourceVideoID,
		}

		enc := json.NewEncoder(&buf)
		if err := enc.Encode(meta); err != nil {
			return err
		}
		if err := enc.Encode(doc); err != nil {
			return err
		}
		return nil
	}

	for _, v := range vs {
		if err := writePair(v); err != nil {
			return err
		}
		countInBatch++
		if countInBatch >= batchDocs {
			if err := flushBulk(&buf); err != nil {
				return err
			}
			buf.Reset()
			countInBatch = 0
		}
	}
	if buf.Len() > 0 {
		return flushBulk(&buf)
	}
	return nil
}

func flushBulk(buf *bytes.Buffer) error {
	if buf.Len() == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, esBaseURL+"/_bulk", buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-ndjson")
	resp, err := esHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("bulk: %d %s", resp.StatusCode, string(b))
	}
	var br struct {
		Errors bool `json:"errors"`
	}
	if err := json.Unmarshal(b, &br); err == nil && br.Errors {
		return fmt.Errorf("bulk had errors: %s", string(b))
	}
	return nil
}

func pickHighlight(h map[string][]string, fallback string) string {
	if h == nil {
		return fallback
	}
	for _, k := range []string{"title", "author", "tags"} {
		if xs, ok := h[k]; ok && len(xs) > 0 {
			return xs[0]
		}
	}
	return fallback
}

type esSearchResponse struct {
	Hits struct {
		Total struct {
			Value    int64  `json:"value"`
			Relation string `json:"relation"`
		} `json:"total"`
		Hits []struct {
			Score     float64              `json:"_score"`
			Source    Video                `json:"_source"`
			Highlight map[string][]string `json:"highlight"`
		} `json:"hits"`
	} `json:"hits"`
}

// searchElasticsearch：multi_match 得到相关度 _score → script_score 加权互动（log1p）得到最终分；
// min_score 作用在最终综合分上，过滤「相关太弱且综合分太低」的结果。
const esRankingPainless = `
double likes = doc['likes'].size() > 0 ? doc['likes'].value : 0.0;
double comments = doc['comments'].size() > 0 ? doc['comments'].value : 0.0;
double shares = doc['shares'].size() > 0 ? doc['shares'].value : 0.0;
double rel = _score;
return params.wRel * rel
	+ params.wLike * Math.log1p(likes)
	+ params.wComment * Math.log1p(comments)
	+ params.wShare * Math.log1p(shares);
`

func searchElasticsearch(keyword string, offset, limit int) (int, []Video, error) {
	if keyword == "" {
		return 0, nil, nil
	}

	body := map[string]any{
		"track_total_hits": true,
		"query": map[string]any{
			"function_score": map[string]any{
				"query": map[string]any{
					"bool": map[string]any{
						"must": []any{
							map[string]any{
								"multi_match": map[string]any{
									"query":    keyword,
									"fields":   []string{"title^3", "tags^2", "author"},
									"type":     "best_fields",
									"operator": "or",
								},
							},
						},
					},
				},
				"functions": []any{
					map[string]any{
						"script_score": map[string]any{
							"script": map[string]any{
								"lang":   "painless",
								"source": strings.TrimSpace(esRankingPainless),
								"params": map[string]float64{
									"wRel":     esWRel,
									"wLike":    esWLike,
									"wComment": esWComment,
									"wShare":   esWShare,
								},
							},
						},
					},
				},
				"boost_mode": "replace",
				"score_mode": "max",
			},
		},
		"sort": []any{
			map[string]any{"_score": map[string]any{"order": "desc"}},
		},
		"highlight": map[string]any{
			"pre_tags":  []string{"<em>"},
			"post_tags": []string{"</em>"},
			"fields": map[string]any{
				"title": map[string]any{"fragment_size": 200, "number_of_fragments": 1},
				"author": map[string]any{
					"fragment_size":        120,
					"number_of_fragments": 1,
				},
				"tags": map[string]any{"number_of_fragments": 1},
			},
		},
		"from": offset,
		"size": limit,
	}
	if esMinScore > 0 {
		body["min_score"] = esMinScore
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	u := esBaseURL + "/" + esIndex + "/_search"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := esHTTPClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return 0, nil, fmt.Errorf("es search %d: %s", resp.StatusCode, string(rb))
	}

	var out esSearchResponse
	if err := json.Unmarshal(rb, &out); err != nil {
		return 0, nil, err
	}

	total := int(out.Hits.Total.Value)
	list := make([]Video, 0, len(out.Hits.Hits))
	for _, h := range out.Hits.Hits {
		v := h.Source
		v.Highlight = pickHighlight(h.Highlight, v.Title)
		list = append(list, v)
	}
	return total, list, nil
}
