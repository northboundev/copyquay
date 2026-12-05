package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/atotto/clipboard"
)

func (systemClipboard) Read() (string, error) {
	// Match atotto's backend selection when both display servers are present.
	var probe []string
	if os.Getenv("WAYLAND_DISPLAY") != "" && hasCommand("wl-copy") && hasCommand("wl-paste") {
		probe = []string{"wl-paste", "--list-types"}
	} else if hasCommand("xclip") {
		probe = []string{"xclip", "-selection", "clipboard", "-t", "TARGETS", "-o"}
	}
	if len(probe) > 0 {
		if err := checkClipboardTypes(probe); err != nil {
			return "", err
		}
	}

	read := clipboard.ReadAll
	if len(probe) > 0 && probe[0] == "wl-paste" {
		// Without --type, wl-paste may fall back to a non-text selection.
		read = func() (string, error) { return clipboardCommand("wl-paste", "--type", "text", "--no-newline") }
	}
	text, err := read()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		// An empty selection or a selection without text makes paste exit nonzero.
		return "", nil
	}
	if err != nil || text == "" || len(probe) == 0 {
		return text, err
	}
	// X11 and Wayland command-line tools query targets and text separately.
	// Check again in case the selection changed during the read.
	if err := checkClipboardTypes(probe); err != nil {
		return "", err
	}
	return text, nil
}

func hasCommand(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func clipboardCommand(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return string(out), err
}

func checkClipboardTypes(probe []string) error {
	types, err := clipboardCommand(probe[0], probe[1:]...)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			// X11 owners may provide text without answering the TARGETS query.
			return nil
		}
		return err
	}
	if slices.Contains(strings.Fields(types), "x-kde-passwordManagerHint") {
		return errSensitiveClipboard
	}
	return nil
}
