package main

import (
	"errors"
	"testing"
	"time"
)

func TestCircuitBreakerOpensAfterFailures(t *testing.T) {
	cb := newCircuitBreaker(time.Hour, 0.5, 3, 50*time.Millisecond, 1)

	engineCalls := 0
	eng := func() (int, []Video, error) {
		engineCalls++
		return 0, nil, errors.New("boom")
	}
	fb := func() (int, []Video) {
		return 2, []Video{{ID: 99}}
	}

	for i := 0; i < 3; i++ {
		total, results, sf, st := cb.execute(eng, fb)
		if total != 2 || len(results) != 1 || results[0].ID != 99 || !sf {
			t.Fatalf("iter %d: total=%d sf=%v st=%s", i, total, sf, st)
		}
	}
	if engineCalls != 3 {
		t.Fatalf("engine calls want 3 got %d", engineCalls)
	}

	// 熔断打开后不再调用引擎
	engineCalls = 0
	total, got, sf, st := cb.execute(eng, fb)
	if engineCalls != 0 {
		t.Fatalf("open state should not call engine, got %d calls", engineCalls)
	}
	if total != 2 || len(got) != 1 || got[0].ID != 99 || !sf || st != "OPEN" {
		t.Fatalf("want OPEN fallback, got st=%s total=%d sf=%v results=%v", st, total, sf, got)
	}
}

func TestCircuitBreakerSuccessClosed(t *testing.T) {
	cb := newCircuitBreaker(time.Hour, 0.5, 5, time.Second, 1)
	total, _, sf, st := cb.execute(
		func() (int, []Video, error) { return 1, []Video{{ID: 1}}, nil },
		func() (int, []Video) { return 0, nil },
	)
	if total != 1 || sf || st != "CLOSED" {
		t.Fatalf("got total=%d sf=%v st=%s", total, sf, st)
	}
}
