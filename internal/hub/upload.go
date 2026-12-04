package hub

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/northboundev/copyquay/internal/clip"
)

var (
	errLarge = errors.New("The clipboard item is too large.")
	errInput = errors.New("Send non-empty text or a PNG, JPEG or WebP image.")
)

func uploadError(w http.ResponseWriter, err error) {
	var maxBytes *http.MaxBytesError
	switch {
	case errors.Is(err, errLarge), errors.As(err, &maxBytes):
		fail(w, http.StatusRequestEntityTooLarge, errLarge.Error())
	default:
		fail(w, http.StatusBadRequest, errInput.Error())
	}
}

func readLimited(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = errLarge
	}
	return data, err
}

type upload struct {
	kind string
	mime string
	data []byte
}

func textUpload(text string) (upload, error) {
	if len(text) > clip.MaxText {
		return upload{}, errLarge
	}
	if text == "" {
		return upload{}, errInput
	}
	return upload{"text", "text/plain", []byte(text)}, nil
}

func readText(w http.ResponseWriter, r *http.Request) (upload, error) {
	// JSON can represent each byte of a text clip as a six-byte escape.
	r.Body = http.MaxBytesReader(w, r.Body, 6*clip.MaxText+4096)
	decoder := json.NewDecoder(r.Body)
	var input struct{ Kind, Text string }
	if err := decoder.Decode(&input); err != nil {
		return upload{}, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err != nil {
			return upload{}, err
		}
		return upload{}, errInput
	}
	if input.Kind != "text" {
		return upload{}, errInput
	}
	return textUpload(input.Text)
}

func (h *Hub) readForm(w http.ResponseWriter, r *http.Request, share bool) (upload, error) {
	limit := h.maxImage + (64 << 10)
	if share {
		limit += clip.MaxText
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	reader, err := r.MultipartReader()
	if err != nil {
		return upload{}, err
	}
	var image upload
	fields := make(map[string]string, 3)
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return upload{}, err
		}
		name := part.FormName()
		if part.FileName() != "" || strings.HasPrefix(part.Header.Get("Content-Type"), "image/") {
			if image.kind != "" {
				return upload{}, errInput
			}
			data, err := readLimited(part, h.maxImage)
			if err != nil {
				return upload{}, err
			}
			actual := http.DetectContentType(data)
			switch actual {
			case "image/png", "image/jpeg", "image/webp":
				image = upload{"image", actual, data}
			default:
				return upload{}, errInput
			}
			continue
		}
		if share && (name == "title" || name == "text" || name == "url") {
			data, err := readLimited(part, clip.MaxText)
			if err != nil {
				return upload{}, err
			}
			fields[name] = string(data)
		}
	}
	// The multipart reader can stop at the final delimiter with unread
	// epilogue bytes. Drain through the same limit before accepting the item.
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		return upload{}, err
	}
	if image.kind != "" {
		return image, nil
	}
	if !share {
		return upload{}, errInput
	}
	text := fields["text"]
	if url := fields["url"]; url != "" && url != text {
		if text != "" {
			text += "\n"
		}
		text += url
	}
	if text == "" {
		text = fields["title"]
	}
	return textUpload(text)
}

func (h *Hub) post(w http.ResponseWriter, r *http.Request) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var input upload
	var err error
	switch mediaType {
	case "application/json":
		input, err = readText(w, r)
	case "multipart/form-data":
		input, err = h.readForm(w, r, false)
	default:
		fail(w, http.StatusUnsupportedMediaType, errInput.Error())
		return
	}
	if err != nil {
		uploadError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, h.add(r, input.kind, input.mime, input.data))
}

func (h *Hub) share(w http.ResponseWriter, r *http.Request) {
	input, err := h.readForm(w, r, true)
	if err != nil {
		uploadError(w, err)
		return
	}
	h.add(r, input.kind, input.mime, input.data)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
