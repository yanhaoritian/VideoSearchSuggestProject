package main

import (
	"context"
	"sort"
	"strings"
	"sync"
)

var fallbackByLikes []Video

var fallbackMu sync.RWMutex

func buildFallbackByLikes() {
	buildFallbackByLikesFromVideos(videos)
}

// buildFallbackByLikesFromVideos 用给定数据刷新 Top N 兜底列表。
func buildFallbackByLikesFromVideos(vs []Video) {
	// 兜底推荐：按点赞量取 Top N
	if len(vs) == 0 {
		fallbackMu.Lock()
		fallbackByLikes = nil
		fallbackMu.Unlock()
		return
	}

	cp := make([]Video, len(vs))
	copy(cp, vs)
	sort.Slice(cp, func(i, j int) bool { return cp[i].Likes > cp[j].Likes })
	// 为了节省内存/排序成本，只保留 Top 200
	if len(cp) > 200 {
		cp = cp[:200]
	}
	fallbackMu.Lock()
	fallbackByLikes = cp
	fallbackMu.Unlock()
}

func getFallback(keyword string, offset int, limit int) (int, []Video) {
	fallbackMu.RLock()
	defer fallbackMu.RUnlock()
	total := len(fallbackByLikes)
	if offset >= total {
		return total, []Video{}
	}
	end := minInt(offset+limit, total)
	out := make([]Video, 0, end-offset)
	for i := offset; i < end; i++ {
		dto := fallbackByLikes[i]
		dto.Highlight = strings.ReplaceAll(dto.Title, keyword, "<em>"+keyword+"</em>")
		out = append(out, dto)
	}
	return total, out
}

// refreshFallbackByLikesFromMySQL 从 MySQL 侧刷新 Top 200 兜底推荐。
// 为了与 Bloom/ES 当前“已同步数据范围”一致，只查询 <= maxPoint 的记录。
func refreshFallbackByLikesFromMySQL(ctx context.Context, maxPoint mysqlCursorPoint) error {
	table := getenv("MYSQL_TABLE", "videos")
	// 这里沿用 mysql_cli.go 的列顺序约定：id, updated_at, title, author, tags, likes, comments, shares
	// updated_at 字段用于 cursor，兜底构建中不直接使用，但保留以复用统一解析。
	whereClause := mysqlCursorMaxWhereClause(maxPoint)
	where := ""
	if strings.TrimSpace(whereClause) != "" {
		where = "WHERE " + whereClause
	}
	query := `
SELECT
  id,
  updated_at,
  title,
  author,
  tags,
  likes,
  comments,
  shares,
  video_url,
  cover_url,
  source,
  source_video_id
FROM ` + "`" + table + "`" + `
` + where + `
ORDER BY likes DESC, id ASC
LIMIT 200;
`
	vs, _, err := mysqlQueryVideos(ctx, query)
	if err != nil {
		return err
	}
	buildFallbackByLikesFromVideos(vs)
	return nil
}
