package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/northboundev/copyquay/internal/clip"
)

type fakeClipboard struct {
	mu    sync.Mutex
	text  string
	image []byte
	err   error
}

func (f *fakeClipboard) Read() (Content, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return Content{text: f.text, image: f.image}, f.err
}

func (f *fakeClipboard) Write(content Content) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.text, f.image = content.text, content.image
	return nil
}

func sample(id, text, node string, createdAt time.Time) clip.Clip {
	return clip.Clip{
		ID: id, Kind: "text", Text: text, SHA256: clip.Hash([]byte(text)),
		Source: clip.Source{Node: node}, CreatedAt: createdAt, Delivered: []string{},
	}
}

func TestAgentDoesNotOverwriteNewerLocalClipboard(t *testing.T) {
	cb := &fakeClipboard{text: "initial"}
	state := syncState{clipboard: cb, send: true}
	now := time.Now()
	if err := state.observe(now); err != nil {
		t.Fatal(err)
	}
	_ = cb.Write(Content{text: "latest local"})
	u := update{node: "local", clip: sample("1", "stale remote", "other", now.Add(time.Hour)), receivedAt: now}
	applied, err := state.apply(u, now.Add(time.Second))
	if err != nil || applied {
		t.Fatal("stale clip should not apply, even before the next poll")
	}
	if current, _ := cb.Read(); current.text != "latest local" || state.pending.text != current.text {
		t.Fatal("local change was lost")
	}
	u.clip = sample("2", "latest remote", "other", now.Add(2*time.Hour))
	u.receivedAt = now.Add(2 * time.Second)
	applied, err = state.apply(u, now.Add(3*time.Second))
	if err != nil || !applied {
		t.Fatal("newer remote clip was not applied")
	}
	if current, _ := cb.Read(); current.text != "latest remote" || !state.pending.empty() {
		t.Fatal("remote clip did not replace the stale queue")
	}
}

func TestAgentSkipsInvalidRemoteText(t *testing.T) {
	cb := &fakeClipboard{text: "initial"}
	state := syncState{clipboard: cb}
	now := time.Now()
	for _, text := range []string{"", "synthetic\x00text", "synthetic\xfftext", strings.Repeat("a", clip.MaxText+1)} {
		u := update{node: "local", clip: sample("1", text, "other", now), receivedAt: now}
		if applied, err := state.apply(u, now); err != nil || applied {
			t.Fatalf("invalid text was not skipped: applied=%v, err=%v", applied, err)
		}
	}
	if current, _ := cb.Read(); current.text != "initial" {
		t.Fatal("invalid text overwrote the clipboard")
	}
	if _, ok := decodeClip([]byte("{\"kind\":\"text\",\"text\":\"\xff\"}")); ok {
		t.Fatal("invalid UTF-8 was accepted from the hub")
	}
}

func TestAgentAppliesRemoteWhenClipboardHasNoReadableText(t *testing.T) {
	for _, readErr := range []error{nil, errors.New("synthetic read failure")} {
		cb := &fakeClipboard{text: "initial"}
		state := syncState{clipboard: cb, send: true}
		now := time.Now()
		if err := state.observe(now); err != nil {
			t.Fatal(err)
		}
		cb.text, cb.err = "", readErr
		item := sample("remote", "incoming synthetic text", "other", now.Add(-time.Hour))
		u := update{node: "local", clip: item, receivedAt: now}
		if applied, err := state.apply(u, now.Add(time.Second)); err != nil || !applied {
			t.Fatalf("remote clip was skipped with read error %v: applied=%v, err=%v", readErr, applied, err)
		}
		if cb.text != item.Text || !state.pending.empty() {
			t.Fatal("remote text was not applied or was queued for sending")
		}
	}
}

func TestAgentClearsPendingWhenLocalTextCannotBeSent(t *testing.T) {
	for _, test := range []struct {
		text string
		err  error
	}{
		{},
		{text: "synthetic\x00text"},
		{text: "synthetic\xfftext"},
		{text: strings.Repeat("a", clip.MaxText+1)},
		{err: errLargeClipboard},
		{err: errSensitiveClipboard},
	} {
		cb := &fakeClipboard{text: "initial"}
		state := syncState{clipboard: cb, send: true, pending: Content{text: "waiting to retry"}}
		now := time.Now()
		if err := state.observe(now); err != nil {
			t.Fatal(err)
		}
		cb.text, cb.err = test.text, test.err
		if err := state.observe(now.Add(time.Second)); err != nil || !state.pending.empty() {
			t.Fatalf("pending text was not cleared: err=%v", err)
		}
	}
}

func TestAgentSyncDoesNotEchoAppliedClip(t *testing.T) {
	cb := &fakeClipboard{text: "initial"}
	stream := make(chan clip.Clip, 2)
	ready := make(chan struct{})
	acks := make(chan string, 2)
	sends := make(chan string, 2)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(clip.Source{Node: "local"})
	})
	// This hub clock is deliberately ahead of the agent's wall clock.
	historical := sample("historical", "previous synthetic text", "other", time.Now().Add(time.Hour))
	mux.HandleFunc("GET /api/clips", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]clip.Clip{historical})
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, ": connected\n\n")
		w.(http.Flusher).Flush()
		close(ready)
		for {
			select {
			case c := <-stream:
				data, _ := json.Marshal(c)
				_, _ = fmt.Fprintf(w, "event: clip\ndata: %s\n\n", data)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	})
	mux.HandleFunc("POST /api/clips", func(w http.ResponseWriter, r *http.Request) {
		var sent clip.Clip
		_ = json.NewDecoder(r.Body).Decode(&sent)
		sends <- sent.Text
		w.WriteHeader(201)
	})
	mux.HandleFunc("POST /api/clips/{id}/ack", func(w http.ResponseWriter, r *http.Request) {
		acks <- r.PathValue("id")
		w.WriteHeader(204)
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	client, err := NewClient(server.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	client.http = server.Client()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, client, cb, Options{Send: true, Receive: true, NoDefaultIgnores: true}) }()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("agent never subscribed")
	}

	if text, _ := cb.Read(); text.text != "initial" {
		t.Fatal("history overwrote the clipboard at startup")
	}
	remote := sample("remote", "received synthetic text", "other", historical.CreatedAt.Add(time.Second))
	stream <- historical
	stream <- remote
	select {
	case id := <-acks:
		if text, _ := cb.Read(); id != remote.ID || text.text != remote.Text {
			t.Fatalf("incorrect applied clip: %q, %q", id, text.text)
		}
	case <-ctx.Done():
		t.Fatal("agent did not acknowledge the received clip")
	}
	stream <- remote // the hub broadcasts a delivery update with the same timestamp
	select {
	case text := <-sends:
		t.Fatalf("agent echoed remote clip: %q", text)
	case id := <-acks:
		t.Fatalf("agent acknowledged duplicate event: %q", id)
	case <-time.After(750 * time.Millisecond):
	}

	_ = cb.Write(Content{text: "new local text"})
	select {
	case text := <-sends:
		if text != "new local text" {
			t.Fatalf("agent sent %q", text)
		}
	case <-ctx.Done():
		t.Fatal("agent did not send the local clipboard")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestLatestClipSkipsUnknownKindsButKeepsWebP(t *testing.T) {
	now := time.Now()
	want := sample("text", "synthetic history", "other", now)
	items := make([]clip.Clip, 51)
	for i := range items[:50] {
		items[i] = clip.Clip{ID: fmt.Sprint(i), Kind: "synthetic-kind", CreatedAt: now.Add(time.Second)}
	}
	items[50] = want
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/clips" || r.URL.Query().Get("limit") != "2147483647" {
			t.Errorf("unexpected list URL: %s", r.URL)
			http.Error(w, "unexpected URL", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(items)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	client.http = server.Client()
	got, err := client.latestClip(context.Background())
	if err != nil || got.ID != want.ID {
		t.Fatalf("latest text = %q, err = %v", got.ID, err)
	}
	webp := clip.Clip{ID: "webp", Kind: "image", MIME: "image/webp", CreatedAt: now.Add(2 * time.Second)}
	items = append([]clip.Clip{webp}, items...)
	if got, err := client.latestClip(context.Background()); err != nil || got.ID != "webp" {
		t.Fatalf("a newer WebP clip was skipped: %q, %v", got.ID, err)
	}
}

func TestClientBoundsHubResponses(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"node":%q}`, strings.Repeat("a", identityLimit))
	})
	mux.HandleFunc("GET /api/clips", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `[{"kind":"image","unused":%q}]`, strings.Repeat("a", itemLimit))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	client, err := NewClient(server.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.me(t.Context()); err == nil {
		t.Fatal("oversized identity was accepted")
	}
	if _, err := client.latestClip(t.Context()); err == nil {
		t.Fatal("oversized history item was accepted")
	}
}

func TestSubscriptionBoundsEvents(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"node":"local"}`)
	})
	mux.HandleFunc("GET /api/clips", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `[]`)
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "event: clip\ndata: %s\n\n", strings.Repeat("a", itemLimit+16))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	client, err := NewClient(server.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	updates := make(chan update, 4)
	initialized := false
	if err := client.subscribe(t.Context(), updates, &initialized, true); err == nil || !strings.Contains(err.Error(), "event limit") {
		t.Fatalf("expected bounded event stream error, got %v", err)
	}
	if len(updates) != 3 {
		t.Fatal("oversized event was delivered beyond the startup snapshots")
	}
}

func TestBackoffStopsAtThirtySeconds(t *testing.T) {
	var delay time.Duration
	for _, seconds := range []int{1, 2, 4, 8, 16, 30, 30} {
		delay = nextDelay(delay)
		if delay != time.Duration(seconds)*time.Second {
			t.Fatalf("got %s, expected %ds", delay, seconds)
		}
	}
}
