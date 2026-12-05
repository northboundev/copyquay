package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

const (
	maxNodeStreams = 8
	maxStreams     = 256
	heartbeat      = 25 * time.Second
)

type event struct {
	name string
	data []byte
}

type events struct {
	mu          sync.Mutex
	subscribers map[chan event]bool // false while an overflowing stream exits
	byNode      map[string]int
}

func streamKey(id Identity) string {
	if id.nodeID != "" {
		return "id:" + id.nodeID
	}
	return "name:" + id.Node
}

func (e *events) subscribe(node string) (chan event, func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.subscribers) >= maxStreams || e.byNode[node] >= maxNodeStreams {
		return nil, nil
	}
	ch := make(chan event, 8)
	e.subscribers[ch] = true
	e.byNode[node]++
	return ch, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		delete(e.subscribers, ch)
		e.byNode[node]--
		if e.byNode[node] == 0 {
			delete(e.byNode, node)
		}
	}
}

func (e *events) publish(name string, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for ch, active := range e.subscribers {
		if !active {
			continue
		}
		select {
		case ch <- event{name, data}:
		default:
			// A lagging client reconnects and reloads the current snapshot.
			e.subscribers[ch] = false
			close(ch)
		}
	}
}

func (h *Hub) streamEvents(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	key := streamKey(id)
	ch, unsubscribe := h.events.subscribe(key)
	if ch == nil {
		fail(w, http.StatusTooManyRequests, "Too many open event streams. Close another connection and try again.")
		return
	}
	defer unsubscribe()
	w.Header().Set("Content-Type", "text/event-stream")
	controller := http.NewResponseController(w)
	send := func(message string) bool {
		_ = controller.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_, err := fmt.Fprint(w, message)
		if err != nil || controller.Flush() != nil {
			return false
		}
		h.noteRequest(id.Node, false)
		return true
	}
	// The flushed headers are the client's subscription barrier.
	if !send(": connected\n\n") {
		return
	}
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			current, ok := h.identify(ctx, r.RemoteAddr)
			cancel()
			if !ok || streamKey(current) != key {
				return
			}
			id = current
			if !send(": heartbeat\n\n") {
				return
			}
		case event, ok := <-ch:
			if !ok || !send(fmt.Sprintf("event: %s\ndata: %s\n\n", event.name, event.data)) {
				return
			}
		}
	}
}
