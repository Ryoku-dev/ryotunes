package look

import (
	"image"
	"testing"
)

// The label's barcode is real Interleaved 2 of 5: reading the bars and
// spaces back gives the digits printed beside it.
func TestBarcodeReadsBackItsDigits(t *testing.T) {
	digits := "041200300925"
	widths := itfWidths(digits)
	modules := 0
	for _, w := range widths {
		modules += w
	}
	if modules != 117 {
		t.Fatalf("12 digits take %d modules, want 117", modules)
	}
	read := ""
	for at := 4; at+10 <= len(widths)-3; at += 10 {
		var bars, spaces [5]byte
		for k := range 5 {
			bars[k], spaces[k] = byte(widths[at+2*k]/3), byte(widths[at+2*k+1]/3)
		}
		for d, pattern := range itf {
			if pattern == bars {
				read += string(rune('0' + d))
			}
		}
		for d, pattern := range itf {
			if pattern == spaces {
				read += string(rune('0' + d))
			}
		}
	}
	if read != digits {
		t.Fatalf("the barcode reads %q, the label prints %q", read, digits)
	}
}

// The sticker's colours come from the grating and the light, so they move
// when the case leans.
func TestStickerFoilChangesWithTheLean(t *testing.T) {
	size := image.Pt(120, 40)
	left, right := stickerFoil(size, -.5, 0), stickerFoil(size, .5, 0)
	differ := 0
	for i := 0; i < len(left.Pix); i += 4 {
		d := int(left.Pix[i]) - int(right.Pix[i]) + int(left.Pix[i+2]) - int(right.Pix[i+2])
		if d > 30 || d < -30 {
			differ++
		}
	}
	if differ < len(left.Pix)/4/10 {
		t.Fatalf("only %d of %d pixels change as the case leans", differ, len(left.Pix)/4)
	}
}
