package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type mysqlCursorFile struct {
	UpdatedAt string `json:"updated_at"`
	ID        int64  `json:"id"`
}

var (
	mysqlSyncMu sync.Mutex

	lastSyncedCursorMu sync.RWMutex
	lastSyncedCursor   mysqlCursorPoint
)

func mysqlConfigured() bool {
	return strings.TrimSpace(getenv("MYSQL_USER", "")) != ""
}

// mysqlCursorPath 与 initMySQLSync 使用同一套路径规则，避免 env 含空格/混用分隔符导致读写不一致。
func mysqlCursorPath() string {
	p := strings.TrimSpace(getenv("MYSQL_CURSOR_FILE", "data/mysql_cursor.json"))
	if p == "" {
		p = "data/mysql_cursor.json"
	}
	return filepath.Clean(p)
}

// mysqlCursorHistoryPath 游标追加日志（JSON Lines）。空 / none / - 表示不写历史。
func mysqlCursorHistoryPath() string {
	p := strings.TrimSpace(getenv("MYSQL_CURSOR_HISTORY_FILE", "data/mysql_cursor_history.jsonl"))
	if p == "" || strings.EqualFold(p, "none") || p == "-" {
		return ""
	}
	return filepath.Clean(p)
}

// appendMySQLCursorHistory 每次成功推进游标后追加一行，不覆盖 mysql_cursor.json。
func appendMySQLCursorHistory(p mysqlCursorPoint, reason string, rows int) {
	path := mysqlCursorHistoryPath()
	if path == "" {
		return
	}
	ent := map[string]any{
		"ts":     time.Now().UTC().Format(time.RFC3339Nano),
		"reason": reason,
		"rows":   rows,
		"id":     p.ID,
	}
	if !p.UpdatedAt.IsZero() {
		ent["updated_at"] = p.UpdatedAt.UTC().Format(time.RFC3339Nano)
	}
	line, err := json.Marshal(ent)
	if err != nil {
		log.Printf("[MySQL Sync] history marshal: %v", err)
		return
	}
	dir := filepath.Dir(path)
	if dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			log.Printf("[MySQL Sync] history mkdir: %v", err)
			return
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		log.Printf("[MySQL Sync] history open: %v", err)
		return
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		log.Printf("[MySQL Sync] history write: %v", err)
	}
}

func parseIntEnv(key string, def int) int {
	v := strings.TrimSpace(getenv(key, ""))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func setLastSyncedCursor(p mysqlCursorPoint) {
	lastSyncedCursorMu.Lock()
	lastSyncedCursor = p
	lastSyncedCursorMu.Unlock()
}

func getLastSyncedCursor() mysqlCursorPoint {
	lastSyncedCursorMu.RLock()
	p := lastSyncedCursor
	lastSyncedCursorMu.RUnlock()
	return p
}

// mysqlCursorLess 表示 a 严格小于 b。
func mysqlCursorLess(a, b mysqlCursorPoint) bool {
	if a.UpdatedAt.IsZero() {
		return !b.UpdatedAt.IsZero()
	}
	if b.UpdatedAt.IsZero() {
		return false
	}
	if a.UpdatedAt.Before(b.UpdatedAt) {
		return true
	}
	if a.UpdatedAt.After(b.UpdatedAt) {
		return false
	}
	return a.ID < b.ID
}

func initMySQLSync(ctx context.Context) error {
	if !mysqlConfigured() {
		return nil
	}

	// 环境变量（默认值与计划一致）
	cursorFile := mysqlCursorPath()
	initLimit := parseIntEnv("MYSQL_INIT_LIMIT", 10000)
	batchSize := parseIntEnv("MYSQL_BATCH_SIZE", 1000)
	intervalSec := parseIntEnv("MYSQL_SYNC_INTERVAL_SEC", 30)
	table := getenv("MYSQL_TABLE", "videos")

	// 1) 初次同步：从头拉取前 initLimit 条，并用于“重置”Bloom/兜底，保证一致性。
	log.Printf("[MySQL Sync] initial sync start: limit=%d batch=%d table=%s", initLimit, batchSize, table)
	if err := os.MkdirAll(filepath.Dir(cursorFile), 0755); err != nil && filepath.Dir(cursorFile) != "." {
		// 允许目录创建失败在边缘情况但会在 write 时报错；此处记录便于定位。
		log.Printf("[MySQL Sync] mkdir cursor dir warning: %v", err)
	}

	// 依照计划：初次同步不依赖 cursor 文件，直接从开头抓取。
	initialQuery := buildVideosQueryWithCursorWhere(table, mysqlCursorPoint{}, initLimit)
	initialVideos, lastPoint, err := mysqlQueryVideos(ctx, initialQuery)
	if err != nil {
		metrics.noteMySQLSyncFailure()
		return err
	}

	if err := bulkUpsertVideos(initialVideos); err != nil {
		metrics.noteMySQLSyncFailure()
		return err
	}
	resetBloomAndShinglesFromVideos(initialVideos)
	if err := refreshFallbackByLikesFromMySQL(ctx, lastPoint); err != nil {
		metrics.noteMySQLSyncFailure()
		return err
	}
	bumpDataVersion()
	metrics.noteMySQLSyncSuccess(len(initialVideos))

	// 2) 将 cursor 文件推进到 initial 最后一条。
	if err := writeMySQLCursor(cursorFile, lastPoint); err != nil {
		metrics.noteMySQLSyncFailure()
		return err
	}
	appendMySQLCursorHistory(lastPoint, "initial", len(initialVideos))
	currentCursor := lastPoint
	setLastSyncedCursor(currentCursor)

	// 2.1) 启动前追平历史存量：避免只完成首批后就对外提供“非全量”检索。
	// 持续按 batch 拉取直到当前库中无更多数据，再启动 HTTP 服务。
	catchUpBatches := 0
	for {
		before := currentCursor
		if err := runMySQLIncrementalOnce(ctx, table, cursorFile, batchSize, &currentCursor); err != nil {
			metrics.noteMySQLSyncFailure()
			return err
		}
		if currentCursor == before {
			break
		}
		catchUpBatches++
	}

	// 3) 增量循环
	go func() {
		ticker := time.NewTicker(time.Duration(intervalSec) * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			// 每次 tick 只拉取一个批次，避免长事务/大批量阻塞。
			mysqlSyncMu.Lock()
			err := runMySQLIncrementalOnce(ctx, table, cursorFile, batchSize, &currentCursor)
			mysqlSyncMu.Unlock()
			if err != nil {
				metrics.noteMySQLSyncFailure()
				log.Printf("[MySQL Sync] incremental step error: %v", err)
			}
		}
	}()

	log.Printf("[MySQL Sync] ready: initial=%d catch_up_batches=%d lastPoint=(updated_at=%s id=%d), interval=%ds",
		len(initialVideos), catchUpBatches, currentCursor.UpdatedAt.Format(time.RFC3339), currentCursor.ID, intervalSec)
	return nil
}

func runMySQLIncrementalOnce(ctx context.Context, table, cursorFile string, batchSize int, currentCursor *mysqlCursorPoint) error {
	if currentCursor == nil {
		return fmt.Errorf("nil currentCursor")
	}

	query := buildVideosQueryWithCursorWhere(table, *currentCursor, batchSize)
	vs, lastPoint, err := mysqlQueryVideos(ctx, query)
	if err != nil {
		return err
	}
	if len(vs) == 0 {
		return nil
	}

	// 写 ES
	if err := bulkUpsertVideos(vs); err != nil {
		return err
	}

	// 增量写 Bloom（不做 reset，避免浪费；写锁保证与搜索线程安全）
	for _, v := range vs {
		addBloomFromVideo(v)
	}

	// 增量更新 cursor
	*currentCursor = lastPoint
	setLastSyncedCursor(*currentCursor)
	if err := writeMySQLCursor(cursorFile, lastPoint); err != nil {
		return err
	}
	appendMySQLCursorHistory(lastPoint, "incremental", len(vs))

	// 刷新 fallback：只覆盖当前已同步范围（<= cursor）
	if err := refreshFallbackByLikesFromMySQL(ctx, lastPoint); err != nil {
		return err
	}

	bumpDataVersion()
	metrics.noteMySQLSyncSuccess(len(vs))
	return nil
}

// mysqlQueryLatestCursor 查询 MySQL 最新游标点（updated_at, id）。
func mysqlQueryLatestCursor(ctx context.Context, table string) (mysqlCursorPoint, error) {
	// 查询列顺序：updated_at, id
	query := fmt.Sprintf(`
SELECT updated_at, id
FROM %s
ORDER BY updated_at DESC, id DESC
LIMIT 1;`, "`"+strings.ReplaceAll(table, "`", "``")+"`")

	host := getenv("MYSQL_HOST", "127.0.0.1")
	port := getenv("MYSQL_PORT", "3306")
	user := getenv("MYSQL_USER", "")
	pass := getenv("MYSQL_PASSWORD", "")
	db := getenv("MYSQL_DB", "video_search")

	args := []string{
		"--batch",
		"--raw",
		"--skip-column-names",
		"-h", host,
		"-P", port,
		"-u", user,
		"--default-character-set=utf8mb4",
	}
	if pass != "" {
		args = append(args, "--password="+pass)
	}
	args = append(args, db, "-e", query)

	cmd := exec.CommandContext(ctx, "mysql", args...)
	var out bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return mysqlCursorPoint{}, fmt.Errorf("mysql latest cursor failed: %w; stderr=%s", err, strings.TrimSpace(stderr.String()))
	}

	line := strings.TrimSpace(out.String())
	if line == "" {
		return mysqlCursorPoint{}, nil
	}
	fields := strings.Split(line, "\t")
	if len(fields) != 2 {
		return mysqlCursorPoint{}, fmt.Errorf("mysql latest cursor parse: want 2 cols got %d line=%q", len(fields), line)
	}

	updatedAt, err := parseMySQLTime(fields[0])
	if err != nil {
		return mysqlCursorPoint{}, fmt.Errorf("parse updated_at: %w", err)
	}
	id, err := parseInt64OrZero(fields[1])
	if err != nil {
		return mysqlCursorPoint{}, fmt.Errorf("parse id: %w", err)
	}
	return mysqlCursorPoint{UpdatedAt: updatedAt, ID: id}, nil
}

// ensureMySQLSyncedForSearch 在 /search 请求内按需追平 MySQL -> ES。
// 默认最多等待 MYSQL_SEARCH_SYNC_MAX_WAIT_SEC 秒（环境变量可调，默认 5 秒）。
func ensureMySQLSyncedForSearch(ctx context.Context) {
	if !mysqlConfigured() {
		return
	}

	maxWaitSec := parseIntEnv("MYSQL_SEARCH_SYNC_MAX_WAIT_SEC", 5)
	if maxWaitSec <= 0 {
		return
	}
	maxWait := time.Duration(maxWaitSec) * time.Second

	table := getenv("MYSQL_TABLE", "videos")
	cursorFile := mysqlCursorPath()
	batchSize := parseIntEnv("MYSQL_BATCH_SIZE", 1000)

	latest, err := mysqlQueryLatestCursor(ctx, table)
	if err != nil {
		return
	}
	cur := getLastSyncedCursor()
	if !mysqlCursorLess(cur, latest) {
		return
	}

	mysqlSyncMu.Lock()
	defer mysqlSyncMu.Unlock()

	// 拿到锁后再次确认
	cur = getLastSyncedCursor()
	if !mysqlCursorLess(cur, latest) {
		return
	}

	p, err := readMySQLCursor(cursorFile)
	if err != nil {
		p = mysqlCursorPoint{}
	}

	deadline := time.Now().Add(maxWait)
	for mysqlCursorLess(p, latest) && time.Now().Before(deadline) {
		before := p
		_ = runMySQLIncrementalOnce(ctx, table, cursorFile, batchSize, &p)
		if p == before {
			break
		}
		if ctx.Err() != nil {
			break
		}
		cur = getLastSyncedCursor()
		if !mysqlCursorLess(cur, latest) {
			break
		}
	}
}

func buildVideosQueryWithCursorWhere(table string, cursor mysqlCursorPoint, limit int) string {
	where := mysqlCursorIncrementalWhereClause(cursor)
	if strings.TrimSpace(where) == "" {
		return fmt.Sprintf(`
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
FROM `+"`"+table+"`"+`
ORDER BY updated_at ASC, id ASC
LIMIT %d;`, limit)
	}

	return fmt.Sprintf(`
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
FROM `+"`"+table+"`"+`
WHERE `+where+`
ORDER BY updated_at ASC, id ASC
LIMIT %d;`, limit)
}

// mysqlCursorIncrementalWhereClause 构造增量游标 WHERE 子句：
//   updated_at > t OR (updated_at = t AND id > cursorID)
// 若 cursor.UpdatedAt 是零值，则返回空串表示不加 WHERE（从开头同步）。
func mysqlCursorIncrementalWhereClause(cursor mysqlCursorPoint) string {
	if cursor.UpdatedAt.IsZero() {
		return ""
	}
	t := cursor.UpdatedAt.UTC().Format("2006-01-02 15:04:05.000000")
	// 注意：这里用死字符串拼接（不是 SQL parameter），用于 demo/离线环境下 mysql CLI。
	// 由于 t/id 来自本地时间与整数，不包含用户输入，风险较低。
	return fmt.Sprintf("(updated_at > '%s' OR (updated_at = '%s' AND id > %d))", t, t, cursor.ID)
}

func mysqlCursorMaxWhereClause(cursor mysqlCursorPoint) string {
	if cursor.UpdatedAt.IsZero() {
		return ""
	}
	t := cursor.UpdatedAt.UTC().Format("2006-01-02 15:04:05.000000")
	return fmt.Sprintf("(updated_at < '%s' OR (updated_at = '%s' AND id <= %d))", t, t, cursor.ID)
}

func readMySQLCursor(path string) (mysqlCursorPoint, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return mysqlCursorPoint{}, err
	}
	var f mysqlCursorFile
	if err := json.Unmarshal(b, &f); err != nil {
		return mysqlCursorPoint{}, err
	}
	if strings.TrimSpace(f.UpdatedAt) == "" {
		return mysqlCursorPoint{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, f.UpdatedAt)
	if err != nil {
		// 兼容老格式：无纳秒
		t2, err2 := time.Parse(time.RFC3339, f.UpdatedAt)
		if err2 != nil {
			return mysqlCursorPoint{}, err
		}
		t = t2
	}
	return mysqlCursorPoint{UpdatedAt: t, ID: f.ID}, nil
}

func writeMySQLCursor(path string, p mysqlCursorPoint) error {
	f := mysqlCursorFile{
		UpdatedAt: "",
		ID:        p.ID,
	}
	if !p.UpdatedAt.IsZero() {
		f.UpdatedAt = p.UpdatedAt.UTC().Format(time.RFC3339Nano)
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	// 确保目录存在
	dir := filepath.Dir(path)
	if dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, raw, 0644)
}

