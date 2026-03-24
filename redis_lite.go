package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"strings"
	"time"
)

// 极简 Redis 客户端（RESP），不依赖 go-redis，适合离线/内网环境。

var (
	redisAddr     string
	redisPassword string
)

const redisSearchKeyPrefix = "vsearch:"

func initRedisOptional() {
	redisAddr = strings.TrimSpace(getenv("REDIS_ADDR", ""))
	redisPassword = getenv("REDIS_PASSWORD", "")
	if redisAddr == "" {
		return
	}
	if ok, why := redisPingLite(); ok {
		log.Println("Redis L2 cache PING OK:", redisAddr)
	} else {
		log.Printf("Redis %s 启动时未连通（%s）。服务仍可用，仅无 L2；需要缓存请启动 Redis 后重启本程序。\n", redisAddr, why)
	}
}

func redisConfigured() bool {
	return redisAddr != ""
}

func writeBulk(w *strings.Builder, s string) {
	w.WriteString(fmt.Sprintf("$%d\r\n%s\r\n", len(s), s))
}

func redisAuth(c net.Conn, pass string) error {
	if pass == "" {
		return nil
	}
	var b strings.Builder
	b.WriteString("*2\r\n")
	writeBulk(&b, "AUTH")
	writeBulk(&b, pass)
	if _, err := c.Write([]byte(b.String())); err != nil {
		return err
	}
	br := bufio.NewReader(c)
	line, err := br.ReadString('\n')
	if err != nil {
		return err
	}
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "-") {
		return errors.New(line)
	}
	if !strings.HasPrefix(line, "+OK") {
		return fmt.Errorf("redis AUTH: %s", line)
	}
	return nil
}

// redisPingLite 返回 (是否 PONG, 失败原因说明)，便于日志排查。
func redisPingLite() (bool, string) {
	c, err := net.DialTimeout("tcp", redisAddr, 2*time.Second)
	if err != nil {
		return false, fmt.Sprintf("TCP 连不上（常见：Redis 未启动或端口错）: %v", err)
	}
	defer c.Close()
	if err := redisAuth(c, redisPassword); err != nil {
		return false, fmt.Sprintf("AUTH 失败（检查 REDIS_PASSWORD）: %v", err)
	}
	if _, err := c.Write([]byte("*1\r\n$4\r\nPING\r\n")); err != nil {
		return false, fmt.Sprintf("发送 PING 失败: %v", err)
	}
	br := bufio.NewReader(c)
	line, err := br.ReadString('\n')
	if err != nil {
		return false, fmt.Sprintf("读响应失败: %v", err)
	}
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "+PONG") {
		return true, ""
	}
	return false, fmt.Sprintf("期望 +PONG，实际: %q", line)
}

func redisReadBulk(br *bufio.Reader) ([]byte, error) {
	line, err := br.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimSuffix(line, "\r\n")
	if strings.HasPrefix(line, "$") {
		n, err := strconv.Atoi(line[1:])
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, nil // nil 表示 key 不存在
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(br, buf); err != nil {
			return nil, err
		}
		return buf[:n], nil
	}
	if strings.HasPrefix(line, "-") {
		return nil, errors.New(line)
	}
	return nil, fmt.Errorf("redis: unexpected %s", line)
}

func redisGet(key string) ([]byte, error) {
	c, err := net.DialTimeout("tcp", redisAddr, 3*time.Second)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if err := redisAuth(c, redisPassword); err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("*2\r\n")
	writeBulk(&b, "GET")
	writeBulk(&b, key)
	if _, err := c.Write([]byte(b.String())); err != nil {
		return nil, err
	}
	return redisReadBulk(bufio.NewReader(c))
}

func redisSetEX(key string, val []byte, ttlSec int) error {
	if ttlSec < 1 {
		ttlSec = 1
	}
	c, err := net.DialTimeout("tcp", redisAddr, 3*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := redisAuth(c, redisPassword); err != nil {
		return err
	}
	ttlStr := strconv.Itoa(ttlSec)
	var b strings.Builder
	b.WriteString("*5\r\n")
	writeBulk(&b, "SET")
	writeBulk(&b, key)
	writeBulk(&b, string(val))
	writeBulk(&b, "EX")
	writeBulk(&b, ttlStr)
	if _, err := c.Write([]byte(b.String())); err != nil {
		return err
	}
	br := bufio.NewReader(c)
	line, err := br.ReadString('\n')
	if err != nil {
		return err
	}
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "-") {
		return errors.New(line)
	}
	if !strings.HasPrefix(line, "+OK") {
		return fmt.Errorf("redis SET: %s", line)
	}
	return nil
}

// Redis 中缓存的 /search 结果（JSON）
type redisSearchPayload struct {
	ExpiresUnix int64   `json:"e"`
	Total       int     `json:"t"`
	Results     []Video `json:"r"`
	Bloom       bool    `json:"b"`
	Fallback    bool    `json:"f"`
	CBState     string  `json:"c"`
}

func redisPushSearchCache(cacheKey string, entry *searchCacheEntry) {
	if !redisConfigured() || entry == nil {
		return
	}
	ttlSec := int(time.Until(entry.expiresAt).Seconds())
	if ttlSec < 1 {
		ttlSec = 1
	}
	p := redisSearchPayload{
		ExpiresUnix: entry.expiresAt.Unix(),
		Total:       entry.total,
		Results:     entry.results,
		Bloom:       entry.bloom,
		Fallback:    entry.fallback,
		CBState:     entry.cbState,
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return
	}
	if err := redisSetEX(redisSearchKeyPrefix+cacheKey, raw, ttlSec); err != nil {
		log.Println("redis SET search cache:", err)
	}
}

func redisPopSearchCache(cacheKey string) (*searchCacheEntry, bool) {
	if !redisConfigured() {
		return nil, false
	}
	raw, err := redisGet(redisSearchKeyPrefix + cacheKey)
	if err != nil || len(raw) == 0 {
		return nil, false
	}
	var p redisSearchPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, false
	}
	if time.Now().Unix() > p.ExpiresUnix {
		return nil, false
	}
	return &searchCacheEntry{
		expiresAt: time.Unix(p.ExpiresUnix, 0),
		total:     p.Total,
		results:   p.Results,
		bloom:     p.Bloom,
		fallback:  p.Fallback,
		cbState:   p.CBState,
	}, true
}

// L1 未命中时尝试 Redis，命中则回填 L1
func trySearchCacheHit(cacheKey string) (*searchCacheEntry, string) {
	if e, ok := l1SearchCache.get(cacheKey); ok {
		return e, "memory"
	}
	if e, ok := redisPopSearchCache(cacheKey); ok {
		l1SearchCache.set(cacheKey, e)
		return e, "redis"
	}
	return nil, ""
}

func cacheSearchSetLocalAndRemote(cacheKey string, entry *searchCacheEntry) {
	l1SearchCache.set(cacheKey, entry)
	redisPushSearchCache(cacheKey, entry)
}
