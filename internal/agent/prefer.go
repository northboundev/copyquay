package agent

import (
	"net/url"
	"path"
	"strings"
)

var imageExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true,
	".tif": true, ".tiff": true, ".heic": true, ".heif": true, ".avif": true, ".svg": true,
}

// preferImage reports whether an image offered together with text should be
// synced instead of the text. Spreadsheets, word processors and file managers
// offer a rendering or an icon next to the real text, so non-empty text wins
// unless it is only the URL or file name that browsers put next to a copied
// image.
func preferImage(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return true
	}
	if len(text) > 4096 || strings.ContainsAny(text, "\r\n") {
		return false
	}
	if u, err := url.Parse(text); err == nil && !strings.ContainsAny(text, " \t") {
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "file", "data", "blob":
			return true
		}
	}
	return !strings.ContainsAny(text, `/\`) && imageExtensions[strings.ToLower(path.Ext(text))]
}

// supportedImageMIME reports whether the agent can paste a remote image.
// An empty type is left to the decoder.
func supportedImageMIME(mime string) bool {
	return mime == "" || mime == "image/png" || mime == "image/jpeg"
}
