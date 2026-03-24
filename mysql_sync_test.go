package main

import (
	"testing"
	"time"
)

func TestMySQLCursorWhereClause(t *testing.T) {
	p := mysqlCursorPoint{
		UpdatedAt: time.Date(2020, 1, 2, 3, 4, 5, 123456000, time.UTC),
		ID:        99,
	}
	wantInc := "(updated_at > '2020-01-02 03:04:05.123456' OR (updated_at = '2020-01-02 03:04:05.123456' AND id > 99))"
	if got := mysqlCursorIncrementalWhereClause(p); got != wantInc {
		t.Fatalf("incremental clause:\n got=%q\nwant=%q", got, wantInc)
	}

	wantMax := "(updated_at < '2020-01-02 03:04:05.123456' OR (updated_at = '2020-01-02 03:04:05.123456' AND id <= 99))"
	if got := mysqlCursorMaxWhereClause(p); got != wantMax {
		t.Fatalf("max clause:\n got=%q\nwant=%q", got, wantMax)
	}
}

func TestMySQLCursorWhereClauseZeroBounds(t *testing.T) {
	p := mysqlCursorPoint{UpdatedAt: time.Time{}, ID: 10}
	if got := mysqlCursorIncrementalWhereClause(p); got != "" {
		t.Fatalf("incremental zero cursor should be empty, got=%q", got)
	}
	if got := mysqlCursorMaxWhereClause(p); got != "" {
		t.Fatalf("max zero cursor should be empty, got=%q", got)
	}
}

func TestMySQLCursorWhereClauseIDBoundary(t *testing.T) {
	p := mysqlCursorPoint{
		UpdatedAt: time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC),
		ID:        0,
	}
	wantInc := "(updated_at > '2020-01-02 03:04:05.000000' OR (updated_at = '2020-01-02 03:04:05.000000' AND id > 0))"
	if got := mysqlCursorIncrementalWhereClause(p); got != wantInc {
		t.Fatalf("incremental clause for ID boundary:\n got=%q\nwant=%q", got, wantInc)
	}
	wantMax := "(updated_at < '2020-01-02 03:04:05.000000' OR (updated_at = '2020-01-02 03:04:05.000000' AND id <= 0))"
	if got := mysqlCursorMaxWhereClause(p); got != wantMax {
		t.Fatalf("max clause for ID boundary:\n got=%q\nwant=%q", got, wantMax)
	}
}

