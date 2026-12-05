package agent

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/northboundev/copyquay/internal/clip"
)

// focusScript returns the given focus samples in order and then repeats the last.
func focusScript(samples ...string) func() ([]string, error) {
	return func() ([]string, error) {
		next := samples[0]
		if len(samples) > 1 {
			samples = samples[1:]
		}
		return []string{next}, nil
	}
}

func TestFocusIsSampledEveryTickAndAroundTheRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		samples []string
	}{
		// The manager was frontmost at the previous tick, then the user copied
		// and switched away before the next one.
		{name: "previous sample", samples: []string{"SyntheticVault", "Editor", "Editor"}},
		// The manager was frontmost just before the read.
		{name: "before read", samples: []string{"Editor", "SyntheticVault", "Editor"}},
		// The manager became frontmost just after the read.
		{name: "after read", samples: []string{"Editor", "Editor", "SyntheticVault"}},
	} {
		cb := &fakeClipboard{text: "initial"}
		filter := newAppFilter(Options{NoDefaultIgnores: true, IgnoreApps: []string{"SyntheticVault"}})
		filter.focus = focusScript(tc.samples...)
		state := syncState{clipboard: cb, send: true, filter: filter}
		_ = state.observe(time.Now()) // baseline, first sample
		_ = cb.Write(Content{text: "synthetic secret"})
		_ = state.observe(time.Now())
		if !state.pending.empty() {
			t.Fatalf("%s: change made while an excluded app was focused was queued", tc.name)
		}
	}
	cb := &fakeClipboard{text: "initial"}
	filter := newAppFilter(Options{NoDefaultIgnores: true, IgnoreApps: []string{"SyntheticVault"}})
	samples := 0
	filter.focus = func() ([]string, error) { samples++; return []string{"Editor"}, nil }
	state := syncState{clipboard: cb, send: true, filter: filter}
	for range 3 {
		_ = state.observe(time.Now())
	}
	if samples != 3 {
		t.Fatalf("focus was sampled %d times in 3 ticks without clipboard changes", samples)
	}
	_ = cb.Write(Content{text: "permitted"})
	_ = state.observe(time.Now())
	if state.pending.text != "permitted" {
		t.Fatal("change in a permitted app was not queued")
	}
}

func TestDefaultIgnoresIncludeProtonPassAndKeePass2(t *testing.T) {
	filter := newAppFilter(Options{})
	for _, name := range []string{"ProtonPass.exe", "protonpass", "KeePass2", "keepass2", "KeePass.exe"} {
		filter.focus = func() ([]string, error) { return []string{name}, nil }
		if !filter.sample() {
			t.Fatalf("%q is not excluded by default", name)
		}
	}
}

type reportingClipboard struct {
	fakeClipboard
	focus []string
}

func (r *reportingClipboard) reportsFocus() bool { return true }

func (r *reportingClipboard) Read() (Content, error) {
	content, err := r.fakeClipboard.Read()
	content.focus = r.focus
	return content, err
}

func TestReadReportedFocusReplacesTheSampleBeforeTheRead(t *testing.T) {
	cb := &reportingClipboard{fakeClipboard: fakeClipboard{text: "initial"}, focus: []string{"Editor"}}
	filter := newAppFilter(Options{NoDefaultIgnores: true, IgnoreApps: []string{"SyntheticVault"}})
	samples := 0
	filter.focus = func() ([]string, error) { samples++; return []string{"Editor"}, nil }
	state := syncState{clipboard: cb, send: true, filter: filter}
	_ = state.observe(time.Now())
	if samples != 0 {
		t.Fatal("focus was sampled separately although the read reports it")
	}
	cb.focus = []string{"SyntheticVault"}
	_ = cb.Write(Content{text: "synthetic secret"})
	_ = state.observe(time.Now())
	if !state.pending.empty() {
		t.Fatal("the focus reported by the read was ignored")
	}
}

func TestPauseEndsOnlyWhenHubSaysSo(t *testing.T) {
	cb := &fakeClipboard{text: "initial"}
	state := syncState{clipboard: cb, send: true}
	now := time.Now()
	_ = state.observe(now)
	state.setPause(now.Add(-time.Hour), now)
	if !state.paused {
		t.Fatal("a pausedUntil in the past did not pause")
	}
	_ = cb.Write(Content{text: "copied during pause"})
	// The main loop does not observe while paused, but nothing may leave even if it did.
	_ = state.observe(now)
	results := make(chan uploadResult, 1)
	state.flush(t.Context(), failingSender{}, now, results)
	if state.uploadCancel != nil {
		t.Fatal("upload started during a pause")
	}
	var retry time.Duration
	if d := refetchDelay(now.Add(-time.Hour), now, &retry); d != time.Second {
		t.Fatalf("first re-fetch after local expiry in %s", d)
	}
	if d := refetchDelay(now.Add(-time.Hour), now, &retry); d != 2*time.Second {
		t.Fatalf("second re-fetch after local expiry in %s", d)
	}
	if d := refetchDelay(now.Add(time.Hour), now, &retry); d != 5*time.Minute || retry != 0 {
		t.Fatalf("re-fetch during a long pause in %s", d)
	}
	state.setPause(time.Time{}, now)
	if state.paused || !state.pending.empty() || state.hash != (Content{text: "copied during pause"}).hash() {
		t.Fatal("resuming did not take the current clipboard as the baseline")
	}
}

type failingSender struct{}

func (failingSender) send(context.Context, Content) error { return errors.New("synthetic failure") }

func TestChangesWhileDisconnectedAreNotSent(t *testing.T) {
	cb := &fakeClipboard{text: "initial"}
	state := syncState{clipboard: cb, send: true}
	now := time.Now()
	_ = state.observe(now)
	state.setPause(time.Time{}, now)
	_ = cb.Write(Content{text: "queued before the drop"})
	_ = state.observe(now)
	state.connectionLost()
	if !state.pending.empty() {
		t.Fatal("pending change survived the lost connection")
	}
	_ = cb.Write(Content{text: "copied while offline"})
	_ = state.observe(now)
	results := make(chan uploadResult, 1)
	state.flush(t.Context(), failingSender{}, now, results)
	if state.uploadCancel != nil {
		t.Fatal("upload started while the pause state was unknown")
	}
	state.setPause(time.Time{}, now)
	if !state.pending.empty() {
		t.Fatal("change copied while offline was sent after reconnecting")
	}
	_ = cb.Write(Content{text: "copied after reconnecting"})
	_ = state.observe(now)
	if state.pending.text != "copied after reconnecting" {
		t.Fatal("change after reconnecting was not queued")
	}
}

func TestUnsentContentIsNotSentAfterEmptyRead(t *testing.T) {
	// Baseline content.
	cb := &fakeClipboard{text: "synthetic secret"}
	state := syncState{clipboard: cb, send: true}
	_ = state.observe(time.Now())
	cb.text = ""
	_ = state.observe(time.Now())
	cb.text = "synthetic secret"
	_ = state.observe(time.Now())
	if !state.pending.empty() {
		t.Fatal("baseline content was sent after a transient empty read")
	}

	// Content copied in an excluded app.
	cb = &fakeClipboard{text: "initial"}
	filter := newAppFilter(Options{NoDefaultIgnores: true, IgnoreApps: []string{"SyntheticVault"}})
	focused := "SyntheticVault"
	filter.focus = func() ([]string, error) { return []string{focused}, nil }
	state = syncState{clipboard: cb, send: true, filter: filter}
	_ = state.observe(time.Now())
	_ = cb.Write(Content{text: "synthetic secret"})
	_ = state.observe(time.Now())
	focused = "Editor"
	for range 2 {
		_ = state.observe(time.Now())
	}
	cb.text = ""
	_ = state.observe(time.Now())
	cb.text = "synthetic secret"
	_ = state.observe(time.Now())
	if !state.pending.empty() {
		t.Fatal("excluded content was sent after a transient empty read")
	}
	_ = cb.Write(Content{text: "next"})
	_ = state.observe(time.Now())
	if state.pending.text != "next" {
		t.Fatal("new content was not queued")
	}
}

func TestSkippedLocalCopyBlocksOlderRemoteClip(t *testing.T) {
	cb := &fakeClipboard{text: "initial"}
	state := syncState{clipboard: cb, send: true, pauseKnown: true}
	start := time.Now()
	_ = state.observe(start)
	// A remote image was announced before the local copy and downloads slowly.
	received := start.Add(time.Second)
	cb.text, cb.err = "", errSensitiveClipboard
	_ = state.observe(start.Add(2 * time.Second))
	u := update{node: "local", clip: clip.Clip{ID: "1", Kind: "text", Text: "remote", Source: clip.Source{Node: "other"},
		CreatedAt: start}, receivedAt: received}
	if applied, _ := state.apply(u, start.Add(3*time.Second)); applied {
		t.Fatal("remote clip overwrote a sensitive local copy made after it was announced")
	}

	// The same sensitive content copied again shares its hash. The change
	// counter shows that it is a new copy.
	seq := &seqClipboard{seq: 1, err: errSensitiveClipboard}
	state = syncState{clipboard: seq, send: true, pauseKnown: true}
	_ = state.observe(start)
	seq.seq = 2
	_ = state.observe(start.Add(5 * time.Second))
	u.receivedAt = start.Add(4 * time.Second)
	u.clip.ID = "2"
	if applied, _ := state.apply(u, start.Add(6*time.Second)); applied {
		t.Fatal("repeated sensitive copy did not count as a local change")
	}
}

type seqClipboard struct {
	seq uint64
	err error
}

func (s *seqClipboard) Read() (Content, error) { return Content{seq: s.seq}, s.err }
func (s *seqClipboard) Write(Content) error    { return nil }

func TestPreferImage(t *testing.T) {
	for text, want := range map[string]bool{
		"":                                    true,
		"  ":                                  true,
		"https://example.com/picture.jpg":     true,
		"file:///tmp/example.png":             true,
		"Screenshot 2026-01-01.png":           true,
		"A1\tB1\nA2\tB2":                      false,
		"Quarterly synthetic summary":         false,
		"see https://example.com/picture.jpg": false,
		"folder/picture.png":                  false,
	} {
		if got := preferImage(text); got != want {
			t.Errorf("preferImage(%q) = %v", text, got)
		}
	}
}

func TestDIBV5SkipsRepeatedMasksAndTreatsZeroAlphaAsOpaque(t *testing.T) {
	const width, height = 2, 1
	header := make([]byte, dibV5HeaderSize)
	put := binary.LittleEndian.PutUint32
	put(header, dibV5HeaderSize)
	put(header[4:], width)
	put(header[8:], height)
	binary.LittleEndian.PutUint16(header[12:], 1)
	binary.LittleEndian.PutUint16(header[14:], 32)
	put(header[16:], dibBitfields)
	put(header[20:], width*height*4)
	put(header[40:], 0x00ff0000)
	put(header[44:], 0x0000ff00)
	put(header[48:], 0x000000ff)
	put(header[52:], 0xff000000)
	masks := header[40:52]
	pixels := []byte{10, 20, 30, 0, 40, 50, 60, 0} // BGRA with zero alpha
	data := append(append(append([]byte{}, header...), masks...), pixels...)
	img, err := decodeDIB(data)
	if err != nil {
		t.Fatal(err)
	}
	if img.NRGBAAt(0, 0) != (color.NRGBA{R: 30, G: 20, B: 10, A: 255}) ||
		img.NRGBAAt(1, 0) != (color.NRGBA{R: 60, G: 50, B: 40, A: 255}) {
		t.Fatalf("decoded %v %v", img.NRGBAAt(0, 0), img.NRGBAAt(1, 0))
	}
	// Without the repeated masks the pixels follow the header directly.
	img, err = decodeDIB(append(append([]byte{}, header...), pixels...))
	if err != nil || img.NRGBAAt(1, 0) != (color.NRGBA{R: 60, G: 50, B: 40, A: 255}) {
		t.Fatal("DIB without repeated masks decoded incorrectly")
	}
	// Real alpha is kept.
	pixels[3] = 128
	img, err = decodeDIB(append(append([]byte{}, header...), pixels...))
	if err != nil || img.NRGBAAt(0, 0).A != 128 || img.NRGBAAt(1, 0).A != 0 {
		t.Fatal("alpha was changed although some pixels are visible")
	}
}

func TestPreferredDIBFormatFollowsEnumerationOrder(t *testing.T) {
	if preferredDIBFormat([]uintptr{13, dibFormat, 2, dibV5Format}) != dibFormat ||
		preferredDIBFormat([]uintptr{dibV5Format, 13, dibFormat}) != dibV5Format ||
		preferredDIBFormat([]uintptr{13}) != 0 {
		t.Fatal("the application's original bitmap format was not preferred")
	}
}

func TestParseMacReply(t *testing.T) {
	reply, err := parseMacReply("[\"Editor\",\"com.example.editor\"]\nunchanged\n")
	if err != nil || !reply.unchanged || len(reply.focus) != 2 {
		t.Fatalf("unchanged reply: %+v, %v", reply, err)
	}
	reply, err = parseMacReply("\n42 text+image:c3ludGhldGljLnBuZw==")
	if err != nil || reply.kind != "text+image" || reply.content.text != "synthetic.png" ||
		reply.content.seq != 42 || reply.focus != nil {
		t.Fatalf("text and image reply: %+v, %v", reply, err)
	}
	reply, err = parseMacReply("[]\n43 sensitive")
	if err != nil || reply.err != errSensitiveClipboard || reply.content.seq != 43 {
		t.Fatalf("sensitive reply: %+v, %v", reply, err)
	}
	reply, err = parseMacReply("[]\n44 changed")
	if err != nil || reply.err != errPasteboardChanged {
		t.Fatalf("changed reply: %+v, %v", reply, err)
	}
	for _, bad := range []string{"unchanged", "[]\nx text:", "[]\n1 text:%%%", "[]\n1 other"} {
		if _, err := parseMacReply(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestTransferTimeoutScalesWithSize(t *testing.T) {
	if transferTimeout(0) != 15*time.Second || transferTimeout(1<<20) != 23*time.Second ||
		transferTimeout(maxImageBytes) != 95*time.Second || transferTimeout(1<<30) != 3*time.Minute {
		t.Fatal("unexpected transfer timeouts")
	}
}

func TestUploadRetriesAreBounded(t *testing.T) {
	state := syncState{clipboard: &fakeClipboard{}, send: true, pauseKnown: true}
	state.pending = Content{text: "synthetic"}
	results := make(chan uploadResult, 1)
	now := time.Now()
	attempts := 0
	for !state.pending.empty() {
		state.flush(t.Context(), failingSender{}, now, results)
		if state.uploadCancel == nil {
			t.Fatal("upload did not start")
		}
		attempts++
		state.uploaded(<-results, now)
		now = state.nextSend
	}
	if attempts != maxSendAttempts {
		t.Fatalf("gave up after %d attempts", attempts)
	}
}

func TestPauseEventCancelsSlowUpload(t *testing.T) {
	events := make(chan string, 1)
	started := make(chan struct{})
	cancelled := make(chan struct{})
	ready := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/pause", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"pausedUntil":null}`)
		close(ready)
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, ": connected\n\n")
		w.(http.Flusher).Flush()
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
	mux.HandleFunc("POST /api/clips", func(w http.ResponseWriter, r *http.Request) {
		// Read the body so the server notices when the client gives up.
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done() // a relay that never answers
		close(cancelled)
	})
	cb := &fakeClipboard{text: "initial"}
	startAgent(t, mux, cb, Options{Send: true, NoDefaultIgnores: true})
	select {
	case <-ready:
	case <-time.After(4 * time.Second):
		t.Fatal("agent did not connect")
	}
	time.Sleep(300 * time.Millisecond)
	_ = cb.Write(Content{text: "synthetic upload"})
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("upload did not start")
	}
	until, _ := json.Marshal(time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	events <- fmt.Sprintf("event: pause\ndata: {\"pausedUntil\":%s}\n\n", until)
	select {
	case <-cancelled:
	case <-time.After(4 * time.Second):
		t.Fatal("pause event was not processed during the upload")
	}
}

func TestAgentSkipsWebPWithoutDownloadingOrApplyingOlderClips(t *testing.T) {
	now := time.Now()
	webp := clip.Clip{ID: "b-webp", Kind: "image", MIME: "image/webp", CreatedAt: now,
		Source: clip.Source{Node: "other"}, Size: 10}
	older := sample("a-older", "older synthetic text", "other", now.Add(-time.Minute))
	blob := make(chan struct{}, 1)
	acks := make(chan string, 2)
	ready := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"node":"local"}`)
	})
	mux.HandleFunc("GET /api/pause", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"pausedUntil":null}`)
	})
	mux.HandleFunc("GET /api/clips", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]clip.Clip{older})
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, item := range []clip.Clip{webp, older} {
			data, _ := json.Marshal(item)
			_, _ = fmt.Fprintf(w, "event: clip\ndata: %s\n\n", data)
		}
		w.(http.Flusher).Flush()
		close(ready)
		<-r.Context().Done()
	})
	mux.HandleFunc("GET /api/clips/{id}/blob", func(w http.ResponseWriter, _ *http.Request) {
		blob <- struct{}{}
		w.WriteHeader(404)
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
		t.Fatal("agent did not connect")
	}
	select {
	case <-blob:
		t.Fatal("agent downloaded an image it cannot paste")
	case id := <-acks:
		t.Fatalf("agent applied %q", id)
	case <-time.After(500 * time.Millisecond):
	}
	if got, _ := cb.Read(); got.text != "initial" {
		t.Fatal("clipboard changed")
	}
}
