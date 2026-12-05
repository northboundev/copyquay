package agent

import (
	"encoding/binary"
	"image/color"
	"testing"
)

func TestDIBV5PreservesAlphaAndRowOrder(t *testing.T) {
	want := color.NRGBA{R: 240, G: 70, B: 18, A: 90}
	data, err := pngDIB(syntheticImage(t, want))
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeDIB(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.NRGBAAt(1, 0) != want || got.NRGBAAt(1, 1) != (color.NRGBA{}) {
		t.Fatal("DIB round trip changed pixel values or orientation")
	}
}

func TestDIB24BitBottomUpAndDimensionLimit(t *testing.T) {
	data := make([]byte, 48)
	binary.LittleEndian.PutUint32(data, 40)
	binary.LittleEndian.PutUint32(data[4:], 1)
	binary.LittleEndian.PutUint32(data[8:], 2)
	binary.LittleEndian.PutUint16(data[12:], 1)
	binary.LittleEndian.PutUint16(data[14:], 24)
	copy(data[40:], []byte{20, 10, 30, 0, 60, 50, 40, 0})
	img, err := decodeDIB(data)
	if err != nil {
		t.Fatal(err)
	}
	if img.NRGBAAt(0, 0) != (color.NRGBA{R: 40, G: 50, B: 60, A: 255}) ||
		img.NRGBAAt(0, 1) != (color.NRGBA{R: 30, G: 10, B: 20, A: 255}) {
		t.Fatal("DIB rows, padding or BGR channels decoded incorrectly")
	}
	if _, err := decodeDIB(data[:41]); err != errInvalidImage {
		t.Fatal("truncated pixels were accepted")
	}
	binary.LittleEndian.PutUint32(data[4:], maxImageSide+1)
	if _, err := decodeDIB(data); err != errLargeImage {
		t.Fatal("oversized DIB was accepted")
	}
}
