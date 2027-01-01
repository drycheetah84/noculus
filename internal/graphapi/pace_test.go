package graphapi

import (
	"testing"
	"time"
)

func TestPace(t *testing.T) {
	var p pace
	now := time.Now()
	for i := range paceMost {
		if !p.allow("a", now.Add(time.Duration(i)*time.Second)) {
			t.Fatal(i)
		}
	}
	if p.allow("a", now.Add(paceMost*time.Second)) || !p.allow("b", now) {
		t.Fatal("no limit, or one for all")
	}
	if !p.allow("a", now.Add(paceTime+time.Second)) {
		t.Fatal("never again")
	}
}
