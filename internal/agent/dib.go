package agent

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math/bits"
)

// Windows clipboard bitmaps are packed DIBs with no BITMAPFILEHEADER.
const (
	dibFormat         = 8  // CF_DIB
	dibV5Format       = 17 // CF_DIBV5
	dibRGB            = 0
	dibBitfields      = 3
	dibAlphaBitfields = 6
	dibV5HeaderSize   = 124
	maxDIBBytes       = maxImagePixels*4 + maxImageSide*4 + 64<<10
)

// preferredDIBFormat picks the bitmap format that comes first in the
// clipboard's enumeration order, which is the one the application placed
// rather than the one Windows converted from it.
func preferredDIBFormat(order []uintptr) uintptr {
	for _, format := range order {
		if format == dibFormat || format == dibV5Format {
			return format
		}
	}
	return 0
}

func decodeDIB(data []byte) (*image.NRGBA, error) {
	if len(data) < 40 {
		return nil, errInvalidImage
	}
	u16, u32 := binary.LittleEndian.Uint16, binary.LittleEndian.Uint32
	headerSize := int(u32(data))
	if headerSize < 40 || headerSize > len(data) || u16(data[12:]) != 1 {
		return nil, errInvalidImage
	}
	width, height := int(int32(u32(data[4:]))), int(int32(u32(data[8:])))
	topDown := height < 0
	if topDown {
		height = -height
	}
	if err := checkImageSize(width, height); err != nil {
		return nil, err
	}
	depth, compression := int(u16(data[14:])), u32(data[16:])
	var masks [4]dibMask
	offset := headerSize
	switch compression {
	case dibRGB:
		if depth == 16 {
			masks = [4]dibMask{newDIBMask(0x7c00), newDIBMask(0x03e0), newDIBMask(0x001f)}
		}
	case dibBitfields, dibAlphaBitfields:
		if depth != 16 && depth != 32 {
			return nil, errInvalidImage
		}
		count := 3
		if compression == dibAlphaBitfields || headerSize >= 56 {
			count = 4
		}
		end := 40 + 4*count
		if headerSize == 40 {
			offset = end // BITMAPINFOHEADER stores masks between header and pixels.
		} else if headerSize < end {
			return nil, errInvalidImage
		}
		if len(data) < end {
			return nil, errInvalidImage
		}
		for i := range count {
			masks[i] = newDIBMask(u32(data[40+4*i:]))
		}
	default:
		return nil, errInvalidImage
	}

	paletteSize := int(u32(data[32:]))
	switch depth {
	case 1, 4, 8:
		if paletteSize == 0 {
			paletteSize = 1 << depth
		}
		if paletteSize > 1<<depth {
			return nil, errInvalidImage
		}
	case 16, 24, 32:
	default:
		return nil, errInvalidImage
	}
	if paletteSize > (len(data)-offset)/4 {
		return nil, errInvalidImage
	}
	palette := data[offset : offset+4*paletteSize]
	offset += len(palette)
	stride := (width*depth + 31) / 32 * 4
	if compression == dibBitfields && headerSize > 40 && len(data)-offset >= 12 &&
		bytes.Equal(data[offset:offset+12], data[40:52]) {
		// CF_DIBV5 synthesized from a BI_BITFIELDS CF_DIB can repeat the three
		// color masks after the header. Skip them when the pixels still fit.
		pixels := len(data) - offset - 12
		if sizeImage := int(u32(data[20:])); height <= pixels/stride && (sizeImage == 0 || sizeImage <= pixels) {
			offset += 12
		}
	}
	if height > (len(data)-offset)/stride {
		return nil, errInvalidImage
	}

	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		row := y
		if !topDown {
			row = height - 1 - y
		}
		src := data[offset+row*stride:][:stride]
		dst := img.Pix[y*img.Stride:]
		for x := range width {
			pixel, ok := dibPixel(src, x, depth, masks, palette)
			if !ok {
				return nil, errInvalidImage
			}
			copy(dst[4*x:], []byte{pixel.R, pixel.G, pixel.B, pixel.A})
		}
	}
	if masks[3].mask != 0 {
		// Many applications leave the alpha byte at zero. A bitmap with no
		// visible pixel at all is meant to be opaque.
		transparent := true
		for i := 3; i < len(img.Pix); i += 4 {
			if img.Pix[i] != 0 {
				transparent = false
				break
			}
		}
		if transparent {
			for i := 3; i < len(img.Pix); i += 4 {
				img.Pix[i] = 255
			}
		}
	}
	return img, nil
}

type dibMask struct {
	mask  uint32
	shift int
	max   uint64
}

func newDIBMask(mask uint32) dibMask {
	shift := bits.TrailingZeros32(mask)
	return dibMask{mask, shift, uint64(mask >> shift)}
}

func (m dibMask) channel(pixel uint32, fallback byte) byte {
	if m.mask == 0 {
		return fallback
	}
	value := uint64((pixel & m.mask) >> m.shift)
	return byte((255*value + m.max/2) / m.max)
}

func dibPixel(src []byte, x, depth int, masks [4]dibMask, palette []byte) (color.NRGBA, bool) {
	switch depth {
	case 1, 4, 8:
		bit := x * depth
		index := int(src[bit/8]>>(8-depth-bit%8)) & ((1 << depth) - 1)
		if index >= len(palette)/4 {
			return color.NRGBA{}, false
		}
		bgr := palette[4*index:]
		return color.NRGBA{R: bgr[2], G: bgr[1], B: bgr[0], A: 255}, true
	case 24:
		bgr := src[x*3:]
		return color.NRGBA{R: bgr[2], G: bgr[1], B: bgr[0], A: 255}, true
	case 32:
		if masks[0].mask == 0 {
			bgr := src[x*4:]
			return color.NRGBA{R: bgr[2], G: bgr[1], B: bgr[0], A: 255}, true
		}
	}
	var value uint32
	if depth == 16 {
		value = uint32(binary.LittleEndian.Uint16(src[2*x:]))
	} else {
		value = binary.LittleEndian.Uint32(src[4*x:])
	}
	return color.NRGBA{
		R: masks[0].channel(value, 0), G: masks[1].channel(value, 0),
		B: masks[2].channel(value, 0), A: masks[3].channel(value, 255),
	}, true
}

func pngDIB(data []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errInvalidImage
	}
	b := img.Bounds()
	width, height := b.Dx(), b.Dy()
	out := make([]byte, dibV5HeaderSize+width*height*4)
	put32 := binary.LittleEndian.PutUint32
	put32(out, dibV5HeaderSize)
	put32(out[4:], uint32(width))
	put32(out[8:], uint32(-height)) // top-down rows
	binary.LittleEndian.PutUint16(out[12:], 1)
	binary.LittleEndian.PutUint16(out[14:], 32)
	put32(out[16:], dibBitfields)
	put32(out[20:], uint32(width*height*4))
	put32(out[40:], 0x00ff0000)
	put32(out[44:], 0x0000ff00)
	put32(out[48:], 0x000000ff)
	put32(out[52:], 0xff000000)
	put32(out[56:], 0x73524742) // LCS_sRGB
	put32(out[108:], 4)         // LCS_GM_IMAGES

	row := out[dibV5HeaderSize:]
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			p := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			row[0], row[1], row[2], row[3] = p.B, p.G, p.R, p.A
			row = row[4:]
		}
	}
	return out, nil
}
