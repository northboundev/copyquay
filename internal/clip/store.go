// Package clip defines the wire model and the in-memory clipboard history.
package clip

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	MaxText         = 1 << 20
	DefaultMaxBytes = 256 << 20
	MaxPinned       = 100
)

var (
	ErrCapacity = errors.New("Clipboard history has no room for this item. Unpin or delete clips to free space.")
	ErrPinLimit = fmt.Errorf("Only %d clips can be pinned. Unpin a clip first.", MaxPinned)
	ErrNotFound = errors.New("That clip is no longer available.")
)

func ValidText(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

type Source struct {
	Node string `json:"node"`
	OS   string `json:"os"`
}

type Clip struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Text      string    `json:"text,omitempty"`
	Size      int       `json:"size"`
	MIME      string    `json:"mime"`
	SHA256    string    `json:"sha256"`
	Source    Source    `json:"source"`
	CreatedAt time.Time `json:"createdAt"`
	Pinned    bool      `json:"pinned"`
	Delivered []string  `json:"delivered"`
}

func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type entry struct {
	clip Clip
	blob []byte
}

type Store struct {
	mu       sync.Mutex
	entries  []entry // newest first, including pins
	maxClips int
	maxBytes int64
	bytes    int64
	ttl      time.Duration
	now      func() time.Time
	lastID   int64
	suffix   string
}

func NewStore(maxClips int, ttl time.Duration, maxBytes int64) *Store {
	return &Store{maxClips: maxClips, maxBytes: maxBytes, ttl: ttl, now: time.Now, suffix: rand.Text()}
}

func snapshot(c Clip) Clip {
	c.Delivered = slices.Clone(c.Delivered)
	return c
}

// Add returns the current clip, whether it changed, and the IDs it displaced.
func (s *Store) Add(kind, mime string, data []byte, source Source) (Clip, bool, []string, error) {
	hash := Hash(data)
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now().UTC()
	removed := s.trim(now)
	if len(s.entries) != 0 && s.entries[0].clip.SHA256 == hash {
		current := &s.entries[0].clip
		changed := current.Source.Node != source.Node
		if changed {
			current.CreatedAt = now
			current.Source = source
			current.Delivered = []string{}
		}
		return snapshot(*current), changed, removed, nil
	}

	// Find the oldest unpinned clips needed to make room before evicting any.
	available := s.maxBytes - s.bytes
	at := len(s.entries)
	for at > 0 && available < int64(len(data)) {
		at--
		if c := s.entries[at].clip; !c.Pinned {
			available += int64(c.Size)
		}
	}
	if available < int64(len(data)) {
		return Clip{}, false, removed, ErrCapacity
	}
	s.removeFrom(at, &removed, func(c Clip) bool { return !c.Pinned })

	// A logical timestamp keeps IDs sortable if two inserts share a timestamp
	// or the wall clock steps backwards.
	s.lastID = max(s.lastID+1, now.UnixNano())
	c := Clip{
		ID: fmt.Sprintf("%016x-%s", s.lastID, s.suffix), Kind: kind, Size: len(data),
		MIME: mime, SHA256: hash, Source: source, CreatedAt: now, Delivered: []string{},
	}
	var blob []byte
	if kind == "text" {
		c.Text = string(data)
	} else {
		blob = slices.Clone(data)
	}
	s.entries = slices.Insert(s.entries, 0, entry{clip: c, blob: blob})
	s.bytes += int64(c.Size)
	return snapshot(c), true, append(removed, s.trim(now)...), nil
}

func (s *Store) List(limit int) []Clip {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	result := make([]Clip, 0, min(limit, len(s.entries)))
	for _, item := range s.entries {
		if len(result) == limit {
			break
		}
		if s.live(item.clip, now) {
			result = append(result, snapshot(item.clip))
		}
	}
	return result
}

// Blob returns a shared, immutable byte slice.
func (s *Store) Blob(id string) ([]byte, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.find(id)
	if at < 0 || s.entries[at].clip.Kind != "image" {
		return nil, "", false
	}
	item := s.entries[at]
	return item.blob, item.clip.MIME, true
}

func (s *Store) Pin(id string, pinned bool) (Clip, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.find(id)
	if at < 0 {
		return Clip{}, nil, ErrNotFound
	}
	if pinned && !s.entries[at].clip.Pinned {
		count := 0
		for _, item := range s.entries {
			if item.clip.Pinned {
				count++
			}
			if count == MaxPinned {
				return Clip{}, nil, ErrPinLimit
			}
		}
	}
	s.entries[at].clip.Pinned = pinned
	c := snapshot(s.entries[at].clip)
	return c, s.trim(s.now()), nil
}

func (s *Store) Ack(id, node string) (Clip, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.find(id)
	if at < 0 {
		return Clip{}, false, false
	}
	c := &s.entries[at].clip
	changed := !slices.Contains(c.Delivered, node)
	if changed {
		c.Delivered = append(c.Delivered, node)
	}
	return snapshot(*c), true, changed
}

func (s *Store) Delete(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.find(id)
	if at < 0 {
		return false
	}
	s.bytes -= int64(s.entries[at].clip.Size)
	s.entries = slices.Delete(s.entries, at, at+1)
	return true
}

func (s *Store) Expire() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.trim(s.now())
}

func (s *Store) find(id string) int {
	now := s.now()
	return slices.IndexFunc(s.entries, func(item entry) bool {
		return item.clip.ID == id && s.live(item.clip, now)
	})
}

func (s *Store) live(c Clip, now time.Time) bool {
	return c.Pinned || now.Before(c.CreatedAt.Add(s.ttl))
}

func (s *Store) trim(now time.Time) []string {
	var removed []string
	unpinned := 0
	s.removeFrom(0, &removed, func(c Clip) bool {
		if c.Pinned {
			return false
		}
		if s.live(c, now) && unpinned < s.maxClips {
			unpinned++
			return false
		}
		return true
	})
	return removed
}

func (s *Store) removeFrom(at int, removed *[]string, matches func(Clip) bool) {
	kept := slices.DeleteFunc(s.entries[at:], func(item entry) bool {
		if !matches(item.clip) {
			return false
		}
		s.bytes -= int64(item.clip.Size)
		*removed = append(*removed, item.clip.ID)
		return true
	})
	s.entries = s.entries[:at+len(kept)]
}
