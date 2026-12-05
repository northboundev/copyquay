package agent

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
)

// The hub defaults to 10 MiB. A hub with a lower custom limit rejects the
// upload with HTTP 413, which the agent treats as a permanent rejection.
const (
	maxImageBytes  = 10 << 20
	maxImageSide   = 16_384
	maxImagePixels = 40_000_000
)

var (
	errLargeImage   = errors.New("clipboard image exceeds the size or dimension limit, skipping")
	errInvalidImage = errors.New("clipboard image is invalid or unsupported, skipping")
)

func checkImageSize(width, height int) error {
	if width <= 0 || height <= 0 {
		return errInvalidImage
	}
	if width > maxImageSide || height > maxImageSide || width*height > maxImagePixels {
		return errLargeImage
	}
	return nil
}

func inspectImage(data []byte) (string, error) {
	if len(data) > maxImageBytes {
		return "", errLargeImage
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", errInvalidImage
	}
	return format, checkImageSize(config.Width, config.Height)
}

func readImage(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxImageBytes+1))
	if len(data) > maxImageBytes {
		return nil, errLargeImage
	}
	return data, err
}

type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buf.Len() {
		b.overflow = true
		return 0, errLargeImage
	}
	return b.buf.Write(p)
}

func encodePNG(img image.Image) ([]byte, error) {
	out := limitedBuffer{limit: maxImageBytes}
	err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, img)
	return out.buf.Bytes(), err
}

func clipboardPNG(data []byte) ([]byte, error) {
	format, err := inspectImage(data)
	if err != nil {
		return nil, err
	}
	// Decode JPEGs before writing because the system backends share PNG as
	// their paste format. Decode PNGs as well to reject incomplete blobs.
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errInvalidImage
	}
	if format == "png" {
		return trimPNG(data), nil
	}
	return encodePNG(img)
}

func trimPNG(data []byte) []byte {
	for offset := 8; len(data)-offset >= 12; {
		size := uint64(binary.BigEndian.Uint32(data[offset:]))
		if size > uint64(len(data)-offset-12) {
			break
		}
		end := offset + 12 + int(size)
		if size == 0 && string(data[offset+4:offset+8]) == "IEND" {
			return data[:end]
		}
		offset = end
	}
	return data
}
