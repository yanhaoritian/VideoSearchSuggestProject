package main

import (
	"sync"
	"time"
)

// Circuit Breaker（熔断：模拟 ES 故障时兜底）

type circuitBreakerState int

const (
	cbClosed circuitBreakerState = iota
	cbOpen
	cbHalfOpen
)

type circuitBreaker struct {
	mu sync.Mutex

	state            circuitBreakerState
	windowStart      time.Time
	windowDuration   time.Duration
	openDuration     time.Duration
	openUntil        time.Time
	failureCount     int
	requestCount     int
	failureRateThd   float64
	minRequests      int
	halfOpenMaxReq   int
	halfOpenInFlight int
}

func newCircuitBreaker(windowDuration time.Duration, failureRateThd float64, minRequests int, openDuration time.Duration, halfOpenMaxReq int) *circuitBreaker {
	return &circuitBreaker{
		state:            cbClosed,
		windowStart:      time.Now(),
		windowDuration:   windowDuration,
		openDuration:     openDuration,
		failureRateThd:   failureRateThd,
		minRequests:      minRequests,
		halfOpenMaxReq:   halfOpenMaxReq,
		halfOpenInFlight: 0,
	}
}

func (cb *circuitBreaker) stateName() string {
	switch cb.state {
	case cbClosed:
		return "CLOSED"
	case cbOpen:
		return "OPEN"
	case cbHalfOpen:
		return "HALF_OPEN"
	default:
		return "UNKNOWN"
	}
}

// engineSearchFn：底层引擎调用（此处用 simpleSearch + 故障模拟）
// fallbackFn：熔断/失败时兜底数据生成
func (cb *circuitBreaker) execute(
	engineSearchFn func() (int, []Video, error),
	fallbackFn func() (int, []Video),
) (total int, results []Video, servedFallback bool, cbState string) {
	cb.mu.Lock()
	now := time.Now()

	// open -> half_open 转换
	if cb.state == cbOpen && now.After(cb.openUntil) {
		cb.state = cbHalfOpen
		cb.failureCount = 0
		cb.requestCount = 0
		cb.windowStart = now
		cb.halfOpenInFlight = 0
	}

	// open 状态：直接兜底
	if cb.state == cbOpen {
		st := cb.stateName()
		cb.mu.Unlock()
		total, results = fallbackFn()
		return total, results, true, st
	}

	// half-open：限制并发试探请求
	if cb.state == cbHalfOpen {
		if cb.halfOpenInFlight >= cb.halfOpenMaxReq {
			st := cb.stateName()
			cb.mu.Unlock()
			total, results = fallbackFn()
			return total, results, true, st
		}
		cb.halfOpenInFlight++
		cb.mu.Unlock()

		total, results, err := engineSearchFn()
		cb.mu.Lock()
		cb.halfOpenInFlight--
		// half-open 下成功就关闭，失败就打开
		if err == nil {
			cb.state = cbClosed
			cb.failureCount = 0
			cb.requestCount = 0
			cb.windowStart = now
			cbState = "CLOSED"
			cb.mu.Unlock()
			return total, results, false, cbState
		}
		// half-open 失败 => 打开熔断窗口
		cb.state = cbOpen
		cb.openUntil = now.Add(cb.openDuration)
		cbState = cb.stateName()
		cb.mu.Unlock()

		total, results = fallbackFn()
		return total, results, true, cbState
	}

	// closed：按窗口统计失败率；窗口超时重置计数
	if now.Sub(cb.windowStart) > cb.windowDuration {
		cb.windowStart = now
		cb.failureCount = 0
		cb.requestCount = 0
	}
	cb.mu.Unlock()

	total, results, err := engineSearchFn()

	cb.mu.Lock()
	// 再次处理窗口超时（避免极端情况下窗口切换导致统计错乱）
	now = time.Now()
	if now.Sub(cb.windowStart) > cb.windowDuration {
		cb.windowStart = now
		cb.failureCount = 0
		cb.requestCount = 0
	}
	cb.requestCount++
	if err != nil {
		cb.failureCount++
	}

	// 只有 closed 下失败才触发熔断打开
	st := cb.stateName()
	if err != nil && cb.requestCount >= cb.minRequests {
		failRate := float64(cb.failureCount) / float64(cb.requestCount)
		if failRate >= cb.failureRateThd {
			cb.state = cbOpen
			cb.openUntil = now.Add(cb.openDuration)
			st = cb.stateName()
		}
	}
	cb.mu.Unlock()

	if err == nil {
		return total, results, false, st
	}

	total, results = fallbackFn()
	return total, results, true, st
}

var cbSearch *circuitBreaker
