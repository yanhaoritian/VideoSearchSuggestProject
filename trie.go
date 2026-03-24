package main

type trieNode struct {
	children map[rune]*trieNode
	isEnd    bool
}

type trie struct {
	root *trieNode
}

func newTrie() *trie {
	return &trie{
		root: &trieNode{
			children: make(map[rune]*trieNode),
		},
	}
}

// 往 Trie 中插入一个词
func (t *trie) insert(word string) {
	node := t.root
	for _, ch := range word {
		if node.children[ch] == nil {
			node.children[ch] = &trieNode{
				children: make(map[rune]*trieNode),
			}
		}
		node = node.children[ch]
	}
	node.isEnd = true
}

// 根据前缀找到对应节点
func (t *trie) findNode(prefix string) *trieNode {
	node := t.root
	for _, ch := range prefix {
		next := node.children[ch]
		if next == nil {
			return nil
		}
		node = next
	}
	return node
}

// 从某个节点开始 DFS，收集单词，最多收集 limit 个
func (t *trie) collectFrom(node *trieNode, prefix string, limit int, result *[]string) {
	if node == nil || len(*result) >= limit {
		return
	}
	if node.isEnd {
		*result = append(*result, prefix)
		if len(*result) >= limit {
			return
		}
	}
	for ch, child := range node.children {
		t.collectFrom(child, prefix+string(ch), limit, result)
		if len(*result) >= limit {
			return
		}
	}
}

// 对外提供：根据前缀返回最多 limit 个结果
func (t *trie) suggest(prefix string, limit int) []string {
	startNode := t.findNode(prefix)
	if startNode == nil {
		return nil
	}
	var result []string
	t.collectFrom(startNode, prefix, limit, &result)
	return result
}

// 全局 Trie 变量
var hotWordsTrie *trie
