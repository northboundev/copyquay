package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/northboundev/copyquay/internal/clip"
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
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		res.Body.Close()
		return nil, statusError(res.StatusCode)
	}
	return res, nil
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
	_, _ = io.Copy(io.Discard, res.Body)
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
	_, _ = io.Copy(io.Discard, res.Body)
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
	var id clip.Source
	if err := json.NewDecoder(res.Body).Decode(&id); err != nil || id.Node == "" {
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
	decoder := json.NewDecoder(res.Body)
	if token, err := decoder.Token(); err != nil || token != json.Delim('[') {
		return clip.Clip{}, errors.New("hub did not return a clip list")
	}
	for decoder.More() {
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return clip.Clip{}, err
		}
		if item, ok := decodeClip(raw); ok && item.Kind == "text" {
			return item, nil
		}
	}
	_, err = decoder.Token()
	return clip.Clip{}, err
}

func decodeClip(raw []byte) (clip.Clip, bool) {
	var item clip.Clip
	if err := jsonv2.Unmarshal(raw, &item); err != nil {
		log.Print("Received an invalid clipboard item. Skipping it.")
		return clip.Clip{}, false
	}
	return item, true
}

type update struct {
	node string
	clip clip.Clip
}

func (c *Client) subscribe(ctx context.Context, updates chan<- update) (ready bool, err error) {
	node, err := c.me(ctx)
	if err != nil {
		return false, err
	}
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := c.request(streamCtx, http.MethodGet, "/api/events", nil)
	if err != nil {
		return false, err
	}
	defer stream.Body.Close()
	// A half-open connection must reconnect when the 25-second
	// heartbeats stop arriving.
	watchdog := time.AfterFunc(65*time.Second, cancel)
	defer watchdog.Stop()

	// Subscribe before fetching history so clips created during the fetch
	// are replayed from the open stream.
	latest, err := c.latestText(ctx)
	if err != nil {
		return false, err
	}
	deliver := func(item clip.Clip) bool {
		select {
		case updates <- update{node: node, clip: item}:
			return true
		case <-streamCtx.Done():
			return false
		}
	}
	if !deliver(latest) {
		return true, streamCtx.Err()
	}
	scanner := bufio.NewScanner(stream.Body)
	scanner.Buffer(make([]byte, 4096), 7<<20)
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
					return true, streamCtx.Err()
				}
			}
			event, data = "", ""
		}
	}
	return true, scanner.Err()
}
