package main

import (
	"hash/fnv"
	"strings"
	"sync"
)

// Bloom Filter（缓存穿透拦截：用于明显不存在的关键词短路）

type BloomFilter struct {
	m      uint64
	k      uint64
	bitset []uint64
}

func newBloomFilter(m uint64, k uint64) *BloomFilter {
	if m == 0 || k == 0 {
		return nil
	}
	words := (m + 63) / 64
	return &BloomFilter{
		m:      m,
		k:      k,
		bitset: make([]uint64, words),
	}
}

func fnv1a64(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return h.Sum64()
}

func (bf *BloomFilter) setBit(pos uint64) {
	word := pos / 64
	bit := pos % 64
	bf.bitset[word] |= (uint64(1) << bit)
}

func (bf *BloomFilter) testBit(pos uint64) bool {
	word := pos / 64
	bit := pos % 64
	return (bf.bitset[word] & (uint64(1) << bit) != 0)
}

func (bf *BloomFilter) Add(el string) {
	if bf == nil {
		return
	}
	h1 := fnv1a64(el)
	// 第二个 hash：和 h1 仅做简单变体，避免引入额外依赖
	h2 := fnv1a64("seed2:" + el)
	for i := uint64(0); i < bf.k; i++ {
		pos := (h1 + i*h2) % bf.m
		bf.setBit(pos)
	}
}

func (bf *BloomFilter) MightContain(el string) bool {
	if bf == nil {
		return true
	}
	h1 := fnv1a64(el)
	h2 := fnv1a64("seed2:" + el)
	for i := uint64(0); i < bf.k; i++ {
		pos := (h1 + i*h2) % bf.m
		if !bf.testBit(pos) {
			return false
		}
	}
	return true
}

func bigramsFromRunes(s string) []string {
	rs := []rune(s)
	if len(rs) < 2 {
		return nil
	}
	bs := make([]string, 0, len(rs)-1)
	for i := 0; i < len(rs)-1; i++ {
		bs = append(bs, string(rs[i:i+2]))
	}
	return bs
}

var keywordBloom *BloomFilter
var keywordShingleSet map[string]struct{}

var keywordBloomMu sync.RWMutex

func buildBloomFromVideos() {
	resetBloomAndShinglesFromVideos(videos)
}

// resetBloomAndShinglesFromVideos 完成 Bloom + 精确 shingle 集合的“初次构建/重置”。
// 本函数会用写锁保护全局引用的替换以及集合的构建。
func resetBloomAndShinglesFromVideos(vs []Video) {
	// 经验值：位图越大、hash 越多，误判率越低（demo 为了可演示，这里适当加大）
	bf := newBloomFilter(1<<24, 8) // 16M bits ~= 2MB
	var set map[string]struct{}
	if bf != nil {
		set = make(map[string]struct{}, 1<<20)
	}

	for _, v := range vs {
		// 用 title/author/tags 构建“可出现的二元组”，用于安全短路：缺任何二元组 => 一定不可能命中
		// 同时维护精确集合，用于演示的“确定性短路”（避免 Bloom 误判导致短路不稳定）。
		for _, bg := range bigramsFromRunes(strings.ToLower(v.Title)) {
			bf.Add(bg)
			set[bg] = struct{}{}
		}
		for _, bg := range bigramsFromRunes(strings.ToLower(v.Author)) {
			bf.Add(bg)
			set[bg] = struct{}{}
		}
		for _, tag := range v.Tags {
			for _, bg := range bigramsFromRunes(strings.ToLower(tag)) {
				bf.Add(bg)
				set[bg] = struct{}{}
			}
		}
	}

	keywordBloomMu.Lock()
	defer keywordBloomMu.Unlock()
	keywordBloom = bf
	keywordShingleSet = set
}

// addBloomFromVideo 将单条 Video 增量加入 Bloom + 精确 shingle 集合。
func addBloomFromVideo(v Video) {
	keywordBloomMu.Lock()
	defer keywordBloomMu.Unlock()
	if keywordBloom == nil {
		keywordBloom = newBloomFilter(1<<24, 8)
	}
	if keywordShingleSet == nil {
		keywordShingleSet = make(map[string]struct{}, 1<<20)
	}

	for _, bg := range bigramsFromRunes(strings.ToLower(v.Title)) {
		keywordBloom.Add(bg)
		keywordShingleSet[bg] = struct{}{}
	}
	for _, bg := range bigramsFromRunes(strings.ToLower(v.Author)) {
		keywordBloom.Add(bg)
		keywordShingleSet[bg] = struct{}{}
	}
	for _, tag := range v.Tags {
		for _, bg := range bigramsFromRunes(strings.ToLower(tag)) {
			keywordBloom.Add(bg)
			keywordShingleSet[bg] = struct{}{}
		}
	}
}

func bloomFiltersKeyword(keyword string) bool {
	keywordBloomMu.RLock()
	defer keywordBloomMu.RUnlock()
	if keywordBloom == nil {
		return false
	}
	bgs := bigramsFromRunes(strings.ToLower(keyword))
	if len(bgs) == 0 {
		return false
	}

	// 演示友好规则：
	// - 若关键词包含中文/非 ASCII，则忽略纯 ASCII bigram（否则含英文 fail/error 会被 Bloom 过度过滤，CB 演示不了）
	hasNonASCII := false
	for _, r := range keyword {
		if r > 127 {
			hasNonASCII = true
			break
		}
	}

	// 如果有任意一个二元组在 bloom 中不存在（且参与校验），则 keyword 不可能作为 substring 出现在任意字段里
	for _, bg := range bgs {
		if hasNonASCII {
			hasASCII := false
			for _, r := range bg {
				// 若 bigram 里包含任意 ASCII 字符，直接忽略它（避免英文 fail/error 影响 Bloom）
				if r <= 127 {
					hasASCII = true
					break
				}
			}
			if hasASCII {
				continue
			}
		}
		// 1) Bloom：如果确定缺失，直接短路
		if !keywordBloom.MightContain(bg) {
			return true
		}
		// 2) 精确集合：如果 Bloom 给了误判（FP），用精确集合把演示变成“确定性结果”
		if keywordShingleSet != nil {
			if _, ok := keywordShingleSet[bg]; !ok {
				return true
			}
		}
	}
	return false
}
