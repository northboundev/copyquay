//go:build dev

package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"

	"github.com/northboundev/copyquay/internal/clip"
	"github.com/northboundev/copyquay/internal/hub"
)

type devOptions struct {
	listen string
}

func (d *devOptions) register(flags *flag.FlagSet) {
	flags.StringVar(&d.listen, "dev-listen", "", "Serve with fake identities on a loopback address")
}

func isLoopback(host string) bool {
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}

func permitsHTTP(rawURL string) bool {
	u, err := url.Parse(rawURL)
	return err == nil && (isLoopback(u.Hostname()) || u.Hostname() == "localhost")
}

type devNodeKey struct{}

const devOwner = "dev"

type devNetwork struct {
	mu    sync.Mutex
	nodes map[string]struct{}
}

func (d *devNetwork) Identify(ctx context.Context, _ string) (hub.Identity, error) {
	node, _ := ctx.Value(devNodeKey{}).(string)
	d.mu.Lock()
	d.nodes[node] = struct{}{}
	d.mu.Unlock()
	return hub.Identity{Source: clip.Source{Node: node, OS: "dev"}, User: devOwner}, nil
}

func (d *devNetwork) Devices(context.Context) ([]hub.Device, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	devices := make([]hub.Device, 0, len(d.nodes))
	for node := range d.nodes {
		devices = append(devices, hub.Device{Name: node, OS: "dev", Online: true, User: devOwner})
	}
	return devices, nil
}

func (d devOptions) run(ctx context.Context, options serveFlags) (bool, error) {
	if d.listen == "" {
		return false, nil
	}
	host, _, err := net.SplitHostPort(d.listen)
	if err != nil || !isLoopback(host) {
		return true, fmt.Errorf("--dev-listen requires a loopback IP and port")
	}
	listener, err := net.Listen("tcp", d.listen)
	if err != nil {
		return true, fmt.Errorf("start dev listener: %w", err)
	}
	wrap := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host, _, err := net.SplitHostPort(r.Host)
			if err != nil {
				host = r.Host
			}
			if !isLoopback(host) && host != "localhost" {
				http.Error(w, "Loopback host required.", http.StatusForbidden)
				return
			}
			node := strings.TrimSpace(r.Header.Get("X-Dev-Node"))
			if node == "" {
				node = "dev-browser"
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), devNodeKey{}, node)))
		})
	}
	log.Print("Copyquay dev is ready at http://" + listener.Addr().String())
	options.hub.Owner = devOwner
	return true, serveHTTP(ctx, listener, options, &devNetwork{nodes: make(map[string]struct{})}, wrap)
}
