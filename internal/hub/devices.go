package hub

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/northboundev/copyquay/internal/clip"
	"tailscale.com/client/local"
	"tailscale.com/ipn/ipnstate"
)

type Identity struct {
	clip.Source
	User   string   `json:"-"`
	Tags   []string `json:"-"`
	nodeID string
}

type Device struct {
	Name        string     `json:"name"`
	OS          string     `json:"os"`
	Online      bool       `json:"online"`
	LastSeen    *time.Time `json:"lastSeen"`
	IsSelf      bool       `json:"isSelf"`
	HasCopyquay bool       `json:"hasCopyquay"`
	User        string     `json:"-"`
	Tags        []string   `json:"-"`
}

type Network interface {
	Identify(context.Context, string) (Identity, error)
	Devices(context.Context) ([]Device, error)
}

type Tailnet struct {
	Client      *local.Client
	MagicSuffix string
}

func (t Tailnet) Identify(ctx context.Context, address string) (Identity, error) {
	who, err := t.Client.WhoIs(ctx, address)
	if err != nil {
		return Identity{}, err
	}
	if who == nil || who.Node == nil {
		return Identity{}, errors.New("WhoIs did not return a node")
	}
	node := who.Node
	name := t.nodeName(node.Name)
	if name == "" || (node.Hostinfo.Valid() && node.Hostinfo.ShareeNode()) {
		return Identity{}, errors.New("node is outside this tailnet")
	}
	id := Identity{Source: clip.Source{Node: name}, Tags: node.Tags, nodeID: string(node.StableID)}
	if node.Hostinfo.Valid() {
		id.OS = node.Hostinfo.OS()
	}
	if who.UserProfile != nil {
		id.User = who.UserProfile.LoginName
	}
	return id, nil
}

func (t Tailnet) Devices(ctx context.Context) ([]Device, error) {
	status, err := t.Client.Status(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]Device, 0, len(status.Peer)+1)
	add := func(peer *ipnstate.PeerStatus) {
		name := t.nodeName(peer.DNSName)
		if name == "" || peer.ShareeNode {
			return
		}
		device := Device{Name: name, OS: peer.OS, Online: peer.Online}
		if peer.IsTagged() {
			device.Tags = peer.Tags.AsSlice()
		} else {
			device.User = status.User[peer.UserID].LoginName
		}
		if !peer.LastSeen.IsZero() {
			device.LastSeen = &peer.LastSeen
		}
		result = append(result, device)
	}
	if status.Self != nil {
		add(status.Self)
	}
	for _, peer := range status.Peer {
		add(peer)
	}
	return result, nil
}

// Only use a short name once the control plane's DNS name identifies a
// member of this tailnet. Shared nodes can have the same short name.
func (t Tailnet) nodeName(dnsName string) string {
	name, suffix, ok := strings.Cut(strings.TrimSuffix(dnsName, "."), ".")
	if !ok || suffix == "" || !strings.EqualFold(suffix, strings.TrimSuffix(t.MagicSuffix, ".")) {
		return ""
	}
	return name
}

func (h *Hub) noteRequest(node string, post bool) (first, permitted bool) {
	h.activity.Lock()
	defer h.activity.Unlock()
	now := time.Now()
	activity := h.seen[node]
	first = now.Sub(activity.lastSeen) >= 24*time.Hour
	activity.lastSeen = now
	if now.Sub(activity.start) >= 10*time.Second {
		activity.start = now
		activity.posts = 0
	}
	permitted = !post || activity.posts < 20
	if post && permitted {
		activity.posts++
	}
	h.seen[node] = activity
	return first, permitted
}

func (h *Hub) deviceSnapshot(ctx context.Context, caller string) ([]Device, error) {
	devices, err := h.network.Devices(ctx)
	if err != nil {
		return nil, err
	}
	visible := make([]Device, 0, len(devices))
	h.activity.Lock()
	defer h.activity.Unlock()
	now := time.Now()
	for _, d := range devices {
		if !h.config.allows(d.Name, d.User, d.Tags) {
			continue
		}
		d.HasCopyquay = now.Sub(h.seen[d.Name].lastSeen) < 24*time.Hour
		d.IsSelf = d.Name == caller
		visible = append(visible, d)
	}
	slices.SortFunc(visible, func(a, b Device) int { return strings.Compare(a.Name, b.Name) })
	return visible, nil
}

func (h *Hub) devices(w http.ResponseWriter, r *http.Request) {
	devices, err := h.deviceSnapshot(r.Context(), identity(r).Node)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "Devices are temporarily unavailable.")
		return
	}
	writeJSON(w, http.StatusOK, devices)
}

// Maintain expires old clips and reports changes to the tailnet device list.
func (h *Hub) Maintain(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var previous string
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.mutations.Lock()
			h.publishDeletes(h.store.Expire())
			h.mutations.Unlock()

			h.activity.Lock()
			for name, activity := range h.seen {
				if time.Since(activity.lastSeen) >= 24*time.Hour {
					delete(h.seen, name)
				}
			}
			h.activity.Unlock()

			statusCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			devices, err := h.deviceSnapshot(statusCtx, "")
			cancel()
			if err != nil {
				continue
			}
			data, err := json.Marshal(devices)
			if err != nil {
				log.Print("could not encode device status")
			} else if string(data) != previous {
				previous = string(data)
				h.events.publish("devices", struct{}{})
			}
		}
	}
}
