package main

import "sync/atomic"

// dataVersion 用于让 /search 缓存与数据更新“解耦”：
// 每次 MySQL 初次/增量同步成功后递增，新的 cacheKey 会天然避免旧缓存陈旧命中。
var dataVersion atomic.Uint64

func currentDataVersion() uint64 {
	return dataVersion.Load()
}

func bumpDataVersion() uint64 {
	return dataVersion.Add(1)
}

