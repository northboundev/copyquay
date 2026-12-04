//go:build !dev

package main

import (
	"strings"
	"testing"
)

func TestReleaseRejectsDevListener(t *testing.T) {
	_, _, err := parseServe([]string{"--dev-listen", "127.0.0.1:7477"})
	if err == nil || !strings.Contains(err.Error(), "flag provided but not defined") {
		t.Fatalf("release unexpectedly recognizes the dev listener: %v", err)
	}
	if permitsHTTP("http://127.0.0.1:7477") {
		t.Fatal("release unexpectedly allows plain HTTP for agents")
	}
}
