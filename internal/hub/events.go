package hub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

type event struct {
	name string
	data []byte
}

type events struct {
	mu          sync.Mutex
	subscribers map[chan event]struct{}
}

func (e *events) subscribe() (chan event, func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ch := make(chan event, 8)
	e.subscribers[ch] = struct{}{}
	return ch, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		delete(e.subscribers, ch)
	}
}

func (e *events) publish(name string, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for ch := range e.subscribers {
		select {
		case ch <- event{name, data}:
		default:
			// A lagging client reconnects and reloads the current snapshot.
			delete(e.subscribers, ch)
			close(ch)
		}
	}
}

func (h *Hub) streamEvents(w http.ResponseWriter, r *http.Request) {
	node := identity(r).Node
	ch, unsubscribe := h.events.subscribe()
	defer unsubscribe()
	w.Header().Set("Content-Type", "text/event-stream")
	controller := http.NewResponseController(w)
	send := func(message string) bool {
		_ = controller.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_, err := fmt.Fprint(w, message)
		if err != nil || controller.Flush() != nil {
			return false
		}
		h.noteRequest(node, false)
		return true
	}
	// The flushed headers are the client's subscription barrier.
	if !send(": connected\n\n") {
		return
	}
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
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
