package agent

import (
	"os"

	"github.com/atotto/clipboard"
)

func configureClipboard() error {
	if os.Getenv("LC_ALL") == "" && os.Getenv("LC_CTYPE") == "" && os.Getenv("LANG") == "" {
		return os.Setenv("LC_CTYPE", "UTF-8")
	}
	return nil
}

func (systemClipboard) Read() (string, error) {
	// pbpaste cannot expose pasteboard types such as org.nspasteboard.ConcealedType.
	return clipboard.ReadAll()
}
