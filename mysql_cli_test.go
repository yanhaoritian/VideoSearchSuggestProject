package main

import "testing"

func TestParseTagsCSV(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{in: "a,b,c", want: []string{"a", "b", "c"}},
		{in: " a, b , , c ", want: []string{"a", "b", "c"}},
		{in: "", want: nil},
		{in: " \t ", want: nil},
		{in: "\\N", want: nil},
		{in: "NULL", want: nil},
		{in: "a,\\N,,NULL,b", want: []string{"a", "b"}},
	}

	for _, tc := range cases {
		got := parseTagsCSV(tc.in)
		if len(got) != len(tc.want) {
			t.Fatalf("in=%q got=%v want=%v", tc.in, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("in=%q got=%v want=%v", tc.in, got, tc.want)
			}
		}
	}
}

func TestParseMySQLVideoRowWithURLs(t *testing.T) {
	row := []string{
		"1001",
		"2026-03-20 10:11:12",
		"城市夜景航拍",
		"作者A",
		"航拍,城市,夜景",
		"120",
		"8",
		"3",
		"https://cdn.example.com/v/1001.mp4",
		"https://cdn.example.com/c/1001.jpg",
		"pexels",
		"pexels_1001",
	}
	v, p, err := parseMySQLVideoRow(row)
	if err != nil {
		t.Fatalf("parse row err: %v", err)
	}
	if v.ID != 1001 || v.VideoURL == "" || v.CoverURL == "" || v.Source != "pexels" || v.SourceVideoID != "pexels_1001" {
		t.Fatalf("unexpected video parsed: %+v", v)
	}
	if p.ID != 1001 || p.UpdatedAt.IsZero() {
		t.Fatalf("unexpected cursor parsed: %+v", p)
	}
}

