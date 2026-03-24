package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// mysqlCursorPoint 用于游标增量同步。
// 约定：按 (updated_at, id) 顺序推进，保证同一 updated_at 下不会漏/重数据。
type mysqlCursorPoint struct {
	UpdatedAt time.Time
	ID        int64
}

const mysqlTSVVideoCols = 12

// mysqlQueryVideos 将 MySQL 查询结果以 TSV（tab-separated）方式输出，
// 并解析成 []Video；同时返回该批次最后一行的游标点（updated_at + id）。
//
// 查询列顺序必须为：
//   id, updated_at, title, author, tags, likes, comments, shares, video_url, cover_url, source, source_video_id
func mysqlQueryVideos(ctx context.Context, query string) ([]Video, mysqlCursorPoint, error) {
	host := getenv("MYSQL_HOST", "127.0.0.1")
	port := getenv("MYSQL_PORT", "3306")
	user := getenv("MYSQL_USER", "")
	pass := getenv("MYSQL_PASSWORD", "")
	db := getenv("MYSQL_DB", "video_search")

	// user/pass 为空时仍可能由本机 MySQL 账户规则允许，这里不强制校验。
	// 若 mysql 未在 PATH，会在 exec 阶段报错。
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
	// 注意：mysql 的 -e 查询参数一般放在库名后面。
	args = append(args, db, "-e", query)

	cmd := exec.CommandContext(ctx, "mysql", args...)
	var out bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		// 仍把 stdout 带上，便于排查字段/编码问题
		return nil, mysqlCursorPoint{}, fmt.Errorf("mysql query failed: %w; stderr=%s; stdout=%s", err, strings.TrimSpace(stderr.String()), strings.TrimSpace(out.String()))
	}

	sc := bufio.NewScanner(bytes.NewReader(out.Bytes()))
	// 单行最大长度（tags 可能比较长），避免 bufio.Scanner 默认 64K 截断导致解析错误。
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var (
		vs       []Video
		lastPoint mysqlCursorPoint
		seenAny  bool
	)

	for sc.Scan() {
		line := sc.Text()
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != mysqlTSVVideoCols {
			return nil, mysqlCursorPoint{}, fmt.Errorf("mysql tsv parse: want %d cols, got %d line=%q", mysqlTSVVideoCols, len(fields), line)
		}

		v, p, err := parseMySQLVideoRow(fields)
		if err != nil {
			return nil, mysqlCursorPoint{}, err
		}
		vs = append(vs, v)
		lastPoint = p
		seenAny = true
	}
	if err := sc.Err(); err != nil {
		return nil, mysqlCursorPoint{}, fmt.Errorf("mysql tsv scan error: %w", err)
	}

	if !seenAny {
		return []Video{}, mysqlCursorPoint{}, nil
	}
	return vs, lastPoint, nil
}

func parseMySQLVideoRow(cols []string) (Video, mysqlCursorPoint, error) {
	// cols: id, updated_at, title, author, tags, likes, comments, shares, video_url, cover_url, source, source_video_id
	id, err := parseInt64OrZero(cols[0])
	if err != nil {
		return Video{}, mysqlCursorPoint{}, fmt.Errorf("parse id: %w", err)
	}

	updatedAt, err := parseMySQLTime(cols[1])
	if err != nil {
		return Video{}, mysqlCursorPoint{}, fmt.Errorf("parse updated_at: %w", err)
	}

	title := nullOrUnescapeString(cols[2])
	author := nullOrUnescapeString(cols[3])
	tagsCSV := nullOrUnescapeString(cols[4])
	tags := parseTagsCSV(tagsCSV)

	likes, err := parseIntOrZero(cols[5])
	if err != nil {
		return Video{}, mysqlCursorPoint{}, fmt.Errorf("parse likes: %w", err)
	}
	comments, err := parseIntOrZero(cols[6])
	if err != nil {
		return Video{}, mysqlCursorPoint{}, fmt.Errorf("parse comments: %w", err)
	}
	shares, err := parseIntOrZero(cols[7])
	if err != nil {
		return Video{}, mysqlCursorPoint{}, fmt.Errorf("parse shares: %w", err)
	}
	videoURL := nullOrUnescapeString(cols[8])
	coverURL := nullOrUnescapeString(cols[9])
	source := nullOrUnescapeString(cols[10])
	sourceVideoID := nullOrUnescapeString(cols[11])

	return Video{
			ID:            int(id),
			Title:         title,
			Author:        author,
			Tags:          tags,
			Likes:         likes,
			Comments:      comments,
			Shares:        shares,
			VideoURL:      videoURL,
			CoverURL:      coverURL,
			Source:        source,
			SourceVideoID: sourceVideoID,
			Highlight:     "",
		}, mysqlCursorPoint{
			UpdatedAt: updatedAt,
			ID:        id,
		}, nil
}

func nullOrUnescapeString(s string) string {
	// mysql --raw 通常会把 NULL 输出成 \N；保守处理一下。
	s = strings.TrimSpace(s)
	if s == "\\N" || s == "NULL" {
		return ""
	}
	return s
}

// parseTagsCSV 将 tags_csv 字符串解析为 []string。
// 约定：用逗号分隔；会去掉空白和空项；忽略 \N / NULL 。
func parseTagsCSV(tagsCSV string) []string {
	tagsCSV = strings.TrimSpace(tagsCSV)
	if tagsCSV == "" || tagsCSV == "\\N" || tagsCSV == "NULL" {
		return nil
	}
	parts := strings.Split(tagsCSV, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t == "" || t == "\\N" || t == "NULL" {
			continue
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func parseMySQLTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "\\N" || s == "NULL" {
		return time.Time{}, nil
	}
	// 常见输出样式：YYYY-MM-DD HH:MM:SS(.ffffff)
	layouts := []string{
		"2006-01-02 15:04:05",
		"2006-01-02 15:04:05.999999",
		"2006-01-02 15:04:05.000000",
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02T15:04:05.999999",
	}
	var lastErr error
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		} else {
			lastErr = err
		}
	}
	return time.Time{}, fmt.Errorf("unsupported datetime format %q: %v", s, lastErr)
}

func parseIntOrZero(s string) (int, error) {
	v, err := parseInt64OrZero(s)
	return int(v), err
}

func parseInt64OrZero(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "\\N" || s == "NULL" {
		return 0, nil
	}
	return strconv.ParseInt(s, 10, 64)
}

