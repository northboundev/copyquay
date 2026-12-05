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
	return []Device{{Name: "alpha", OS: "linux", Online: true}, {Name: "beta"}}, nil
}

var alpha = Identity{Source: clip.Source{Node: "alpha", OS: "linux"}, User: "u@example.test", Tags: []string{"tag:test"}}

func newHub(network fakeNetwork, allow []string, maxImage int64) *Hub {
	return New(network, clip.NewStore(50, time.Hour, clip.DefaultMaxBytes), allow, maxImage, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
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
	for _, selector := range []string{"alpha", "u@example.test", "tag:test", "beta"} {
		h := newHub(fakeNetwork{id: alpha}, []string{selector}, 4096)
		w := request(h, "GET", "/api/me", "", nil)
		if selector == "beta" {
			expectStatus(t, w, 403)
			continue
		}
		expectStatus(t, w, 200)
		if got := decode[Identity](t, w); got.Node != "alpha" || got.OS != "linux" || got.User != alpha.User {
			t.Fatal("incorrect identity returned")
		}
		if w.Header().Get("Access-Control-Allow-Origin") != "" ||
			w.Header().Get("Cache-Control") != "no-store" ||
			w.Header().Get("X-Content-Type-Options") != "nosniff" ||
			strings.Contains(w.Header().Get("Content-Security-Policy"), "https:") {
			t.Fatal("incorrect security headers")
		}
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
	if allowed(Identity{User: "tag:test"}, []string{"tag:test"}) {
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
				[]string{"alpha"}, 4096, http.NotFoundHandler())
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
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "https://copyquay.example.test/share", nil)
	r.Header.Set("Origin", "https://other.example.test")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	h.ServeHTTP(w, r)
	expectStatus(t, w, 403)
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
