package agent

import "testing"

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
		if err := checkClipboardTypes([]string{"sh", "-c", tc.script}); err != tc.want {
			t.Fatalf("unexpected probe result: %v", err)
		}
	}
}
