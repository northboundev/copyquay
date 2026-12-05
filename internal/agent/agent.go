// Package agent syncs a desktop text clipboard with the Copyquay hub.
package agent

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/atotto/clipboard"
	"github.com/northboundev/copyquay/internal/clip"
)

type Clipboard interface {
	Read() (string, error)
	Write(string) error
}

type systemClipboard struct{}

func (systemClipboard) Read() (string, error)   { return clipboard.ReadAll() }
func (systemClipboard) Write(text string) error { return clipboard.WriteAll(text) }

func SystemClipboard() (Clipboard, error) {
	if clipboard.Unsupported {
		return nil, errors.New("clipboard unavailable; on Linux install xclip or xsel for X11, or wl-clipboard for Wayland")
	}
	return systemClipboard{}, nil
}

type syncState struct {
	clipboard        Clipboard
	send             bool
	hash             string
	lastLocalChange  time.Time
	latestRemoteTime time.Time
	latestRemoteID   string
	pending          string
	nextSend         time.Time
	sendDelay        time.Duration
}

func (s *syncState) observe(now time.Time) error {
	text, err := s.clipboard.Read()
	if err != nil {
		return err
	}
	hash := clip.Hash([]byte(text))
	if s.hash == "" {
		s.hash = hash
		return nil
	}
	if s.hash == hash {
		return nil
	}
	s.hash = hash
	s.lastLocalChange = now
	if s.send {
		s.pending = text
		s.nextSend = time.Time{}
		s.sendDelay = 0
		if len(text) > clip.MaxText {
			log.Print("Clipboard text exceeds 1 MiB and was skipped.")
			s.pending = ""
		}
	}
	return nil
}

func (s *syncState) apply(u update, now time.Time) (bool, error) {
	item := u.clip
	if item.Kind != "text" || item.ID == "" ||
		item.CreatedAt.Before(s.latestRemoteTime) ||
		(item.CreatedAt.Equal(s.latestRemoteTime) && item.ID <= s.latestRemoteID) {
		return false, nil
	}
	if !clip.ValidText(item.Text) {
		log.Print("Received invalid clipboard text. Skipping it.")
		return false, nil
	}
	if err := s.observe(now); err != nil {
		return false, err
	}
	applied := item.Source.Node != u.node && item.CreatedAt.After(s.lastLocalChange)
	if applied && s.hash != item.SHA256 {
		if err := s.clipboard.Write(item.Text); err != nil {
			return false, err
		}
		s.hash = item.SHA256
	}
	if applied {
		s.pending = ""
	}
	s.latestRemoteTime, s.latestRemoteID = item.CreatedAt, item.ID
	return applied, nil
}

func nextDelay(delay time.Duration) time.Duration {
	return min(max(delay*2, time.Second), 30*time.Second)
}

func listen(ctx context.Context, client *Client, updates chan<- update) {
	defer close(updates)
	var delay time.Duration
	for ctx.Err() == nil {
		ready, _ := client.subscribe(ctx, updates)
		if ready {
			delay = 0
		}
		delay = nextDelay(delay)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (s *syncState) flush(ctx context.Context, client *Client, now time.Time) {
	if s.pending == "" || now.Before(s.nextSend) {
		return
	}
	err := client.send(ctx, s.pending)
	if err == nil {
		s.pending = ""
		return
	}
	var status statusError
	if errors.As(err, &status) && (status == 400 || status == 413 || status == 415) {
		s.pending = ""
		log.Print("The hub rejected the clipboard text.")
		return
	}
	if s.sendDelay == 0 {
		log.Print("Could not send clipboard text. Retrying.")
	}
	s.sendDelay = nextDelay(s.sendDelay)
	s.nextSend = time.Now().Add(s.sendDelay)
}

func Run(ctx context.Context, client *Client, clipboard Clipboard, send, receive bool) error {
	state := syncState{clipboard: clipboard, send: send}
	if err := state.observe(time.Now()); err != nil {
		return errors.New("cannot read the system clipboard; start the agent in a desktop session with clipboard access")
	}
	var updates chan update
	if receive {
		updates = make(chan update)
		go listen(ctx, client, updates)
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	readFailed := false
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			now := time.Now()
			err := state.observe(now)
			if err != nil && !readFailed {
				log.Print("Could not read the system clipboard. Retrying.")
			}
			readFailed = err != nil
			if !readFailed {
				state.flush(ctx, client, now)
			}
		case u, ok := <-updates:
			if !ok {
				return nil
			}
			applied, err := state.apply(u, time.Now())
			if err != nil {
				log.Print("Could not update the system clipboard.")
			} else if applied && client.ack(ctx, u.clip.ID) != nil && ctx.Err() == nil {
				log.Print("Copied, but could not confirm delivery to the hub.")
			}
		}
	}
}
