package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/northboundev/copyquay/internal/clip"
)

func syntheticImage(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(1, 0, c)
	data, err := encodePNG(img)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAgentUploadsImageAndSkipsImageEcho(t *testing.T) {
	local := syntheticImage(t, color.NRGBA{R: 80, A: 255})
	var remote bytes.Buffer
	if err := jpeg.Encode(&remote, image.NewGray(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	post := make(chan []byte, 2)
	ack := make(chan string, 2)
	stream := make(chan []byte, 1)
	ready := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"node":"local"}`)
	})
	mux.HandleFunc("GET /api/clips", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `[]`)
	})
	mux.HandleFunc("GET /api/pause", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"pausedUntil":null}`)
		close(ready)
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, ": connected\n\n")
		w.(http.Flusher).Flush()
		select {
		case event := <-stream:
			_, _ = w.Write(event)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case <-r.Context().Done():
		}
	})
	mux.HandleFunc("POST /api/clips", func(w http.ResponseWriter, r *http.Request) {
		form, err := r.MultipartReader()
		if err != nil {
			t.Error("upload was not multipart")
			w.WriteHeader(400)
			return
		}
		part, err := form.NextPart()
		if err != nil || part.FormName() != "image" || part.Header.Get("Content-Type") != "image/png" {
			t.Error("upload did not contain a PNG image part")
			w.WriteHeader(400)
			return
		}
		data, err := readImage(part)
		if err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		post <- data
		w.WriteHeader(201)
	})
	mux.HandleFunc("GET /api/clips/synthetic-image/blob", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(remote.Bytes())
	})
	mux.HandleFunc("POST /api/clips/{id}/ack", func(w http.ResponseWriter, r *http.Request) {
		ack <- r.PathValue("id")
		w.WriteHeader(204)
	})

	cb := &fakeClipboard{text: "initial"}
	startAgent(t, mux, cb, Options{Send: true, Receive: true, NoDefaultIgnores: true})
	select {
	case <-ready:
	case <-time.After(4 * time.Second):
		t.Fatal("agent did not connect")
	}
	// Changes made before the agent knows the pause state are not sent.
	time.Sleep(300 * time.Millisecond)
	_ = cb.Write(Content{image: local})
	select {
	case got := <-post:
		if !bytes.Equal(got, local) {
			t.Fatal("multipart body did not preserve the local PNG")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("no image upload")
	}
	data, _ := json.Marshal(clip.Clip{
		ID: "synthetic-image", Kind: "image", MIME: "image/jpeg", CreatedAt: time.Now(),
		Source: clip.Source{Node: "other"}, Size: remote.Len(), SHA256: clip.Hash(remote.Bytes()),
	})
	stream <- []byte(fmt.Sprintf("event: clip\ndata: %s\n\n", data))
	select {
	case id := <-ack:
		got, _ := cb.Read()
		format, err := inspectImage(got.image)
		if id != "synthetic-image" || got.text != "" || format != "png" || err != nil {
			t.Fatal("remote JPEG was not written as PNG")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("no remote image acknowledgement")
	}
	select {
	case <-post:
		t.Fatal("agent echoed the remote image")
	case <-time.After(750 * time.Millisecond):
	}
}

func TestSendOnlyAgentResumesOnlyWhenHubSaysSo(t *testing.T) {
	const frozen = "copied during pause"
	const next = "copied after pause"
	snapshot := make(chan struct{})
	sends := make(chan string, 2)
	var mu sync.Mutex
	fetches := 0
	resumed := false
	mux := http.NewServeMux()
	until := time.Now().Add(-time.Hour) // the local clock already considers it over
	mux.HandleFunc("GET /api/pause", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		fetches++
		if resumed {
			_, _ = fmt.Fprint(w, `{"pausedUntil":null}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]time.Time{"pausedUntil": until.UTC()})
		if fetches == 1 {
			close(snapshot)
		}
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, ": connected\n\n")
		w.(http.Flusher).Flush()
		// No resume event. The agent has to ask the hub again.
		<-r.Context().Done()
	})
	mux.HandleFunc("POST /api/clips", func(w http.ResponseWriter, r *http.Request) {
		var item clip.Clip
		_ = json.NewDecoder(r.Body).Decode(&item)
		sends <- item.Text
		w.WriteHeader(201)
	})

	cb := &fakeClipboard{text: "initial"}
	startAgent(t, mux, cb, Options{Send: true, NoDefaultIgnores: true})
	select {
	case <-snapshot:
	case <-time.After(4 * time.Second):
		t.Fatal("send-only agent did not fetch pause state")
	}
	_ = cb.Write(Content{text: frozen})
	// A pausedUntil in the past still means paused until the hub says null.
	select {
	case got := <-sends:
		t.Fatalf("agent uploaded during a pause the hub still reports: %q", got)
	case <-time.After(2500 * time.Millisecond):
	}
	mu.Lock()
	if fetches < 2 {
		mu.Unlock()
		t.Fatal("agent did not ask the hub again after the local expiry")
	}
	resumed = true
	mu.Unlock()
	deadline := time.After(6 * time.Second)
	for {
		mu.Lock()
		n := fetches
		mu.Unlock()
		_ = cb.Write(Content{text: fmt.Sprintf("%s %d", next, n)})
		select {
		case got := <-sends:
			if got == frozen {
				t.Fatal("agent uploaded the clipboard copied during the pause")
			}
			return
		case <-time.After(700 * time.Millisecond):
		case <-deadline:
			t.Fatal("agent did not resume after the hub reported no pause")
		}
	}
}

func TestPauseEventDiscardsIncomingClipsUntilResume(t *testing.T) {
	mux := http.NewServeMux()
	acks := make(chan string, 2)
	ready := make(chan struct{})
	events := make(chan string, 1)
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"node":"local"}`)
	})
	mux.HandleFunc("GET /api/pause", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"pausedUntil":null}`)
	})
	mux.HandleFunc("GET /api/clips", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `[]`)
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, ": connected\n\n")
		w.(http.Flusher).Flush()
		close(ready)
		for {
			select {
			case event := <-events:
				_, _ = fmt.Fprint(w, event)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	})
	mux.HandleFunc("POST /api/clips/{id}/ack", func(w http.ResponseWriter, r *http.Request) {
		acks <- r.PathValue("id")
		w.WriteHeader(204)
	})
	cb := &fakeClipboard{text: "initial"}
	startAgent(t, mux, cb, Options{Receive: true})
	select {
	case <-ready:
	case <-time.After(4 * time.Second):
		t.Fatal("receive-only agent did not connect")
	}
	now := time.Now()
	frozen, _ := json.Marshal(sample("frozen", "frozen", "other", now))
	resumed, _ := json.Marshal(sample("resumed", "resumed", "other", now.Add(time.Second)))
	events <- fmt.Sprintf("event: pause\ndata: {\"pausedUntil\":%q}\n\nevent: clip\ndata: %s\n\n",
		now.Add(time.Minute).UTC().Format(time.RFC3339), frozen)
	select {
	case <-acks:
		t.Fatal("agent wrote an incoming clip during a pause")
	case <-time.After(200 * time.Millisecond):
	}
	got, _ := cb.Read()
	if got.text != "initial" {
		t.Fatal("paused event replaced local clipboard")
	}
	events <- fmt.Sprintf("event: pause\ndata: {\"pausedUntil\":null}\n\nevent: clip\ndata: %s\n\nevent: clip\ndata: %s\n\n", frozen, resumed)
	select {
	case id := <-acks:
		if id != "resumed" {
			t.Fatalf("agent acknowledged %q after resuming", id)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("agent did not resume after the SSE event")
	}
}

func TestApplicationFilterDiscardsChangeWithoutQueuingIt(t *testing.T) {
	cb := &fakeClipboard{text: "initial"}
	filter := newAppFilter(Options{IgnoreApps: []string{" Synthetic App, ExampleTool ", "app.synthetic"}})
	focused := "BITWARDEN.EXE"
	filter.focus = func() ([]string, error) { return []string{"unrelated", focused}, nil }
	state := syncState{clipboard: cb, send: true, filter: filter}
	_ = state.observe(time.Now())
	for _, name := range []string{"BITWARDEN.EXE", "synthetic app", "app.synthetic", "ExampleTool.exe"} {
		focused = name
		_ = cb.Write(Content{text: name})
		_ = state.observe(time.Now())
		if !state.pending.empty() {
			t.Fatalf("ignored application %q queued a clipboard change", name)
		}
	}
	focused = "permitted"
	_ = state.observe(time.Now())
	if !state.pending.empty() {
		t.Fatal("switching focus retriggered the excluded clipboard")
	}
	state.filter = newAppFilter(Options{NoDefaultIgnores: true, IgnoreApps: []string{"custom"}})
	state.filter.focus = func() ([]string, error) { return []string{"com.bitwarden.desktop"}, nil }
	_ = cb.Write(Content{text: "next"})
	_ = state.observe(time.Now())
	if state.pending.text != "next" {
		t.Fatal("the default list was not disabled")
	}
}

func startAgent(t *testing.T, handler http.Handler, cb Clipboard, opts Options) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, client, cb, opts) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func TestSubscriptionFetchesPauseAgainOnReconnect(t *testing.T) {
	until := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	next := make(chan string, 2)
	next <- fmt.Sprintf(`{"pausedUntil":%q}`, until.Format(time.RFC3339))
	next <- `{"pausedUntil":null}`
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, ": connected\n\n")
	})
	mux.HandleFunc("GET /api/pause", func(w http.ResponseWriter, _ *http.Request) {
		select {
		case body := <-next:
			_, _ = fmt.Fprint(w, body)
		default:
			w.WriteHeader(500)
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	client, err := NewClient(server.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []time.Time{until, {}} {
		updates := make(chan update, 1)
		initialized := false
		if err := client.subscribe(t.Context(), updates, &initialized, false); err == nil {
			t.Fatal("expected the server to close the stream")
		}
		select {
		case got := <-updates:
			if got.pause == nil || !got.pause.Equal(want) {
				t.Fatal("incorrect pause state on connection")
			}
		default:
			t.Fatal("pause state was not delivered")
		}
	}
}

func TestAgentRejectsOversizedImagesAndDropsRejectedUpload(t *testing.T) {
	cb := &fakeClipboard{text: "initial"}
	state := syncState{clipboard: cb, send: true}
	_ = state.observe(time.Now())
	_ = cb.Write(Content{image: make([]byte, maxImageBytes+1)})
	if err := state.observe(time.Now()); err != nil || !state.pending.empty() {
		t.Fatal("oversized clipboard image was queued")
	}
	if checkImageSize(7000, 6000) != errLargeImage || checkImageSize(maxImageSide+1, 1) != errLargeImage {
		t.Fatal("image dimension limits were not enforced")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	state.pauseKnown = true
	state.pending = Content{image: syntheticImage(t, color.NRGBA{})}
	results := make(chan uploadResult, 1)
	state.flush(t.Context(), client, time.Now(), results)
	state.uploaded(<-results, time.Now())
	if !state.pending.empty() || state.uploadCancel != nil {
		t.Fatal("image rejected by a lower hub limit was queued for retry")
	}
}
