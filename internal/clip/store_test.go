package clip

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestStoreRetentionAndPins(t *testing.T) {
	store := NewStore(2, time.Hour, DefaultMaxBytes)
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	add := func(text string) Clip {
		item, changed, _, err := store.Add("text", "text/plain", []byte(text), Source{Node: "alpha"})
		if err != nil || !changed {
			t.Fatal("expected a new clip")
		}
		return item
	}

	pinned := add("keep this")
	if c, _, err := store.Pin(pinned.ID, true); err != nil || !c.Pinned {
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
	if _, removed, err := store.Pin(pinned.ID, false); err != nil || !slices.Equal(removed, []string{pinned.ID}) {
		t.Fatal("unpinning an expired item should remove it")
	}
}

func TestStoreDedupAndDelivery(t *testing.T) {
	store := NewStore(3, time.Hour, DefaultMaxBytes)
	now := time.Now().UTC()
	store.now = func() time.Time { return now }
	add := func(node string) (Clip, bool, []string) {
		item, changed, removed, err := store.Add("text", "text/plain", []byte("synthetic"), Source{Node: node})
		if err != nil {
			t.Fatal(err)
		}
		return item, changed, removed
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

func TestStoreByteBudget(t *testing.T) {
	store := NewStore(10, time.Hour, 10)
	add := func(kind, data string) Clip {
		t.Helper()
		item, _, _, err := store.Add(kind, "synthetic", []byte(data), Source{})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	oldest := add("text", "old")
	pinned := add("image", "keep")
	if _, _, err := store.Pin(pinned.ID, true); err != nil {
		t.Fatal(err)
	}
	recent := add("text", "new")
	item, _, evicted, err := store.Add("image", "synthetic", []byte("add"), Source{})
	if err != nil || !slices.Equal(evicted, []string{oldest.ID}) {
		t.Fatalf("want eviction of oldest unpinned clip, got %v, %v", evicted, err)
	}
	if _, changed, evicted, err := store.Add("text", "synthetic", []byte("too big"), Source{}); err != ErrCapacity || changed || len(evicted) != 0 {
		t.Fatalf("rejected insert changed history: changed=%v evicted=%v err=%v", changed, evicted, err)
	}
	if clips := store.List(10); len(clips) != 3 || clips[0].ID != item.ID || clips[1].ID != recent.ID || clips[2].ID != pinned.ID {
		t.Fatalf("unexpected retained clips: %+v", clips)
	}
	if !store.Delete(pinned.ID) {
		t.Fatal("could not delete pinned image")
	}
	add("image", "fits")
	if store.bytes != 10 {
		t.Fatalf("stored bytes = %d, want 10", store.bytes)
	}
}

func TestStorePinLimit(t *testing.T) {
	store := NewStore(2, time.Hour, DefaultMaxBytes)
	var first Clip
	for i := 0; i <= MaxPinned; i++ {
		item, _, _, err := store.Add("text", "text/plain", []byte(fmt.Sprint(i)), Source{})
		if err != nil {
			t.Fatal(err)
		}
		switch i {
		case 0:
			first = item
		case MaxPinned:
			if _, _, err := store.Pin(first.ID, true); err != nil {
				t.Fatal("pinning an already pinned clip should succeed")
			}
			if _, _, err := store.Pin(item.ID, true); err != ErrPinLimit {
				t.Fatalf("pinning clip beyond the cap returned %v", err)
			}
			if _, _, err := store.Pin(first.ID, false); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := store.Pin(item.ID, true); err != nil {
			t.Fatal(err)
		}
	}
}
