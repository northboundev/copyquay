package agent

import (
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atotto/clipboard"
	"github.com/northboundev/copyquay/internal/clip"
)

type systemClipboard struct{}

var errClipboardChanged = errors.New("clipboard changed during read")

func waylandClipboard() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" && hasCommand("wl-copy") && hasCommand("wl-paste")
}

func (systemClipboard) Read() (Content, error) {
	wayland := waylandClipboard()
	var probe []string
	var seq uint64
	switch {
	case wayland:
		// Wayland offers no clipboard change counter.
		probe = []string{"wl-paste", "--list-types"}
	case hasCommand("xclip"):
		probe = []string{"xclip", "-selection", "clipboard", "-t", "TARGETS", "-o"}
		seq = x11Timestamp()
	default:
		text, err := clipboard.ReadAll()
		if isCommandExit(err) {
			return Content{}, nil
		}
		return Content{text: text}, err
	}
	types, err := clipboardTypes(probe)
	if err != nil {
		return Content{seq: seq}, err
	}
	imageType, hasText := linuxTargets(types)
	var content Content
	if imageType == "" || hasText {
		// Office suites offer a rendering next to the text. Text wins unless it
		// is only the URL or name of an image copied from a browser.
		data, err := readLinuxTarget(wayland, "text", clip.MaxText)
		switch {
		case err == errLargeImage:
			return Content{seq: seq}, errLargeClipboard
		case err != nil:
			return Content{}, err
		}
		content.text = string(data)
	}
	if imageType != "" && preferImage(content.text) {
		data, err := readLinuxTarget(wayland, imageType, maxImageBytes)
		if err != nil {
			return Content{seq: seq}, err
		}
		content = Content{image: data}
	}
	if content.empty() {
		return Content{seq: seq}, nil
	}
	// The tools query types and contents separately. Check again in case the
	// selection changed to a password manager's selection during the read.
	if _, err := clipboardTypes(probe); err != nil {
		return Content{seq: seq}, err
	}
	if seq != 0 && x11Timestamp() != seq {
		return Content{}, errClipboardChanged
	}
	content.seq = seq
	return content, nil
}

// x11Timestamp returns the X server time at which the clipboard owner took
// the selection, which changes with every copy. It returns zero when the
// clipboard has no owner or the owner does not report the time.
func x11Timestamp() uint64 {
	out, err := clipboardOutput(time.Second, 64, "xclip", "-selection", "clipboard", "-t", "TIMESTAMP", "-o")
	if err != nil {
		return 0
	}
	return parseX11Timestamp(out)
}

// parseX11Timestamp reads xclip's decimal output, or the raw native integer
// that older versions write.
func parseX11Timestamp(out []byte) uint64 {
	if v, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil {
		// X server times are 32 bits. Xlib may hand them over sign-extended.
		return uint64(uint32(v))
	}
	switch len(out) {
	case 4:
		return uint64(binary.LittleEndian.Uint32(out))
	case 8:
		return uint64(uint32(binary.LittleEndian.Uint64(out)))
	}
	return 0
}

// linuxTargets picks the image type to read, if any, and reports whether the
// selection also offers text. File managers offer an icon next to copied
// files, which is not an image copy.
func linuxTargets(types []string) (imageType string, hasText bool) {
	if types == nil {
		// The owner did not answer the TARGETS query. Try text.
		return "", true
	}
	files := false
	for _, t := range types {
		switch strings.ToLower(t) {
		case "text/plain", "text/plain;charset=utf-8", "utf8_string", "string", "text":
			hasText = true
		case "text/uri-list", "x-special/gnome-copied-files", "application/x-kde-cutselection":
			files = true
		}
	}
	if !files {
		for _, mime := range []string{"image/png", "image/jpeg"} {
			if slices.Contains(types, mime) {
				return mime, hasText
			}
		}
	}
	return "", hasText
}

func readLinuxTarget(wayland bool, target string, limit int) ([]byte, error) {
	var data []byte
	var err error
	switch {
	case wayland:
		data, err = clipboardOutput(time.Second, limit, "wl-paste", "--type", target, "--no-newline")
	case target == "text":
		data, err = clipboardOutput(time.Second, limit, "xclip", "-selection", "clipboard", "-o")
	default:
		data, err = clipboardOutput(time.Second, limit, "xclip", "-selection", "clipboard", "-t", target, "-o")
	}
	if isCommandExit(err) {
		// An empty selection or a selection without this type makes paste exit nonzero.
		return nil, nil
	}
	return data, err
}

func (systemClipboard) Write(content Content) error {
	if len(content.image) == 0 {
		return clipboard.WriteAll(content.text)
	}
	switch {
	case waylandClipboard():
		return clipboardInput(content.image, "wl-copy", "--type", "image/png")
	case hasCommand("xclip"):
		return clipboardInput(content.image, "xclip", "-selection", "clipboard", "-t", "image/png", "-i")
	default:
		return errors.New("image clipboard requires wl-clipboard or xclip")
	}
}

func hasCommand(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func isCommandExit(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit)
}

func clipboardTypes(probe []string) ([]string, error) {
	data, err := clipboardOutput(time.Second, 64<<10, probe[0], probe[1:]...)
	if isCommandExit(err) {
		// X11 owners may provide text without answering the TARGETS query.
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	types := strings.Fields(string(data))
	if slices.Contains(types, "x-kde-passwordManagerHint") {
		return nil, errSensitiveClipboard
	}
	return types, nil
}
