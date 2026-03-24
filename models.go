package main

// Video 简单视频结构 & 模拟数据，用来先跑通核心搜索接口
type Video struct {
	ID            int      `json:"id"`
	Title         string   `json:"title"`
	Author        string   `json:"author"`
	Tags          []string `json:"tags"`
	Likes         int      `json:"likes"`
	Comments      int      `json:"comments"` // 评论数（互动）
	Shares        int      `json:"shares"`   // 转发/分享（互动）
	VideoURL      string   `json:"video_url"`
	CoverURL      string   `json:"cover_url"`
	Source        string   `json:"source"`
	SourceVideoID string   `json:"source_video_id"`
	Highlight     string   `json:"highlight"` // ES highlight 优先，否则前端可用 title
}

// 全量视频数据（后续可以替换成 ES）
var videos []Video
