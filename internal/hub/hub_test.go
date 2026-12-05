package hub

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/northboundev/copyquay/internal/clip"
	"tailscale.com/client/local"
)

type fakeNetwork struct {
	id  Identity
	err error
}

func (f fakeNetwork) Identify(context.Context, string) (Identity, error) { return f.id, f.err }
func (f fakeNetwork) Devices(context.Context) ([]Device, error) {
	return []Device{
		{Name: "alpha", OS: "linux", Online: true, User: "u@example.test"},
		{Name: "beta", User: "other@example.test"},
		{Name: "gamma", User: "u@example.test", Tags: []string{"tag:test"}},
	}, nil
}

var alpha = Identity{Source: clip.Source{Node: "alpha", OS: "linux"}, User: "u@example.test"}

func newHub(network fakeNetwork, allow []string, maxImage int64) *Hub {
	config := Config{Owner: alpha.User, Allow: allow, MaxImage: maxImage}
	return New(network, clip.NewStore(50, time.Hour, clip.DefaultMaxBytes), config, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
}

func request(h *Hub, method, path, contentType string, body io.Reader) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, path, body)
	r.Header.Set("Content-Type", contentType)
	h.ServeHTTP(w, r)
	return w
}

func expectStatus(t *testing.T, w *httptest.ResponseRecorder, status int) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("got %d (%s), want %d", w.Code, w.Body, status)
	}
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestIdentityAndAllowlist(t *testing.T) {
	tagged := alpha
	tagged.Tags = []string{"tag:test"}
	other := alpha
	other.User = "other@example.test"
	for _, tt := range []struct {
		name, selector string
		id             Identity
		allowTailnet   bool
		want           int
	}{
		{"default owner", "", alpha, false, 200},
		{"default foreign owner", "", other, false, 403},
		{"default tagged", "", tagged, false, 403},
		{"tailnet", "", other, true, 200},
		{"tailnet tagged", "", tagged, true, 200},
		{"exact node name", "ALPHA", tagged, false, 200},
		{"partial node name", "alp", alpha, false, 403},
		{"case-insensitive user", "U@EXAMPLE.TEST", alpha, false, 200},
		{"tagged user", "U@EXAMPLE.TEST", tagged, false, 403},
		{"tagged match", "tag:test", tagged, false, 200},
		{"no tag", "tag:test", alpha, false, 403},
		{"different node", "beta", alpha, false, 403},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newHub(fakeNetwork{id: tt.id}, nil, 4096)
			if tt.selector != "" {
				h.config.Allow = []string{tt.selector}
			}
			h.config.AllowTailnet = tt.allowTailnet
			w := request(h, "GET", "/api/me", "", nil)
			expectStatus(t, w, tt.want)
			if tt.want != 200 {
				return
			}
			if got := decode[map[string]string](t, w); len(got) != 2 || got["node"] != "alpha" || got["os"] != "linux" {
				t.Fatal("incorrect identity returned")
			}
			if w.Header().Get("Access-Control-Allow-Origin") != "" ||
				w.Header().Get("Cache-Control") != "no-store" ||
				w.Header().Get("X-Content-Type-Options") != "nosniff" ||
				strings.Contains(w.Header().Get("Content-Security-Policy"), "https:") {
				t.Fatal("incorrect security headers")
			}
		})
	}
	noIdentity := newHub(fakeNetwork{err: errors.New("whois failed")}, nil, 4096)
	denied := newHub(fakeNetwork{id: alpha}, []string{"beta"}, 4096)
	for _, h := range []*Hub{noIdentity, denied} {
		for _, route := range [][2]string{
			{"GET", "/"}, {"GET", "/style.css"}, {"GET", "/sw.js"}, {"GET", "/manifest.webmanifest"},
			{"GET", "/api/me"}, {"GET", "/api/devices"}, {"GET", "/api/events"}, {"GET", "/api/clips"},
			{"POST", "/api/clips"}, {"GET", "/api/clips/id/blob"}, {"POST", "/api/clips/id/ack"},
			{"POST", "/api/clips/id/pin"}, {"DELETE", "/api/clips/id/pin"}, {"DELETE", "/api/clips/id"},
			{"POST", "/share"},
		} {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(route[0], route[1], nil)
			r.Header.Set("X-Dev-Node", "alpha")
			h.ServeHTTP(w, r)
			expectStatus(t, w, 403)
		}
	}
	if (Config{Allow: []string{"tag:test"}}).allows("alpha", "tag:test", nil) {
		t.Fatal("a tag selector must match a node tag")
	}
}

type localTransport func(*http.Request) (*http.Response, error)

func (f localTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTailnetIdentity(t *testing.T) {
	for _, test := range []struct {
		name, node, hostinfo string
		want                 int
	}{
		{"member", "alpha.tail.example.ts.net.", `,"Hostinfo":{"OS":"linux"}`, 200},
		{"member without Hostinfo", "alpha.tail.example.ts.net.", "", 200},
		{"same short name outside tailnet", "alpha.other.ts.net.", "", 403},
		{"share recipient", "alpha.tail.example.ts.net.", `,"Hostinfo":{"ShareeNode":true}`, 403},
		{"missing DNS identity", "", `,"Hostinfo":{"Hostname":"alpha"}`, 403},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &local.Client{OmitAuth: true, Transport: localTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/localapi/v0/whois" || r.URL.Query().Get("addr") != "100.64.1.2:1234" {
					t.Fatalf("unexpected WhoIs URL: %s", r.URL)
				}
				body := `{"Node":{"Name":"` + test.node + `","Tags":["tag:test"]` + test.hostinfo +
					`},"UserProfile":{"LoginName":"u@example.test"}}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			h := New(Tailnet{Client: client, MagicSuffix: "tail.example.ts.net"}, clip.NewStore(50, time.Hour, clip.DefaultMaxBytes),
				Config{Allow: []string{"alpha"}, MaxImage: 4096}, http.NotFoundHandler())
			r := httptest.NewRequest("GET", "/api/me", nil)
			r.RemoteAddr = "100.64.1.2:1234"
			r.Header.Set("X-Forwarded-For", "100.64.9.9")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			expectStatus(t, w, test.want)
		})
	}
}

func TestTextAPI(t *testing.T) {
	h := newHub(fakeNetwork{id: alpha}, nil, 4096)
	w := request(h, "POST", "/api/clips", "application/json", strings.NewReader(`{"kind":"text","text":"Una prueba"}`))
	expectStatus(t, w, 201)
	c := decode[clip.Clip](t, w)
	if c.Kind != "text" || c.Text != "Una prueba" || c.Source.Node != "alpha" || c.Size != len(c.Text) {
		t.Fatalf("incorrect clip: %+v", c)
	}
	path := "/api/clips/" + c.ID
	w = request(h, "GET", "/api/clips?limit=1", "", nil)
	expectStatus(t, w, 200)
	if clips := decode[[]clip.Clip](t, w); len(clips) != 1 || clips[0].ID != c.ID {
		t.Fatal("wrong list result")
	}
	w = request(h, "POST", path+"/pin", "", nil)
	expectStatus(t, w, 200)
	if !decode[clip.Clip](t, w).Pinned {
		t.Fatal("item not pinned")
	}
	w = request(h, "DELETE", path+"/pin", "", nil)
	expectStatus(t, w, 200)
	if decode[clip.Clip](t, w).Pinned {
		t.Fatal("item still pinned")
	}
	w = request(h, "POST", path+"/ack", "", nil)
	expectStatus(t, w, 200)
	if delivered := decode[clip.Clip](t, w).Delivered; len(delivered) != 1 || delivered[0] != "alpha" {
		t.Fatalf("delivery not recorded: %v", delivered)
	}
	expectStatus(t, request(h, "DELETE", path, "", nil), 204)
	expectStatus(t, request(h, "POST", path+"/ack", "", nil), 404)
	expectStatus(t, request(h, "GET", "/api/clips?limit=-1", "", nil), 400)
	h.config.Allow = []string{"alpha", "beta"}
	w = request(h, "GET", "/api/devices", "", nil)
	devices := decode[[]Device](t, w)
	if len(devices) != 2 || !devices[0].HasCopyquay || !devices[0].IsSelf || devices[1].HasCopyquay {
		t.Fatalf("incorrect device activity: %+v", devices)
	}
}

func multipartRequest(t *testing.T, fields map[string]string, file []byte) (string, *bytes.Buffer) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for name, value := range fields {
		if err := form.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	if file != nil {
		part, err := form.CreateFormFile("files", "test.png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(file); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return form.FormDataContentType(), &body
}

func TestImageAndShare(t *testing.T) {
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	h := newHub(fakeNetwork{id: alpha}, nil, 4096)
	ct, body := multipartRequest(t, nil, imageBytes.Bytes())
	w := request(h, "POST", "/api/clips", ct, body)
	expectStatus(t, w, 201)
	item := decode[clip.Clip](t, w)
	if item.Kind != "image" || item.MIME != "image/png" || item.Size != imageBytes.Len() {
		t.Fatalf("incorrect image metadata: %+v", item)
	}
	w = request(h, "GET", "/api/clips/"+item.ID+"/blob", "", nil)
	expectStatus(t, w, 200)
	if !bytes.Equal(w.Body.Bytes(), imageBytes.Bytes()) {
		t.Fatal("incorrect image bytes")
	}

	ct, body = multipartRequest(t, map[string]string{"title": "Synthetic", "text": "Test", "url": "https://example.test"}, nil)
	w = request(h, "POST", "/share", ct, body)
	expectStatus(t, w, 303)
	if w.Header().Get("Location") != "/" || h.store.List(1)[0].Text != "Test\nhttps://example.test" {
		t.Fatal("share target did not save the text and URL")
	}
	ct, body = multipartRequest(t, nil, imageBytes.Bytes())
	expectStatus(t, request(h, "POST", "/share", ct, body), 303)
	if h.store.List(1)[0].Kind != "image" {
		t.Fatal("share target did not save the image")
	}
	ct, body = multipartRequest(t, nil, []byte("<html>not an image</html>"))
	expectStatus(t, request(h, "POST", "/api/clips", ct, body), 400)
}

func TestUploadAndRateLimits(t *testing.T) {
	h := newHub(fakeNetwork{id: alpha}, nil, 16)
	escaped := `{"kind":"text","text":"` + strings.Repeat(`\u0061`, clip.MaxText) + `"}`
	expectStatus(t, request(h, "POST", "/api/clips", "application/json", strings.NewReader(escaped)), 201)
	tooLarge := `{"kind":"text","text":"` + strings.Repeat("x", clip.MaxText+1) + `"}`
	expectStatus(t, request(h, "POST", "/api/clips", "application/json", strings.NewReader(tooLarge)), 413)
	bodyTooLarge := strings.Repeat(" ", 6*clip.MaxText+4097)
	expectStatus(t, request(h, "POST", "/api/clips", "application/json", strings.NewReader(bodyTooLarge)), 413)
	ct, body := multipartRequest(t, nil, make([]byte, 17))
	expectStatus(t, request(h, "POST", "/api/clips", ct, body), 413)
	for i := 4; i < 20; i++ {
		expectStatus(t, request(h, "POST", "/api/clips", "application/json", strings.NewReader(`{"kind":"text","text":"rate"}`)), 201)
	}
	expectStatus(t, request(h, "POST", "/api/clips", "application/json", nil), 429)
}

func TestInvalidText(t *testing.T) {
	h := newHub(fakeNetwork{id: alpha}, nil, 4096)
	for _, body := range []string{
		`{"kind":"text","text":"test\u0000text"}`,
		"{\"kind\":\"text\",\"text\":\"test\xfftext\"}",
		`{"kind":"text","text":"test\ud800text"}`,
	} {
		expectStatus(t, request(h, "POST", "/api/clips", "application/json", strings.NewReader(body)), 400)
	}
	for _, text := range []string{"test\x00text", "test\xfftext"} {
		ct, body := multipartRequest(t, map[string]string{"text": text}, nil)
		expectStatus(t, request(h, "POST", "/share", ct, body), 400)
	}
	expectStatus(t, request(h, "POST", "/api/clips", "application/json", strings.NewReader(`{"kind":"text","text":"valid \ufffd"}`)), 201)
}

func TestStorageLimitResponses(t *testing.T) {
	h := newHub(fakeNetwork{id: alpha}, nil, 4096)
	h.store = clip.NewStore(2, time.Hour, 4)
	post := func(text string) *httptest.ResponseRecorder {
		return request(h, "POST", "/api/clips", "application/json", strings.NewReader(fmt.Sprintf(`{"kind":"text","text":%q}`, text)))
	}
	w := post("keep")
	expectStatus(t, w, 201)
	item := decode[clip.Clip](t, w)
	expectStatus(t, request(h, "POST", "/api/clips/"+item.ID+"/pin", "", nil), 200)
	expectStatus(t, post("new"), 507)
	ct, body := multipartRequest(t, map[string]string{"text": "new"}, nil)
	expectStatus(t, request(h, "POST", "/share", ct, body), 507)

	h.store = clip.NewStore(2, time.Hour, clip.DefaultMaxBytes)
	for i := range clip.MaxPinned {
		c, _, _, err := h.store.Add("text", "text/plain", []byte(fmt.Sprint(i)), alpha.Source)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := h.store.Pin(c.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	w = post("extra")
	expectStatus(t, w, 201)
	item = decode[clip.Clip](t, w)
	expectStatus(t, request(h, "POST", "/api/clips/"+item.ID+"/pin", "", nil), 409)
}

func TestCrossOriginMutation(t *testing.T) {
	h := newHub(fakeNetwork{id: alpha}, nil, 4096)
	for range 21 {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "https://copyquay.example.test/share", nil)
		r.Header.Set("Origin", "https://other.example.test")
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		h.ServeHTTP(w, r)
		expectStatus(t, w, 403)
	}
	expectStatus(t, request(h, "POST", "/api/clips", "application/json", strings.NewReader(`{"kind":"text","text":"same origin"}`)), 201)
}

func TestMagicDNSHost(t *testing.T) {
	h := newHub(fakeNetwork{id: alpha}, nil, 4096)
	h.config.Host = "copyquay.tail.example.ts.net"
	for _, tt := range []struct {
		host string
		want int
	}{
		{h.config.Host, 200},
		{strings.ToUpper(h.config.Host) + ":443", 200},
		{h.config.Host + ".:443", 200},
		{h.config.Host + ":80", 421},
		{h.config.Host + ".other.test", 421},
		{"100.64.1.2", 421},
		{"", 421},
	} {
		r := httptest.NewRequest("GET", "/api/me", nil)
		r.Host = tt.host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		expectStatus(t, w, tt.want)
	}
}

func TestDeviceInventoryUsesAccessPolicy(t *testing.T) {
	h := newHub(fakeNetwork{id: alpha}, nil, 4096)
	w := request(h, "GET", "/api/devices", "", nil)
	expectStatus(t, w, 200)
	if got := decode[[]Device](t, w); len(got) != 1 || got[0].Name != "alpha" || !got[0].IsSelf || !got[0].HasCopyquay {
		t.Fatalf("unexpected owner inventory: %+v", got)
	}
	h.config.Allow = []string{"U@EXAMPLE.TEST", "tag:test"}
	w = request(h, "GET", "/api/devices", "", nil)
	expectStatus(t, w, 200)
	if got := decode[[]Device](t, w); len(got) != 2 || got[0].Name != "alpha" || got[1].Name != "gamma" {
		t.Fatalf("unexpected allowlist inventory: %+v", got)
	}
	if strings.Contains(w.Body.String(), "example.test") || strings.Contains(w.Body.String(), "tag:test") {
		t.Fatal("inventory exposed authorization data")
	}
	h.config.AllowTailnet = true
	w = request(h, "GET", "/api/devices", "", nil)
	expectStatus(t, w, 200)
	if got := decode[[]Device](t, w); len(got) != 3 {
		t.Fatalf("unexpected tailnet inventory: %+v", got)
	}
}

type changingInventory struct {
	fakeNetwork
	devices []Device
}

func (n *changingInventory) Devices(context.Context) ([]Device, error) {
	return n.devices, nil
}

func TestDeviceEventsUseVisibleSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHub(fakeNetwork{id: alpha}, nil, 4096)
		network := &changingInventory{devices: []Device{{Name: "alpha", User: alpha.User}}}
		h.network = network
		events, release := h.events.subscribe("observer")
		defer release()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go h.Maintain(ctx)
		advance := func() {
			time.Sleep(5 * time.Second)
			synctest.Wait()
		}
		advance()
		expectEvent := func() {
			select {
			case evt := <-events:
				if evt.name != "devices" || string(evt.data) != "{}" {
					t.Fatalf("unexpected device event: %s %s", evt.name, evt.data)
				}
			default:
				t.Fatal("expected a device change")
			}
		}
		expectEvent()
		network.devices = append(network.devices, Device{Name: "other", User: "other@example.test"})
		advance()
		select {
		case <-events:
			t.Fatal("an excluded device triggered a device change")
		default:
		}
		network.devices = append(network.devices, Device{Name: "allowed", User: alpha.User})
		advance()
		expectEvent()
	})
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *deadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	w.deadlines = append(w.deadlines, deadline)
	return nil
}

func TestWriteDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHub(fakeNetwork{id: alpha}, nil, 4096)
		for _, tt := range []struct {
			path  string
			limit time.Duration
		}{
			{"/", 30 * time.Second},
			{"/api/me", 30 * time.Second},
			{"/api/events", 10 * time.Second},
		} {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", tt.path, nil))
			if len(w.deadlines) != 1 || !w.deadlines[0].Equal(time.Now().Add(tt.limit)) {
				t.Fatalf("unexpected deadlines for %s: %v", tt.path, w.deadlines)
			}
		}
	})
}

func TestBodylessMutations(t *testing.T) {
	h := newHub(fakeNetwork{id: alpha}, nil, 4096)
	item, _, _, err := h.store.Add("text", "text/plain", []byte("bodyless probe"), clip.Source{Node: "beta"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/clips/" + item.ID
	for _, route := range [][2]string{
		{"POST", path + "/pin"}, {"DELETE", path + "/pin"}, {"POST", path + "/ack"}, {"DELETE", path},
	} {
		expectStatus(t, request(h, route[0], route[1], "", strings.NewReader("unwanted body")), 400)
		r := httptest.NewRequest(route[0], route[1], nil)
		r.ContentLength = -1
		r.TransferEncoding = []string{"chunked"}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		expectStatus(t, w, 400)
	}
	if clips := h.store.List(1); len(clips) != 1 || clips[0].Pinned || len(clips[0].Delivered) != 0 {
		t.Fatalf("invalid request mutated the store: %+v", clips)
	}
}

func TestUploadLimitSharedByRoutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHub(fakeNetwork{id: alpha}, nil, 4096)
		var writers []*io.PipeWriter
		var responses []chan *httptest.ResponseRecorder
		for range 4 {
			reader, writer := io.Pipe()
			defer writer.Close()
			writers = append(writers, writer)
			done := make(chan *httptest.ResponseRecorder, 1)
			responses = append(responses, done)
			go func() { done <- request(h, "POST", "/api/clips", "application/json", reader) }()
		}
		synctest.Wait()
		expectStatus(t, request(h, "POST", "/api/clips", "application/json", nil), 429)
		expectStatus(t, request(h, "POST", "/share", "", nil), 429)
		for i, writer := range writers {
			_ = writer.Close()
			expectStatus(t, <-responses[i], 400)
		}
		expectStatus(t, request(h, "POST", "/api/clips", "application/json", strings.NewReader(`{"kind":"text","text":"released upload slot"}`)), 201)
	})
}

func TestEventStream(t *testing.T) {
	h := newHub(fakeNetwork{id: alpha}, nil, 4096)
	server := httptest.NewServer(h)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal("invalid SSE content type")
	}
	expectStatus(t, request(h, "POST", "/api/clips", "application/json", strings.NewReader(`{"kind":"text","text":"stream probe"}`)), 201)
	scanner := bufio.NewScanner(res.Body)
	for scanner.Scan() {
		if scanner.Text() == "event: clip" {
			if !scanner.Scan() || !strings.Contains(scanner.Text(), "stream probe") {
				t.Fatal("clip event missing its payload")
			}
			return
		}
	}
	t.Fatalf("never received clip event: %v", scanner.Err())
}

func TestEventStreamLimits(t *testing.T) {
	h := newHub(fakeNetwork{id: alpha}, nil, 4096)
	node := streamKey(alpha)
	var releases []func()
	for i := range maxStreams {
		key := node
		if i >= maxNodeStreams {
			key = fmt.Sprint(i)
		}
		_, release := h.events.subscribe(key)
		if release == nil {
			t.Fatalf("subscription %d unexpectedly rejected", i)
		}
		releases = append(releases, release)
		if i == maxNodeStreams-1 {
			expectStatus(t, request(h, "GET", "/api/events", "", nil), 429)
		}
	}
	if ch, _ := h.events.subscribe("one more node"); ch != nil {
		t.Fatal("global limit did not reject a new node")
	}
	for range 9 {
		h.events.publish("test", nil)
	}
	if ch, _ := h.events.subscribe("one more node"); ch != nil {
		t.Fatal("overflowing streams freed slots before exiting")
	}
	for _, release := range releases {
		release()
	}
	if _, release := h.events.subscribe(node); release == nil {
		t.Fatal("slot was not freed after disconnect")
	} else {
		release()
	}
}

type changingNetwork struct {
	fakeNetwork
	identify func(string) (Identity, error)
}

func (n changingNetwork) Identify(_ context.Context, address string) (Identity, error) {
	return n.identify(address)
}

func TestEventStreamReauthenticates(t *testing.T) {
	for _, removed := range []bool{false, true} {
		name := "renamed"
		if removed {
			name = "removed"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := httptest.NewRequest("GET", "/api/events", nil)
				ctx, cancel := context.WithCancel(r.Context())
				defer cancel()
				id := alpha
				id.nodeID = "synthetic-node-id"
				var revoked bool
				var calls int
				network := changingNetwork{identify: func(address string) (Identity, error) {
					if address != r.RemoteAddr {
						t.Errorf("Identify used %q, want %q", address, r.RemoteAddr)
					}
					calls++
					if revoked && removed {
						return Identity{}, errors.New("unknown device")
					}
					if revoked {
						renamed := id
						renamed.Node = "renamed"
						return renamed, nil
					}
					return id, nil
				}}
				h := newHub(fakeNetwork{}, []string{alpha.Node}, 4096)
				h.network = network
				w := httptest.NewRecorder()
				closed := make(chan struct{})
				go func() {
					h.ServeHTTP(w, r.WithContext(ctx))
					close(closed)
				}()
				synctest.Wait()
				time.Sleep(heartbeat)
				synctest.Wait()
				if calls != 2 || !strings.Contains(w.Body.String(), ": heartbeat\n\n") {
					t.Fatal("authorized connection did not receive a checked heartbeat")
				}
				revoked = true
				time.Sleep(heartbeat)
				synctest.Wait()
				select {
				case <-closed:
				default:
					t.Fatal("stream stayed open after authorization was lost")
				}
				if calls != 3 || strings.Count(w.Body.String(), ": heartbeat\n\n") != 1 {
					t.Fatal("revoked connection received a heartbeat")
				}
			})
		})
	}
}

func TestPauseAPI(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHub(fakeNetwork{id: alpha}, nil, 4096)
		check := func(w *httptest.ResponseRecorder, want string) {
			t.Helper()
			expectStatus(t, w, http.StatusOK)
			if got := strings.TrimSpace(w.Body.String()); got != want {
				t.Fatalf("pause state = %s, want %s", got, want)
			}
		}
		const active = `{"pausedUntil":null}`
		check(request(h, "GET", "/api/pause", "", nil), active)
		for _, invalid := range []string{
			`{}`, `{"minutes":0}`, `{"minutes":1441}`, `{"minutes":-1}`,
			`{"minutes":1.5}`, `{"minutes":"15"}`, `{"minutes":null}`, `{"minutes":1}{}`,
		} {
			expectStatus(t, request(h, "PUT", "/api/pause", "application/json", strings.NewReader(invalid)), http.StatusBadRequest)
		}
		large := `{"minutes":1}` + strings.Repeat(" ", 1024)
		expectStatus(t, request(h, "PUT", "/api/pause", "application/json", strings.NewReader(large)), http.StatusRequestEntityTooLarge)
		expectStatus(t, request(h, "PUT", "/api/pause", "text/plain", strings.NewReader(`{"minutes":1}`)), http.StatusUnsupportedMediaType)

		want := fmt.Sprintf(`{"pausedUntil":%q}`, time.Now().UTC().Add(24*time.Hour).Format(time.RFC3339))
		check(request(h, "PUT", "/api/pause", "application/json", strings.NewReader(`{"minutes":1440}`)), want)
		expectStatus(t, request(h, "DELETE", "/api/pause", "application/json", strings.NewReader("{}")), http.StatusBadRequest)
		check(request(h, "GET", "/api/pause", "", nil), want)
		expectStatus(t, request(h, "POST", "/api/clips", "application/json", strings.NewReader(`{"kind":"text","text":"manual send"}`)), http.StatusCreated)
		check(request(h, "DELETE", "/api/pause", "", nil), active)
		check(request(h, "GET", "/api/pause", "", nil), active)
	})

	h := newHub(fakeNetwork{id: Identity{Source: clip.Source{Node: "guest"}}}, nil, 4096)
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		expectStatus(t, request(h, method, "/api/pause", "", nil), http.StatusForbidden)
	}
	h = newHub(fakeNetwork{id: alpha}, nil, 4096)
	for _, method := range []string{"PUT", "DELETE"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/api/pause", strings.NewReader(`{"minutes":1}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		h.ServeHTTP(w, r)
		expectStatus(t, w, http.StatusForbidden)
	}
}

func TestPauseEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHub(fakeNetwork{id: alpha}, nil, 4096)
		r := httptest.NewRequest("GET", "/api/events", nil)
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		w := httptest.NewRecorder()
		go h.ServeHTTP(w, r.WithContext(ctx))
		synctest.Wait()

		put := func(minutes int) string {
			t.Helper()
			body := fmt.Sprintf(`{"minutes":%d}`, minutes)
			res := request(h, "PUT", "/api/pause", "application/json", strings.NewReader(body))
			expectStatus(t, res, http.StatusOK)
			return strings.TrimSpace(res.Body.String())
		}
		first := put(1)
		time.Sleep(30 * time.Second)
		second := put(1)
		time.Sleep(30 * time.Second)
		synctest.Wait()
		const resumed = `event: pause` + "\n" + `data: {"pausedUntil":null}` + "\n\n"
		if strings.Contains(w.Body.String(), resumed) {
			t.Fatal("the replaced timer resumed sync early")
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		third := put(1)
		expectStatus(t, request(h, "DELETE", "/api/pause", "", nil), http.StatusOK)
		time.Sleep(time.Minute)
		synctest.Wait()
		var got []string
		for block := range strings.SplitSeq(w.Body.String(), "\n\n") {
			if strings.HasPrefix(block, "event: pause\ndata: ") {
				got = append(got, strings.TrimPrefix(block, "event: pause\ndata: "))
			}
		}
		want := []string{first, second, `{"pausedUntil":null}`, third, `{"pausedUntil":null}`}
		if !slices.Equal(got, want) {
			t.Fatalf("pause events = %v, want %v", got, want)
		}
	})
}

func TestLatestClipAndShortcuts(t *testing.T) {
	const latest = "/api/clips/latest"
	h := newHub(fakeNetwork{id: alpha}, nil, 4096)
	w := request(h, "GET", latest, "", nil)
	expectStatus(t, w, http.StatusNoContent)
	if w.Body.Len() != 0 || w.Header().Get("X-Copyquay-Clip-Id") != "" {
		t.Fatal("empty history returned clip data")
	}
	expectStatus(t, request(newHub(fakeNetwork{}, nil, 4096), "GET", latest, "", nil), http.StatusForbidden)

	// A native client has neither Origin nor Sec-Fetch-Site.
	w = request(h, "POST", "/api/clips", "application/json", strings.NewReader(`{"kind":"text","text":"Test: café\n"}`))
	expectStatus(t, w, http.StatusCreated)
	item := decode[clip.Clip](t, w)
	w = request(h, "GET", latest, "", nil)
	expectStatus(t, w, http.StatusOK)
	if w.Body.String() != item.Text || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" ||
		w.Header().Get("X-Copyquay-Clip-Id") != item.ID {
		t.Fatal("latest text or its headers did not match the stored clip")
	}
	head := request(h, "HEAD", latest, "", nil)
	expectStatus(t, head, http.StatusOK)
	if head.Body.Len() != 0 || head.Header().Get("X-Copyquay-Clip-Id") != item.ID ||
		head.Header().Get("ETag") != w.Header().Get("ETag") {
		t.Fatal("HEAD did not identify the text clip")
	}
	get := func(tag string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", latest, nil)
		r.Header.Set("If-Match", tag)
		h.ServeHTTP(w, r)
		return w
	}
	expectStatus(t, get(head.Header().Get("ETag")), http.StatusOK)

	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "test.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(imageBytes.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, request(h, "POST", "/share", form.FormDataContentType(), bytes.NewReader(body.Bytes())), http.StatusSeeOther)
	expectStatus(t, get(head.Header().Get("ETag")), http.StatusPreconditionFailed)
	w = request(h, "GET", latest, "", nil)
	expectStatus(t, w, http.StatusOK)
	id := w.Header().Get("X-Copyquay-Clip-Id")
	if id == "" || id == item.ID || w.Header().Get("Content-Type") != "image/png" || !bytes.Equal(w.Body.Bytes(), imageBytes.Bytes()) {
		t.Fatal("latest image or its headers did not match the uploaded file")
	}
	ack := "/api/clips/" + id + "/ack"
	w = request(h, "POST", ack, "", nil)
	expectStatus(t, w, http.StatusOK)
	if c := decode[clip.Clip](t, w); c.ID != id || !slices.Equal(c.Delivered, []string{alpha.Node}) {
		t.Fatal("the shortcut's acknowledgement was not recorded")
	}

	textForm := "text=https%3A%2F%2Fexample.test%2F%3Fx%3D%2520"
	expectStatus(t, request(h, "POST", "/share", "application/x-www-form-urlencoded", strings.NewReader(textForm)), http.StatusSeeOther)
	if got := request(h, "GET", latest, "", nil).Body.String(); got != "https://example.test/?x=%20" {
		t.Fatalf("shared URL = %q", got)
	}
	expectStatus(t, request(h, "POST", "/share", "application/x-www-form-urlencoded",
		strings.NewReader("text="+strings.Repeat("x", clip.MaxText+1))), http.StatusRequestEntityTooLarge)

	for _, test := range []struct {
		path, contentType string
		body              io.Reader
	}{
		{"/api/clips", "application/json", strings.NewReader(`{"kind":"text","text":"cross-origin"}`)},
		{"/share", form.FormDataContentType(), bytes.NewReader(body.Bytes())},
		{ack, "", nil},
	} {
		w = httptest.NewRecorder()
		r := httptest.NewRequest("POST", "https://copyquay.example.test"+test.path, test.body)
		r.Header.Set("Content-Type", test.contentType)
		r.Header.Set("Origin", "https://other.example.test")
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		h.ServeHTTP(w, r)
		expectStatus(t, w, http.StatusForbidden)
	}
}
