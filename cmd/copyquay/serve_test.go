package main

import (
	"strings"
	"testing"

	"github.com/northboundev/copyquay/internal/hub"
	"tailscale.com/feature/buildfeatures"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/types/views"
)

func TestConfigureTailnet(t *testing.T) {
	const owner = "owner@example.test"
	status := &ipnstate.Status{
		Self: &ipnstate.PeerStatus{DNSName: "copyquay.tail.example.ts.net.", UserID: 1},
		User: map[tailcfg.UserID]tailcfg.UserProfile{1: {LoginName: owner}},
	}
	var config hub.Config
	if err := configureTailnet(&config, status); err != nil {
		t.Fatal(err)
	}
	if config.Owner != owner || config.Host != "copyquay.tail.example.ts.net" {
		t.Fatalf("unexpected owner or host: %+v", config)
	}
	tags := views.SliceOf([]string{"tag:hub"})
	status.Self.Tags = &tags
	if err := configureTailnet(&hub.Config{}, status); err == nil || !strings.Contains(err.Error(), "--allow or --allow-tailnet") {
		t.Fatalf("tagged hub did not require explicit access: %v", err)
	}
	for _, args := range [][]string{{"--allow", "tag:hub"}, {"--allow-tailnet"}} {
		opts, _, err := parseServe(args)
		if err != nil {
			t.Fatal(err)
		}
		if err := configureTailnet(&opts.hub, status); err != nil || opts.hub.Owner != "" {
			t.Fatalf("tagged hub with explicit access failed: %+v, %v", opts.hub, err)
		}
	}
}

func TestHardenedBuild(t *testing.T) {
	if hardenedBuild != (!buildfeatures.HasLogTail && !buildfeatures.HasPeerAPIServer) {
		t.Fatal("build status disagrees with the linked Tailscale features")
	}
}
