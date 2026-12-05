package hub

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
)

const (
	maxImageSide   = 16_384
	maxImagePixels = 40_000_000
)

var errDimensions = errors.New("Images must be at most 40 megapixels and 16,384 pixels per side.")

func validateDimensions(width, height int) error {
	if width <= 0 || height <= 0 {
		return errInput
	}
	if width > maxImageSide || height > maxImageSide || width*height > maxImagePixels {
		return errDimensions
	}
	return nil
}

func validateImage(data []byte, mime string) error {
	if mime == "image/webp" {
		return validateWebP(data)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return errInput
	}
	return validateDimensions(config.Width, config.Height)
}

func uint24(data []byte) int {
	return int(data[0]) | int(data[1])<<8 | int(data[2])<<16
}

func webPChunk(data []byte) (tag string, payload, rest []byte, err error) {
	if len(data) < 8 {
		return "", nil, nil, errInput
	}
	size := uint64(binary.LittleEndian.Uint32(data[4:8]))
	padded := size + size%2
	if padded > uint64(len(data)-8) {
		return "", nil, nil, errInput
	}
	return string(data[:4]), data[8 : 8+int(size)], data[8+int(padded):], nil
}

func webPBitstreamSize(tag string, data []byte) (image.Point, error) {
	var size image.Point
	switch tag {
	case "VP8 ":
		if len(data) < 10 || data[0]&1 != 0 || string(data[3:6]) != "\x9d\x01\x2a" {
			return size, errInput
		}
		size.X = int(binary.LittleEndian.Uint16(data[6:8]) & 0x3fff)
		size.Y = int(binary.LittleEndian.Uint16(data[8:10]) & 0x3fff)
	case "VP8L":
		if len(data) < 5 || data[0] != 0x2f || data[4]&0xe0 != 0 {
			return size, errInput
		}
		bits := binary.LittleEndian.Uint32(data[1:5])
		size.X = int(bits&0x3fff) + 1
		size.Y = int(bits>>14&0x3fff) + 1
	}
	return size, validateDimensions(size.X, size.Y)
}

func validateWebP(data []byte) error {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" ||
		uint64(binary.LittleEndian.Uint32(data[4:8])) != uint64(len(data)-8) {
		return errInput
	}
	var canvas image.Point
	sized := false
	for remaining := data[12:]; len(remaining) != 0; {
		tag, chunk, rest, err := webPChunk(remaining)
		if err != nil {
			return err
		}
		remaining = rest
		switch tag {
		case "VP8X":
			if len(chunk) < 10 {
				return errInput
			}
			canvas = image.Pt(uint24(chunk[4:7])+1, uint24(chunk[7:10])+1)
			if err := validateDimensions(canvas.X, canvas.Y); err != nil {
				return err
			}
			sized = true
		case "VP8 ", "VP8L":
			size, err := webPBitstreamSize(tag, chunk)
			if err != nil {
				return err
			}
			if canvas != (image.Point{}) && size != canvas {
				return errInput
			}
			sized = true
		case "ANMF":
			if err := validateWebPFrame(chunk, canvas); err != nil {
				return err
			}
		}
	}
	if !sized {
		return errInput
	}
	return nil
}

func validateWebPFrame(data []byte, canvas image.Point) error {
	if len(data) < 16 {
		return errInput
	}
	frame := image.Pt(uint24(data[6:9])+1, uint24(data[9:12])+1)
	if err := validateDimensions(frame.X, frame.Y); err != nil {
		return err
	}
	if 2*uint24(data[:3])+frame.X > canvas.X || 2*uint24(data[3:6])+frame.Y > canvas.Y {
		return errInput
	}
	sized := false
	for remaining := data[16:]; len(remaining) != 0; {
		tag, chunk, rest, err := webPChunk(remaining)
		if err != nil {
			return err
		}
		remaining = rest
		if tag == "VP8 " || tag == "VP8L" {
			size, err := webPBitstreamSize(tag, chunk)
			if err != nil {
				return err
			}
			if size != frame {
				return errInput
			}
			sized = true
		}
	}
	if !sized {
		return errInput
	}
	return nil
}
