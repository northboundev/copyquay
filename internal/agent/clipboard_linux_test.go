package agent

import (
	"bytes"
	"encoding/binary"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestClipboardTypeProbeRecognizesSensitiveHint(t *testing.T) {
	for _, tc := range []struct {
		script string
		want   error
	}{
		{script: `printf '%s\n' text/plain x-kde-passwordManagerHint`, want: errSensitiveClipboard},
		{script: `printf '%s\n' TARGETS UTF8_STRING x-kde-passwordManagerHint`, want: errSensitiveClipboard},
		{script: `printf '%s\n' text/plain x-kde-passwordManagerHintExtra`},
		{script: `exit 1`},
	} {
		if _, err := clipboardTypes([]string{"sh", "-c", tc.script}); err != tc.want {
			t.Fatalf("unexpected probe result: %v", err)
		}
	}
}

func TestLinuxImageClipboardCommands(t *testing.T) {
	dir := t.TempDir()
	data := syntheticImage(t, color.NRGBA{B: 200, A: 255})
	source, written := filepath.Join(dir, "source"), filepath.Join(dir, "written")
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("COPYQUAY_SOURCE", source)
	t.Setenv("COPYQUAY_WRITTEN", written)
	executable := func(name, script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	executable("xclip", `
		case "$*" in
		'-selection clipboard -t TARGETS -o') printf 'TARGETS image/png UTF8_STRING\n';;
		'-selection clipboard -t image/png -o') cat "$COPYQUAY_SOURCE";;
		'-selection clipboard -t image/png -i') cat > "$COPYQUAY_WRITTEN";;
		*) exit 7;;
		esac`)
	executable("wl-paste", `
		case "$*" in
		'--list-types') printf 'text/plain\nimage/png\n';;
		'--type image/png --no-newline') cat "$COPYQUAY_SOURCE";;
		*) exit 7;;
		esac`)
	executable("wl-copy", `
		test "$*" = '--type image/png' || exit 7
		cat > "$COPYQUAY_WRITTEN"`)
	executable("xprop", `
		case "$*" in
		'-root _NET_ACTIVE_WINDOW') printf '_NET_ACTIVE_WINDOW(WINDOW): window id # 0x123\n';;
		'-id 0x123 WM_CLASS') printf 'WM_CLASS(STRING) = "example", "Synthetic App"\n';;
		*) exit 7;;
		esac`)

	for _, display := range []string{"", "wayland-test"} {
		t.Setenv("WAYLAND_DISPLAY", display)
		t.Setenv("XDG_SESSION_TYPE", "")
		content, err := (systemClipboard{}).Read()
		if err != nil || !bytes.Equal(content.image, data) {
			t.Fatalf("read failed for display %q: %v", display, err)
		}
		if err := (systemClipboard{}).Write(content); err != nil {
			t.Fatalf("write failed for display %q: %v", display, err)
		}
		got, err := os.ReadFile(written)
		if err != nil || !bytes.Equal(data, got) {
			t.Fatal("clipboard command did not receive the exact PNG")
		}
		apps, err := focusedApps()
		if display == "" {
			if err != nil || !slices.Equal(apps, []string{"example", "Synthetic App"}) {
				t.Fatal("failed to obtain both X11 window classes")
			}
		} else if err == nil {
			t.Fatal("Wayland used X11 focus detection")
		}
	}
}

func TestActiveWindowParsing(t *testing.T) {
	for out, want := range map[string]string{
		"_NET_ACTIVE_WINDOW(WINDOW): window id # 0x2a00007\n":      "0x2a00007",
		"_NET_ACTIVE_WINDOW(WINDOW): window id # 0x2a00007, 0x0\n": "0x2a00007",
		"_NET_ACTIVE_WINDOW(WINDOW): window id # 0x0\n":            "",
		"_NET_ACTIVE_WINDOW(WINDOW): window id # 0x0, 0x2a00007\n": "",
		"_NET_ACTIVE_WINDOW:  not found.\n":                        "",
	} {
		got, ok := activeWindow(out)
		if got != want || ok != (want != "") {
			t.Errorf("activeWindow(%q) = %q, %v", out, got, ok)
		}
	}
}

func TestLinuxTextWinsOverAccompanyingImage(t *testing.T) {
	dir := t.TempDir()
	data := syntheticImage(t, color.NRGBA{G: 200, A: 255})
	source := filepath.Join(dir, "source")
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("COPYQUAY_SOURCE", source)
	for _, tc := range []struct {
		targets, text string
		image         bool
	}{
		{targets: "TARGETS UTF8_STRING image/png", text: "A1\tB1", image: false},
		{targets: "TARGETS UTF8_STRING image/png", text: "https://example.com/picture.png", image: true},
		{targets: "TARGETS image/png", image: true},
		{targets: "TARGETS text/uri-list UTF8_STRING image/png", text: "file:///tmp/example.png", image: false},
	} {
		t.Setenv("COPYQUAY_TARGETS", tc.targets)
		t.Setenv("COPYQUAY_TEXT", tc.text)
		script := `#!/bin/sh
case "$*" in
'-selection clipboard -t TARGETS -o') printf '%s\n' "$COPYQUAY_TARGETS";;
'-selection clipboard -o') test -n "$COPYQUAY_TEXT" || exit 1; printf '%s' "$COPYQUAY_TEXT";;
'-selection clipboard -t image/png -o') cat "$COPYQUAY_SOURCE";;
*) exit 7;;
esac`
		if err := os.WriteFile(filepath.Join(dir, "xclip"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		content, err := (systemClipboard{}).Read()
		if err != nil {
			t.Fatal(err)
		}
		if tc.image != (len(content.image) != 0) || (!tc.image && content.text != tc.text) {
			t.Fatalf("targets %q, text %q: got image=%v text=%q", tc.targets, tc.text, len(content.image) != 0, content.text)
		}
	}
}

func TestParseX11Timestamp(t *testing.T) {
	raw8 := binary.LittleEndian.AppendUint64(nil, 0x1234)
	raw4 := binary.LittleEndian.AppendUint32(nil, 0x5678)
	for out, want := range map[string]uint64{
		"123456\n":   123456,
		"-1\n":       0xffffffff,
		string(raw8): 0x1234,
		string(raw4): 0x5678,
		"":           0,
		"abc":        0,
	} {
		if got := parseX11Timestamp([]byte(out)); got != want {
			t.Errorf("parseX11Timestamp(%q) = %d, want %d", out, got, want)
		}
	}
}

// TestX11TimestampSeparatesSensitiveCopies copies one password twice on X11.
// The selection timestamp tells the copies apart, so the second one blocks a
// remote clip that was announced before it.
func TestX11TimestampSeparatesSensitiveCopies(t *testing.T) {
	dir := t.TempDir()
	state := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("COPYQUAY_DIR", dir)
	script := `#!/bin/sh
case "$*" in
'-selection clipboard -t TIMESTAMP -o') test -s "$COPYQUAY_DIR/timestamp" || exit 1
	if test -f "$COPYQUAY_DIR/tick"; then n=$(cat "$COPYQUAY_DIR/timestamp"); echo $((n+1)) > "$COPYQUAY_DIR/timestamp"; echo "$n"
	else cat "$COPYQUAY_DIR/timestamp"; fi;;
'-selection clipboard -t TARGETS -o') cat "$COPYQUAY_DIR/targets";;
'-selection clipboard -o') printf '%s' "$(cat "$COPYQUAY_DIR/text")";;
*) exit 7;;
esac`
	state("xclip", script)
	if err := os.Chmod(filepath.Join(dir, "xclip"), 0700); err != nil {
		t.Fatal(err)
	}
	sensitive := func(timestamp string) {
		state("timestamp", timestamp)
		state("targets", "TARGETS UTF8_STRING x-kde-passwordManagerHint\n")
		state("text", "synthetic secret")
	}

	sensitive("1000\n")
	if content, err := (systemClipboard{}).Read(); err != errSensitiveClipboard || content.seq != 1000 {
		t.Fatalf("sensitive read: seq %d, %v", content.seq, err)
	}
	start := time.Now()
	sync := syncState{clipboard: systemClipboard{}, send: true, pauseKnown: true}
	_ = sync.observe(start)
	sensitive("2000\n")
	_ = sync.observe(start.Add(2 * time.Second))
	u := update{node: "local", receivedAt: start.Add(time.Second),
		clip: sample("1", "remote", "other", start)}
	if applied, _ := sync.apply(u, start.Add(3*time.Second)); applied {
		t.Fatal("remote clip overwrote a sensitive copy repeated on X11")
	}
	if !sync.pending.empty() {
		t.Fatal("sensitive content was queued")
	}

	// A selection that changes during the read is not trusted.
	state("targets", "TARGETS UTF8_STRING\n")
	state("tick", "")
	if _, err := (systemClipboard{}).Read(); err != errClipboardChanged {
		t.Fatalf("read during a change: %v", err)
	}
	// Owners that do not report the time leave the sequence unknown.
	_ = os.Remove(filepath.Join(dir, "tick"))
	state("timestamp", "")
	if content, err := (systemClipboard{}).Read(); err != nil || content.seq != 0 || content.text != "synthetic secret" {
		t.Fatalf("read without TIMESTAMP: %+v, %v", content, err)
	}
}
