// Package hub serves the clipboard API and PWA to authenticated tailnet peers.
package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/northboundev/copyquay/internal/clip"
)

type nodeActivity struct {
	lastSeen time.Time
	start    time.Time
	posts    int
}

type Config struct {
	Owner        string
	Host         string
	Allow        []string
	AllowTailnet bool
	MaxImage     int64
}

type Hub struct {
	network     Network
	store       *clip.Store
	config      Config
	uploads     chan struct{}
	events      events
	mutations   sync.Mutex // publish mutations in store order
	activity    sync.Mutex
	seen        map[string]nodeActivity
	handler     http.Handler
	origins     http.CrossOriginProtection
	pauseMu     sync.Mutex
	pausedUntil time.Time
	pauseTimer  *time.Timer
}

func New(network Network, store *clip.Store, config Config, shell http.Handler) *Hub {
	h := &Hub{
		network: network, store: store, config: config,
		uploads: make(chan struct{}, 4),
		events:  events{subscribers: make(map[chan event]bool), byNode: make(map[string]int)},
		seen:    make(map[string]nodeActivity),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, identity(r).Source)
	})
	mux.HandleFunc("GET /api/clips", h.list)
	mux.HandleFunc("GET /api/clips/latest", h.latest)
	mux.HandleFunc("POST /api/clips", h.limitUploads(h.post))
	mux.HandleFunc("GET /api/clips/{id}/blob", h.blob)
	mux.HandleFunc("POST /api/clips/{id}/pin", withoutBody(h.pin))
	mux.HandleFunc("DELETE /api/clips/{id}/pin", withoutBody(h.pin))
	mux.HandleFunc("DELETE /api/clips/{id}", withoutBody(h.delete))
	mux.HandleFunc("POST /api/clips/{id}/ack", withoutBody(h.ack))
	mux.HandleFunc("GET /api/devices", h.devices)
	mux.HandleFunc("GET /api/events", h.streamEvents)
	mux.HandleFunc("GET /api/pause", h.getPause)
	mux.HandleFunc("PUT /api/pause", h.putPause)
	mux.HandleFunc("DELETE /api/pause", withoutBody(h.deletePause))
	mux.HandleFunc("POST /share", h.limitUploads(h.share))
	mux.Handle("GET /", shell)
	h.handler = mux
	return h
}

type identityKey struct{}

func identity(r *http.Request) Identity {
	return r.Context().Value(identityKey{}).(Identity)
}

func (c Config) allows(node, user string, tags []string) bool {
	if node == "" {
		return false
	}
	if c.AllowTailnet {
		return true
	}
	if len(c.Allow) == 0 {
		return len(tags) == 0 && c.Owner != "" && strings.EqualFold(user, c.Owner)
	}
	for _, selector := range c.Allow {
		if strings.HasPrefix(selector, "tag:") {
			if slices.Contains(tags, selector) {
				return true
			}
			continue
		}
		if strings.EqualFold(selector, node) || (len(tags) == 0 && strings.EqualFold(selector, user)) {
			return true
		}
	}
	return false
}

func (h *Hub) identify(ctx context.Context, address string) (Identity, bool) {
	id, err := h.network.Identify(ctx, address)
	return id, err == nil && h.config.allows(id.Node, id.User, id.Tags)
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/events" {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
	}
	headers := w.Header()
	headers.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' blob: data:; style-src 'self'; font-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'; object-src 'none'")
	headers.Set("X-Content-Type-Options", "nosniff")
	headers.Set("Referrer-Policy", "no-referrer")
	headers.Set("Cache-Control", "no-store")
	host := strings.TrimSuffix(strings.TrimSuffix(r.Host, ":443"), ".")
	if h.config.Host != "" && !strings.EqualFold(host, h.config.Host) {
		fail(w, http.StatusMisdirectedRequest, "Use the hub's MagicDNS name to access Copyquay.")
		return
	}
	if err := h.origins.Check(r); err != nil {
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	id, ok := h.identify(r.Context(), r.RemoteAddr)
	if !ok {
		fail(w, http.StatusForbidden, "This device cannot access Copyquay.")
		return
	}
	first, permitted := h.noteRequest(id.Node, r.Method == http.MethodPost)
	if first {
		h.events.publish("devices", struct{}{})
	}
	if !permitted {
		fail(w, http.StatusTooManyRequests, "Too many requests. Try again in a few seconds.")
		return
	}
	h.handler.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey{}, id)))
}

func withoutBody(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			fail(w, http.StatusBadRequest, "This request must have an empty body.")
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func fail(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func (h *Hub) list(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if value := r.URL.Query().Get("limit"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n <= 0 {
			fail(w, http.StatusBadRequest, "Limit must be a positive integer.")
			return
		}
		limit = n
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := io.WriteString(w, "["); err != nil {
		return
	}
	encoder := json.NewEncoder(w)
	for i, item := range h.store.List(limit) {
		if i != 0 {
			if _, err := io.WriteString(w, ","); err != nil {
				return
			}
		}
		if err := encoder.Encode(item); err != nil {
			return
		}
	}
	_, _ = io.WriteString(w, "]")
}

func (h *Hub) publishDeletes(ids []string) {
	for _, id := range ids {
		h.events.publish("delete", map[string]string{"id": id})
	}
}

func (h *Hub) add(r *http.Request, kind, mime string, data []byte) (clip.Clip, error) {
	h.mutations.Lock()
	defer h.mutations.Unlock()
	c, changed, removed, err := h.store.Add(kind, mime, data, identity(r).Source)
	h.publishDeletes(removed)
	if changed {
		log.Printf("clip id=%s kind=%s size=%d node=%q", c.ID, c.Kind, c.Size, c.Source.Node)
		h.events.publish("clip", c)
	}
	return c, err
}

// latestContent selects the clip and its bytes together. Blob returns immutable
// data, so the response can be written after releasing the mutation lock.
func (h *Hub) latestContent() (id, mime string, body io.ReadSeeker) {
	h.mutations.Lock()
	defer h.mutations.Unlock()
	for {
		items := h.store.List(1)
		if len(items) == 0 {
			return "", "", nil
		}
		item := items[0]
		switch item.Kind {
		case "text":
			return item.ID, "text/plain; charset=utf-8", strings.NewReader(item.Text)
		case "image":
			if data, mime, ok := h.store.Blob(item.ID); ok {
				return item.ID, mime, bytes.NewReader(data)
			}
		default:
			return "", "", nil
		}
		// An image can cross its TTL between List and Blob. Try the next live clip.
	}
}

func (h *Hub) latest(w http.ResponseWriter, r *http.Request) {
	id, mime, body := h.latestContent()
	if body == nil {
		if r.Header.Get("If-Match") != "" {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Copyquay-Clip-Id", id)
	// Shortcuts reads the ID with HEAD before GET. If-Match keeps those
	// requests tied to the same clip even while other devices are sending.
	w.Header().Set("ETag", strconv.Quote(id))
	http.ServeContent(w, r, "", time.Time{}, body)
}

func (h *Hub) blob(w http.ResponseWriter, r *http.Request) {
	data, mime, ok := h.store.Blob(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusNotFound, "That image is no longer available.")
		return
	}
	w.Header().Set("Content-Type", mime)
	_, _ = w.Write(data)
}

func (h *Hub) pin(w http.ResponseWriter, r *http.Request) {
	h.mutations.Lock()
	c, removed, err := h.store.Pin(r.PathValue("id"), r.Method == http.MethodPost)
	if err == nil {
		h.events.publish("pin", c)
		h.publishDeletes(removed)
	}
	h.mutations.Unlock()
	if err != nil {
		status := http.StatusNotFound
		if err == clip.ErrPinLimit {
			status = http.StatusConflict
		}
		fail(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (h *Hub) delete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.mutations.Lock()
	ok := h.store.Delete(id)
	if ok {
		h.publishDeletes([]string{id})
	}
	h.mutations.Unlock()
	if !ok {
		fail(w, http.StatusNotFound, "That clip is no longer available.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Hub) ack(w http.ResponseWriter, r *http.Request) {
	h.mutations.Lock()
	c, ok, changed := h.store.Ack(r.PathValue("id"), identity(r).Node)
	if changed {
		h.events.publish("clip", c)
	}
	h.mutations.Unlock()
	if !ok {
		fail(w, http.StatusNotFound, "That clip is no longer available.")
		return
	}
	writeJSON(w, http.StatusOK, c)
}
