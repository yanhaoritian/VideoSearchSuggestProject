package main

import (
	"slices"
	"testing"
)

func TestTrieSuggest(t *testing.T) {
	tr := newTrie()
	tr.insert("周杰伦新歌")
	tr.insert("周杰伦演唱会")
	tr.insert("周深现场")

	got := tr.suggest("周杰伦", 10)
	if len(got) != 2 {
		t.Fatalf("want 2 suggestions, got %d: %v", len(got), got)
	}
	// DFS 顺序与 map 迭代相关，只断言集合一致
	want := []string{"周杰伦新歌", "周杰伦演唱会"}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("got %v want %v", got, want)
	}

	if tr.suggest("不存在的", 5) != nil {
		t.Errorf("unknown prefix should return nil slice")
	}
}

func TestTrieInsertPrefix(t *testing.T) {
	tr := newTrie()
	tr.insert("ab")
	tr.insert("abc")
	got := tr.suggest("ab", 10)
	if len(got) != 2 {
		t.Fatalf("got %v", got)
	}
}
