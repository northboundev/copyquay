package agent

import (
	"strings"
	"testing"
)

func TestWindowsReadLimit(t *testing.T) {
	data := make([]uint16, windowsReadLimit)
	for i := range data {
		data[i] = 'a'
	}
	if _, err := readWindowsText(data); err != errLargeClipboard {
		t.Fatal("read cap did not catch truncated text")
	}
	data[len(data)-1] = 0
	if text, err := readWindowsText(data); err != nil || text != strings.Repeat("a", windowsReadLimit-1) {
		t.Fatal("terminated text within the read cap was rejected")
	}
}
