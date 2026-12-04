package clip

import (
	"slices"
	"testing"
	"time"
)

func TestStoreRetentionAndPins(t *testing.T) {
	store := NewStore(2, time.Hour)
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	add := func(text string) Clip {
		item, changed, _ := store.Add("text", "text/plain", []byte(text), Source{Node: "alpha"})
		if !changed {
			t.Fatal("expected a new clip")
		}
		return item
	}

	pinned := add("keep this")
	if c, ok, _ := store.Pin(pinned.ID, true); !ok || !c.Pinned {
		t.Fatal("pin failed")
	}
	evicted := add("will be evicted")
	second := add("second")
	newest := add("newest")
	clips := store.List(10)
	if len(clips) != 3 || clips[0].ID != newest.ID || clips[1].ID != second.ID || clips[2].ID != pinned.ID {
		t.Fatalf("unexpected history: %+v", clips)
	}
	if !(newest.ID > second.ID && second.ID > evicted.ID) {
		t.Fatal("IDs should sort even for clips created at the same time")
	}

	now = now.Add(time.Hour)
	if got := store.List(10); len(got) != 1 || got[0].ID != pinned.ID {
		t.Fatalf("TTL should hide unpinned clips at the deadline: %+v", got)
	}
	if expired := store.Expire(); !slices.Equal(expired, []string{newest.ID, second.ID}) {
		t.Fatalf("wrong expiry results: %v", expired)
	}
	if _, ok, removed := store.Pin(pinned.ID, false); !ok || !slices.Equal(removed, []string{pinned.ID}) {
		t.Fatal("unpinning an expired item should remove it")
	}
}

func TestStoreDedupAndDelivery(t *testing.T) {
	store := NewStore(3, time.Hour)
	now := time.Now().UTC()
	store.now = func() time.Time { return now }
	add := func(node string) (Clip, bool, []string) {
		return store.Add("text", "text/plain", []byte("synthetic"), Source{Node: node})
	}

	first, _, _ := add("alpha")
	ack, ok, changed := store.Ack(first.ID, "beta")
	if !ok || !changed || !slices.Equal(ack.Delivered, []string{"beta"}) {
		t.Fatal("first ack was not recorded")
	}
	ack.Delivered[0] = "edited by caller"
	if ack, _, changed = store.Ack(first.ID, "beta"); changed || ack.Delivered[0] != "beta" {
		t.Fatal("acks should be idempotent and snapshots should be independent")
	}

	now = now.Add(time.Minute)
	same, changed, _ := add("alpha")
	if changed || !same.CreatedAt.Equal(first.CreatedAt) || same.ID != first.ID {
		t.Fatal("a duplicate from the same node should not refresh the clip")
	}
	other, changed, _ := add("charlie")
	if !changed || other.ID != first.ID || !other.CreatedAt.Equal(now) ||
		other.Source.Node != "charlie" || len(other.Delivered) != 0 {
		t.Fatal("a duplicate from a different node should refresh the same clip")
	}
}
