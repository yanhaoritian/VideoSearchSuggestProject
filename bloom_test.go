package main

import "testing"

func TestBigramsFromRunes(t *testing.T) {
	if bigramsFromRunes("周") != nil {
		t.Fatal("single rune")
	}
	bg := bigramsFromRunes("周杰伦")
	if len(bg) != 2 || bg[0] != "周杰" || bg[1] != "杰伦" {
		t.Fatalf("got %v", bg)
	}
}

func TestBloomFilterAddContains(t *testing.T) {
	bf := newBloomFilter(1024, 4)
	if bf == nil {
		t.Fatal("nil bloom")
	}
	bf.Add("hello")
	if !bf.MightContain("hello") {
		t.Fatal("should contain")
	}
	// 极短 m/k 时偶发假阴性理论上可能；1024/4 对单元素应稳定
	if bf.MightContain("totally-random-xyz-123") {
		// 假阳性允许存在；若命中也不算失败
	}
}
