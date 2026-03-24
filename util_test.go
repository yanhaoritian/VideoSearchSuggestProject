package main

import "testing"

func TestMinInt(t *testing.T) {
	if minInt(3, 5) != 3 || minInt(5, 3) != 3 {
		t.Fail()
	}
}

func TestMinFloat(t *testing.T) {
	if minFloat(1.5, 2.0) != 1.5 {
		t.Fail()
	}
}
