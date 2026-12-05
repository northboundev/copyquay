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

func (systemClipboard) Write(text string) error { return clipboard.WriteAll(text) }

var (
	errSensitiveClipboard = errors.New("skipping clipboard content marked as sensitive")
	errLargeClipboard     = errors.New("clipboard text too large, skipping")
)

func SystemClipboard() (Clipboard, error) {
	if err := configureClipboard(); err != nil {
		return nil, err
	}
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
	if err != nil && err != errLargeClipboard && err != errSensitiveClipboard {
		return err
	}
	if len(text) > clip.MaxText {
		err = errLargeClipboard
	}
	var hash string
	if err != nil {
		hash = err.Error()
		text = ""
	} else {
		hash = clip.Hash([]byte(text))
	}
	if s.hash == hash {
		return nil
	}
	if err != nil && s.send {
		log.Print(err)
	}
	if s.hash == "" {
		s.hash = hash
		return nil
	}
	s.hash = hash
	if clip.ValidText(text) && text != "" {
		s.lastLocalChange = now
	} else {
		s.lastLocalChange = time.Time{}
		text = ""
	}
	if s.send {
		s.pending = text
		s.nextSend = time.Time{}
		s.sendDelay = 0
	}
	return nil
}

func (s *syncState) apply(u update, now time.Time) (bool, error) {
	item := u.clip
	if u.baseline {
		s.latestRemoteTime, s.latestRemoteID = item.CreatedAt, item.ID
		return false, nil
	}
	if item.Kind != "text" || item.ID == "" ||
		item.CreatedAt.Before(s.latestRemoteTime) ||
		(item.CreatedAt.Equal(s.latestRemoteTime) && item.ID <= s.latestRemoteID) {
		return false, nil
	}
	if len(item.Text) > clip.MaxText || item.Text == "" || !clip.ValidText(item.Text) {
		log.Print("Received invalid clipboard text. Skipping it.")
		return false, nil
	}
	readErr := s.observe(now)
	// Compare local observation times. Hub timestamps only order remote clips.
	applied := item.Source.Node != u.node && u.receivedAt.After(s.lastLocalChange)
	hash := clip.Hash([]byte(item.Text))
	if applied && (readErr != nil || s.hash != hash) {
		if err := s.clipboard.Write(item.Text); err != nil {
			return false, err
		}
		s.hash = hash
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
	initialized := false
	for ctx.Err() == nil {
		started := time.Now()
		err := client.subscribe(ctx, updates, &initialized)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) >= 30*time.Second {
			delay = 0
		}
		log.Printf("Clipboard subscription lost: %v", err)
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
	if ctx.Err() != nil {
		return
	}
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
		log.Printf("Could not send clipboard text. Retrying: %v", err)
	}
	s.sendDelay = nextDelay(s.sendDelay)
	s.nextSend = time.Now().Add(s.sendDelay)
}

func Run(ctx context.Context, client *Client, clipboard Clipboard, send, receive bool) error {
	state := syncState{clipboard: clipboard, send: send}
	readFailed := state.observe(time.Now()) != nil
	if readFailed {
		log.Print("Could not read the system clipboard. Retrying.")
	}
	var updates chan update
	if receive {
		updates = make(chan update)
		go listen(ctx, client, updates)
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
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
