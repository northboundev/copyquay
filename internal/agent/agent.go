// Package agent syncs a desktop clipboard with the Copyquay hub.
package agent

import (
	"context"
	"errors"
	"log"
	"strconv"
	"time"

	"github.com/atotto/clipboard"
	"github.com/northboundev/copyquay/internal/clip"
)

type Clipboard interface {
	Read() (Content, error)
	Write(Content) error
}

// focusReporter is implemented by clipboards whose reads also report the
// applications that were focused just before the read.
type focusReporter interface {
	reportsFocus() bool
}

// Content is one clipboard state. seq is the platform's clipboard change
// counter when the backend knows it and zero otherwise. focus lists the
// focused applications reported by the read, if the backend reports them.
type Content struct {
	text  string
	image []byte
	seq   uint64
	focus []string
}

func (c Content) empty() bool { return c.text == "" && len(c.image) == 0 }

func (c Content) hash() string {
	if len(c.image) != 0 {
		return "image:" + clip.Hash(c.image)
	}
	return "text:" + clip.Hash([]byte(c.text))
}

var (
	errSensitiveClipboard = errors.New("skipping clipboard content marked as sensitive")
	errLargeClipboard     = errors.New("clipboard text too large, skipping")
	errInvalidText        = errors.New("clipboard text is not valid UTF-8 or contains NUL bytes, skipping")
	emptyHash             = Content{}.hash()
)

// maxSendAttempts bounds the uploads of one clipboard change.
const maxSendAttempts = 6

func SystemClipboard() (Clipboard, error) {
	if err := configureClipboard(); err != nil {
		return nil, err
	}
	if clipboard.Unsupported {
		return nil, errors.New("clipboard unavailable; on Linux install xclip or xsel for X11, or wl-clipboard for Wayland")
	}
	return &systemClipboard{}, nil
}

type syncState struct {
	clipboard        Clipboard
	send             bool
	filter           appFilter
	hash             string // "" while there is no baseline
	held             string // hash of the latest content that must not be sent
	heldSeq          uint64 // sequence number of the copy that produced held, zero if unknown
	seq              uint64 // latest known sequence number, zero if unknown
	emptyBaseline    int    // consecutive empty reads while taking a baseline
	ignoredSinceRead bool   // an excluded app was focused since the last successful read
	selfWrite        bool   // the agent wrote the clipboard and has not read it back yet
	lastLocalChange  time.Time
	latestRemoteTime time.Time
	latestRemoteID   string

	pending      Content
	nextSend     time.Time
	sendDelay    time.Duration
	sendAttempts int
	inflight     Content
	uploadGen    int
	uploadCancel context.CancelFunc

	// The hub is the only authority on pauses. pausedUntil only schedules
	// re-fetches of the pause state and never ends a pause by itself.
	pauseKnown  bool
	paused      bool
	pausedUntil time.Time
}

func (s *syncState) resetSend() {
	s.nextSend, s.sendDelay, s.sendAttempts = time.Time{}, 0, 0
}

func (s *syncState) observe(now time.Time) error {
	wasIgnored := s.filter.last
	reported := false
	if r, ok := s.clipboard.(focusReporter); ok {
		reported = r.reportsFocus()
	}
	focusIgnored := false
	if s.send && !reported {
		focusIgnored = s.filter.sample()
	}
	content, err := s.clipboard.Read()
	if s.send && reported {
		switch {
		case content.focus != nil:
			focusIgnored = s.filter.match(content.focus, nil)
		case err == nil:
			// No application is frontmost.
			s.filter.last = false
		}
		// Otherwise the read failed before it reported the focus. Keep the
		// previous sample instead of reporting detection as unavailable.
	}
	// A change that only a later read sees may have been made while an
	// excluded app was focused, so remember it until a read succeeds.
	s.ignoredSinceRead = s.ignoredSinceRead || wasIgnored || focusIgnored
	seq := content.seq
	if err == nil {
		switch {
		case len(content.image) != 0:
			_, err = inspectImage(content.image)
		case len(content.text) > clip.MaxText:
			err = errLargeClipboard
		case !clip.ValidText(content.text):
			err = errInvalidText
		}
	}
	var hash string
	skipped := false
	switch {
	case err == nil:
		hash = content.hash()
	case errors.Is(err, errLargeClipboard), errors.Is(err, errSensitiveClipboard), errors.Is(err, errInvalidText),
		errors.Is(err, errLargeImage), errors.Is(err, errInvalidImage):
		hash = err.Error()
		if seq != 0 {
			// Unreadable content has no hash. Each copy gets its own marker so
			// that copying one password twice is still a change.
			hash += "#" + strconv.FormatUint(seq, 10)
		}
		content = Content{}
		skipped = true
	default:
		return err
	}
	ignored := s.ignoredSinceRead
	s.ignoredSinceRead = false
	// copied is false only when the clipboard reads as empty.
	copied := skipped || !content.empty()
	recopied := seq != 0 && s.seq != 0 && seq != s.seq
	if seq != 0 {
		s.seq = seq
	}
	if s.selfWrite {
		s.selfWrite = false
		if hash == s.hash {
			// The sequence moved because of the agent's own write.
			if hash == s.held {
				s.heldSeq = seq
			}
			return nil
		}
	}
	if s.hash == "" {
		// Take a baseline. Existing contents are never sent. An empty read can
		// be a transient failure of the clipboard tool, so only a second one in
		// a row confirms an empty clipboard.
		if !copied {
			s.emptyBaseline++
			if s.emptyBaseline < 2 {
				return nil
			}
		}
		s.emptyBaseline = 0
		s.hash = hash
		if copied {
			s.held, s.heldSeq = hash, seq
		}
		return nil
	}
	if s.hash == hash {
		// A new copy that reads the same, such as content without text or image
		// copied twice or unsent content copied again, is still a local change
		// that a remote clip must not overwrite.
		if recopied && (!copied || hash == s.held) {
			s.lastLocalChange = now
			if copied {
				s.heldSeq = seq
			}
		}
		return nil
	}
	if err != nil && s.send {
		log.Print(err)
	}
	previous := s.hash
	s.hash = hash
	// The change supersedes the upload in progress, which must not be retried.
	s.inflight = Content{}
	if !copied {
		// Keep held. An empty read can be a transient failure of the clipboard
		// tool, and the previous contents may return. A new sequence number
		// shows a real copy without text or image, such as files.
		if recopied {
			s.lastLocalChange = now
		}
		if s.send {
			s.pending = Content{}
			s.resetSend()
		}
		return nil
	}
	s.lastLocalChange = now
	if !s.send {
		return nil
	}
	// Unsent content that returns after an empty read stays unsent, unless a
	// new sequence number shows that it was copied again.
	newCopy := s.heldSeq != 0 && seq != 0 && seq != s.heldSeq
	switch {
	case skipped:
	case ignored || s.filter.sample():
		// An excluded app was focused at a sample since the last successful
		// read, just before this read or just after it.
		skipped = true
	case previous == emptyHash && hash == s.held && !newCopy:
		skipped = true
	}
	s.pending = Content{}
	s.resetSend()
	if skipped {
		s.held, s.heldSeq = hash, seq
		return nil
	}
	s.pending = content
	return nil
}

// connectionLost forgets the pause state. Changes observed until the next
// connection are not sent, because the hub may have paused syncing meanwhile.
func (s *syncState) connectionLost() {
	s.pauseKnown = false
	s.pending = Content{}
	s.resetSend()
	s.cancelUpload()
}

// setPause applies the hub's pause state. A zero time means not paused. Any
// other time means paused until the hub reports otherwise, whatever the local
// clock says.
func (s *syncState) setPause(until, now time.Time) {
	resync := !s.pauseKnown || s.paused
	s.pauseKnown = true
	if !until.IsZero() {
		s.paused, s.pausedUntil = true, until
		s.pending = Content{}
		s.resetSend()
		s.cancelUpload()
		return
	}
	s.paused, s.pausedUntil = false, time.Time{}
	if resync {
		// Whatever was copied while paused or disconnected stays local. If the
		// read fails, the first successful observation becomes the baseline.
		s.pending = Content{}
		s.resetSend()
		s.hash, s.emptyBaseline = "", 0
		_ = s.observe(now)
	}
}

func (s *syncState) newRemote(item clip.Clip) bool {
	return (item.Kind == "text" || item.Kind == "image") && item.ID != "" &&
		(item.CreatedAt.After(s.latestRemoteTime) ||
			item.CreatedAt.Equal(s.latestRemoteTime) && item.ID > s.latestRemoteID)
}

func (s *syncState) markRemote(item clip.Clip) {
	s.latestRemoteTime, s.latestRemoteID = item.CreatedAt, item.ID
}

func (s *syncState) apply(u update, now time.Time) (bool, error) {
	item := u.clip
	if u.baseline {
		s.markRemote(item)
		return false, nil
	}
	if !s.newRemote(item) {
		return false, nil
	}
	if u.node == item.Source.Node || s.paused {
		s.markRemote(item)
		return false, nil
	}

	content := Content{text: item.Text, image: u.image}
	if item.Kind == "text" && (len(item.Text) > clip.MaxText || item.Text == "" || !clip.ValidText(item.Text)) {
		log.Print("Received invalid clipboard text. Skipping it.")
		return false, nil
	}
	readErr := s.observe(now)
	// Compare local observation times. Hub timestamps only order remote clips.
	applied := u.receivedAt.After(s.lastLocalChange)
	hash := content.hash()
	if applied && (readErr != nil || s.hash != hash) {
		if err := s.clipboard.Write(content); err != nil {
			return false, err
		}
		s.hash, s.emptyBaseline, s.selfWrite = hash, 0, true
		s.heldSeq = 0
	} else if applied {
		s.heldSeq = s.seq
	}
	if applied {
		// Never send the applied clip back, even after a transient empty read.
		s.held = hash
		s.pending = Content{}
		s.resetSend()
		s.cancelUpload()
	}
	s.markRemote(item)
	return applied, nil
}

func nextDelay(delay time.Duration) time.Duration {
	return min(max(delay*2, time.Second), 30*time.Second)
}

func listen(ctx context.Context, client *Client, updates chan<- update, receive bool) {
	defer close(updates)
	var delay time.Duration
	initialized := false
	for ctx.Err() == nil {
		started := time.Now()
		err := client.subscribe(ctx, updates, &initialized, receive)
		select {
		case updates <- update{disconnected: true}:
		case <-ctx.Done():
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

type sender interface {
	send(context.Context, Content) error
}

type uploadResult struct {
	gen int
	err error
}

// flush starts uploading the pending change in the background so that pause
// events and remote clips keep being processed during a slow upload.
func (s *syncState) flush(ctx context.Context, client sender, now time.Time, results chan<- uploadResult) {
	if s.uploadCancel != nil || s.pending.empty() || !s.pauseKnown || s.paused || now.Before(s.nextSend) {
		return
	}
	s.uploadGen++
	gen, content := s.uploadGen, s.pending
	s.pending, s.inflight = Content{}, content
	ctx, cancel := context.WithCancel(ctx)
	s.uploadCancel = cancel
	go func() {
		err := client.send(ctx, content)
		select {
		case results <- uploadResult{gen: gen, err: err}:
		case <-ctx.Done():
		}
	}()
}

func (s *syncState) cancelUpload() {
	if s.uploadCancel != nil {
		s.uploadCancel()
		s.uploadCancel = nil
	}
	s.inflight = Content{}
}

func (s *syncState) uploaded(result uploadResult, now time.Time) {
	if result.gen != s.uploadGen || s.uploadCancel == nil {
		return
	}
	content := s.inflight
	s.cancelUpload()
	if result.err == nil {
		s.resetSend()
		return
	}
	var status statusError
	if errors.As(result.err, &status) && (status == 400 || status == 413 || status == 415) {
		log.Print("The hub rejected the clipboard item.")
		return
	}
	if content.empty() || !s.pending.empty() || s.paused || !s.pauseKnown {
		// A newer change, a pause or a lost connection supersedes the retry.
		return
	}
	s.sendAttempts++
	if s.sendAttempts >= maxSendAttempts {
		log.Printf("Could not send clipboard item after %d attempts. Dropping it: %v", s.sendAttempts, result.err)
		s.resetSend()
		return
	}
	if s.sendAttempts == 1 {
		log.Printf("Could not send clipboard item. Retrying: %v", result.err)
	}
	s.sendDelay = nextDelay(s.sendDelay)
	s.nextSend = now.Add(s.sendDelay)
	s.pending = content
}

type imageFetch struct {
	update
	cancel context.CancelFunc
}

type imageResult struct {
	fetch *imageFetch
	data  []byte
	err   error
}

func startImageFetch(ctx context.Context, client *Client, u update, results chan<- imageResult) *imageFetch {
	ctx, cancel := context.WithCancel(ctx)
	fetch := &imageFetch{update: u, cancel: cancel}
	go func() {
		data, err := client.blob(ctx, u.clip)
		select {
		case results <- imageResult{fetch: fetch, data: data, err: err}:
		case <-ctx.Done():
		}
	}()
	return fetch
}

type pauseResult struct {
	gen   int
	until time.Time
	err   error
}

// refetchDelay is how long to wait before asking the hub again whether a pause
// has ended. The hub also announces the end over the event stream, so this is
// a fallback that tolerates clock differences in both directions.
func refetchDelay(until, now time.Time, retry *time.Duration) time.Duration {
	wait := until.Sub(now)
	if wait <= 0 {
		// The local clock says the pause is over but the hub disagrees.
		*retry = nextDelay(*retry)
		return *retry
	}
	*retry = 0
	return min(max(wait, time.Second), 5*time.Minute)
}

func Run(ctx context.Context, client *Client, clipboard Clipboard, opts Options) error {
	state := syncState{clipboard: clipboard, send: opts.Send, filter: newAppFilter(opts)}
	defer state.cancelUpload()
	readFailed := state.observe(time.Now()) != nil
	if readFailed {
		log.Print("Could not read the system clipboard. Retrying.")
	}
	updates := make(chan update)
	go listen(ctx, client, updates, opts.Receive)
	var fetching *imageFetch
	results := make(chan imageResult)
	uploads := make(chan uploadResult)
	pauses := make(chan pauseResult)
	cancelImage := func() {
		if fetching != nil {
			fetching.cancel()
			fetching = nil
		}
	}
	defer cancelImage()
	apply := func(u update, now time.Time) {
		applied, err := state.apply(u, now)
		if err != nil {
			log.Print("Could not update the system clipboard.")
		} else if applied && client.ack(ctx, u.clip.ID) != nil && ctx.Err() == nil {
			log.Print("Copied, but could not confirm delivery to the hub.")
		}
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	refetch := time.NewTimer(0)
	refetch.Stop()
	defer refetch.Stop()
	pauseGen := 0
	var pauseRetry time.Duration
	applyPause := func(until, now time.Time) {
		pauseGen++
		refetch.Stop()
		state.setPause(until, now)
		if !state.paused {
			pauseRetry = 0
			return
		}
		if fetching != nil {
			state.markRemote(fetching.clip)
			cancelImage()
		}
		refetch.Reset(refetchDelay(state.pausedUntil, now, &pauseRetry))
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-refetch.C:
			if !state.pauseKnown || !state.paused {
				continue
			}
			gen := pauseGen
			go func() {
				until, err := client.pause(ctx)
				select {
				case pauses <- pauseResult{gen: gen, until: until, err: err}:
				case <-ctx.Done():
				}
			}()
		case result := <-pauses:
			if result.gen != pauseGen || !state.pauseKnown {
				continue
			}
			if result.err != nil {
				pauseRetry = nextDelay(pauseRetry)
				refetch.Reset(pauseRetry)
				continue
			}
			applyPause(result.until, time.Now())
		case result := <-uploads:
			state.uploaded(result, time.Now())
		case <-ticker.C:
			if state.paused {
				continue
			}
			now := time.Now()
			err := state.observe(now)
			if err != nil && !readFailed {
				log.Print("Could not read the system clipboard. Retrying.")
			}
			readFailed = err != nil
			if !readFailed {
				state.flush(ctx, client, now, uploads)
			}
		case result := <-results:
			if fetching != result.fetch {
				continue
			}
			cancelImage()
			u := result.fetch.update
			switch {
			case result.err == nil:
				u.image = result.data
				apply(u, time.Now())
			case errors.Is(result.err, errLargeImage), errors.Is(result.err, errInvalidImage), result.err == statusError(404):
				state.markRemote(u.clip)
				log.Print("Received an unavailable, oversized or unsupported clipboard image. Skipping it.")
			default:
				log.Print("Could not download the clipboard image.")
			}
		case u, ok := <-updates:
			if !ok {
				return nil
			}
			now := time.Now()
			switch {
			case u.disconnected:
				pauseGen++
				refetch.Stop()
				state.connectionLost()
				cancelImage()
			case u.pause != nil:
				applyPause(*u.pause, now)
			default:
				if !u.baseline && state.newRemote(u.clip) {
					if fetching != nil {
						current := fetching.clip
						if u.clip.CreatedAt.Before(current.CreatedAt) ||
							(u.clip.CreatedAt.Equal(current.CreatedAt) && u.clip.ID <= current.ID) {
							continue
						}
						cancelImage()
					}
					if u.clip.Kind == "image" && u.node != u.clip.Source.Node && !state.paused {
						if !supportedImageMIME(u.clip.MIME) {
							// Mark it as seen so an older clip never replaces a newer
							// one this agent cannot paste.
							state.markRemote(u.clip)
							log.Print("Received an image format the agent cannot paste. Skipping it.")
							continue
						}
						fetching = startImageFetch(ctx, client, u, results)
						continue
					}
				}
				apply(u, now)
			}
		}
	}
}
