package agent

import (
	"errors"
	"testing"
	"time"
)

var errSyntheticBusy = errors.New("synthetic busy clipboard")

// seqFake is a clipboard with a change counter. Tests set seq themselves.
type seqFake struct {
	text string
	seq  uint64
	err  error
}

func (f *seqFake) Read() (Content, error) {
	if f.err != nil {
		return Content{}, f.err
	}
	return Content{text: f.text, seq: f.seq}, nil
}

func (f *seqFake) Write(content Content) error {
	f.text = content.text
	f.seq++
	return nil
}

// failingFocusClipboard reports the focus with each read, like the macOS
// script, and reports nothing when the read fails.
type failingFocusClipboard struct {
	fakeClipboard
	focus []string
}

func (f *failingFocusClipboard) reportsFocus() bool { return true }

func (f *failingFocusClipboard) Read() (Content, error) {
	content, err := f.fakeClipboard.Read()
	if err != nil {
		return Content{}, err
	}
	content.focus = f.focus
	return content, nil
}

func remoteText(id, text string, receivedAt time.Time) update {
	return update{node: "local", receivedAt: receivedAt,
		clip: sample(id, text, "other", receivedAt.Add(-time.Hour))}
}

func TestFailedReadKeepsExcludedAppSample(t *testing.T) {
	for _, failures := range []int{1, 2} {
		cb := &fakeClipboard{text: "initial"}
		filter := newAppFilter(Options{NoDefaultIgnores: true, IgnoreApps: []string{"SyntheticVault"}})
		filter.focus = focusScript("Editor", "SyntheticVault", "Editor")
		state := syncState{clipboard: cb, send: true, filter: filter}
		now := time.Now()
		_ = state.observe(now) // baseline
		_ = state.observe(now) // the manager is frontmost
		// The user copies, switches away, and the next reads fail.
		_ = cb.Write(Content{text: "synthetic secret"})
		cb.err = errSyntheticBusy
		for range failures {
			if state.observe(now) == nil {
				t.Fatal("read did not fail")
			}
		}
		cb.err = nil
		_ = state.observe(now)
		if !state.pending.empty() {
			t.Fatalf("change copied in an excluded app was queued after %d failed reads", failures)
		}
		_ = cb.Write(Content{text: "permitted"})
		_ = state.observe(now)
		if state.pending.text != "permitted" {
			t.Fatal("the excluded sample was not cleared by the successful read")
		}
	}
}

func TestFailedReadWithoutFocusReportKeepsSample(t *testing.T) {
	cb := &failingFocusClipboard{fakeClipboard: fakeClipboard{text: "initial"}, focus: []string{"Editor"}}
	filter := newAppFilter(Options{NoDefaultIgnores: true, IgnoreApps: []string{"SyntheticVault"}})
	filter.focus = func() ([]string, error) { return []string{"Editor"}, nil }
	state := syncState{clipboard: cb, send: true, filter: filter}
	now := time.Now()
	_ = state.observe(now)
	cb.focus = []string{"SyntheticVault"}
	_ = state.observe(now)
	_ = cb.Write(Content{text: "synthetic secret"})
	cb.focus = []string{"Editor"}
	cb.err = errSyntheticBusy
	_ = state.observe(now)
	if state.filter.warned {
		t.Fatal("a failed read was reported as unavailable focus detection")
	}
	cb.err = nil
	_ = state.observe(now)
	if !state.pending.empty() {
		t.Fatal("change copied in an excluded app was queued after a read without focus")
	}
}

func TestTransientEmptyBaselineDoesNotSendExistingContent(t *testing.T) {
	now := time.Now()
	results := make(chan uploadResult, 1)
	check := func(name string, state *syncState, cb *fakeClipboard) {
		t.Helper()
		cb.text = "synthetic existing"
		_ = state.observe(now)
		state.flush(t.Context(), failingSender{}, now, results)
		if !state.pending.empty() || state.uploadCancel != nil {
			t.Fatalf("%s: existing content was sent after a transient empty baseline", name)
		}
		_ = cb.Write(Content{text: "synthetic new copy"})
		_ = state.observe(now)
		if state.pending.text != "synthetic new copy" {
			t.Fatalf("%s: a new copy after the baseline was not queued", name)
		}
	}

	// Startup.
	cb := &fakeClipboard{}
	state := syncState{clipboard: cb, send: true, pauseKnown: true}
	_ = state.observe(now)
	check("startup", &state, cb)

	// Resume after a pause.
	cb = &fakeClipboard{text: "initial"}
	state = syncState{clipboard: cb, send: true}
	state.setPause(time.Time{}, now)
	state.setPause(now.Add(time.Hour), now)
	cb.text = ""
	state.setPause(time.Time{}, now)
	check("resume", &state, cb)

	// Reconnection.
	cb = &fakeClipboard{text: "initial"}
	state = syncState{clipboard: cb, send: true}
	state.setPause(time.Time{}, now)
	state.connectionLost()
	cb.text = ""
	state.setPause(time.Time{}, now)
	check("reconnect", &state, cb)

	// Two empty reads in a row confirm an empty clipboard.
	cb = &fakeClipboard{}
	state = syncState{clipboard: cb, send: true, pauseKnown: true}
	_ = state.observe(now)
	_ = state.observe(now)
	_ = cb.Write(Content{text: "synthetic first copy"})
	_ = state.observe(now)
	if state.pending.text != "synthetic first copy" {
		t.Fatal("a copy after a confirmed empty baseline was not queued")
	}
}

func TestSensitiveCopiesGetDistinctMarkersWithSequence(t *testing.T) {
	cb := &seqClipboard{seq: 1, err: errSensitiveClipboard}
	state := syncState{clipboard: cb, send: true, pauseKnown: true}
	start := time.Now()
	_ = state.observe(start)
	first := state.hash
	cb.seq = 2
	_ = state.observe(start.Add(2 * time.Second))
	if state.hash == first || state.held != state.hash || !state.pending.empty() {
		t.Fatal("two sensitive copies collapsed into one hash or were queued")
	}
	if applied, _ := state.apply(remoteText("1", "remote", start.Add(time.Second)), start.Add(3*time.Second)); applied {
		t.Fatal("a remote clip overwrote a freshly copied sensitive item")
	}
}

func TestSupersededUploadIsNotRetried(t *testing.T) {
	for _, next := range []struct {
		text string
		err  error
	}{{err: errSensitiveClipboard}, {}} {
		cb := &fakeClipboard{text: "initial"}
		state := syncState{clipboard: cb, send: true, pauseKnown: true}
		now := time.Now()
		_ = state.observe(now)
		_ = cb.Write(Content{text: "first synthetic clip"})
		_ = state.observe(now)
		results := make(chan uploadResult, 1)
		state.flush(t.Context(), failingSender{}, now, results)
		if state.uploadCancel == nil {
			t.Fatal("upload did not start")
		}
		cb.text, cb.err = next.text, next.err
		_ = state.observe(now)
		state.uploaded(<-results, now)
		if !state.pending.empty() {
			t.Fatalf("superseded clip was queued for retry after %v", next.err)
		}
	}
}

func TestMacEmptyReplyIsNotCached(t *testing.T) {
	for reply, want := range map[string]bool{
		"[]\n7 ":                     false,
		"[]\n7 changed":              false,
		"[]\n7 text:c3ludGhldGlj":    true,
		"[]\n7 sensitive":            true,
		"[]\n7 large-image":          true,
		"[\"Editor\"]\n7 image:AAAA": true,
	} {
		parsed, err := parseMacReply(reply)
		if err != nil {
			t.Fatal(err)
		}
		if parsed.cacheable() != want {
			t.Errorf("cacheable(%q) = %v", reply, !want)
		}
	}
}

func TestAppliedRemoteClipIsNotEchoedAfterEmptyRead(t *testing.T) {
	cb := &fakeClipboard{text: "initial"}
	state := syncState{clipboard: cb, send: true, pauseKnown: true}
	now := time.Now()
	_ = state.observe(now)
	if applied, err := state.apply(remoteText("1", "remote synthetic", now.Add(time.Second)), now.Add(2*time.Second)); err != nil || !applied {
		t.Fatal("remote clip was not applied")
	}
	_ = state.observe(now.Add(3 * time.Second))
	cb.text = ""
	_ = state.observe(now.Add(4 * time.Second))
	cb.text = "remote synthetic"
	_ = state.observe(now.Add(5 * time.Second))
	if !state.pending.empty() {
		t.Fatal("applied remote clip was sent back after a transient empty read")
	}
}

func TestNewSequenceWithoutContentIsLocalChange(t *testing.T) {
	start := time.Now()
	cb := &seqFake{text: "initial", seq: 1}
	state := syncState{clipboard: cb, send: true, pauseKnown: true}
	_ = state.observe(start)
	// Files are copied while an older remote clip downloads.
	cb.text, cb.seq = "", 2
	_ = state.observe(start.Add(2 * time.Second))
	if applied, _ := state.apply(remoteText("1", "remote", start.Add(time.Second)), start.Add(3*time.Second)); applied {
		t.Fatal("remote clip overwrote a copy without text or image")
	}
	if !state.pending.empty() {
		t.Fatal("a copy without text or image was queued")
	}
	// Files copied again read the same.
	cb.seq = 3
	_ = state.observe(start.Add(5 * time.Second))
	if applied, _ := state.apply(remoteText("2", "remote again", start.Add(4*time.Second)), start.Add(6*time.Second)); applied {
		t.Fatal("remote clip overwrote a repeated copy without text or image")
	}

	// An empty read without a new sequence number is not a local change.
	cb = &seqFake{text: "initial", seq: 1}
	state = syncState{clipboard: cb, send: true, pauseKnown: true}
	_ = state.observe(start)
	cb.text, cb.seq = "", 0
	_ = state.observe(start.Add(2 * time.Second))
	if applied, _ := state.apply(remoteText("3", "remote", start.Add(time.Second)), start.Add(3*time.Second)); !applied {
		t.Fatal("a transient empty read blocked a remote clip")
	}
}

func TestNewSequenceAllowsResyncOfHeldContent(t *testing.T) {
	now := time.Now()
	cb := &seqFake{text: "synthetic held", seq: 1}
	state := syncState{clipboard: cb, send: true, pauseKnown: true}
	_ = state.observe(now)
	// A transient empty read, then the same copy: still unsent.
	cb.text, cb.seq = "", 0
	_ = state.observe(now)
	cb.text, cb.seq = "synthetic held", 1
	_ = state.observe(now)
	if !state.pending.empty() {
		t.Fatal("held content was sent after a transient empty read")
	}
	// A real clear, then the user copies the same text again.
	cb.text, cb.seq = "", 2
	_ = state.observe(now)
	cb.text, cb.seq = "synthetic held", 3
	_ = state.observe(now)
	if state.pending.text != "synthetic held" {
		t.Fatal("a legitimate new copy of previously held content was not queued")
	}

	// A baseline without a sequence number never becomes sendable.
	cb = &seqFake{text: "synthetic held"}
	state = syncState{clipboard: cb, send: true, pauseKnown: true}
	_ = state.observe(now)
	cb.text = ""
	_ = state.observe(now)
	cb.text, cb.seq = "synthetic held", 7
	_ = state.observe(now)
	if !state.pending.empty() {
		t.Fatal("baseline content was sent when a sequence number appeared")
	}

	// Content copied again in an excluded app stays held under its new number.
	cb = &seqFake{text: "initial", seq: 1}
	filter := newAppFilter(Options{NoDefaultIgnores: true, IgnoreApps: []string{"SyntheticVault"}})
	filter.focus = func() ([]string, error) { return []string{"SyntheticVault"}, nil }
	state = syncState{clipboard: cb, send: true, pauseKnown: true, filter: filter}
	_ = state.observe(now)
	cb.text, cb.seq = "synthetic secret", 2
	_ = state.observe(now)
	cb.seq = 3
	_ = state.observe(now)
	state.filter.focus = func() ([]string, error) { return []string{"Editor"}, nil }
	_ = state.observe(now)
	cb.text, cb.seq = "", 0
	_ = state.observe(now)
	cb.text, cb.seq = "synthetic secret", 3
	_ = state.observe(now)
	if !state.pending.empty() {
		t.Fatal("excluded content copied twice was sent after a transient empty read")
	}
}

func TestOwnWriteDoesNotCountAsLocalChange(t *testing.T) {
	start := time.Now()
	cb := &seqFake{text: "initial", seq: 1}
	state := syncState{clipboard: cb, send: true, pauseKnown: true}
	_ = state.observe(start)
	if applied, _ := state.apply(remoteText("1", "remote synthetic", start.Add(time.Second)), start.Add(time.Second)); !applied {
		t.Fatal("remote clip was not applied")
	}
	_ = state.observe(start.Add(2 * time.Second))
	u := remoteText("2", "newer remote", start.Add(1500*time.Millisecond))
	u.clip.CreatedAt = start.Add(time.Hour)
	if applied, _ := state.apply(u, start.Add(3*time.Second)); !applied {
		t.Fatal("the agent's own write blocked a later remote clip")
	}
	if !state.pending.empty() {
		t.Fatal("an applied remote clip was queued")
	}
}
