package main

import "sync"

// 异步事件（MQ 模拟：后续可替换为 Kafka/RabbitMQ）

type SearchEvent struct {
	Type    string `json:"type"` // 例如: "search_click"
	UserID  string `json:"user_id"`
	Keyword string `json:"keyword"`
	VideoID int    `json:"video_id"`
}

var (
	eventCh       chan SearchEvent
	clickCountMu  sync.Mutex
	clickCountMap = make(map[int]uint64)
)
