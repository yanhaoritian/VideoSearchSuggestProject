package main

import (
	"errors"
	"math"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 初始化模拟视频数据
func initMockVideos(n int) {
	rand.Seed(time.Now().UnixNano())

	baseTitles := []string{
		"周杰伦演唱会现场", "周杰伦新歌官方 MV", "周杰伦经典歌曲合集",
		"周深现场高清版", "张学友演唱会安可", "五月天演唱会全程",
		"热门华语歌单", "经典粤语金曲", "高燃运动 BGM",
	}
	authors := []string{"官方账号", "音乐号", "现场狂魔", "剪辑师小李", "演唱会精剪", "乐迷自制"}
	tagsPool := []string{"周杰伦", "周深", "张学友", "五月天", "演唱会", "现场", "新歌", "经典", "高清", "4K"}

	videos = make([]Video, 0, n)
	for i := 1; i <= n; i++ {
		title := baseTitles[rand.Intn(len(baseTitles))]
		author := authors[rand.Intn(len(authors))]

		// 随机挑 2~4 个标签
		tagCount := 2 + rand.Intn(3)
		shuffled := rand.Perm(len(tagsPool))
		var tags []string
		for j := 0; j < tagCount; j++ {
			tags = append(tags, tagsPool[shuffled[j]])
		}

		likes := 1000 + rand.Intn(1000000)
		comments := rand.Intn(50000)
		shares := rand.Intn(20000)

		videos = append(videos, Video{
			ID:            i,
			Title:         title,
			Author:        author,
			Tags:          tags,
			Likes:         likes,
			Comments:      comments,
			Shares:        shares,
			VideoURL:      "https://example.com/videos/" + strconv.Itoa(i) + ".mp4",
			CoverURL:      "https://example.com/covers/" + strconv.Itoa(i) + ".jpg",
			Source:        "mock",
			SourceVideoID: "mock_" + strconv.Itoa(i),
		})
	}

	// 初始化 Bloom Filter 与兜底推荐数据（用于缓存穿透拦截与熔断降级）
	buildBloomFromVideos()
	buildFallbackByLikes()
}

// 简单的关键词匹配搜索：先用内存模拟，后续可迁移为 ES DSL 查询
func simpleSearch(keyword string, offset int, limit int) (total int, results []Video) {
	if keyword == "" {
		return 0, []Video{}
	}

	keywordLower := strings.ToLower(keyword)

	type scoredVideo struct {
		video Video
		final float64 // 与 ES 一致：wRel*rel + w*log1p(互动)
	}

	var tmp []scoredVideo

	for _, v := range videos {
		score := 0

		titleLower := strings.ToLower(v.Title)
		authorLower := strings.ToLower(v.Author)

		if strings.Contains(titleLower, keywordLower) {
			score += 10
		}
		if strings.Contains(authorLower, keywordLower) {
			score += 5
		}
		for _, tag := range v.Tags {
			if strings.Contains(strings.ToLower(tag), keywordLower) {
				score += 3
			}
		}

		if score <= 0 {
			continue
		}
		// 与 ES script_score 同构（rel 用整数规则分代替 Lucene _score）
		final := esWRel*float64(score) +
			esWLike*math.Log1p(float64(v.Likes)) +
			esWComment*math.Log1p(float64(v.Comments)) +
			esWShare*math.Log1p(float64(v.Shares))
		if esMinScore > 0 && final < esMinScore {
			continue
		}
		tmp = append(tmp, scoredVideo{video: v, final: final})
	}

	sort.Slice(tmp, func(i, j int) bool { return tmp[i].final > tmp[j].final })

	total = len(tmp)
	if offset >= total {
		return total, []Video{}
	}

	end := minInt(offset+limit, total)

	result := make([]Video, 0, end-offset)
	for i := offset; i < end; i++ {
		dto := tmp[i].video
		dto.Highlight = strings.ReplaceAll(dto.Title, keyword, "<em>"+keyword+"</em>")
		result = append(result, dto)
	}
	return total, result
}

// engineSearch：底层引擎调用（优先 Elasticsearch；不可用时回退内存检索）
// 为了演示 Circuit Breaker，关键词含 fail/error 时强制返回错误。
func engineSearch(keyword string, offset int, limit int) (int, []Video, error) {
	lower := strings.ToLower(keyword)
	if strings.Contains(lower, "fail") || strings.Contains(lower, "error") {
		return 0, nil, errors.New("simulated engine failure")
	}
	if esEnabled {
		return searchElasticsearch(keyword, offset, limit)
	}
	total, results := simpleSearch(keyword, offset, limit)
	return total, results, nil
}
