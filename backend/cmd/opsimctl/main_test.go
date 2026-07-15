package main

import (
	"reflect"
	"testing"
)

func TestRunningSubset(t *testing.T) {
	got := runningSubset([]string{"api", "web", "ghost"}, []string{"api", "web", "postgres"})
	if !reflect.DeepEqual(got, []string{"api", "web"}) {
		t.Fatalf("got %v, want [api web] (ghost is not a real service)", got)
	}
}
