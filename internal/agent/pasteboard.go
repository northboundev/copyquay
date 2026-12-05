package agent

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/northboundev/copyquay/internal/clip"
)

var errPasteboardChanged = errors.New("pasteboard changed during read")

// macReply is one answer of the macOS pasteboard script. Its first line lists
// the focused application, and its second line is either "unchanged" or the
// pasteboard change count followed by the contents.
type macReply struct {
	focus     []string
	unchanged bool
	change    uint64
	kind      string // "", "text", "image" or "text+image"
	content   Content
	err       error
}

func parseMacReply(out string) (macReply, error) {
	invalid := errors.New("invalid pasteboard response")
	focusLine, rest, ok := strings.Cut(strings.TrimRight(out, "\n"), "\n")
	if !ok {
		return macReply{}, invalid
	}
	var reply macReply
	if focusLine != "" && json.Unmarshal([]byte(focusLine), &reply.focus) != nil {
		return macReply{}, invalid
	}
	if rest == "unchanged" {
		reply.unchanged = true
		return reply, nil
	}
	count, body, _ := strings.Cut(rest, " ")
	change, err := strconv.ParseUint(count, 10, 64)
	if err != nil {
		return macReply{}, invalid
	}
	reply.change = change
	kind, encoded, _ := strings.Cut(body, ":")
	switch kind {
	case "":
	case "sensitive":
		reply.err = errSensitiveClipboard
	case "large-image":
		reply.err = errLargeImage
	case "large-text":
		reply.err = errLargeClipboard
	case "invalid":
		reply.err = errInvalidImage
	case "changed":
		reply.err = errPasteboardChanged
	case "text", "text+image", "image":
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return macReply{}, invalid
		}
		reply.kind = kind
		switch {
		case kind == "image":
			reply.content.image = data
		case len(data) > clip.MaxText:
			reply.err = errLargeClipboard
		default:
			reply.content.text = string(data)
		}
	default:
		return macReply{}, invalid
	}
	reply.content.seq = change
	reply.content.focus = reply.focus
	return reply, nil
}

// cacheable reports whether the reply describes its change count for good. An
// empty reply can come from a read between clearContents and setData, or from
// a lazy item such as a Universal Clipboard copy that failed to load, so the
// same change count is read again.
func (r macReply) cacheable() bool {
	switch r.err {
	case nil:
		return r.kind != ""
	case errSensitiveClipboard, errLargeImage, errLargeClipboard, errInvalidImage:
		return true
	}
	return false
}
