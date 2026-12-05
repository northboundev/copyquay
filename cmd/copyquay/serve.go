package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/northboundev/copyquay/internal/clip"
	"github.com/northboundev/copyquay/internal/hub"
	"github.com/northboundev/copyquay/web"
	"tailscale.com/tsnet"
)

type serveFlags struct {
	hostname string
	stateDir string
	maxClips int
	maxBytes int64
	ttl      time.Duration
	maxImage int64
	allow    []string
}

func parseServe(args []string) (serveFlags, devOptions, error) {
	var options serveFlags
	var dev devOptions
	configDir, _ := os.UserConfigDir()
	defaultDir := ""
	if configDir != "" {
		defaultDir = filepath.Join(configDir, "copyquay")
	}
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.StringVar(&options.hostname, "hostname", "copyquay", "Tailnet node hostname")
	flags.StringVar(&options.stateDir, "state-dir", defaultDir, "Directory for Tailscale state")
	flags.IntVar(&options.maxClips, "max-clips", 50, "Maximum number of unpinned clips")
	flags.Int64Var(&options.maxBytes, "max-bytes", clip.DefaultMaxBytes, "Maximum total size of stored clipboard items in bytes")
	flags.DurationVar(&options.ttl, "ttl", 24*time.Hour, "How long to keep unpinned clips")
	flags.Int64Var(&options.maxImage, "max-image", 10<<20, "Maximum image size in bytes")
	flags.Func("allow", "Allow a node name, tag, or user login (repeatable)", func(value string) error {
		value = strings.TrimSpace(value)
		if value == "" {
			return errors.New("empty allowlist selector")
		}
		options.allow = append(options.allow, value)
		return nil
	})
	dev.register(flags)
	if err := flags.Parse(args); err != nil {
		return options, dev, err
	}
	if flags.NArg() != 0 || options.hostname == "" || options.maxClips <= 0 || options.maxBytes <= 0 ||
		options.ttl <= 0 || options.maxImage <= 0 || options.maxImage > (1<<62) {
		return options, dev, errors.New("provide a hostname and positive clip, storage, image and TTL limits")
	}
	return options, dev, nil
}

func runServe(ctx context.Context, args []string) error {
	options, dev, err := parseServe(args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	if handled, err := dev.run(ctx, options); handled {
		return err
	}
	if options.stateDir == "" {
		return errors.New("user configuration directory unavailable; specify --state-dir")
	}
	if err := os.MkdirAll(options.stateDir, 0700); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}
	node := &tsnet.Server{
		Hostname: options.hostname, Dir: options.stateDir,
		UserLogf: log.Printf, Logf: func(string, ...any) {},
	}
	defer node.Close()
	status, err := node.Up(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("start Tailscale node: %w", err)
	}
	if status.Self == nil || status.Self.DNSName == "" ||
		status.CurrentTailnet == nil || status.CurrentTailnet.MagicDNSSuffix == "" {
		return errors.New("enable MagicDNS and HTTPS certificates in the tailnet settings")
	}
	client, err := node.LocalClient()
	if err != nil {
		return fmt.Errorf("connect to Tailscale LocalAPI: %w", err)
	}
	listener, err := node.ListenTLS("tcp", ":443")
	if err != nil {
		return fmt.Errorf("start tailnet HTTPS listener (enable MagicDNS and HTTPS certificates): %w", err)
	}
	log.Print("Copyquay is ready at https://" + strings.TrimSuffix(status.Self.DNSName, "."))
	network := hub.Tailnet{Client: client, MagicSuffix: status.CurrentTailnet.MagicDNSSuffix}
	return serveHTTP(ctx, listener, options, network, nil)
}

func serveHTTP(ctx context.Context, listener net.Listener, options serveFlags, network hub.Network, wrap func(http.Handler) http.Handler) error {
	h := hub.New(network, clip.NewStore(options.maxClips, options.ttl, options.maxBytes), options.allow, options.maxImage, web.Handler())
	go h.Maintain(ctx)
	var handler http.Handler = h
	if wrap != nil {
		handler = wrap(handler)
	}
	server := &http.Server{
		Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		IdleTimeout: 90 * time.Second, MaxHeaderBytes: 16 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}
