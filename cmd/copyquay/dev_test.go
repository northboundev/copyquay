//go:build dev

package main

import (
	"context"
	"testing"
)

func TestDevListenerRejectsNonLoopback(t *testing.T) {
	options, dev, err := parseServe([]string{"--dev-listen", "0.0.0.0:0"})
	if err != nil {
		t.Fatal(err)
	}
	handled, err := dev.run(context.Background(), options)
	if !handled || err == nil {
		t.Fatal("non-loopback listener was not rejected")
	}
}
