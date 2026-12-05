package agent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/northboundev/copyquay/internal/clip"
)

const (
	identityLimit = 64 << 10
	itemLimit     = 6*clip.MaxText + (64 << 10)
)

type Client struct {
	base *url.URL
	http *http.Client
}

func NewClient(rawURL string, allowHTTP bool) (*Client, error) {
	base, err := url.Parse(rawURL)
	if err != nil || base.Hostname() == "" || base.User != nil || base.RawQuery != "" ||
		base.ForceQuery || base.Fragment != "" || (base.Path != "" && base.Path != "/") ||
		(base.Scheme != "https" && !(allowHTTP && base.Scheme == "http")) {
		return nil, errors.New("provide a hub origin such as https://copyquay.example.ts.net")
	}
	if !strings.HasSuffix(strings.TrimSuffix(strings.ToLower(base.Hostname()), "."), ".ts.net") {
		fmt.Fprintln(os.Stderr, "this hub is not a Tailscale MagicDNS name; make sure it is yours")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = 10 * time.Second
	return &Client{
		base: base,
		http: &http.Client{
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (c *Client) request(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	target, err := c.base.Parse(path)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, connectionError(err)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		res.Body.Close()
		return nil, statusError(res.StatusCode)
	}
	return res, nil
}

// Do not log protocol error strings that can contain data supplied by the hub.
func connectionError(err error) error {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var alert tls.AlertError
	var network net.Error
	var op *net.OpError
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return errors.New("hub connection timed out")
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.As(err, &dns):
		return errors.New("hub hostname lookup failed")
	case errors.As(err, &cert):
		return errors.New("hub TLS certificate verification failed")
	case errors.Is(err, http.ErrSchemeMismatch), errors.As(err, &record), errors.As(err, &alert),
		errors.As(err, &op) && op.Op == "remote error":
		return errors.New("hub TLS handshake failed")
	case errors.As(err, &op) && op.Op == "dial":
		return errors.New("could not connect to hub")
	default:
		return errors.New("hub HTTP request failed")
	}
}

type statusError int

func (e statusError) Error() string { return fmt.Sprintf("hub returned HTTP %d", e) }

func (c *Client) send(ctx context.Context, text string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, err := json.Marshal(map[string]string{"kind": "text", "text": text})
	if err != nil {
		return err
	}
	res, err := c.request(ctx, http.MethodPost, "/api/clips", body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, identityLimit))
	return nil
}

func (c *Client) ack(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := c.request(ctx, http.MethodPost, "/api/clips/"+url.PathEscape(id)+"/ack", nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, identityLimit))
	return nil
}

func (c *Client) me(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := c.request(ctx, http.MethodGet, "/api/me", nil)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, identityLimit+1))
	if err != nil || len(data) > identityLimit {
		return "", errors.New("could not read hub identity within the response limit")
	}
	var id clip.Source
	if err := jsonv2.Unmarshal(data, &id); err != nil || id.Node == "" {
		return "", errors.New("hub did not return a node identity")
	}
	return id.Node, nil
}

func (c *Client) latestText(ctx context.Context) (clip.Clip, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := c.request(ctx, http.MethodGet, "/api/clips?limit=2147483647", nil)
	if err != nil {
		return clip.Clip{}, err
	}
	defer res.Body.Close()
	limited := &io.LimitedReader{R: res.Body, N: itemLimit}
	decoder := jsontext.NewDecoder(limited, jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true))
	if token, err := decoder.ReadToken(); err != nil || token.Kind() != '[' {
		return clip.Clip{}, errors.New("hub did not return a clip list")
	}
	for {
		// Count bytes already buffered by the decoder against the next item's budget.
		limited.N = itemLimit - int64(len(decoder.UnreadBuffer()))
		if decoder.PeekKind() == ']' {
			return clip.Clip{}, nil
		}
		raw, err := decoder.ReadValue()
		if err != nil {
			return clip.Clip{}, errors.New("hub clip list is malformed or exceeds the item limit")
		}
		if item, ok := decodeClip(raw); ok && item.Kind == "text" {
			return item, nil
		}
	}
}

func decodeClip(raw []byte) (clip.Clip, bool) {
	var item clip.Clip
	if err := jsonv2.Unmarshal(raw, &item); err != nil {
		log.Print("Received an invalid clipboard item. Skipping it.")
		return clip.Clip{}, false
	}
	if len(item.Text) > clip.MaxText {
		log.Print("Received oversized clipboard text. Skipping it.")
		return clip.Clip{}, false
	}
	return item, true
}

type update struct {
	node       string
	clip       clip.Clip
	receivedAt time.Time
	baseline   bool
}

func (c *Client) subscribe(ctx context.Context, updates chan<- update, initialized *bool) error {
	node, err := c.me(ctx)
	if err != nil {
		return err
	}
	if !*initialized {
		// Take the baseline before subscribing so the catch-up fetch can deliver
		// clips copied between the baseline and the start of the stream.
		latest, err := c.latestText(ctx)
		if err != nil {
			return err
		}
		select {
		case updates <- update{clip: latest, baseline: true}:
			*initialized = true
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := c.request(streamCtx, http.MethodGet, "/api/events", nil)
	if err != nil {
		return err
	}
	defer stream.Body.Close()
	if kind, _, _ := strings.Cut(stream.Header.Get("Content-Type"), ";"); kind != "text/event-stream" {
		return errors.New("hub did not return an event stream")
	}
	// A half-open connection must reconnect when the 25-second
	// heartbeats stop arriving.
	watchdog := time.AfterFunc(65*time.Second, cancel)
	defer watchdog.Stop()

	// Subscribe before fetching history so clips created during the fetch
	// are replayed from the open stream.
	latest, err := c.latestText(ctx)
	if err != nil {
		return err
	}
	deliver := func(item clip.Clip) bool {
		select {
		case updates <- update{node: node, clip: item, receivedAt: time.Now()}:
			return true
		case <-streamCtx.Done():
			return false
		}
	}
	if !deliver(latest) {
		return streamCtx.Err()
	}
	scanner := bufio.NewScanner(stream.Body)
	scanner.Buffer(make([]byte, 4096), itemLimit+16)
	var event string
	var data string
	for scanner.Scan() {
		watchdog.Reset(65 * time.Second)
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		case line == "":
			if event == "clip" {
				if item, ok := decodeClip([]byte(data)); ok && !deliver(item) {
					return streamCtx.Err()
				}
			}
			event, data = "", ""
		}
	}
	if streamCtx.Err() != nil {
		return errors.New("hub event stream timed out")
	}
	if scanner.Err() != nil {
		return errors.New("hub event stream read failed or exceeded the event limit")
	}
	return errors.New("hub closed the event stream")
}
