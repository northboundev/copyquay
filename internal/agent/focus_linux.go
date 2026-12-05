package agent

import (
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	errFocusUnavailable = errors.New("focused application unavailable")
	x11Class            = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
)

func focusedApps() ([]string, error) {
	if os.Getenv("WAYLAND_DISPLAY") != "" || strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") {
		return nil, errFocusUnavailable
	}
	out, err := clipboardOutput(time.Second, 4096, "xprop", "-root", "_NET_ACTIVE_WINDOW")
	if err != nil {
		return nil, err
	}
	id, ok := activeWindow(string(out))
	if !ok {
		return nil, errFocusUnavailable
	}
	out, err = clipboardOutput(time.Second, 4096, "xprop", "-id", id, "WM_CLASS")
	if err != nil {
		return nil, err
	}
	var apps []string
	for _, match := range x11Class.FindAllString(string(out), -1) {
		if name, err := strconv.Unquote(match); err == nil && name != "" {
			apps = append(apps, name)
		}
	}
	return apps, nil
}

// activeWindow takes the first window ID after "#" in xprop's output, such as
// "_NET_ACTIVE_WINDOW(WINDOW): window id # 0x2a00007, 0x0". 0x0 means none.
func activeWindow(out string) (string, bool) {
	_, after, ok := strings.Cut(out, "#")
	if !ok {
		return "", false
	}
	fields := strings.Fields(strings.ReplaceAll(after, ",", " "))
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "0x") {
		return "", false
	}
	if value, err := strconv.ParseUint(fields[0], 0, 32); err != nil || value == 0 {
		return "", false
	}
	return fields[0], true
}
