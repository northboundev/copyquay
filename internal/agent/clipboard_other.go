//go:build !darwin && !linux && !windows

package agent

import (
	"errors"

	"github.com/atotto/clipboard"
)

type systemClipboard struct{}

func (systemClipboard) Read() (Content, error) {
	text, err := clipboard.ReadAll()
	return Content{text: text}, err
}

func (systemClipboard) Write(content Content) error {
	if len(content.image) != 0 {
		return errors.New("image clipboard unavailable")
	}
	return clipboard.WriteAll(content.text)
}

func focusedApps() ([]string, error) {
	return nil, errors.New("focused application unavailable")
}
