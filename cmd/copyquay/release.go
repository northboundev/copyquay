//go:build !dev

package main

import (
	"context"
	"flag"
)

type devOptions struct{}

func (devOptions) register(*flag.FlagSet) {}

func (devOptions) run(context.Context, serveFlags) (bool, error) { return false, nil }

func permitsHTTP(string) bool { return false }
