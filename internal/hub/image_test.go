package hub

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"slices"
	"testing"
)

func TestImageDimensionLimits(t *testing.T) {
	pixel := image.NewRGBA(image.Rect(0, 0, 1, 1))
	var pngData, jpegData bytes.Buffer
	if err := png.Encode(&pngData, pixel); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&jpegData, pixel, nil); err != nil {
		t.Fatal(err)
	}
	// Keep only the metadata needed to read the dimensions.
	pngHeader := slices.Clone(pngData.Bytes()[:33])
	binary.BigEndian.PutUint32(pngHeader[16:20], maxImageSide+1)
	binary.BigEndian.PutUint32(pngHeader[29:33], crc32.ChecksumIEEE(pngHeader[12:29]))
	sof := bytes.Index(jpegData.Bytes(), []byte{0xff, 0xc0})
	if sof < 0 {
		t.Fatal("missing JPEG frame header")
	}
	sofLength := int(binary.BigEndian.Uint16(jpegData.Bytes()[sof+2 : sof+4]))
	jpegHeader := slices.Clone(jpegData.Bytes()[:sof+2+sofLength])
	binary.BigEndian.PutUint16(jpegHeader[sof+5:sof+7], 8000)
	binary.BigEndian.PutUint16(jpegHeader[sof+7:sof+9], 6000)
	jpegHeader = append(jpegHeader, 0xff, 0xda, 0, 2)

	h := newHub(fakeNetwork{id: alpha}, nil, 4096)
	for _, header := range [][]byte{pngHeader, jpegHeader} {
		for _, path := range []string{"/api/clips", "/share"} {
			ct, body := multipartRequest(t, nil, header)
			w := request(h, "POST", path, ct, body)
			expectStatus(t, w, 400)
			if decoded := decode[map[string]string](t, w); decoded["code"] != "imageDimensions" {
				t.Fatalf("expected dimensions error, got %v", decoded)
			}
		}
	}
	ct, body := multipartRequest(t, nil, jpegData.Bytes())
	expectStatus(t, request(h, "POST", "/api/clips", ct, body), 201)
}

func webPTestChunk(tag string, payload []byte) []byte {
	data := append([]byte(tag), binary.LittleEndian.AppendUint32(nil, uint32(len(payload)))...)
	data = append(data, payload...)
	if len(payload)%2 != 0 {
		data = append(data, 0)
	}
	return data
}

func webPTestFile(chunks ...[]byte) []byte {
	return webPTestChunk("RIFF", append([]byte("WEBP"), slices.Concat(chunks...)...))
}

func TestWebPDimensions(t *testing.T) {
	vp8 := webPTestChunk("VP8 ", []byte{0, 0, 0, 0x9d, 0x01, 0x2a, 2, 0, 2, 0})
	vp8l := webPTestChunk("VP8L", []byte{0x2f, 1, 0x40, 0, 0})
	vp8x := webPTestChunk("VP8X", []byte{0, 0, 0, 0, 1, 0, 0, 1, 0, 0})
	frame := make([]byte, 16)
	frame[6], frame[9] = 1, 1
	anim := webPTestChunk("ANMF", append(frame, vp8l...))
	canvas := slices.Clone(vp8x)
	canvas[8] = 2 // animation flag
	largeVP8 := slices.Clone(vp8)
	binary.LittleEndian.PutUint16(largeVP8[14:16], 8000)
	binary.LittleEndian.PutUint16(largeVP8[16:18], 6000)
	largeVP8L := webPTestChunk("VP8L", binary.LittleEndian.AppendUint32([]byte{0x2f}, 7999|5999<<14))
	largeCanvas := slices.Clone(vp8x)
	largeCanvas[14] = 0x40 // width minus one becomes 0x4001
	largeFrame := webPTestChunk("ANMF", append(frame, largeVP8L...))

	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"VP8", webPTestFile(vp8), nil},
		{"VP8L", webPTestFile(vp8l), nil},
		{"VP8X", webPTestFile(vp8x, vp8), nil},
		{"animated", webPTestFile(canvas, webPTestChunk("ANIM", make([]byte, 6)), anim), nil},
		{"VP8 pixel limit", webPTestFile(largeVP8), errDimensions},
		{"VP8L pixel limit", webPTestFile(largeVP8L), errDimensions},
		{"VP8X side limit", webPTestFile(largeCanvas, vp8), errDimensions},
		{"oversized VP8 inside small canvas", webPTestFile(vp8x, largeVP8), errDimensions},
		{"oversized frame bitstream", webPTestFile(canvas, largeFrame), errDimensions},
		{"truncated chunk", webPTestFile(vp8l[:len(vp8l)-2]), errInput},
		{"truncated bitstream", webPTestFile(webPTestChunk("VP8L", []byte{0x2f})), errInput},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateImage(tc.data, "image/webp"); err != tc.want {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
