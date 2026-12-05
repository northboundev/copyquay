//go:build !darwin && !linux && !windows

package agent

import "github.com/atotto/clipboard"

func (systemClipboard) Read() (string, error) { return clipboard.ReadAll() }
