// Package clip defines the wire model and the in-memory clipboard history.
package clip

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"sync"
	"time"
)

const MaxText = 1 << 20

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
	ttl      time.Duration
	now      func() time.Time
	lastID   int64
	suffix   string
}

func NewStore(maxClips int, ttl time.Duration) *Store {
	return &Store{maxClips: maxClips, ttl: ttl, now: time.Now, suffix: rand.Text()}
}

func snapshot(c Clip) Clip {
	c.Delivered = slices.Clone(c.Delivered)
	return c
}

// Add returns the current clip, whether it changed, and the IDs it displaced.
func (s *Store) Add(kind, mime string, data []byte, source Source) (Clip, bool, []string) {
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
		return snapshot(*current), changed, removed
	}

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
	return snapshot(c), true, append(removed, s.trim(now)...)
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

func (s *Store) Pin(id string, pinned bool) (Clip, bool, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.find(id)
	if at < 0 {
		return Clip{}, false, nil
	}
	s.entries[at].clip.Pinned = pinned
	c := snapshot(s.entries[at].clip)
	return c, true, s.trim(s.now())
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
	s.entries = slices.DeleteFunc(s.entries, func(item entry) bool {
		c := item.clip
		if c.Pinned {
			return false
		}
		if s.live(c, now) && unpinned < s.maxClips {
			unpinned++
			return false
		}
		removed = append(removed, c.ID)
		return true
	})
	return removed
}
